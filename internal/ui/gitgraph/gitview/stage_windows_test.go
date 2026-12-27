//go:build windows

package gitview

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-31 (DEVDESK-923), criterion 6 [P]: what a stage does on Windows when git converts line endings and when a path is
// too long. The file builds on Windows only (its tag, never a test of runtime.GOOS), so the job `Git (windows-latest)`
// (`mise run test-git`) is the one that runs it. Like the switch's (switch_windows_test.go), the machinery is driven as
// Linux (`openedWritableHere`, which says Linux through the platform seam) because the writes are greyed outside Linux and
// WSL2 (D211): nothing in production changes, and TestOnWindowsTheStageKeyStaysGreyed... holds both halves.
//
// What is NOT known when this file is written: what git for Windows prints when it cannot add a file whose path is over 260
// characters with core.longpaths=false (the probe, stage_probe_windows_test.go, logs it, and the text goes into
// docs/measurements/2026-12-11-stage-unstage.md and into measured_stage_test.go only after it was observed). The test of the
// path therefore asserts what the criterion asks and nothing of git's words: nothing is staged partly, and the footer says
// the path is too long, in the sentence of the registry, when git's line says so (git says `Filename too long` through the
// C library of Windows, the one the switch case measured).

func TestOnWindowsTheStageKeyStaysGreyedAndTheTestsDriveTheMachineryAsLinux(t *testing.T) {
	r := repoWith(t, "a.txt")
	r.WriteFile("a.txt", "changed\n")
	isolate(t)
	prod := sized(New(r.Root))
	prod = onLevel(t, drive(t, prod, prod.Init()), keymap.GitChanges)
	if prod.facts.GOOS != "windows" {
		t.Fatalf("the view reports %q on this machine, want windows: the platform seam is not the production one", prod.facts.GOOS)
	}
	prod = fileRowAt(t, prod, areaUnstaged, "a.txt")
	if got, want := reasonOf(prod, keymap.Space), gitgraph.ReasonWritesNeedLinux.Text; got != want {
		t.Errorf("space on Windows is greyed with %q, want %q", got, want)
	}

	m := openedWritableHere(t, r.Root)
	if m.facts.GOOS != "linux" {
		t.Errorf("the machinery is driven as %q, want linux", m.facts.GOOS)
	}
}

// The view says whether git warned of a conversion: with core.autocrlf=true git for Windows prints its warning for a
// file with LF line ends, and the footer says it at Warn; when this git does not warn, the stage is plain. The control, the
// raw command on a twin, decides which of the two this machine must show.
func TestTheCRLFWarningIsSaidOnWindows(t *testing.T) {
	twin := repoWith(t, "keep.txt")
	twin.SetConfig("core.autocrlf", "true")
	twin.WriteFile("f.txt", "one\ntwo\n")
	raw := twin.Try("add", "--", "f.txt")
	if raw.Err != nil {
		t.Fatalf("control: %v\n%s", raw.Err, raw.Stderr)
	}
	warns := strings.Contains(raw.Stderr, "LF will be replaced by CRLF")
	t.Logf("PROBE gg-31 crlf control: the raw git add warns: %t, stderr %q", warns, raw.Stderr)

	r := repoWith(t, "keep.txt")
	r.SetConfig("core.autocrlf", "true")
	r.WriteFile("f.txt", "one\ntwo\n")
	f := newFlow(t, fileRowAt(t, openedWritableHere(t, r.Root), areaUntracked, "f.txt"))
	s := spaceOn(f)
	if !s.started || s.res.Outcome != OutcomeDone {
		t.Fatalf("started %v, outcome %v, footer %q", s.started, s.res.Outcome, s.text)
	}
	want, level := "Staged f.txt", components.LevelInfo
	if warns {
		want, level = "Staged f.txt — git will replace LF with CRLF in it", components.LevelWarning
	}
	if s.text != want || s.level != level {
		t.Errorf("footer %q at %v, want %q at %v", s.text, s.level, want, level)
	}
	if got := stagedOf(t, r); !slices.Equal(got, []string{"A  f.txt"}) {
		t.Errorf("staged = %q", got)
	}
}

