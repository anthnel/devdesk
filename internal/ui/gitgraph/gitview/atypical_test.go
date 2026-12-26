package gitview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-14: a repository that is not an ordinary one says what it is in the footer, with no silent
// error and no table filled with something false. Each case is a repository of the harness.

func statusOf(m Model) (string, components.Level) {
	s := m.status()
	return s.Text, s.Level
}

func reasonOf(m Model, key string) string {
	switch key {
	case "enter":
		return m.availability().Enter.Reason
	case keymap.New:
		return m.availability().New.Reason
	case keymap.Delete:
		return m.availability().Delete.Reason
	case keymap.Space:
		return m.availability().Space.Reason
	case keymap.Fetch:
		return m.availability().Fetch.Reason
	}
	return m.availability().Publish.Reason
}

func onLevel(t *testing.T, m Model, l keymap.GitLevel) Model {
	t.Helper()
	for range 4 {
		if m.Level() == l {
			return m
		}
		m = pressed(t, m, "tab")
	}
	t.Fatalf("no level %s", l)
	return m
}

func TestAnEmptyRepositorySaysItHasNoCommitsAndShowsItsFiles(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("todo.txt", "untracked\n")
	m := opened(t, r.Root)

	if text, level := statusOf(m); !strings.Contains(text, "No commits yet") || level != components.LevelInfo {
		t.Errorf("status = %q (%v), want No commits yet at Info", text, level)
	}
	if len(m.graph.Items()) != 0 {
		t.Error("the Graph holds commits that do not exist")
	}
	if len(changeFiles(m)) != 1 {
		t.Errorf("Changes holds %d rows, want the untracked file", len(changeFiles(m)))
	}
	// what needs a commit is greyed with the reason of the registry
	for _, k := range []string{keymap.New, keymap.Fetch, keymap.Publish} {
		if got := reasonOf(m, k); got != gitgraph.ReasonNoCommit.Text {
			t.Errorf("%s: reason %q, want %q", k, got, gitgraph.ReasonNoCommit.Text)
		}
	}
	// the switch of branch is greyed too, and says it as well
	b := onLevel(t, m, keymap.GitBranches)
	if got := reasonOf(b, keymap.New); got != gitgraph.ReasonNoCommit.Text {
		t.Errorf("N at Branches: %q", got)
	}
	// the read actions stay: the filter and the levels still answer
	if next, _ := press(t, m, "/"); !next.InEditMode() {
		t.Error("the filter does not open on an empty repository")
	}
}

func TestAnUnbornBranchWithHistoryElsewhereListsThatHistory(t *testing.T) {
	m := opened(t, gitrepo.Unborn(t).Root)
	if len(m.graph.Items()) == 0 {
		t.Error("the commits of the other branch are not listed")
	}
	if text, _ := statusOf(m); !strings.Contains(text, "This branch has no commits yet") {
		t.Errorf("status = %q", text)
	}
	if got := m.branchLabel(); !strings.HasSuffix(got, "(no commits)") {
		t.Errorf("branch label = %q", got)
	}
}

func TestAShallowCloneSaysItsHistoryIsCutAndBlocksNothingElse(t *testing.T) {
	m := opened(t, gitrepo.Shallow(t).Root)
	if text, _ := statusOf(m); !strings.Contains(text, "History is shallow: older commits are not available") {
		t.Errorf("status = %q", text)
	}
	if len(m.graph.Items()) != 1 {
		t.Errorf("the graph holds %d commits, want the one of the boundary", len(m.graph.Items()))
	}
	// only the Graph says it
	if text, _ := statusOf(onLevel(t, m, keymap.GitChanges)); strings.Contains(text, "shallow") {
		t.Errorf("Changes says the history is shallow: %q", text)
	}
	// fetch and publish are not blocked by it
	for _, k := range []string{keymap.Fetch, keymap.Publish} {
		if got := reasonOf(m, k); strings.Contains(strings.ToLower(got), "shallow") {
			t.Errorf("%s is blocked by the shallow history: %q", k, got)
		}
	}
}

