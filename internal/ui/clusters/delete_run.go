package clusters

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
)

// The deletion chain (OC-65a, DEVDESK-883): startDeletion, waitForLaneToDeleteCmd, ClusterDeleteStartedMsg,
// runDeletionCmd, ClusterDeletedMsg, the counterpart of the creation chain of create_run.go on the same lane.
//
// Compile stubs of the test-first step: the implementation follows.

// confirmedDeletion is what the confirmation of a deletion froze: the backend that was judged and the name.
type confirmedDeletion struct {
	backend cluster.Backend
	name    cluster.Name
}

// deleteTimeout bounds one deletion (hypothesis, to revisit after OC-68).
const deleteTimeout = 2 * time.Minute

// deleteContext is the context Delete runs in: independent of the queue's, so a started deletion is not cut.
var deleteContext = func() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), deleteTimeout)
}

func (m Model) startDeletion(c confirmedDeletion) (tea.Model, tea.Cmd) { return m, nil }

func waitForLaneToDeleteCmd(ctx context.Context, contextName string, c confirmedDeletion) tea.Cmd {
	return nil
}

// ClusterDeleteStartedMsg says the lane is held and the deletion goes out.
type ClusterDeleteStartedMsg struct {
	deletion confirmedDeletion
	context  string
	release  func()
}

func (m ClusterDeleteStartedMsg) Transition() jobs.Transition { return jobs.Transition{} }

func (m ClusterDeleteStartedMsg) Next() tea.Cmd { return nil }

func (m ClusterDeleteStartedMsg) Abandon() {}

// ClusterDeletedMsg is the outcome of one deletion.
type ClusterDeletedMsg struct {
	Name    cluster.Name
	Context string
	Err     error
}

func (m ClusterDeletedMsg) Transition() jobs.Transition { return jobs.Transition{} }

func runDeletionCmd(c confirmedDeletion, contextName string, release func()) tea.Cmd {
	return func() tea.Msg { return nil }
}