// A path over 260 characters with core.longpaths=false: the lot is not staged in part, silently. Three outcomes are
// right, and which one this git gives is logged: git manages the path (then everything is staged and said); the status
// lists it and `add` fails as a whole (the footer names the cause readably); or, what the first run of the job showed
// (DEVDESK-1067), the status cannot open the folder and leaves it out with an exit of 0, and then the view says that not
// every change is listed and "stage all" is refused. git's standard error of the status is logged as it is, so the
// job measures the line gitread reads (`warning: could not open directory '<path>': <reason>`, assumed, not measured).
func TestAPathOverTheLimitIsSaidTooLongAndNothingIsStagedInPart(t *testing.T) {
	r := repoWith(t, "keep.txt")
	r.SetConfig("core.longpaths", "false")
	rel := longFile()
	if len(rel) <= 260 {
		t.Fatalf("the path is %d characters, not more than 260: the scenario is not the one of the criterion", len(rel))
	}
	r.WriteFile("ok.txt", "ok\n")
	r.WriteFile(filepath.ToSlash(rel), "deep\n")
	before := indexOf(t, r)
	lg := newE5(t, "stage-long-path", r)
	lg.add("relative path length: %d", len(rel))
	raw := r.Try("status", "--porcelain=v2", "-z", "--untracked-files=normal")
	lg.add("raw status: err=%v stdout=%q stderr=%q", raw.Err, raw.Stdout, raw.Stderr)
	st, err := gitread.ReadStatus(t.Context(), r.Root, gitread.StatusRequest{})
	lg.add("read status: err=%v files=%d unreadable=%q (total %d) whole=%t", err, len(st.Files), st.Unreadable, st.UnreadableTotal, st.Whole())

	m := allRowAt(t, openedWritableHere(t, r.Root))
	if st.UnreadableTotal > 0 {
		unreadableLongPath(t, lg, r, m, before)
		return
	}
	f := newFlow(t, m)
	f.key(keymap.Space)
	if f.m.stageAll == nil {
		text, level := f.said()
		t.Fatalf("no confirmation opened (footer %q at %v)", text, level)
	}
	f.key("left", "enter")
	if !f.started() {
		text, level := f.said()
		t.Fatalf("nothing started (footer %q at %v)", text, level)
	}
	res := f.result()
	lg.add("outcome=%v footer=%q level=%v", res.Outcome, f.g.footer, f.g.level)
	lg.add("git said (the log): %q", res.LogText())

	if res.Outcome == OutcomeDone {
		// git for Windows managed the path: then nothing is partial, both are staged
		if !strings.Contains(indexOf(t, r), "deep/") {
			t.Errorf("a long path was said staged and is not in the index (git's status stderr %q):\n%s", raw.Stderr, indexOf(t, r))
		}
		return
	}
	text := f.g.footer
	if !strings.HasPrefix(text, "Cannot stage ") || !strings.HasSuffix(text, ": its path is too long for this system") || f.g.level != components.LevelError {
		t.Errorf("the message is %q at %v, want `Cannot stage <file>: its path is too long for this system` at Error", text, f.g.level)
	}
	if w := ansi.StringWidth(text); w > 80 {
		t.Errorf("the message is %d cells wide", w)
	}
	if strings.Contains(text, "Filename too long") || strings.Contains(text, "fatal:") || strings.Contains(text, r.Root) {
		t.Errorf("git's words or the absolute path reached the footer: %q", text)
	}
	if now := indexOf(t, r); now != before {
		t.Errorf("a failed lot changed the index (all or nothing):\n%s\n---\n%s", before, now)
	}
}

// unreadableLongPath is the outcome where the status could not open the folder of the long path (DEVDESK-1067): the
// Changes level says not every change is listed, at Warn, and "stage all" is refused with nothing staged.
func unreadableLongPath(t *testing.T, lg *e5Log, r *gitrepo.Repo, m Model, before string) {
	t.Helper()
	text, level := said(m)
	lg.add("derived footer=%q level=%v", text, level)
	if !strings.HasPrefix(text, "Not every change is listed: git could not read ") || level != components.LevelWarning {
		t.Errorf("the Changes level says %q at %v, want `Not every change is listed: git could not read ...` at Warn", text, level)
	}
	if w := ansi.StringWidth(text); w > 80 || strings.Contains(text, r.Root) || strings.Contains(text, "Filename too long") {
		t.Errorf("the note is %d cells wide or carries git's words or the absolute path: %q", w, text)
	}
	f := newFlow(t, m)
	f.key(keymap.Space)
	text, level = f.said()
	lg.add("stage all: confirmation=%t started=%t footer=%q level=%v", f.m.stageAll != nil, f.started(), text, level)
	if f.m.stageAll != nil || f.started() {
		t.Errorf("stage all opened a confirmation or started on a status that misses a folder (footer %q)", text)
	}
	if text != gitgraph.ReasonStageStatusIncomplete.Text || level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", text, level, gitgraph.ReasonStageStatusIncomplete.Text)
	}
	if now := indexOf(t, r); now != before {
		t.Errorf("the index changed:\n%s\n---\n%s", before, now)
	}
}
