package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// gitViewFirstRead is the Cmd of the first read of the seeded git view: the seed holds it back, so
// the view stays loading, and the end of the load runs it.
var gitViewFirstRead tea.Cmd

// seedGitViewLoading opens the git view on a folder that is not there and delivers the signal
// that makes it start reading, without running the read: the table is empty and the footer says
// Reading the repository... with the dot.
func seedGitViewLoading(t *testing.T, a *App) {
	t.Helper()
	gitViewFirstRead = nil // the seed runs once per subtest, each on a view of its own
	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: missingRepo(t)})
	for _, msg := range testutil.Msgs(cmd) {
		if msg == nil {
			continue
		}
		if _, next := a.Update(msg); next != nil && gitViewFirstRead == nil {
			gitViewFirstRead = next
		}
	}
	a.resize(a.width, a.height)
}

// gitViewLoadEnd is the answer of the held read: the folder is not there, which ends the load.
func gitViewLoadEnd(t *testing.T, _ *App) tea.Msg {
	t.Helper()
	if gitViewFirstRead == nil {
		t.Fatal("the git view started no read")
	}
	return testutil.Msg(gitViewFirstRead)
}
