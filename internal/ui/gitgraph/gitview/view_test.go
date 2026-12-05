package gitview

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// Rule 139 and Rule 128: while the reads run the body is the table, empty, and the footer says it
// is reading, with the activity dot.
func TestLoadingIsTheFootersAndTheBodyStaysATable(t *testing.T) {
	isolate(t)
	m := sized(New(newRepo(t).Root))
	m, _ = feed(t, m, enteredMsg{})

	st := m.status()
	if st.Text != "Reading the repository..." || !st.Activity {
		t.Errorf("status = %+v, want the loading line with the activity dot", st)
	}
	if !m.WantsBlink() {
		t.Error("the router would not animate the dot")
	}
	body := ansi.Strip(m.Render())
	if !strings.Contains(body, "Commit") || !strings.Contains(body, "Subject") {
		t.Errorf("the body is not the table while loading: %q", body)
	}
	if strings.Contains(strings.ToLower(body), "loading") || strings.Contains(strings.ToLower(body), "reading") {
		t.Errorf("the body says it is loading: %q", body)
	}
	// the router's frames only turn the dot on and off: the text and the table stay
	blink, _ := feed(t, m, jobs.FrameMsg{Blink: false})
	if blink.status().Text != st.Text {
		t.Error("the blink phase changed the text of the footer")
	}
}

// The dot is gone once every read has answered.
func TestTheDotEndsWhenTheReadsDo(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	if m.WantsBlink() || m.status().Activity {
		t.Error("the view still blinks after its reads answered")
	}
}

// A table that loaded nothing is still a table: a header, no rows.
func TestAnEmptyLevelIsATable(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	m = onLevel(t, m, keymap.GitStash)
	if body := ansi.Strip(m.Render()); !strings.Contains(body, "Entry") || !strings.Contains(body, "Message") {
		t.Errorf("an empty Stash is not a table: %q", body)
	}
}

// At 80x24 the content is readable and the way back is in the header (Rule 101).
func TestTheViewFitsAnEightyByTwentyFourTerminal(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("a-file-with-a-long-name-that-has-to-be-cut-to-fit-the-narrow-terminal.txt", "x\n")
	isolate(t)
	m := New(r.Root)
	m = drive(t, m, m.Init())
	// the router's arithmetic: header 7 + blank + title 1 + footer, border 1
	width, height := 80, 24
	m, _ = feed(t, m, tea.WindowSizeMsg{Width: width, Height: height - 7 - 1 - 1 - m.GetFooterHeight() - 1})

	for _, l := range keymap.GitLevels() {
		m = onLevel(t, m, l)
		frame := m.Render()
		// the cursor row has its own background: what must hold is that no cell is bare, and that
		// every row is as wide as the viewport
		if bare := testutil.BareCells(frame); len(bare) != 0 {
			t.Errorf("%s: %d bare cells, the first at %+v", l, len(bare), bare[0])
		}
		for i, row := range testutil.Cells(frame) {
			if len(row) != width-2 {
				t.Errorf("%s: row %d is %d cells wide, want %d", l, i, len(row), width-2)
			}
		}
		for i, line := range strings.Split(m.RenderFooter(width), "\n") {
			if w := ansi.StringWidth(line); w > width {
				t.Errorf("%s: footer line %d is %d cells wide", l, i, w)
			}
		}
		if got := strings.Count(m.RenderFooter(width), "\n") + 1; got != m.GetFooterHeight() {
			t.Errorf("%s: the footer is %d lines, GetFooterHeight says %d", l, got, m.GetFooterHeight())
		}
	}
	if !testutil.ShortcutEnabled(m.GetShortcuts(), "esc") {
		t.Error("the key that goes back is not in the header")
	}
}

// The filter bar adds its line to the footer and the height says so (Rule 136).
func TestTheFilterBarIsPartOfTheFooterHeight(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	base := m.GetFooterHeight()
	m, _ = press(t, m, "/")
	if m.GetFooterHeight() <= base {
		t.Errorf("footer height %d with the filter open, %d without", m.GetFooterHeight(), base)
	}
	if got := strings.Count(m.RenderFooter(testWidth), "\n") + 1; got != m.GetFooterHeight() {
		t.Errorf("the footer is %d lines, the height says %d", got, m.GetFooterHeight())
	}
}

