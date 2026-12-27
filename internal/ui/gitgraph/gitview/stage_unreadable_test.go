package gitview

import (
	"os"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// DEVDESK-1067: a folder git cannot open is left out of the status with an exit of 0 and a warning on its standard
// error. On Windows with core.longpaths=false it is a path over the limit (stage_windows_test.go); here it is a folder
// with no read right, the same line of git (`could not open directory`) and the same hole in the status. The view says
// that not every change is listed, at Warn, and "stage all" is refused rather than staging what it could see and
// saying it staged all of it.

// unreadableWorld has ok.txt to stage and sub/deep, a folder this user cannot list, with a file in it.
func unreadableWorld(t *testing.T) *gitrepo.Repo {
	t.Helper()
	skip.OnWindows(t, "a folder with no read right is POSIX; the Windows case is a path over the limit (stage_windows_test.go)")
	r := gitrepo.New(t)
	r.WriteFile("ok.txt", "ok\n")
	r.WriteFile("sub/deep/inside.txt", "x\n")
	dir := r.Path("sub/deep")
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("this user can list a folder with no read right (root): git would read it")
	}
	return r
}

func TestTheChangesLevelSaysAFolderGitCouldNotRead(t *testing.T) {
	r := unreadableWorld(t)
	m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
	text, level := said(m)
	want := gitgraph.StatusUnreadableNote([]string{"sub/deep/"}, 1)
	if text != want || level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", text, level, want)
	}
	if want != "Not every change is listed: git could not read sub/deep/" {
		t.Errorf("the sentence is %q", want)
	}
}

func TestStageAllIsRefusedWhenGitCouldNotReadAFolder(t *testing.T) {
	r := unreadableWorld(t)
	before := indexOf(t, r)
	spies := countStages(t)
	f := newFlow(t, allRowAt(t, openedWritable(t, r.Root)))
	f.key(keymap.Space)
	text, level := f.said()
	if f.m.stageAll != nil || f.started() || spies.count() != 0 {
		t.Errorf("a confirmation opened or a write started on a status that misses a folder (footer %q)", text)
	}
	if text != gitgraph.ReasonStageStatusIncomplete.Text || level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", text, level, gitgraph.ReasonStageStatusIncomplete.Text)
	}
	if now := indexOf(t, r); now != before {
		t.Errorf("the index changed:\n%s\n---\n%s", before, now)
	}
}

// One file is not "all": the row git did list still stages, and says only itself.
func TestAFileGitListedStillStagesBesideAnUnreadableFolder(t *testing.T) {
	r := unreadableWorld(t)
	f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "ok.txt"))
	f.key(keymap.Space)
	if !f.started() {
		text, level := f.said()
		t.Fatalf("nothing started (footer %q at %v)", text, level)
	}
	if res := f.result(); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	if f.g.footer != "Staged ok.txt" {
		t.Errorf("footer %q, want %q", f.g.footer, "Staged ok.txt")
	}
}

// DEVDESK-1067, review: a folder git could not open and one changed file refuse the switch with their own reason, not
// with the one of a status cut at its cap (`Too many files to check`), which would be false.
func TestASwitchBesideAnUnreadableFolderSaysSoAndNotTooManyFiles(t *testing.T) {
	r := unreadableWorld(t)
	r.Git("branch", "feat")
	commitFileAs(r, "tracked.txt", "base\n")
	r.WriteFile("tracked.txt", "changed\n")
	m := onBranches(t, openedWritable(t, r.Root), "feat")
	want := gitgraph.SwitchUnreadable("feat").Text
	if got := reasonOf(m, "enter"); got != want {
		t.Errorf("enter is greyed with %q, want %q", got, want)
	}
	if want == gitgraph.SwitchUnchecked("feat").Text {
		t.Fatal("the two reasons say the same")
	}
}

// The note of an unreadable folder comes first, so the notes of the repository that follow it (a detached HEAD here)
// cannot push it past the 80 cells of the footer.
func TestTheUnreadableNoteComesFirst(t *testing.T) {
	r := unreadableWorld(t)
	r.Git("checkout", "-q", "--detach")
	m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
	text, level := said(m)
	want := gitgraph.StatusUnreadableNote([]string{"sub/deep/"}, 1)
	if !strings.HasPrefix(text, want) || level != components.LevelWarning {
		t.Errorf("footer %q at %v, want it to start with %q at Warn", text, level, want)
	}
}

// git's standard error longer than the executor keeps may hide such a warning: the status is not whole, the footer says
// so and "stage all" is refused.
func TestAStatusWhoseWarningsWereCutIsNotWhole(t *testing.T) {
	r := unreadableWorld(t)
	m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
	st, err := gitread.ReadStatus(t.Context(), r.Root, gitread.StatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	st.Unreadable, st.UnreadableTotal, st.StderrCut = nil, 0, true
	m, _ = feed(t, m, StatusReadMsg{gen: m.gen, Status: st})
	if text, level := said(m); text != noteStderrCut || level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", text, level, noteStderrCut)
	}
	f := newFlow(t, allRowAt(t, m))
	f.key(keymap.Space)
	if text, _ := f.said(); f.m.stageAll != nil || f.started() || text != gitgraph.ReasonStageStatusIncomplete.Text {
		t.Errorf("stage all on a status whose warnings were cut: confirmation %v, started %v, footer %q", f.m.stageAll != nil, f.started(), text)
	}
}
