package app

import (
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitview"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// GG-22 (DEVDESK-920) at the router: F pressed in the git view is a run of the registry from the key
// to the result, takes the repository for its whole length and gives it back, and fast-forwards.

func newFetchBench(t *testing.T) (b *writeBench, upstream *gitrepo.Repo) {
	t.Helper()
	skip.OnWindows(t, "writes of the git view are greyed outside Linux and WSL2 (D211), and the tests run the real git")
	t.Cleanup(gitview.SwapPlatformForTest())
	old := gitview.SwapStatusSlowAfterForTest(time.Millisecond)
	t.Cleanup(func() { gitview.SwapStatusSlowAfterForTest(old) })
	testutil.FastTimers(t, &animationBlinkInterval)
	testutil.FastTimers(t, &components.FooterMsgDuration)
	upstream = gitrepo.New(t)
	working := upstream.Clone("working")
	a := router(t, &bareView{})
	a.currentContext = "default"
	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: working.Root})
	pump(t, a, cmd)
	return &writeBench{a: a, r: working}, upstream
}

func TestFInTheGitViewFastForwardsThroughTheRegistry(t *testing.T) {
	b, upstream := newFetchBench(t)
	upstream.CommitFile("second.txt", "two\n", "add second.txt")
	upstream.CommitFile("third.txt", "three\n", "add third.txt")

	_, cmd := b.a.Update(testutil.Key("F"))
	var work = cmd
	var admitted bool
	for _, msg := range testutil.Msgs(cmd) {
		if start, ok := msg.(jobs.StartMsg); ok {
			admitted = true
			_, work = b.a.Update(start)
		}
	}
	if !admitted {
		t.Fatalf("the key started nothing: %q", gitFooter(b.view(t)))
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].Items[0].Target != b.r.Root || runs[0].Items[0].State != jobs.ItemRunning {
		t.Fatalf("runs = %+v", runs)
	}
	if len(b.held()) != 1 {
		t.Fatal("the repository is not held while F runs")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "Fetching origin...") {
		t.Errorf("the footer says %q while F runs", got)
	}

	pump(t, b.a, work)

	if b.r.Head() != upstream.Head() {
		t.Errorf("HEAD = %s, want the upstream's %s", b.r.Head(), upstream.Head())
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if len(b.held()) != 0 || b.view(t).Running() {
		t.Error("the repository or the place is still held after the result")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "Fast-forwarded main: 2 commits") {
		t.Errorf("footer = %q", got)
	}
}

// F in the view and F of `ws` are one resource: while ws syncs the repository the key is refused with
// the registry's sentence, and nothing is fetched.
func TestFInTheGitViewIsRefusedWhileWsSyncsTheRepository(t *testing.T) {
	b, upstream := newFetchBench(t)
	upstream.CommitFile("second.txt", "two\n", "add second.txt")
	b.a.jobs.Start(jobs.NewImmediateRun(jobs.KindSync, command.ViewWorkspaces, b.a.currentContext, "x", b.r.Root))
	b.a.broadcastJobs()
	head := b.r.Head()

	_, cmd := b.a.Update(testutil.Key("F"))
	for _, msg := range testutil.Msgs(cmd) {
		if _, ok := msg.(jobs.StartMsg); ok {
			t.Fatal("a write was started on a repository ws holds")
		}
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "An operation is already running on this repository") {
		t.Errorf("footer = %q", got)
	}
	if b.r.Head() != head {
		t.Error("the branch moved")
	}
}
