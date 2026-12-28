package clusters

import (
	"context"
	"log"
	"maps"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// The creation chain (OC-63a1, DEVDESK-880). One creation is four steps, and only the first runs in
// Update:
//
//	startCreation        Update: registers a queued run and hands the router its work
//	waitForLaneCmd       a Cmd: waits for the cluster lane, in arrival order
//	ClusterCreateStarted the router marks the item running, then runs Next (jobs.Continuer)
//	runCreationCmd       a Cmd: Backend.Create, then, for a creation cancelled once the tool had
//	                     started, one compensating delete (compensate.go); the lane is released in
//	                     the same goroutine, after both
//
// `K` in `:jobs` cuts the context of the queue, and Create runs in a context derived from it: the tool
// is killed, and what it made is deleted before the next operation may start (OC-64).
//
// The router runs the third step whether this view is alive or not: a context switch destroys the
// views, and a lane held by a destroyed view would stay taken for the life of the process.

// confirmedCreation is what the Create button of the form froze: the backend that was judged, the
// name, and a copy of the profile. It is the one way into the creation chain; its fields are
// unexported so that no other package builds one (guard G11b, 63a2, and the type system).
type confirmedCreation struct {
	backend cluster.Backend
	name    cluster.Name
	profile cluster.Profile
	routing cluster.Routing
}

// createTimeout bounds one creation: pulling a node image over a slow link plus the five minutes the
// tool waits for the cluster to be ready. It is a hypothesis, to revisit after OC-68; at the deadline
// the tool is killed by its context, and a creation that ended on its deadline is never compensated.
const createTimeout = 15 * time.Minute

// routedCreateTimeout is createTimeout with the install of a routing after the cluster is ready.
const routedCreateTimeout = 20 * time.Minute

// The seams of the chain, replaced by tests. operations is the lane of the process: the one place that
// serializes the operations that change clusters, shared by every view built for the life of the
// process, so a creation outlives the view that started it.
var (
	operations = cluster.NewLane()
	// createContext is the context Create runs in. It derives from parent, the context of the queue,
	// so a cancellation from `:jobs` reaches the tool; the deadline is its own.
	createContext = func(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
		return context.WithTimeout(parent, timeout)
	}
	userHomeDir = os.UserHomeDir
	relistAfter = cluster.NodesMayAppearWithin
	now         = time.Now
)

// startCreation registers a queued provision and hands its work to the router. It runs in Update, so
// it creates the context of the queue and starts nothing: the lane is taken, and the tool started,
// by the Cmds of the chain. The profile is copied, so nothing the Cmds hold is shared with the model.
//
// One creation per name: a name already queued or running, here or in the registry (every context: the
// cluster lives on the engine), is refused at Warn and registers nothing. The decision is made in this
// Update, so a second confirmation that comes before the registry's broadcast is refused too; the name
// is freed by the outcome (handleCreated).
func (m Model) startCreation(c confirmedCreation) (tea.Model, tea.Cmd) {
	name := c.name.String()
	if m.inFlight[name] || m.beingCreated(name) {
		return m, m.footer.Warn("Cluster '" + components.Printable(name) + "' is already being created")
	}
	m.inFlight = maps.Clone(m.inFlight)
	if m.inFlight == nil {
		m.inFlight = map[string]bool{}
	}
	m.inFlight[name] = true

	c.profile = c.profile.Clone()
	queue, cancel := context.WithCancel(context.Background())
	run := jobs.NewRun(jobs.KindProvision, command.ViewClusters, "", name, c.name.JobTarget()).
		WithDisplay(c.name.JobTarget(), c.name.JobDisplay())
	start := jobs.StartMsg{
		Run:    run,
		Work:   func(contextName string) tea.Cmd { return waitForLaneCmd(queue, contextName, c) },
		Cancel: cancel,
	}
	return m, func() tea.Msg { return start }
}

// waitForLaneCmd waits for the lane until ctx, the context of the queue, ends. A wait that ends first
// answers with the cancellation and takes nothing. The lane is read here, before the Cmd runs. contextName
// is the context the router stamped the run with: the outcome carries it, so a view of another context can
// tell the creation is not its own. Once the lane is held, the creation gets a context of its own below
// ctx and the function that cuts it: that is what the running transition hands the registry.
func waitForLaneCmd(ctx context.Context, contextName string, c confirmedCreation) tea.Cmd {
	lane := operations
	return func() tea.Msg {
		release, err := acquireLane(ctx, lane)
		if err != nil {
			return ClusterCreatedMsg{Name: c.name, Context: contextName, Err: err}
		}
		queue, cancel := context.WithCancel(ctx)
		return ClusterCreateStartedMsg{creation: c, context: contextName, queue: queue, cancel: cancel, release: release}
	}
}

// ClusterCreateStartedMsg says the lane is held and the creation goes out. It is a jobs.Reporter (the
// item is running) and a jobs.Continuer: the router runs Next, which owns the lane from here on.
type ClusterCreateStartedMsg struct {
	creation confirmedCreation
	context  string
	// queue is the context Create derives from: it ends when the run is cancelled, or when cancel is
	// called. cancel cuts it.
	queue   context.Context
	cancel  context.CancelFunc
	release func()
}

// Transition marks the item running. Its Cancel cuts the context of the creation, which kills the tool
// and starts the compensation (OC-64): the item is left running until the outcome says how it ended.
func (m ClusterCreateStartedMsg) Transition() jobs.Transition {
	return jobs.Transition{
		Kind: jobs.KindProvision, Target: m.creation.name.JobTarget(), State: jobs.ItemRunning, Cancel: m.cancel,
	}
}

// Next is the creation itself. The router runs it only for a run it moved to running. A message with
// no lane to give back starts nothing; one with no backend or no context gives the lane back and starts
// nothing.
func (m ClusterCreateStartedMsg) Next() tea.Cmd {
	if m.release == nil {
		return nil
	}
	if m.creation.backend == nil || m.queue == nil || m.cancel == nil {
		m.Abandon()
		return nil
	}
	return runCreationCmd(m.creation, m.context, m.queue, m.cancel, m.release)
}

// Abandon gives the lane back without creating anything: the router calls it when the run was
// cancelled from `:jobs` while this message was on its way. It never blocks and is safe on a zero value.
func (m ClusterCreateStartedMsg) Abandon() {
	if m.cancel != nil {
		m.cancel()
	}
	if m.release != nil {
		m.release()
	}
}

// ClusterCreatedMsg is the outcome of one creation: Err is nil for a cluster that was created, a
// cancellation for one that was stopped, anything else for a failure. Context is the DevDesk
// context the creation was started in: a view of another context shows and reads nothing for it.
type ClusterCreatedMsg struct {
	Name    cluster.Name
	Context string
	Err     error
	// Started says Create was called: the item was running when it ended. A creation cancelled
	// while it waited for the lane, or whose home directory could not be found, was not.
	Started bool
	// Routed says a routing was to be installed.
	Routed bool
	// Undone says a compensating delete ran, because the creation was cancelled once the tool had
	// started (OC-64). UndoErr is how it ended: nil when it removed everything.
	Undone  bool
	UndoErr error
}

// Transition is done, skipped (cancelled, and nothing is left), or failed: with the fixed sentence of the
// error's class, never its cause, or, for a cancelled creation whose compensation failed, with the one that
// says what may be left and where to finish (cluster.MsgCancelLeftover).
func (m ClusterCreatedMsg) Transition() jobs.Transition {
	t := jobs.Transition{Kind: jobs.KindProvision, Target: m.Name.JobTarget(), State: jobs.ItemDone}
	switch {
	case m.Err == nil:
	case m.Undone && m.UndoErr != nil:
		t.State, t.Detail = jobs.ItemFailed, cluster.MsgCancelLeftover
	case isCancelled(m.Err):
		t.State, t.Detail = jobs.ItemSkipped, jobs.CancelledDetail
	default:
		t.State, t.Detail = jobs.ItemFailed, m.failureDetail()
	}
	return t
}

// runCreationCmd creates the cluster and gives the lane back, in this goroutine, whatever happens: a
// failure, an expired deadline and a panic of the backend all end in a ClusterCreatedMsg. The dedicated
// kubeconfig path is computed here from the home directory, never taken from a list. The Cmd reads
// copies and touches no model (Rule 110). This is the one call of Backend.Create in the application
// (guard G11a).
//
// queue is the context of the creation (cancel cuts it, and the Cmd calls cancel when it ends). A
// creation the user cancelled once the tool had started is compensated before the lane is given back, so
// no other operation can start between the cut and the clean-up: when the backend reports an interruption,
// or when Create succeeded although the queue was already cancelled (the cluster is complete, and the
// user asked to stop). Anything else is not: a cancellation before the tool began made nothing, a
// deadline is a slow cluster, and a failure is reported as it always was.
func runCreationCmd(c confirmedCreation, contextName string, queue context.Context, cancel context.CancelFunc, release func()) tea.Cmd {
	home, newContext := userHomeDir, createContext
	return func() (msg tea.Msg) {
		defer release()
		defer cancel()
		started := false
		defer recoverOperation(cluster.OpCreate, c.name, &msg, func(err error) tea.Msg {
			return ClusterCreatedMsg{Name: c.name, Context: contextName, Err: err, Started: started}
		})
		dir, err := home()
		var kubeconfig string
		if err == nil {
			kubeconfig, err = cluster.KubeconfigPath(dir, c.name)
		}
		if err != nil {
			return ClusterCreatedMsg{Name: c.name, Context: contextName, Err: cluster.NewError(cluster.ClassUnknown,
				cluster.OpCreate, c.name, "the home directory cannot be found", err)}
		}
		ctx, cancelCreate := newContext(queue, createTimeoutFor(c.routing))
		defer cancelCreate()
		req := cluster.Request{Name: c.name, Profile: c.profile, Kubeconfig: kubeconfig, Wait: cluster.DefaultWait, Routing: c.routing}
		started = true
		routed := c.routing.Mode != cluster.RoutingNone
		created := ClusterCreatedMsg{Name: c.name, Context: contextName, Started: true, Routed: routed, Err: c.backend.Create(ctx, req, nil)}
		switch {
		case cluster.Interrupted(created.Err):
		case created.Err == nil && queue.Err() != nil:
			created.Err = context.Canceled
		default:
			return created
		}
		created.Undone = true
		created.UndoErr = compensateCreation(c, kubeconfig)
		logCompensation(c.name, created.UndoErr)
		return created
	}
}

// logCompensation journals how a compensation ended: the redacted cause of a failure (never the path of the
// kubeconfig, never a word of the tool outside LogText), a plain line for a success.
func logCompensation(name cluster.Name, err error) {
	if err != nil {
		log.Printf("ERROR [ui/clusters] cancel %s: compensation: %s", name, cluster.LogText(err))
		return
	}
	log.Printf("INFO [ui/clusters] cancel %s: compensated", name)
}

// clustersRelistMsg is the delayed read that follows a failed creation (nodes may still appear).
type clustersRelistMsg struct{ name cluster.Name }

// relistLaterCmd answers with clustersRelistMsg after d. It waits on a timer of its own: the router's
// one animation tick drives this view (the activity guard forbids tea.Tick here).
func relistLaterCmd(d time.Duration, name cluster.Name) tea.Cmd {
	return func() tea.Msg {
		t := time.NewTimer(d)
		defer t.Stop()
		<-t.C
		return clustersRelistMsg{name: name}
	}
}
