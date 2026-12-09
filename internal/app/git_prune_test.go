package app

import (
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitview"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// GG-29b (DEVDESK-1006) at the router: P on the Branches level reads, asks, and prunes as ONE run of the registry, from the
// key to the bilan; a repository another run holds refuses it with the registry's sentence; the answer of the read reaches
// the view wherever the user is. The key is in the header at 80 columns.

// newPruneBench is newWriteBench on a repository with a remote, so that a branch can be merged and pushed.
func newPruneBench(t *testing.T) *writeBench {
	t.Helper()
	skip.OnWindows(t, "writes of the git view are greyed outside Linux and WSL2 (D211), and the tests run the real git")
	t.Cleanup(gitview.SwapPlatformForTest())
	old := gitview.SwapStatusSlowAfterForTest(time.Millisecond)
	t.Cleanup(func() { gitview.SwapStatusSlowAfterForTest(old) })
	testutil.FastTimers(t, &animationBlinkInterval)
	testutil.FastTimers(t, &components.FooterMsgDuration)
	r := gitrepo.WithRemotes(t)
	a := router(t, &bareView{})
	a.currentContext = "default"
	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: r.Root})
	pump(t, a, cmd)
	return &writeBench{a: a, r: r}
}

// prunable is a branch at HEAD that tracks origin/main (nothing says which branch of origin is its default, so none is
// protected for it): merged and pushed.
func prunable(b *writeBench, names ...string) {
	for _, n := range names {
		b.r.Git("branch", "--track", n, "origin/main")
	}
}

var modalFrame = strings.NewReplacer("│", " ", "┌", " ", "┐", " ", "└", " ", "┘", " ", "─", " ")

// modalWords is the text of a modal with its frame removed and its wrapping undone.
func modalWords(s string) string { return strings.Join(strings.Fields(modalFrame.Replace(s)), " ") }

func onTheBranchesLevel(t *testing.T, b *writeBench) {
	t.Helper()
	b.key(t, "ctrl+r")
	b.key(t, "tab", "tab") // Branches
}

func TestPruneInTheGitViewIsOneRunOfTheRegistryFromTheKeyToTheBilan(t *testing.T) {
	b := newPruneBench(t)
	prunable(b, "aaa-merged", "bbb-merged")
	b.r.Git("branch", "ccc-never-pushed")
	onTheBranchesLevel(t, b)

	b.key(t, "P")
	if !b.view(t).InEditMode() {
		t.Fatalf("P did not open the confirmation (footer %q)", gitFooter(b.view(t)))
	}
	got := modalWords(ansi.Strip(b.view(t).Render()))
	for _, want := range []string{"Prune 2 merged branches?", "aaa-merged bbb-merged", "1 not pushed branch kept", "Cancel"} {
		if !strings.Contains(got, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, got)
		}
	}
	if len(b.writes()) != 0 || !branchExists(b.r, "aaa-merged") {
		t.Fatal("something was deleted or registered before the user answered")
	}

	b.key(t, "left")
	_, cmd := b.a.Update(testutil.Key("enter"))
	var work tea.Cmd
	admitted := false
	queue := []tea.Cmd{cmd}
	for steps := 0; steps < 20 && len(queue) > 0 && !admitted; steps++ {
		c := queue[0]
		queue = queue[1:]
		for _, msg := range quickLeaves(c) {
			if start, ok := msg.(jobs.StartMsg); ok {
				admitted = true
				_, work = b.a.Update(start)
				continue
			}
			_, next := b.a.Update(msg)
			queue = append(queue, next)
		}
	}
	if !admitted {
		t.Fatalf("Delete started nothing (footer %q)", gitFooter(b.view(t)))
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].Items[0].Target != b.r.Root || runs[0].Items[0].State != jobs.ItemRunning {
		t.Fatalf("runs = %+v: the whole lot is ONE run on the repository", runs)
	}
	if len(b.held()) != 1 {
		t.Error("the repository is not held while the lot runs")
	}
	settleKeys(t, b.a, work)

	if branchExists(b.r, "aaa-merged") || branchExists(b.r, "bbb-merged") || !branchExists(b.r, "ccc-never-pushed") {
		t.Error("the lot did not delete what it listed, or deleted what it kept")
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if len(b.held()) != 0 || b.view(t).Running() {
		t.Error("the repository or the place is still held after the result")
	}
	if got := gitFooter(b.view(t)); strings.Count(got, "Deleted 2 branches") != 1 {
		t.Errorf("the footer does not say the bilan once:\n%s", got)
	}
}

// While ws syncs the repository P is refused with the registry's sentence and no read starts.
func TestPIsRefusedWhileWsSyncsTheRepository(t *testing.T) {
	b := newPruneBench(t)
	prunable(b, "aaa-merged")
	onTheBranchesLevel(t, b)
	b.a.jobs.Start(jobs.NewImmediateRun(jobs.KindSync, command.ViewWorkspaces, b.a.currentContext, "x", b.r.Root))
	b.a.broadcastJobs()
	b.a.Update(testutil.Key("P"))
	if b.view(t).InEditMode() {
		t.Error("a confirmation opened over an operation that holds the repository")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "An operation is already running on this repository") {
		t.Errorf("footer = %q", got)
	}
	if !branchExists(b.r, "aaa-merged") {
		t.Error("the branch is gone")
	}
}

// The answer of the read reaches the view wherever the user is: one that esc ended opens nothing, and nothing is deleted.
func TestTheAnswerOfTheReadOfPDoesNotOpenAConfirmationWhenTheReadWasEnded(t *testing.T) {
	b := newPruneBench(t)
	prunable(b, "aaa-merged")
	onTheBranchesLevel(t, b)
	_, cmd := b.a.Update(testutil.Key("P"))
	b.a.Update(testutil.Key("esc"))
	settleKeys(t, b.a, cmd)
	if b.view(t).InEditMode() {
		t.Error("the answer of a read that esc ended opened the confirmation")
	}
	if !branchExists(b.r, "aaa-merged") || len(b.writes()) != 0 {
		t.Error("something was deleted or registered")
	}
}

// P is in the header of the git view at the Branches level on an 80 column terminal, with its name.
func TestPIsInTheHeaderAtEightyColumns(t *testing.T) {
	b := newPruneBench(t)
	onTheBranchesLevel(t, b)
	b.a.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	header := ansi.Strip(b.a.renderHeader())
	if !regexp.MustCompile(`<P>\s+Prune\b`).MatchString(header) {
		t.Errorf("the header at 80x24 does not list `P Prune`:\n%s", header)
	}
	for i, line := range strings.Split(header, "\n") {
		if w := ansi.StringWidth(line); w > 80 {
			t.Errorf("header row %d is %d cells wide", i, w)
		}
	}
}