func TestABareRepositoryIsReadOnlyAndSaysItHasNoWorkingTree(t *testing.T) {
	r := gitrepo.Bare(t)
	isolate(t)
	c := counting()
	// on the platform of the writes: elsewhere N is greyed by D211 before the bare repository is named (DEVDESK-1057:
	// on macOS it read "Git writes are available on Linux and WSL2 only for now")
	m := linux(sized(withReader(New(r.Root), c.reader)))
	m, cmd := feed(t, m, enteredMsg{})
	m = drive(t, m, cmd)

	if text, _ := statusOf(m); !strings.Contains(text, "Bare repository: no working tree") {
		t.Errorf("status = %q", text)
	}
	if len(m.graph.Items()) == 0 || len(m.branches.Items()) == 0 {
		t.Error("a bare repository has history and branches to show")
	}
	if len(changeFiles(m)) != 0 || m.levelFail[levelIndex(keymap.GitChanges)] != nil {
		t.Error("Changes shows something for a repository with no working tree")
	}
	// the status is not asked of git, which would refuse
	if m.pending != 0 {
		t.Errorf("a read is still pending: %b", m.pending)
	}
	for _, k := range []string{keymap.Space, keymap.Fetch, keymap.Publish} {
		if got := reasonOf(onLevel(t, m, keymap.GitChanges), k); got != gitgraph.ReasonBareRepository.Text {
			t.Errorf("%s at Changes: %q, want %q", k, got, gitgraph.ReasonBareRepository.Text)
		}
	}
	if got := reasonOf(onLevel(t, m, keymap.GitChanges), keymap.New); got != gitgraph.ReasonBareRepository.Text {
		t.Errorf("N (Commit) at Changes: %q", got)
	}
	if got := reasonOf(onLevel(t, m, keymap.GitStash), keymap.New); got != gitgraph.ReasonBareRepository.Text {
		t.Errorf("N (Stash) at Stash: %q", got)
	}
}

func TestALinkedWorktreeIsOrdinaryAndNamesItsMainRepository(t *testing.T) {
	r := gitrepo.Worktree(t)
	m := opened(t, r.Root)
	text, _ := statusOf(m)
	if !strings.Contains(text, "Linked worktree") {
		t.Errorf("status = %q", text)
	}
	if m.facts.Main != "" && !strings.Contains(text, "of "+baseName(r.Main.Root)) {
		t.Errorf("status %q does not name the main repository %q", text, r.Main.Root)
	}
	if got := m.branchLabel(); got != "feature" {
		t.Errorf("branch = %q, want feature", got)
	}
	if len(m.graph.Items()) == 0 {
		t.Error("a linked worktree lists its history like any repository")
	}
	// the branch main is checked out in the main work tree: it is known as such
	var elsewhere bool
	var mainTree string
	for _, row := range m.branches.Items() {
		if row.Ref.Name == "main" && row.Ref.Worktree != "" {
			elsewhere, mainTree = true, row.Ref.Worktree
		}
	}
	if !elsewhere {
		t.Error("the branch checked out in the main work tree is not known")
	}
	b := onLevel(t, m, keymap.GitBranches)
	b.branches.SetCursor(indexOfRef(b, "main"))
	if got := reasonOf(b, "enter"); got != gitgraph.BranchElsewhere("main", mainTree).Text {
		t.Errorf("enter on main: %q, want the registry's branch-elsewhere reason", got)
	}
}

func indexOfRef(m Model, name string) int {
	for i, row := range m.branches.Visible() {
		if row.Ref.Name == name {
			return i
		}
	}
	return 0
}

func TestAPartialCloneSaysSoAndRefusesADiffThatWouldDownload(t *testing.T) {
	r := gitrepo.Partial(t)
	old := openedWith(t, r.Root, okGit("2.40.0"))
	if text, _ := statusOf(old); !strings.Contains(text, "Partial clone") {
		t.Errorf("status = %q", text)
	}
	if got := reasonOf(old, "enter"); got != reasonDiffNeedsRemote.Text {
		t.Errorf("enter on a partial clone of git 2.40: %q", got)
	}
	// from 2.44 the executor's switch makes git fail by itself: the view does not pre-empt it
	recent := openedWith(t, r.Root, okGit("2.47.0"))
	if got := reasonOf(recent, "enter"); got == reasonDiffNeedsRemote.Text {
		t.Errorf("enter on git 2.47 is refused for a download that cannot happen")
	}
}