// The filter keeps what matches, in the level it was typed in, and not in the others.
func TestTheFilterIsPerLevel(t *testing.T) {
	r := newRepo(t)
	m := opened(t, r.Root)
	m, _ = press(t, m, "/")
	for _, msg := range testutil.Type("zzzz-no-such-subject") {
		m, _ = feed(t, m, msg)
	}
	if got := len(m.graph.Visible()); got != 0 {
		t.Fatalf("the filter kept %d commits", got)
	}
	m, _ = press(t, m, "enter") // confirm the search
	m = pressed(t, m, "tab")
	if got := len(m.changes.Visible()); got != len(m.changes.Items()) {
		t.Error("the filter of Graph hides rows of Changes")
	}
}

// Untrusted text is made drawable before it reaches a cell.
func TestHostileTextNeverReachesACell(t *testing.T) {
	isolate(t)
	m := sized(New("/repo"))
	m, _ = feed(t, m, enteredMsg{})
	hostile := "boom\x1b[31mred\x1b[0m\u202eevil"
	page := gitread.CommitPage{Commits: []gitread.Commit{{
		Hash: strings.Repeat("a", 40), Author: hostile, Subject: hostile + strings.Repeat("x", 400),
	}}}
	m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: page})
	m, _ = feed(t, m, StatusReadMsg{gen: m.gen, Status: gitread.Status{Files: []gitread.StatusFile{
		{Kind: gitread.FileUntracked, Path: hostile}}}})
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: gitread.RefList{Branches: []gitread.Ref{
		{Kind: gitread.RefBranch, Name: hostile, Full: "refs/heads/x", Target: strings.Repeat("b", 40)}}}})
	m, _ = feed(t, m, StashesReadMsg{gen: m.gen, List: gitread.StashList{Entries: []gitread.StashEntry{
		{Commit: strings.Repeat("c", 40), Message: hostile}}}})
	for _, l := range keymap.GitLevels() {
		m = onLevel(t, m, l)
		out := m.Render()
		for _, bad := range []string{"\x1b[31m", "\u202e"} {
			if strings.Contains(out, bad) {
				t.Errorf("%s: %q reached the screen", l, bad)
			}
		}
		if !strings.Contains(ansi.Strip(out), "boom") {
			t.Errorf("%s: the name is not shown at all", l)
		}
	}
	if w := ansi.StringWidth(m.graph.Items()[0].subject); w > maxSubjectCells {
		t.Errorf("a subject of %d cells is not cut at %d", w, maxSubjectCells)
	}
}

// A path that is a pathspec, or starts with a dash, is a name like any other.
func TestNamesThatLookLikeOptionsAreShownAsTheyAre(t *testing.T) {
	m := sized(New("/repo"))
	isolate(t)
	m, _ = feed(t, m, enteredMsg{})
	names := []string{"-rf", "--output=x", ":(top)x", "*", "naïve-ブランチ"}
	var files []gitread.StatusFile
	for _, n := range names {
		files = append(files, gitread.StatusFile{Kind: gitread.FileUntracked, Path: n})
	}
	m, _ = feed(t, m, StatusReadMsg{gen: m.gen, Status: gitread.Status{Files: files}})
	m = onLevel(t, m, keymap.GitChanges)
	out := ansi.Strip(m.Render())
	for _, n := range names {
		if !strings.Contains(out, n) {
			t.Errorf("%q is not shown as it is", n)
		}
	}
}

