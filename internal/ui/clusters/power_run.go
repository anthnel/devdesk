package clusters

import (
	"context"
	"log"
	"maps"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// confirmedPower is a stop or a start of one cluster, already decided: the one value runPowerCmd accepts. Its type is
// unexported so that nothing outside this package can build one (guard G14a keeps the calls to one site).
type confirmedPower struct {
	backend cluster.Backend
	name    cluster.Name
	op      cluster.Operation
}

// stopTimeout and startTimeout bound the call of the backend. They are independent of the queue's context: a call
// that went out is finished by the engine whatever is cancelled, so cancelling a started run cuts nothing.
const (
	stopTimeout  = 2 * time.Minute
	startTimeout = 3 * time.Minute
)

var powerContext = func(op cluster.Operation) (context.Context, context.CancelFunc) {
	if op == cluster.OpStart {
		return context.WithTimeout(context.Background(), startTimeout)
	}
	return context.WithTimeout(context.Background(), stopTimeout)
}

// powerKind is the kind of run that records op.
func powerKind(op cluster.Operation) jobs.Kind {
	if op == cluster.OpStart {
		return jobs.KindStart
	}
	return jobs.KindStop
}

// startPower registers a queued run for the stop or the start and waits for the cluster lane. It does no I/O (Rule 110)
// and refuses, with a Warn and no run, whatever stands in the way of the cluster: another operation on the same name,
// a backend that cannot stop or start, an unusable name.
func (m Model) startPower(c confirmedPower) (tea.Model, tea.Cmd) {
	name := c.name.String()
	caps := cluster.Capabilities{}
	if c.backend != nil {
		caps = c.backend.Capabilities()
	}
	switch {
	case c.name.IsZero() || (c.op != cluster.OpStop && c.op != cluster.OpStart):
		return m, m.footer.Warn(reasonPowerUnsafeName)
	case c.backend == nil:
		return m, m.footer.Warn(reasonDetecting)
	case !caps.Supports(cluster.OpStop) || !caps.Supports(cluster.OpStart):
		return m, m.footer.Warn(cluster.ReasonStopNotOffered)
	case m.beingCancelled(name):
		return m, m.footer.Warn(reasonBeingCancelled)
	case m.inFlight[name] || m.beingCreated(name):
		return m, m.footer.Warn(reasonBeingCreated)
	case m.deleting[name] || m.beingDeleted(name):
		return m, m.footer.Warn(reasonBeingDeleted)
	case m.poweringOp(name) == cluster.OpStop:
		return m, m.footer.Warn(reasonBeingStopped)
	case m.poweringOp(name) == cluster.OpStart:
		return m, m.footer.Warn(reasonBeingStarted)
	}
	m.powering = maps.Clone(m.powering)
	if m.powering == nil {
		m.powering = map[string]cluster.Operation{}
	}
	m.powering[name] = c.op

	queue, cancel := context.WithCancel(context.Background())
	run := jobs.NewRun(powerKind(c.op), command.ViewClusters, "", name, c.name.JobTarget()).
		WithDisplay(c.name.JobTarget(), c.name.JobDisplay())
	start := jobs.StartMsg{
		Run:    run,
		Work:   func(contextName string) tea.Cmd { return waitForLaneToPowerCmd(queue, contextName, c) },
		Cancel: cancel,
	}
	return m, func() tea.Msg { return start }
}

// waitForLaneToPowerCmd waits for the cluster lane shared with creations and deletions. A wait that ends first, because
// the queue was cancelled, answers a cancelled outcome and nothing is called.
func waitForLaneToPowerCmd(ctx context.Context, contextName string, c confirmedPower) tea.Cmd {
	lane := operations
	return func() tea.Msg {
		release, err := acquireLane(ctx, lane)
		if err != nil {
			return ClusterPowerDoneMsg{Name: c.name, Op: c.op, Context: contextName, Err: err}
		}
		return ClusterPowerStartedMsg{power: c, context: contextName, release: release}
	}
}

// ClusterPowerStartedMsg says the lane is held and the call goes out.
type ClusterPowerStartedMsg struct {
	power   confirmedPower
	context string
	release func()
}

func (m ClusterPowerStartedMsg) Transition() jobs.Transition {
	return jobs.Transition{Kind: powerKind(m.power.op), Target: m.power.name.JobTarget(), State: jobs.ItemRunning}
}

func (m ClusterPowerStartedMsg) Next() tea.Cmd {
	if m.release == nil {
		return nil
	}
	if m.power.backend == nil {
		// The run was admitted as running: give the lane back, then settle it as failed.
		m.release()
		done := ClusterPowerDoneMsg{
			Name: m.power.name, Op: m.power.op, Context: m.context,
			Err: cluster.NewError(cluster.ClassUnknown, m.power.op, m.power.name, "no backend", nil),
		}
		return func() tea.Msg { return done }
	}
	return runPowerCmd(m.power, m.context, m.release)
}

func (m ClusterPowerStartedMsg) Abandon() {
	if m.release != nil {
		m.release()
	}
}

// ClusterPowerDoneMsg is the outcome of one stop or start.
type ClusterPowerDoneMsg struct {
	Name    cluster.Name
	Op      cluster.Operation
	Context string
	Err     error
}

func (m ClusterPowerDoneMsg) Transition() jobs.Transition {
	t := jobs.Transition{Kind: powerKind(m.Op), Target: m.Name.JobTarget(), State: jobs.ItemDone}
	switch {
	case m.Err == nil:
	case isCancelled(m.Err):
		t.State, t.Detail = jobs.ItemSkipped, jobs.CancelledDetail
	default:
		t.State, t.Detail = jobs.ItemFailed, cluster.UserMessage(m.Err)
	}
	return t
}

// runPowerCmd is the one call of Stopper.Stop and Stopper.Start in the application (guard G14a).
func runPowerCmd(c confirmedPower, contextName string, release func()) tea.Cmd {
	newContext := powerContext
	return func() (msg tea.Msg) {
		defer release()
		outcome := func(err error) tea.Msg {
			return ClusterPowerDoneMsg{Name: c.name, Op: c.op, Context: contextName, Err: err}
		}
		defer recoverOperation(c.op, c.name, &msg, outcome)
		stopper, ok := c.backend.(cluster.Stopper)
		if !ok {
			return outcome(cluster.NewError(cluster.ClassUnknown, c.op, c.name, "the backend cannot stop or start", nil))
		}
		ctx, cancel := newContext(c.op)
		defer cancel()
		if c.op == cluster.OpStart {
			return outcome(stopper.Start(ctx, c.name))
		}
		return outcome(stopper.Stop(ctx, c.name))
	}
}

// handlePowerDone frees the name, says how the stop or the start went and reads the list again, so the row shows what
// the containers say now. After a call that ran out of time it reads once more later: the engine finishes what it was
// asked, so the nodes may still be moving. A cancellation or an outcome of another context says nothing.
func (m Model) handlePowerDone(msg ClusterPowerDoneMsg) (tea.Model, tea.Cmd) {
	name := msg.Name.String()
	if _, held := m.powering[name]; held {
		m.powering = maps.Clone(m.powering)
		delete(m.powering, name)
	}
	m.shown = withKey(m.shown, heldName{kind: powerKind(msg.Op), name: name}, false)
	if isCancelled(msg.Err) || msg.Context != m.jobsContext {
		return m, nil
	}
	var notice, later tea.Cmd
	if msg.Err == nil {
		past := "Stopped cluster"
		if msg.Op == cluster.OpStart {
			past = "Started cluster"
		}
		notice = m.footer.Succeeded(past, components.ItemCluster, name)
	} else {
		log.Printf("ERROR [ui/clusters] %s %s: %s", msg.Op, msg.Name, cluster.LogText(msg.Err))
		notice = m.footer.Error(components.FailureEvent(powerKind(msg.Op), msg.Name.JobDisplay(), cluster.UserMessage(msg.Err)))
		if cluster.ClassOf(msg.Err) == cluster.ClassTimeout {
			later = relistLaterCmd(relistAfter, msg.Name)
		}
	}
	read := m.startList()
	return m, tea.Batch(notice, read, later)
}

// poweringOp is the operation this view started on name and has no outcome for, or the one the registry holds.
func (m Model) poweringOp(name string) cluster.Operation {
	if op := m.powering[name]; op != "" {
		return op
	}
	switch {
	case m.holds(jobs.KindStop, name):
		return cluster.OpStop
	case m.holds(jobs.KindStart, name):
		return cluster.OpStart
	}
	return ""
}

// pendingWord is `stopping` or `starting` while the registry holds a running stop or start of the cluster.
func (m Model) pendingWord(ref cluster.Name) string {
	if ref.IsZero() {
		return ""
	}
	for _, o := range m.pendingOperations() {
		if o.item.State != jobs.ItemRunning || o.item.Target != ref.JobTarget() {
			continue
		}
		switch o.kind {
		case jobs.KindStop:
			return "stopping"
		case jobs.KindStart:
			return "starting"
		}
	}
	return ""
}