func TestADetachedHeadIsAWarning(t *testing.T) {
	m := opened(t, gitrepo.Detached(t).Root)
	text, level := statusOf(m)
	if !strings.HasPrefix(text, "HEAD detached at ") || level != components.LevelWarning {
		t.Errorf("status = %q (%v)", text, level)
	}
	if got := reasonOf(m, keymap.Fetch); got != gitgraph.ReasonHeadDetached.Text {
		t.Errorf("F: %q", got)
	}
	if got := m.branchLabel(); got != "(detached)" {
		t.Errorf("branch = %q", got)
	}
}

func TestAFolderThatIsGoneIsRefusedWithoutStartingGit(t *testing.T) {
	isolate(t)
	c := counting()
	m := sized(withReader(New(missingFolder(t)), c.reader))
	m, cmd := feed(t, m, enteredMsg{})
	m = drive(t, m, cmd)

	if text, level := statusOf(m); text != "Folder no longer exists" || level != components.LevelWarning {
		t.Errorf("status = %q (%v)", text, level)
	}
	if c.reads.Load() != 0 {
		t.Errorf("git was read %d times for a folder that is not there", c.reads.Load())
	}
	if !strings.Contains(footerText(m), "Folder no longer exists") {
		t.Errorf("the footer does not say it: %q", footerText(m))
	}
	if len(m.graph.Items())+len(changeFiles(m))+len(m.branches.Items()) != 0 {
		t.Error("a table holds rows for a folder that is gone")
	}
	// the view still answers: esc goes back
	if _, cmd := press(t, m, "esc"); cmd == nil {
		t.Error("esc does nothing")
	}
}

// A repository git refuses because another user owns it is named, and the view does nothing to
// make git accept it.
func TestAForeignRepositoryIsNamedAndNeverMadeSafe(t *testing.T) {
	dir := gitrepo.NotARepository(t) // git finds no repository there: what it says of a foreign one
	isolate(t)
	m := sized(New(dir))
	m.reads.foreign = func(string) bool { return true }
	m, cmd := feed(t, m, enteredMsg{})
	m = drive(t, m, cmd)

	text, level := statusOf(m)
	want := "Git refuses this repository: it belongs to another user (safe.directory)"
	if text != want || level != components.LevelError {
		t.Errorf("status = %q (%v), want %q at Error", text, level, want)
	}
	if len(m.graph.Items()) != 0 {
		t.Error("rows for a repository git refuses")
	}
}

// A folder git does not find a repository in, that is not another user's, is unreadable, with the
// first line of what went wrong.
func TestAnUnreadableRepositoryIsNamedWithTheFirstLineOfTheError(t *testing.T) {
	dir := gitrepo.NotARepository(t)
	isolate(t)
	m := sized(New(dir))
	m.reads.foreign = func(string) bool { return false }
	m, cmd := feed(t, m, enteredMsg{})
	m = drive(t, m, cmd)

	text, level := statusOf(m)
	if !strings.HasPrefix(text, "Cannot read this repository — ") || level != components.LevelError {
		t.Errorf("status = %q (%v)", text, level)
	}
	if strings.Contains(text, "\n") {
		t.Error("more than a line of the error")
	}
}

// A damaged repository, where git starts and then fails, gives the same sentence with git's own
// first line, drawable, and the view goes on.
func TestADamagedRepositoryIsNamedAndTheViewStays(t *testing.T) {
	r := newRepo(t)
	bad := strings.Repeat("0123456789", 4)
	if err := os.WriteFile(filepath.Join(r.GitDir, "refs", "heads", "main"), []byte(bad+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := opened(t, r.Root)
	text, level := statusOf(m)
	if !strings.HasPrefix(text, "Cannot read this repository — ") || level != components.LevelError {
		t.Fatalf("status = %q (%v)", text, level)
	}
	if strings.ContainsAny(text, "\x1b\n") {
		t.Errorf("the sentence is not drawable: %q", text)
	}
	if len(m.graph.Items()) != 0 {
		t.Error("the Graph shows commits of a read that failed")
	}
	if next, _ := press(t, m, "tab"); next.Level() != keymap.GitChanges {
		t.Error("the view stopped answering")
	}
}
