package app

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitview"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// GG-19: enter in the git view opens the diff in the viewer the router keeps, esc there comes back
// to the same level and row of the same view, and nothing is read again on the way back.

func TestADiffOpensInTheViewerAndEscComesBackToTheSameRow(t *testing.T) {
	old := gitview.SwapStatusSlowAfterForTest(time.Millisecond)
	t.Cleanup(func() { gitview.SwapStatusSlowAfterForTest(old) })
	r := gitrepo.New(t)
	r.CommitFile("src/c.txt", "the third file\n", "adds c")
	r.CommitFile("src/d.txt", "the fourth file\n", "adds d")

	a := router(t, &bareView{})
	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: r.Root})
	pump(t, a, cmd)
	pump(t, a, feedKey(t, a, testutil.Key("down"))) // the second commit

	var reads atomic.Int64
	var observed []gitread.Event
	stop := gitread.Observe(func(e gitread.Event) {
		if e.Done {
			observed = append(observed, e)
		}
		reads.Add(1)
	})
	defer stop()

	// enter: the router puts the viewer on screen, with the git view as its origin
	pump(t, a, feedKey(t, a, testutil.Key("enter")))
	if a.currentView != command.ViewViewer {
		t.Fatalf("current view = %q, want the viewer", a.currentView)
	}
	v, ok := a.views[command.ViewViewer].(uiviewer.Model)
	if !ok || v.OriginView != command.ViewGit {
		t.Fatalf("the viewer holds %T with origin %q", a.views[command.ViewViewer], v.OriginView)
	}
	screen := ansi.Strip(v.Render())
	if !strings.Contains(screen, "src/c.txt") || !strings.Contains(screen, "+the third file") {
		t.Errorf("the second commit's diff is not on screen:\n%s", screen)
	}
	if got := ansi.Strip(v.RenderFooter(120)); !strings.Contains(got, "External diff and textconv are disabled") {
		t.Errorf("the viewer's footer says %q", got)
	}
	if len(observed) != 1 {
		t.Errorf("a diff started %d git commands, want 1", len(observed))
	}

	// esc: the git view is on screen again, on the commit that was open, and read nothing
	before := reads.Load()
	pump(t, a, feedKey(t, a, testutil.Key("esc")))
	if a.currentView != command.ViewGit {
		t.Fatalf("current view = %q, want the git view", a.currentView)
	}
	if reads.Load() != before {
		t.Errorf("coming back from a diff made %d reads", reads.Load()-before)
	}
	held := a.views[command.ViewGit].(gitview.Model)
	if held.Level() != keymap.GitGraph {
		t.Errorf("back at %s", held.Level())
	}
	got := ansi.Strip(held.Render())
	if !strings.Contains(got, "adds c") {
		t.Errorf("the list is not what it was:\n%s", got)
	}
}

// A diff that was asked for and not shown yet is stopped by esc, and the view that asked is still
// the one the router holds.
func TestEscInTheViewerBeforeTheDiffAnswersLeavesTheGitViewHeld(t *testing.T) {
	old := gitview.SwapStatusSlowAfterForTest(time.Millisecond)
	t.Cleanup(func() { gitview.SwapStatusSlowAfterForTest(old) })
	r := gitrepo.New(t)
	a := router(t, &bareView{})
	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: r.Root})
	pump(t, a, cmd)

	_, cmd = a.handleKeyMsg(testutil.Key("enter"))
	var request uiviewer.OpenRequestMsg
	for _, msg := range testutil.Msgs(cmd) {
		if m, ok := msg.(uiviewer.OpenRequestMsg); ok {
			request = m
		}
	}
	if request.Source == nil {
		t.Fatal("enter asked for no document")
	}
	a.Update(request) // the viewer is on screen; its load has not run
	if _, cmd = a.handleKeyMsg(testutil.Key("esc")); cmd == nil {
		t.Fatal("esc in the viewer did nothing")
	}
	var back tea.Msg
	for _, msg := range testutil.Msgs(cmd) {
		if m, ok := msg.(uiviewer.BackToOriginMsg); ok {
			back = m
		}
	}
	a.Update(back)
	if a.currentView != command.ViewGit {
		t.Errorf("current view = %q", a.currentView)
	}
	if _, held := a.views[command.ViewGit].(gitview.Model); !held {
		t.Error("the git view is not held")
	}
}
