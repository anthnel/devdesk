package app

import (
	"errors"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/netproxy"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// containerForward is the proxy environment of this process. A variable so a
// test can set it (TestMain empties it, so a developer's own HTTPS_PROXY never
// reaches one).
var containerForward = netproxy.ContainerForward

// changedMsg is the snapshot the router broadcasts.
func (a *App) changedMsg() jobs.ChangedMsg {
	return jobs.ChangedMsg{
		Runs:     a.jobs.Snapshot(),
		Failures: a.jobs.Failures(),
		Context:  a.currentContext,
	}
}

// handleStartJobs admits a run a view built and asks the registry for it.
//
// The context is stamped here rather than by the view: the router is what knows
// which context is current, and a view reading it back from the configuration
// would be reading it again — which is the shape of the defect the stamp exists
// to close (a batch outliving a switch and writing into the new context's
// cache).
//
// The stamp is then handed to the work, which is the half that was missing
// (D68): a run carrying the right name while its commands re-read the current
// one told `:jobs` the truth and wrote the cache anyway. Building the work here
// means the name is read once, in Update, and every command of the batch shares
// the string — a switch three repositories later cannot reach it.
func (a *App) handleStartJobs(msg jobs.StartMsg) (tea.Model, tea.Cmd) {
	run := msg.Run
	run.Context = a.currentContext
	// A run that takes its targets alone (a git write, GG-11) is admitted against the registry
	// itself: the view that asked read a copy, and `ws` or another view may have started a run on
	// the repository since. Nothing is registered, no work starts, and the view is told. The other
	// way round, any run whose target an exclusive run holds is refused (a sync of `ws` started
	// from a key or by an MCP call, a scan of `:sec`): the repository is one resource of the disk,
	// whatever the context and the view that asks. The registry is read against every context.
	if run.Kind.Exclusive() && a.holdsTarget(run, false) {
		return a, msg.Busy
	}
	if !run.Kind.Exclusive() && a.holdsTarget(run, true) {
		return a.refuseHeldRun(msg)
	}
	id := a.jobs.Start(run)
	if msg.Cancel != nil {
		a.jobs.AttachRun(id, msg.Cancel)
	}
	// The identifier exists here and nowhere else, which is why an MCP call
	// waiting for one is answered from this handler (§3.61).
	a.settleInvocation(msg.Invocation, id, nil)
	// The work goes out after the registration, which is the whole reason it
	// travels on the message: a transition naming a run the registry has not
	// admitted yet is refused, and the row would spin for the life of the view.
	cmds := []tea.Cmd{a.jobsChanged()}
	if msg.Work != nil {
		cmds = append(cmds, msg.Work(run.Context))
	}
	if warn := a.containerProxyWarning(run.Kind); warn != nil {
		cmds = append(cmds, warn)
	}
	return a, tea.Batch(cmds...)
}

// holdsTarget reports whether an unfinished run holds one of the targets of run, in any context. With
// exclusiveOnly, only a run of a kind that takes its targets alone (jobs.Kind.Exclusive) counts.
func (a *App) holdsTarget(run jobs.Run, exclusiveOnly bool) bool {
	snapshot := a.jobs.Snapshot()
	for _, item := range run.Items {
		for _, held := range jobs.HeldOn(snapshot, item.Target) {
			if !exclusiveOnly || held.Kind.Exclusive() {
				return true
			}
		}
	}
	return false
}

// refuseHeldRun answers a run that was asked for on a target an exclusive run holds: nothing is
// registered or started, an MCP call is answered with the refusal, and a key press says it in the
// footer. A run that came with the function that stops its own pipeline (a clone) has it called, so
// nothing is left running with no run to show it.
func (a *App) refuseHeldRun(msg jobs.StartMsg) (tea.Model, tea.Cmd) {
	if msg.Cancel != nil {
		msg.Cancel()
	}
	reason := gitgraph.ReasonOperationRunning.Text
	if msg.Invocation != "" {
		a.settleInvocation(msg.Invocation, 0, errors.New(reason))
		return a, nil
	}
	return a, components.PostFooter(components.LevelWarning, reason)
}

// containerProxyWarning is the footer Warning for a run about to start a scanner
// container while the proxy variables name this machine's loopback, which the
// container cannot reach (DEVDESK-583). Nil when there is nothing to say. It is
// computed in Update from the detection already held, with no I/O (Rule 110),
// and spoken through the footer (Rule 128). Every launch warns again.
func (a *App) containerProxyWarning(kind jobs.Kind) tea.Cmd {
	var ids []scan.ToolID
	switch {
	case kind == jobs.KindScan:
		ids = scan.Required(a.config.Scan.Categories)
	case kind == jobs.KindPull && a.config.Scan.VerifiesImages():
		// A verified pull runs cosign (hypothesis H3 of the plan).
		ids = []scan.ToolID{scan.ToolCosign}
	default:
		return nil
	}
	containerised := scan.RunsInContainer(a.sharedState.Tools, a.config.Scan.Tools, ids)
	text := scan.ContainerProxyWarning(containerForward(), containerised)
	if text == "" {
		return nil
	}
	return components.PostFooter(components.LevelWarning, text)
}

// routeWork applies a progress message to the registry and hands it to the view
// that owns it.
//
// The registry is written **before** the view sees the message, so the view is
// reading a current snapshot when it handles it — which is what lets it ask
// "has my batch finished?" rather than counting alongside.
//
// A message that reports on work nobody registered is still routed: the view
// has its own reasons to see it, and Apply already returned false rather than
// inventing a run for it. A message that is also a jobs.Continuer has its next step run
// here, whatever view is alive, once the registry moved its run (see continueWork).
func (a *App) routeWork(target command.ViewType, msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	advanced := true
	if reporter, ok := msg.(jobs.Reporter); ok {
		advanced = a.jobs.Apply(reporter.Transition())
		if advanced {
			cmds = append(cmds, a.jobsChanged())
		}
	}
	// A sealer says a progressive run has found everything it is going to
	// (D3). It is a second interface because sealing names no target — the
	// message carrying it is a closed channel, and there is nothing for it to
	// be about.
	if sealer, ok := msg.(jobs.Sealer); ok {
		if a.jobs.Seal(sealer.Seal()) {
			cmds = append(cmds, a.jobsChanged())
		}
	}
	cmds = append(cmds, a.continueWork(msg, advanced))
	_, cmd := a.routeToView(target, msg)
	return a, tea.Batch(append(cmds, cmd)...)
}

// continueWork goes on with a jobs.Continuer, whatever view is alive: its next step runs only when the
// registry moved the run. For a run that no longer matches (cancelled from `:jobs` while the message was
// on its way) nothing starts, and a message that can be abandoned gives back what it holds, such as the
// cluster lane.
func (a *App) continueWork(msg tea.Msg, advanced bool) tea.Cmd {
	continuer, ok := msg.(jobs.Continuer)
	if !ok {
		return nil
	}
	if advanced {
		return continuer.Next()
	}
	if abandoner, ok := msg.(jobs.Abandoner); ok {
		abandoner.Abandon()
	}
	return nil
}

// abandonBatches cancels the runs of an action on several containers when the views are
// about to be destroyed (a context switch, a saved configuration, a logout). The batch lives in
// the containers view: with the view gone nothing starts the next target or writes the bilan,
// so a run left in the registry would read queued for the rest of the session and its context
// would never end. Registry.Cancel cuts the context and skips the targets still queued; the
// target in flight reports its own outcome to the registry (the step is routed there, the new
// view drops it). It returns the broadcast of the change, nil when there was nothing to do.
func (a *App) abandonBatches() tea.Cmd {
	changed := false
	for _, run := range jobs.Unfinished(a.jobs.Snapshot()) {
		if run.Kind == jobs.KindLifecycle && run.Origin == command.ViewContainers && a.jobs.Cancel(run.ID) {
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return a.jobsChanged()
}

// handleCancelOpen stops the open run of a kind and tells every view.
//
// The view that asked is updated by the broadcast like any other, so it does
// not have to keep its own idea of "cancelling" in step with the registry's.
func (a *App) handleCancelOpen(msg jobs.CancelOpenMsg) (tea.Model, tea.Cmd) {
	if !a.jobs.CancelOpen(msg.Kind) {
		return a, nil
	}
	return a, a.jobsChanged()
}

// handleCancel stops a run named by identifier, and handleCancelItem one of its
// targets (D7).
//
// The identifier comes from the snapshot the asking view is rendering, which is
// what makes it addressable at all: a launch site could not hold one — it would
// have to before the registry allocated it — but `:jobs` reads it off the row
// the cursor is on.
//
// A refusal is silent here, and it is not a swallowed error: the view asked
// only because its own guard said it could (Rule 130), so a false answer means
// the run settled between the keypress and this handler. There is nothing to
// tell the user that the next broadcast will not say better.
func (a *App) handleCancel(msg jobs.CancelMsg) (tea.Model, tea.Cmd) {
	if !a.jobs.Cancel(msg.ID) {
		return a, nil
	}
	return a, a.jobsChanged()
}

// handleCancelTarget marks the unfinished run of a kind on a target as asked to stop. The view that owns
// the work has ended it already (a git write: esc), so this only makes `:jobs` read stopping.
func (a *App) handleCancelTarget(msg jobs.CancelTargetMsg) (tea.Model, tea.Cmd) {
	id, ok := a.jobs.FindItem(msg.Kind, msg.Target)
	if !ok || !a.jobs.Cancel(id) {
		return a, nil
	}
	return a, a.jobsChanged()
}

func (a *App) handleCancelItem(msg jobs.CancelItemMsg) (tea.Model, tea.Cmd) {
	if !a.jobs.CancelItem(msg.ID, msg.Target) {
		return a, nil
	}
	return a, a.jobsChanged()
}

// handleForgetTarget drops what the registry remembers about a target a view
// removed outside any run, in the current context only, and broadcasts only
// when something went.
func (a *App) handleForgetTarget(msg jobs.ForgetTargetMsg) (tea.Model, tea.Cmd) {
	if !a.jobs.Forget(msg.Target, a.currentContext) {
		return a, nil
	}
	return a, a.jobsChanged()
}

// jobsChanged is what a launch site or a transition calls once it has written
// to the registry: it tells every view, hands the view on screen the current
// frame, and makes sure the animation chain is alive.
//
// The three are separate and none implies another: a run that starts while
// another is already going changes the snapshot without needing a second chain,
// and a run that settles changes the snapshot while the chain must be allowed
// to die.
func (a *App) jobsChanged() tea.Cmd {
	return tea.Batch(a.broadcastJobs(), a.sendFrameTo(a.currentView), a.ensureTick())
}

// broadcastJobs hands the current snapshot to every view the router holds, on
// screen or not.
//
// Every view and not just the active one: a view is updated where it stands so
// that coming back to it shows what happened while it was away, without it
// having to ask. The cost is one Update per held view per frame, and a view's
// Update returns on the first type switch for a message it does not know.
//
// The layout is re-measured once at the end rather than per view, for the same
// reason forwardToActiveView measures at all: a footer that grew a line has to
// be given it (Rule 124). Only the view on screen can change the height, so one
// check covers the loop.
func (a *App) broadcastJobs() tea.Cmd {
	msg := a.changedMsg()
	a.summarizeJobs(msg)

	cmds := make([]tea.Cmd, 0, len(a.views))
	for name, view := range a.views {
		updated, cmd := view.Update(msg)
		a.setView(name, updated)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	if newFooterHeight := a.getFooterHeight(); newFooterHeight != a.lastFooterHeight {
		a.resize(a.width, a.height)
	}
	return tea.Batch(cmds...)
}

// enterView hands a view that is entering the screen the snapshot and the
// current frame. Every path that installs a view without going through
// switchView calls it too, otherwise the view shows stale rows until the next
// change.
func (a *App) enterView(target command.ViewType) tea.Cmd {
	return tea.Batch(a.sendJobsTo(target), a.sendFrameTo(target), a.sendFocusTo(target, false))
}

// sendJobsTo hands the snapshot to one view, which is what a view entering the
// screen needs: it was updated where it stood, but a view built lazily on the
// way in was not there for any of it.
func (a *App) sendJobsTo(target command.ViewType) tea.Cmd {
	view, ok := a.views[target]
	if !ok {
		return nil
	}
	updated, cmd := view.Update(a.changedMsg())
	a.setView(target, updated)
	return cmd
}