// What a level does not show is said, never silent.
func TestWhatALevelDoesNotShowIsSaid(t *testing.T) {
	isolate(t)
	m := sized(New("/repo"))
	m, _ = feed(t, m, enteredMsg{})
	m, _ = feed(t, m, FactsReadMsg{gen: m.gen, Facts: repoFacts{}})
	m, _ = feed(t, m, StatusReadMsg{gen: m.gen, Status: gitread.Status{Total: 12, Files: []gitread.StatusFile{{Kind: gitread.FileUntracked, Path: "a"}}}})
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: gitread.RefList{TotalTags: 9}})
	m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: gitread.CommitPage{More: true, Commits: []gitread.Commit{{Hash: strings.Repeat("a", 40)}}}})
	m, _ = feed(t, m, StashesReadMsg{gen: m.gen})

	want := map[keymap.GitLevel]string{
		keymap.GitGraph:    "Showing the first 1 commits",
		keymap.GitChanges:  "and 11 more files not shown",
		keymap.GitBranches: "and 9 more references not shown",
	}
	for l, text := range want {
		m = onLevel(t, m, l)
		if got, _ := statusOf(m); !strings.Contains(got, text) {
			t.Errorf("%s: status %q does not say %q", l, got, text)
		}
	}
}

// A detection of git that cannot be read is a Warn, like one that says git is gone: the executor
// does not run on a git whose version it cannot read (D216), so the footer says why instead of
// leaving the reads to fail.
func TestTheDetectionOfGitIsRead(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	m, _ = feed(t, m, shared.ScanToolsMsg{Report: &scan.Report{GitAvailable: true, GitVersion: "not a version"}})
	if got := m.status(); got.Text != gitgraph.ReasonGitVersionUnreadable.Text || got.Level != components.LevelWarning {
		t.Errorf("status = %+v", got)
	}
	m, _ = feed(t, m, shared.ScanToolsMsg{Report: &scan.Report{}})
	if got := m.status(); got.Text != gitgraph.ReasonGitAbsent.Text || got.Level != components.LevelWarning {
		t.Errorf("status = %+v", got)
	}
}

// The header says the repository, the branch and how many rows the level holds.
func TestTheHeaderSaysWhereYouAre(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	get := func() map[string]string {
		out := map[string]string{}
		for _, h := range m.GetHeaderInfo("ctx") {
			out[h.Key] = h.Value
		}
		return out
	}
	h := get()
	if h["Repository"] != "repo" || h["Branch"] != "main" || h["Commits"] != "3" {
		t.Errorf("header = %v", h)
	}
	m = onLevel(t, m, keymap.GitBranches)
	if h := get(); h["References"] != "1" {
		t.Errorf("header at Branches = %v", h)
	}
	if !strings.Contains(m.GetTitle(), "repo") {
		t.Errorf("title = %q", m.GetTitle())
	}
}

// The tab row names the four levels and highlights the one on screen (Rule 123).
func TestTheTabRowNamesTheLevels(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	row := ansi.Strip(m.RenderFooter(testWidth))
	for _, l := range keymap.GitLevels() {
		if !strings.Contains(row, string(l)) {
			t.Errorf("the footer does not name %s", l)
		}
	}
}

// Each level has its own file, so the stories of the levels do not touch each other.
func TestEachLevelHasItsFile(t *testing.T) {
	for _, f := range []string{"level_graph.go", "level_changes.go", "level_branches.go", "level_stash.go"} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

// The view starts no process and names no cluster tool: nothing here imports os/exec, and git is
// started by gitread alone (gitexec is imported for its sentinel errors, never run).
func TestTheViewStartsNoProcess(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range af.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if p == "os/exec" || strings.Contains(p, "/cluster") || strings.Contains(p, "/kind") {
				t.Errorf("%s imports %s", name, p)
			}
		}
		b, _ := os.ReadFile(name)
		if strings.Contains(string(b), "config --global") || strings.Contains(string(b), `"--add"`) {
			t.Errorf("%s changes git's configuration", name)
		}
	}
}

// G10: no sentence of the package names the cluster tool.
func TestNoTextNamesTheClusterTool(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	var all strings.Builder
	for _, l := range keymap.GitLevels() {
		m = onLevel(t, m, l)
		fmt.Fprintln(&all, screen(m), m.GetTitle())
		for _, s := range m.GetShortcuts() {
			fmt.Fprintln(&all, s.Key, s.Description)
		}
	}
	if strings.Contains(strings.ToLower(all.String()), "kind") {
		t.Error("a text of the view holds the word of the cluster tool")
	}
}
