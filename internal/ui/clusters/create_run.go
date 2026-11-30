package clusters

import (
	"context"
	"fmt"
	"log"
	"maps"
	"os"
	"runtime/debug"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/logredact"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// The creation chain (OC-63a1, DEVDESK-880). One creation is four steps, and only the first runs in
// Update:
//
//	startCreation        Update: registers a queued run and hands the router its work
//	waitForLaneCmd       a Cmd: waits for the cluster lane, in arrival order
//	ClusterCreateStarted the router marks the item running, then runs Next (jobs.Continuer)
//	runCreationCmd       a Cmd: Backend.Create, and the lane is released in the same goroutine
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
}

// createTimeout bounds one creation: pulling a node image over a slow link plus the five minutes the
// tool waits for the cluster to be ready. It is a hypothesis, to revisit after OC-68; at the deadline
// the tool is killed by its context.
const createTimeout = 15 * time.Minute

// The seams of the chain, replaced by tests. operations is the lane of the process: the one place that
// serializes the operations that change clusters, shared by every view built for the life of the
// process, so a creation outlives the view that started it.
var (
	operations    = cluster.NewLane()
	createContext = func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), createTimeout)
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

// waitForLaneCmd waits for the lane until ctx ends. A wait that ends first answers with the
// cancellation and takes nothing. The lane is read here, before the Cmd runs. contextName is the
// context the router stamped the run with: the outcome carries it, so a view of another context can
// tell the creation is not its own.
func waitForLaneCmd(ctx context.Context, contextName string, c confirmedCreation) tea.Cmd {
	lane := operations
	return func() tea.Msg {
		release, err := lane.Acquire(ctx)
		if err == nil {
			// Cancelled from :jobs just as the lane was granted: give it back, start nothing.
			if err = ctx.Err(); err != nil {
				release()
			}
		}
		if err != nil {
			return ClusterCreatedMsg{Name: c.name, Context: contextName, Err: err}
		}
		return ClusterCreateStartedMsg{creation: c, context: contextName, release: release}
	}
}

// ClusterCreateStartedMsg says the lane is held and the creation goes out. It is a jobs.Reporter (the
// item is running) and a jobs.Continuer: the router runs Next, which owns the lane from here on.
type ClusterCreateStartedMsg struct {
	creation confirmedCreation
	context  string
	release  func()
}

// Transition marks the item running. It carries no Cancel: a started creation is not cut before OC-64.
func (m ClusterCreateStartedMsg) Transition() jobs.Transition {
	return jobs.Transition{Kind: jobs.KindProvision, Target: m.creation.name.JobTarget(), State: jobs.ItemRunning}
}

// Next is the creation itself. The router runs it only for a run it moved to running. A message with
// no lane to give back starts nothing; one with no backend gives the lane back and starts nothing.
func (m ClusterCreateStartedMsg) Next() tea.Cmd {
	if m.release == nil {
		return nil
	}
	if m.creation.backend == nil {
		m.release()
		return nil
	}
	return runCreationCmd(m.creation, m.context, m.release)
}

// Abandon gives the lane back without creating anything: the router calls it when the run was
// cancelled from `:jobs` while this message was on its way. It never blocks and is safe on a zero value.
func (m ClusterCreateStartedMsg) Abandon() {
	if m.release != nil {
		m.release()
	}
}

// ClusterCreatedMsg is the outcome of one creation: Err is nil for a cluster that was created, a
// cancellation for one that never started, anything else for a failure. Context is the DevDesk
// context the creation was started in: a view of another context shows and reads nothing for it.
type ClusterCreatedMsg struct {
	Name    cluster.Name
	Context string
	Err     error
}

// Transition is done, skipped (cancelled while it waited for the lane) or failed with the fixed
// sentence of the error's class, never its cause.
func (m ClusterCreatedMsg) Transition() jobs.Transition {
	t := jobs.Transition{Kind: jobs.KindProvision, Target: m.Name.JobTarget(), State: jobs.ItemDone}
	switch {
	case m.Err == nil:
	case isCancelled(m.Err):
		t.State, t.Detail = jobs.ItemSkipped, jobs.CancelledDetail
	default:
		t.State, t.Detail = jobs.ItemFailed, cluster.UserMessage(m.Err)
	}
	return t
}

// runCreationCmd creates the cluster and gives the lane back, in this goroutine, whatever happens: a
// failure, an expired deadline and a panic of the backend all end in a ClusterCreatedMsg. The dedicated
// kubeconfig path is computed here from the home directory, never taken from a list. The Cmd reads
// copies and touches no model (Rule 110). This is the one call of Backend.Create in the application
// (guard G11a).
func runCreationCmd(c confirmedCreation, contextName string, release func()) tea.Cmd {
	home, newContext := userHomeDir, createContext
	return func() (msg tea.Msg) {
		defer release()
		defer recoverCreation(c.name, contextName, &msg)
		dir, err := home()
		var kubeconfig string
		if err == nil {
			kubeconfig, err = cluster.KubeconfigPath(dir, c.name)
		}
		if err != nil {
			return ClusterCreatedMsg{Name: c.name, Context: contextName, Err: cluster.NewError(cluster.ClassUnknown,
				cluster.OpCreate, c.name, "the home directory cannot be found", err)}
		}
		ctx, cancel := newContext()
		defer cancel()
		req := cluster.Request{Name: c.name, Profile: c.profile, Kubeconfig: kubeconfig, Wait: cluster.DefaultWait}
		return ClusterCreatedMsg{Name: c.name, Context: contextName, Err: c.backend.Create(ctx, req, nil)}
	}
}

// recoverCreation turns a panic of the backend into a failed creation, so the lane (released by the
// caller's defer) and the item of the registry are never left behind by a bug.
func recoverCreation(name cluster.Name, contextName string, msg *tea.Msg) {
	r := recover()
	if r == nil {
		return
	}
	log.Printf("ERROR [ui/clusters] create %s: panic: %s\n%s", name, logredact.Line(fmt.Sprint(r)), debug.Stack())
	*msg = ClusterCreatedMsg{Name: name, Context: contextName, Err: cluster.NewError(cluster.ClassUnknown,
		cluster.OpCreate, name, "the creation stopped unexpectedly", nil)}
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
