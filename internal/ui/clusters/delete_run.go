package clusters

import (
	"context"
	"maps"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// The deletion chain (OC-65a, DEVDESK-883), the counterpart of the creation chain of create_run.go on the
// same lane. One deletion is four steps, and only the first runs in Update:
//
//	startDeletion          Update: registers a queued run and hands the router its work
//	waitForLaneToDeleteCmd a Cmd: waits for the cluster lane, in arrival order
//	ClusterDeleteStartedMsg the router marks the item running, then runs Next (jobs.Continuer)
//	runDeletionCmd         a Cmd: Backend.Delete, and the lane is released in the same goroutine
//
// As for a creation, the router runs the third step whether this view is alive or not, so a view destroyed
// by a context switch never keeps the lane.

// confirmedDeletion is what the confirmation of a deletion froze: the backend that was judged and the name.
// It is the one way into the deletion chain; its fields are unexported so that no other package builds one.
type confirmedDeletion struct {
	backend cluster.Backend
	name    cluster.Name
}

// deleteTimeout bounds one deletion: measured between 0.9 and 12.7 s, 18.8 s while a creation ran. A
// hypothesis, to revisit after OC-68; at the deadline the tool is killed by its context, and deleting the
// cluster again finishes the job (the tool is idempotent).
const deleteTimeout = 2 * time.Minute

// deleteContext is the context Delete runs in. It is independent of the queue's, so a deletion that has
// started is not cut by a cancellation from `:jobs` (a started delete cannot be stopped).
var deleteContext = func() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), deleteTimeout)
}

// startDeletion registers a queued deletion and hands its work to the router. It runs in Update, so it
// creates the context of the queue and starts nothing: the lane is taken, and the tool started, by the Cmds
// of the chain.
//
// One operation per name: a name being created, or already queued or running for deletion, here or in the
// registry (every context: the cluster lives on the engine), is refused at Warn and registers nothing. The
// decision is made in this Update, so a second confirmation that comes before the registry's broadcast is
// refused too; the name is freed by the outcome (handleDeleted).
func (m Model) startDeletion(c confirmedDeletion) (tea.Model, tea.Cmd) {
	name := c.name.String()
	switch {
	case c.name.IsZero():
		return m, m.footer.Warn(reasonUnsafeName)
	case c.backend == nil:
		return m, m.footer.Warn(reasonDetecting)
	case m.beingCancelled(name):
		return m, m.footer.Warn(reasonBeingCancelled)
	case m.inFlight[name] || m.beingCreated(name):
		return m, m.footer.Warn("Cluster '" + components.Printable(name) + "' is still being created — wait for the creation to end")
	case m.deleting[name] || m.beingDeleted(name):
		return m, m.footer.Warn("Cluster '" + components.Printable(name) + "' is already being deleted")
	case m.poweringOp(name) == cluster.OpStop:
		return m, m.footer.Warn(reasonBeingStopped)
	case m.poweringOp(name) == cluster.OpStart:
		return m, m.footer.Warn(reasonBeingStarted)
	}
	m.deleting = maps.Clone(m.deleting)
	if m.deleting == nil {
		m.deleting = map[string]bool{}
	}
	m.deleting[name] = true

	queue, cancel := context.WithCancel(context.Background())
	run := jobs.NewRun(jobs.KindDelete, command.ViewClusters, "", name, c.name.JobTarget()).
		WithDisplay(c.name.JobTarget(), c.name.JobDisplay())
	start := jobs.StartMsg{
		Run:    run,
		Work:   func(contextName string) tea.Cmd { return waitForLaneToDeleteCmd(queue, contextName, c) },
		Cancel: cancel,
	}
	return m, func() tea.Msg { return start }
}

