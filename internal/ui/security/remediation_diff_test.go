package security

// The Remediation diff opens in the viewer of the git view (DEVDESK-1045): a KindDiff
// computed by patch.Unified, without git, cut at the git view's caps.
//
// The source is only reached through newRemediationDiffSource and the viewer's
// capability interfaces, so these tests do not fix how it is built.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/dockerfile"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/patch"
	"github.com/anthnel/devdesk/internal/remediation"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
	"github.com/anthnel/devdesk/internal/viewer"
)

// ── Fixtures ─────────────────────────────────────────────────────────────────

// paddedDockerfile is total lines of comments with a FROM on each of the given lines.
func paddedDockerfile(total int, froms map[int]string) []string {
	lines := make([]string, total)
	for i := range lines {
		lines[i] = fmt.Sprintf("# line %d", i+1)
	}
	for at, image := range froms {
		lines[at-1] = "FROM " + image
	}
	return lines
}

// writeDockerfile puts content in a new directory outside any repository.
func writeDockerfile(t *testing.T, content string) string {
	t.Helper()
	dir := gitrepo.NotARepository(t)
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// bumps moves each image of content named in to, with the parser's own spans.
func bumps(t *testing.T, content string, to map[string]string) []remediationChange {
	t.Helper()
	var out []remediationChange
	for _, st := range dockerfile.Parse([]byte(content)).Stages {
		ref, ok := to[st.Image]
		if st.Kind != dockerfile.KindImage || !ok {
			continue
		}
		out = append(out, remediationChange{
			File: "Dockerfile", Line: st.Line,
			Edit: patch.Edit{Span: st.Span, Old: st.Image, New: ref},
		})
	}
	if len(out) == 0 {
		t.Fatal("setup: nothing to bump")
	}
	return out
}

// diffSource is the source of content's bumps, in its own directory.
func diffSource(t *testing.T, content string, to map[string]string) viewer.Source {
	t.Helper()
	return newRemediationDiffSource(writeDockerfile(t, content), bumps(t, content, to))
}

var twoBumps = map[string]string{"golang:1.21": "golang:1.23", "alpine:3.18": "alpine:3.21"}

func loadText(t *testing.T, src viewer.Source) string {
	t.Helper()
	body, err := src.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return string(body)
}

func loadNotes(t *testing.T, src viewer.Source) (string, []string) {
	t.Helper()
	annotated, ok := src.(viewer.Annotated)
	if !ok {
		t.Fatalf("%T says nothing about what it read: it is not viewer.Annotated", src)
	}
	body, notes, err := annotated.LoadAnnotated()
	if err != nil {
		t.Fatalf("LoadAnnotated: %v", err)
	}
	return string(body), notes
}

func viewerStep(t *testing.T, m uiviewer.Model, msg tea.Msg) (uiviewer.Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	updated, ok := next.(uiviewer.Model)
	if !ok {
		t.Fatalf("Update() returned %T", next)
	}
	return updated, cmd
}

// openDiff opens the source in the viewer at width cells and reads it.
func openDiff(t *testing.T, src viewer.Source, width int) uiviewer.Model {
	t.Helper()
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	m := uiviewer.NewWithSource(testConfig(), src)
	m, _ = viewerStep(t, m, tea.WindowSizeMsg{Width: width, Height: 40})
	for _, msg := range testutil.Msgs(m.Init()) {
		m, _ = viewerStep(t, m, msg)
	}
	return m
}

func press(t *testing.T, m uiviewer.Model, keys ...string) uiviewer.Model {
	t.Helper()
	for _, key := range keys {
		m, _ = viewerStep(t, m, testutil.Key(key))
	}
	return m
}

func paneFooter(m uiviewer.Model, width int) string { return ansi.Strip(m.RenderFooter(width)) }

func paneHeader(t *testing.T, m uiviewer.Model, key string) string {
	t.Helper()
	for _, info := range m.GetHeaderInfo("ctx") {
		if info.Key == key {
			return info.Value
		}
	}
	t.Fatalf("no %q in the header", key)
	return ""
}

// ── Criteria 1 and 2: real hunks ─────────────────────────────────────────────

// expectedDiff is what git would print for the two bumps of lines, one hunk per
// {first, last} range of line numbers.
func expectedDiff(lines []string, hunks ...[2]int) string {
	var b strings.Builder
	b.WriteString("diff --git a/Dockerfile b/Dockerfile\n--- a/Dockerfile\n+++ b/Dockerfile\n")
	after := strings.NewReplacer("golang:1.21", "golang:1.23", "alpine:3.18", "alpine:3.21")
	for _, h := range hunks {
		n := h[1] - h[0] + 1
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", h[0], n, h[0], n)
		for _, line := range lines[h[0]-1 : h[1]] {
			if after.Replace(line) == line {
				b.WriteString(" " + line + "\n")
				continue
			}
			b.WriteString("-" + line + "\n+" + after.Replace(line) + "\n")
		}
	}
	return b.String()
}

func TestTheRemediationDiffHasRealHunks(t *testing.T) {
	cases := []struct {
		name  string
		froms map[int]string
		hunks [][2]int
	}{
		{"20 lines apart", map[int]string{5: "golang:1.21", 25: "alpine:3.18"}, [][2]int{{2, 8}, {22, 28}}},
		{"5 lines apart", map[int]string{5: "golang:1.21", 10: "alpine:3.18"}, [][2]int{{2, 13}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lines := paddedDockerfile(30, tc.froms)
			got := loadText(t, diffSource(t, strings.Join(lines, "\n")+"\n", twoBumps))
			if want := expectedDiff(lines, tc.hunks...); got != want {
				t.Errorf("diff:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// sgrParams is the parameter run that paints c as a foreground.
func sgrParams(t *testing.T, style lipgloss.Style) string {
	t.Helper()
	m := regexp.MustCompile(`38;2;\d+;\d+;\d+`).FindString(style.Render("x"))
	if m == "" {
		t.Fatal("setup: the theme colour renders no foreground")
	}
	return m
}

func rawRow(frame, text string) string {
	for row := range strings.SplitSeq(frame, "\n") {
		if strings.Contains(ansi.Strip(row), text) {
			return row
		}
	}
	return ""
}

func TestTheRemediationDiffIsDrawnLikeTheGitDiff(t *testing.T) {
	lines := paddedDockerfile(30, map[int]string{5: "golang:1.21", 25: "alpine:3.18"})
	content := strings.Join(lines, "\n") + "\n"

	t.Run("one column", func(t *testing.T) {
		m := openDiff(t, diffSource(t, content, twoBumps), 100)
		if got := paneHeader(t, m, "Format"); got != "diff" {
			t.Errorf("Format = %q, want diff", got)
		}
		frame := m.Render()
		for text, colour := range map[string]lipgloss.Style{
			"+FROM golang:1.23": lipgloss.NewStyle().Foreground(theme.ColorSyntaxInserted),
			"-FROM golang:1.21": lipgloss.NewStyle().Foreground(theme.ColorSyntaxDeleted),
			"@@ -2,7 +2,7 @@":   lipgloss.NewStyle().Foreground(theme.ColorSyntaxKeyword),
		} {
			row := rawRow(frame, text)
			if row == "" {
				t.Errorf("no row holds %q:\n%s", text, ansi.Strip(frame))
				continue
			}
			if want := sgrParams(t, colour); !strings.Contains(row, want) {
				t.Errorf("row of %q lacks the colour %s: %q", text, want, row)
			}
		}
		// The file is named by its separator, the document name does not.
		if body := ansi.Strip(frame); !strings.Contains(body, "Dockerfile") || strings.Contains(body, "diff --git") {
			t.Errorf("want a separator naming Dockerfile instead of git's header:\n%s", body)
		}
	})

	t.Run("two columns", func(t *testing.T) {
		m := openDiff(t, diffSource(t, content, twoBumps), 160)
		if got := paneHeader(t, m, "Format"); got != "diff · two columns" {
			t.Errorf("Format = %q", got)
		}
		body := ansi.Strip(m.Render())
		for _, want := range []string{"│", "FROM golang:1.21", "FROM golang:1.23", "Dockerfile"} {
			if !strings.Contains(body, want) {
				t.Errorf("two columns lack %q:\n%s", want, body)
			}
		}
	})
}

// ── Criterion 3: the keys of a diff ──────────────────────────────────────────

func TestTheRemediationDiffHasTheViewerKeysOfADiff(t *testing.T) {
	lines := paddedDockerfile(30, map[int]string{5: "golang:1.21"})
	content := strings.Join(lines, "\n") + "\n"
	to := map[string]string{"golang:1.21": "golang:1.23"}

	for _, width := range []int{100, 160} {
		m := openDiff(t, diffSource(t, content, to), width)
		keys := testutil.ShortcutKeys(m.GetShortcuts())
		for _, key := range []string{"w", "←/→", "d", "a", "/", "s", "n", "g", "c", keymap.Copy, "ctrl+r"} {
			if !slices.Contains(keys, key) {
				t.Errorf("width %d: no %q among %v", width, key, keys)
			}
		}
		if testutil.HasShortcut(m.GetShortcuts(), "a") && !testutil.ShortcutDisabled(m.GetShortcuts(), "a") {
			t.Errorf("width %d: a is lit on a diff with no whole file", width)
		}
	}

	narrow := press(t, openDiff(t, diffSource(t, content, to), 70), "d")
	if got := paneFooter(narrow, 70); !strings.Contains(got, "Two columns need 80 columns or more") {
		t.Errorf("d at 70 cells says %q", got)
	}
	wide := press(t, openDiff(t, diffSource(t, content, to), 160), "w")
	if got := paneFooter(wide, 160); !strings.Contains(got, "Lines are cut in two columns — d shows one column") {
		t.Errorf("w in two columns says %q", got)
	}

	m := press(t, openDiff(t, diffSource(t, content, to), 100), "/")
	for _, msg := range testutil.Type("FROM") {
		m, _ = viewerStep(t, m, msg)
	}
	m = press(t, m, "enter")
	if got := paneHeader(t, m, "Lines"); !regexp.MustCompile(`^2/\d+$`).MatchString(got) {
		t.Errorf("Lines = %q while searching FROM, want the two changed lines of a total", got)
	}
}

// ── Criterion 4: no whole file ───────────────────────────────────────────────

func TestARefusesTheWholeFileOfTheRemediationDiff(t *testing.T) {
	content := "FROM golang:1.21\n"
	m := openDiff(t, diffSource(t, content, map[string]string{"golang:1.21": "golang:1.23"}), 100)
	before := m.Render()

	m, cmd := viewerStep(t, m, testutil.Key("a"))
	if got := paneFooter(m, 100); !strings.Contains(got, "Whole file view is not available for this diff") {
		t.Errorf("a says %q", got)
	}
	if _, read := testutil.MsgOf[uiviewer.DocumentLoadedMsg](cmd); read {
		t.Error("a started a read")
	}
	if m.Render() != before {
		t.Error("a changed the pane")
	}
}

// ── Criterion 8: no git ──────────────────────────────────────────────────────

func TestTheRemediationDiffStartsNoGit(t *testing.T) {
	skip.OnWindows(t, "the sentinel of the armed repository is a POSIX shell script")
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	const content = "FROM golang:1.21 AS build\nRUN go build\n"
	to := map[string]string{"golang:1.21": "golang:1.23"}
	plain := loadText(t, diffSource(t, content, to))

	r := gitrepo.New(t)
	r.WriteFile("Dockerfile", content)
	r.WriteFile(".gitattributes", "Dockerfile diff=x\n")
	sentinel := gitrepo.NewSentinel(t)
	r.SetConfig("core.fsmonitor", sentinel.Script())
	r.SetConfig("diff.x.textconv", sentinel.Script())
	r.WriteHook("post-checkout", sentinel.ScriptText())

	// the only git left on PATH: it journals every start, and fails the test on any
	fake := fakecli.Install(t, fakecli.Scenario{}, "git")

	var entries []remediation.Entry
	for _, st := range dockerfile.Parse([]byte(content)).Stages {
		entries = append(entries, remediation.Entry{
			File: "Dockerfile", Stage: st, StageLabel: st.Name, Image: st.Image, Candidates: []string{"golang:1.23"},
		})
	}
	m := remediationModelOn(t, r.Root, entries, "golang:1.23")
	m = choose(t, m, "golang:1.23")

	_, cmd := step(t, m, testutil.Key("enter"))
	open, ok := run(t, cmd).(uiviewer.OpenRequestMsg)
	if !ok {
		t.Fatal("enter did not ask the viewer to open anything")
	}
	v := openDiff(t, open.Source, 100)
	v.OriginView = command.ViewSecurity
	v, cmd = viewerStep(t, v, testutil.Key("ctrl+r"))
	for _, msg := range testutil.Msgs(cmd) {
		v, _ = viewerStep(t, v, msg)
	}
	// read before leaving: esc cancels the source
	got := loadText(t, open.Source)
	press(t, v, "esc")

	if got != plain || !strings.HasPrefix(got, "diff --git a/Dockerfile b/Dockerfile\n") {
		t.Errorf("in an armed repository:\n%s\noutside one:\n%s", got, plain)
	}
	for _, inv := range fake.Invocations() {
		t.Errorf("git was started: %q", inv.Args)
	}
	sentinel.NoSentinel(t)
}

// ── Criterion 9: what the file holds is not acted on ─────────────────────────

func TestTheRemediationDiffNeutralisesWhatTheFileHolds(t *testing.T) {
	content := strings.Join([]string{
		"# \x1b]52;c;AAAA\x07 and \x1b[2J and \x07",
		"# \ufeff then \u202eevil",
		"# \xff\xfe 世界世界 \U0001F44D\U0001F3FD",
		"FROM golang:1.21",
		"# " + strings.Repeat("x", 12000),
		"RUN true",
		"",
	}, "\n")
	to := map[string]string{"golang:1.21": "golang:1.23"}

	got := loadText(t, diffSource(t, content, to))
	if !utf8.ValidString(got) {
		t.Errorf("the text is not UTF-8: %q", got[:200])
	}
	for _, r := range got {
		if r != '\n' && r != '\t' && (r < 0x20 || (r >= 0x7f && r < 0xa0)) {
			t.Errorf("the text keeps the control %U", r)
			break
		}
	}
	for _, want := range []string{"␛", "<U+FEFF>", "<U+202E>", "\ufffd", "+FROM golang:1.23"} {
		if !strings.Contains(got, want) {
			t.Errorf("the text lacks %q", want)
		}
	}
	if !strings.Contains(got, "@@ -") {
		t.Error("no hunk header: the hostile lines were not read as context")
	}

	for _, width := range []int{100, 160} {
		m := openDiff(t, diffSource(t, content, to), width)
		for i, row := range strings.Split(m.Render(), "\n") {
			if w := ansi.StringWidth(row); w != width {
				t.Fatalf("width %d: row %d is %d cells: %q", width, i, w, ansi.Strip(row))
			}
		}
		m = press(t, m, "shift+right")
		if got := paneFooter(m, width); !strings.Contains(got, "line cut at 10000 cells") {
			t.Errorf("width %d: the footer says %q", width, got)
		}
	}
}

// ── Criterion 10: nothing to change ──────────────────────────────────────────

func TestARewriteWithNoChangeSaysNoChanges(t *testing.T) {
	const content = "FROM golang:1.21\n"
	dir := writeDockerfile(t, content)
	for name, changes := range map[string][]remediationChange{
		"same image": bumps(t, content, map[string]string{"golang:1.21": "golang:1.21"}),
		"no change":  nil,
	} {
		t.Run(name, func(t *testing.T) {
			src := newRemediationDiffSource(dir, changes)
			text, notes := loadNotes(t, src)
			if text != "" || !slices.Equal(notes, []string{"No changes"}) {
				t.Errorf("text %q, notes %q", text, notes)
			}
			m := openDiff(t, src, 100)
			m.OriginView = command.ViewSecurity
			if got := paneFooter(m, 100); !strings.Contains(got, "No changes") {
				t.Errorf("the footer says %q", got)
			}
			_, cmd := viewerStep(t, m, testutil.Key("esc"))
			if _, ok := testutil.MsgOf[uiviewer.BackToOriginMsg](cmd); !ok {
				t.Error("esc did not go back")
			}
		})
	}
}

// ── Criterion 11: the caps, and stopping ─────────────────────────────────────

func lowerRemediationCaps(t *testing.T, lines, size int) {
	t.Helper()
	old := remediationDiffCaps
	remediationDiffCaps.lines, remediationDiffCaps.bytes = lines, size
	t.Cleanup(func() { remediationDiffCaps = old })
}

// manyStages is n stages built from golang:1.21, each followed by gap comment lines.
func manyStages(n, gap int, comment string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "FROM golang:1.21 AS s%d\n", i)
		for range gap {
			b.WriteString("# " + comment + "\n")
		}
	}
	return b.String()
}

func TestALongRemediationDiffIsCutAtTheGitViewCap(t *testing.T) {
	content := manyStages(40, 10, "pad")
	to := map[string]string{"golang:1.21": "golang:1.23"}
	cases := []struct {
		name        string
		lines, size int
	}{{"lines", 50, 4096}, {"bytes", 20000, 512}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lowerRemediationCaps(t, tc.lines, tc.size)
			text, notes := loadNotes(t, diffSource(t, content, to))
			n := strings.Count(text, "\n")
			if len(text) > tc.size || n > tc.lines || !strings.HasSuffix(text, "\n") {
				t.Errorf("%d bytes, %d lines, ends %q", len(text), n, text[max(len(text)-10, 0):])
			}
			if want := []string{fmt.Sprintf("diff truncated at %d lines", n)}; !slices.Equal(notes, want) {
				t.Errorf("notes = %q, want %q", notes, want)
			}
		})
	}
}

func TestAMultiMegabyteDockerfileIsCut(t *testing.T) {
	content := manyStages(3000, 1, strings.Repeat("y", 1000))
	if len(content) < 3_000_000 {
		t.Fatalf("setup: only %d bytes", len(content))
	}
	text, notes := loadNotes(t, diffSource(t, content, map[string]string{"golang:1.21": "golang:1.23"}))
	if len(text) > 1<<20 || strings.Count(text, "\n") > 20000 || !strings.HasSuffix(text, "\n") {
		t.Errorf("%d bytes, %d lines", len(text), strings.Count(text, "\n"))
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "diff truncated at ") {
		t.Errorf("notes = %q", notes)
	}
}

func TestRemediationDiffCapsAreTheGitViewCaps(t *testing.T) {
	if remediationDiffCaps.lines != gitread.MaxDiffLines || remediationDiffCaps.bytes != gitread.MaxDiffBytes {
		t.Errorf("caps = %+v, want %d lines and %d bytes", remediationDiffCaps, gitread.MaxDiffLines, gitread.MaxDiffBytes)
	}
}

func TestEscCancelsARemediationDiffSilently(t *testing.T) {
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	var logged bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(old) })

	src := diffSource(t, "FROM golang:1.21\n", map[string]string{"golang:1.21": "golang:1.23"})
	m := uiviewer.NewWithSource(testConfig(), src)
	m.OriginView = command.ViewSecurity
	m, _ = viewerStep(t, m, tea.WindowSizeMsg{Width: 100, Height: 40})
	read := m.Init() // not run yet: the user leaves first
	m = press(t, m, "esc")

	loaded, ok := testutil.MsgOf[uiviewer.DocumentLoadedMsg](read)
	if !ok {
		t.Fatal("setup: Init reads nothing")
	}
	if !errors.Is(loaded.Err, context.Canceled) {
		t.Fatalf("the read left behind ended with %v, want context.Canceled", loaded.Err)
	}
	m, _ = viewerStep(t, m, loaded)
	if got := strings.TrimSpace(paneFooter(m, 100)); got != "" {
		t.Errorf("footer = %q", got)
	}
	if strings.Contains(logged.String(), "ERROR") {
		t.Errorf("a cancelled read was logged as a failure: %s", logged.String())
	}
}
