//go:build windows

package gitview

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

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

// A path over 260 characters with core.longpaths=false: the lot is not staged in part, silently. Either git manages it
// (then everything is staged and said) or it fails as a whole and the footer names the cause readably.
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

	m := allRowAt(t, openedWritableHere(t, r.Root))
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
		if _, err := os.Stat(r.Path(rel)); err == nil && !strings.Contains(indexOf(t, r), "deep/") {
			t.Errorf("a long path was said staged and is not in the index:\n%s", indexOf(t, r))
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