// waitForLaneToDeleteCmd waits for the lane until ctx ends. A wait that ends first answers with the
// cancellation and takes nothing. The lane is read here, before the Cmd runs. contextName is the context the
// router stamped the run with: the outcome carries it, so a view of another context can tell the deletion is
// not its own.
func waitForLaneToDeleteCmd(ctx context.Context, contextName string, c confirmedDeletion) tea.Cmd {
	lane := operations
	return func() tea.Msg {
		release, err := acquireLane(ctx, lane)
		if err != nil {
			return ClusterDeletedMsg{Name: c.name, Context: contextName, Err: err}
		}
		return ClusterDeleteStartedMsg{deletion: c, context: contextName, release: release}
	}
}

// ClusterDeleteStartedMsg says the lane is held and the deletion goes out. It is a jobs.Reporter (the item
// is running) and a jobs.Continuer: the router runs Next, which owns the lane from here on.
type ClusterDeleteStartedMsg struct {
	deletion confirmedDeletion
	context  string
	release  func()
}

// Transition marks the item running. It carries no Cancel: a started deletion cannot be cut.
func (m ClusterDeleteStartedMsg) Transition() jobs.Transition {
	return jobs.Transition{Kind: jobs.KindDelete, Target: m.deletion.name.JobTarget(), State: jobs.ItemRunning}
}

// Next is the deletion itself. The router runs it only for a run it moved to running. A message with no
// lane to give back starts nothing; one with no backend gives the lane back and starts nothing.
func (m ClusterDeleteStartedMsg) Next() tea.Cmd {
	if m.release == nil {
		return nil
	}
	if m.deletion.backend == nil {
		m.release()
		return nil
	}
	return runDeletionCmd(m.deletion, m.context, m.release)
}

// Abandon gives the lane back without deleting anything: the router calls it when the run was cancelled from
// `:jobs` while this message was on its way. It never blocks and is safe on a zero value.
func (m ClusterDeleteStartedMsg) Abandon() {
	if m.release != nil {
		m.release()
	}
}

// ClusterDeletedMsg is the outcome of one deletion: Err is nil for a cluster that was deleted (or that was
// already gone: the tool is idempotent), a cancellation for one that never started, anything else for a
// failure. Context is the DevDesk context the deletion was started in.
type ClusterDeletedMsg struct {
	Name    cluster.Name
	Context string
	Err     error
}

// Transition is done, skipped (cancelled while it waited for the lane) or failed with the fixed sentence of
// the error's class, never its cause.
func (m ClusterDeletedMsg) Transition() jobs.Transition {
	t := jobs.Transition{Kind: jobs.KindDelete, Target: m.Name.JobTarget(), State: jobs.ItemDone}
	switch {
	case m.Err == nil:
	case isCancelled(m.Err):
		t.State, t.Detail = jobs.ItemSkipped, jobs.CancelledDetail
	default:
		t.State, t.Detail = jobs.ItemFailed, cluster.UserMessage(m.Err)
	}
	return t
}

// runDeletionCmd deletes the cluster and gives the lane back, in this goroutine, whatever happens: a
// failure, an expired deadline and a panic of the backend all end in a ClusterDeletedMsg. The dedicated
// kubeconfig path is computed here from the home directory, never taken from a list or a modal. The Cmd
// reads copies and touches no model (Rule 110). This is the one call of Backend.Delete in the application
// (guard G12a).
func runDeletionCmd(c confirmedDeletion, contextName string, release func()) tea.Cmd {
	home, newContext := userHomeDir, deleteContext
	return func() (msg tea.Msg) {
		defer release()
		outcome := func(err error) tea.Msg { return ClusterDeletedMsg{Name: c.name, Context: contextName, Err: err} }
		defer recoverOperation(cluster.OpDelete, c.name, &msg, outcome)
		dir, err := home()
		var kubeconfig string
		if err == nil {
			kubeconfig, err = cluster.KubeconfigPath(dir, c.name)
		}
		if err != nil {
			return outcome(cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, c.name, "the home directory cannot be found", err))
		}
		ctx, cancel := newContext()
		defer cancel()
		return outcome(c.backend.Delete(ctx, c.name, kubeconfig))
	}
}
