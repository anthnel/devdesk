package app

import (
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitview"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// GG-24a at the router: Z pressed in the git view opens a confirmation that the router carries to the view
// (its answers are the view's own messages), and the push is then a run of the registry from the pick to the
// result, which takes the repository for its whole length and gives it back.

func TestZInTheGitViewPushesThroughTheRegistry(t *testing.T) {
	skip.OnWindows(t, "writes of the git view are greyed outside Linux and WSL2 (D211), and the tests run the real git")
	t.Cleanup(gitview.SwapPlatformForTest())
	old := gitview.SwapStatusSlowAfterForTest(time.Millisecond)
	t.Cleanup(func() { gitview.SwapStatusSlowAfterForTest(old) })
	testutil.FastTimers(t, &animationBlinkInterval)
	testutil.FastTimers(t, &components.FooterMsgDuration)
	work := gitrepo.WithRemotes(t)
	remote := work.Remotes["origin"]
	work.SetConfig("remote.origin.url", gitrepo.HTTPRemote(t, remote))
	work.CommitFile("second.txt", "two\n", "add second.txt")
	a := router(t, &bareView{})
	a.currentContext = "default"
	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: work.Root})
	pump(t, a, cmd)
	b := &writeBench{a: a, r: work}

	// Z opens the confirmation, left moves to Push, enter picks it: the answer reaches the view through the router
	_, cmd = a.Update(testutil.Key("Z"))
	pump(t, a, cmd)
	_, cmd = a.Update(testutil.Key("left"))
	pump(t, a, cmd)
	_, cmd = a.Update(testutil.Key("enter"))
	var work2 = cmd
	admitted := false
	for _, msg := range testutil.Msgs(cmd) {
		_, next := a.Update(msg)
		for _, m := range testutil.Msgs(next) {
			if start, ok := m.(jobs.StartMsg); ok {
				admitted = true
				_, work2 = a.Update(start)
			}
		}
	}
	if !admitted {
		t.Fatalf("the pick started nothing: %q", gitFooter(b.view(t)))
	}
	if len(b.held()) != 1 {
		t.Fatal("the repository is not held while Z runs")
	}
	pump(t, a, work2)

	if got := strings.TrimSpace(remote.Git("rev-parse", "refs/heads/main")); got != work.Head() {
		t.Errorf("the remote's main is %s, want %s", got, work.Head())
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if len(b.held()) != 0 || b.view(t).Running() {
		t.Error("the repository or the place is still held after the result")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "Pushed 1 commit to origin/main") {
		t.Errorf("footer = %q", got)
	}
}
