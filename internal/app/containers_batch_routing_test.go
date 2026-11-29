package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/containers"
	"github.com/anthnel/devdesk/internal/ui/jobsview"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-52 (DEVDESK-867), the router's half of an action on several containers.
//
// The batch is a run of the registry (jobs.KindLifecycle) whose targets are processed one Cmd
// at a time by the containers view: each answer is a containers.ContainerBatchStepMsg, a
// jobs.Reporter. Two things must hold wherever the user is, and the code today (a RED STUB: the
// message has no route, so it goes to the view on screen) gives neither:
//
//  1. The step is routed with routeWork(ViewContainers, msg): the registry hears it BEFORE the
//     view does, and the view hears it whether or not it is on screen. A stop takes the engine's
//     whole grace delay (10 s) and the user may well have left: a step lost would leave the run
//     "running" in `:jobs` for the session, the footer on `Stopping 2 of 4` for the life of the
//     view, and the remaining targets never started (DEVDESK-953 is the same defect for `:oci`).
//  2. `K` in `:jobs` goes through the registry: Registry.Cancel runs the Cancel the view gave
//     with its StartMsg (the batch's context), the queued targets are skipped, and the step that
//     comes next reports the rest as not processed; the bilan reaches the view off screen too.
//
// Nothing here presses a key of the containers view: OC-52 adds none. The request message is sent
// to the view directly, and the engine is the test binary answering as docker (fakecli, strict).

var batchApp = []docker.Container{
	{ID: "a1a1a1a1a1a1", Name: "web", State: "running"},
	{ID: "b2b2b2b2b2b2", Name: "api", State: "running"},
	{ID: "c3c3c3c3c3c3", Name: "db", State: "running"},
	{ID: "d4d4d4d4d4d4", Name: "cache", State: "running"},
}

func batchAppIDs() []string {
	var ids []string
	for _, c := range batchApp {
		ids = append(ids, c.ID)
	}
	return ids
}

// batchSetup builds a router whose user is on the dashboard, the containers view loaded behind
// it, and the fake docker with `stop <id>` declared for the given IDs only (any other argv fails
// the test). It returns the router, the dashboard view, the fake and the registered run.
func batchSetup(t *testing.T, stoppable ...string) (*App, *bareView, *fakecli.Fake) {
	t.Helper()
	testutil.FastTimers(t, &components.FooterMsgDuration)
	testutil.FastTimers(t, &animationBlinkInterval)
	previous := engine.Current()
	engine.SetCurrent(engine.ShapeFor(engine.Docker))
	t.Cleanup(func() { engine.SetCurrent(previous) })
	scenario := fakecli.Scenario{{Tool: "docker", Args: []string{"ps"}, Prefix: true}}
	for _, id := range stoppable {
		scenario = append(scenario, fakecli.Exchange{Tool: "docker", Args: []string{"stop", id}})
	}
	fake := fakecli.Install(t, scenario, "docker")

	bare := &bareView{}
	a := routerAt(t, bare, 180, 40)
	a.createView(command.ViewContainers)
	var m tea.Model = a.views[command.ViewContainers]
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: a.width, Height: a.height},
		containers.ContainersListMsg{Containers: batchApp},
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewContainers, m)
	return a, bare, fake
}

// requestBatch sends a stop request to the containers view (a message no key sends yet), hands
// the run it asks for to the router, and returns the commands the router answered with (the
// first target's Cmd is in there: it is the router that calls Work).
func requestBatch(t *testing.T, a *App, cancel func()) (jobs.StartMsg, tea.Cmd) {
	t.Helper()
	var targets []containers.BatchTarget
	for _, c := range batchApp {
		targets = append(targets, containers.BatchTarget{ID: c.ID, Name: c.Name})
	}
	updated, cmd := a.views[command.ViewContainers].Update(containers.BatchActionRequestMsg{Verb: docker.BatchStop, Targets: targets})
	a.setView(command.ViewContainers, updated)
	start, ok := firstMsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatal("the containers view asked the router for no run")
	}
	if cancel != nil {
		original := start.Cancel
		start.Cancel = func() { cancel(); original() }
	}
	_, routed := a.Update(start)
	return start, routed
}

// driveBatch delivers each step the commands produce to the router, until there is none.
func driveBatch(t *testing.T, a *App, cmd tea.Cmd) {
	t.Helper()
	for i := 0; i < 20; i++ {
		step, ok := firstMsgOf[containers.ContainerBatchStepMsg](cmd)
		if !ok {
			return
		}
		_, cmd = a.Update(step)
	}
	t.Fatal("the batch never ended")
}

func stopCalls(fake *fakecli.Fake) [][]string {
	var out [][]string
	for _, inv := range fake.Invocations() {
		if len(inv.Args) > 0 && inv.Args[0] == "stop" {
			out = append(out, inv.Args)
		}
	}
	return out
}

// The user left the containers view while the batch ran: the run is in the registry, each step
// writes it (the registry before the view), the view hears every step so the next target is
// started and the footer moves, and the screen on display never receives one. The bilan is there
// when the user comes back.
func TestABatchRunsToTheEndWhileTheUserIsElsewhere(t *testing.T) {
	ids := batchAppIDs()
	a, bare, fake := batchSetup(t, ids...)
	_, cmd := requestBatch(t, a, nil)

	snap := a.jobs.Snapshot()
	if len(snap) != 1 || snap[0].Kind != jobs.KindLifecycle || snap[0].Origin != command.ViewContainers || len(snap[0].Items) != 4 {
		t.Fatalf("registry = %+v, want one lifecycle run from the containers view with 4 items", snap)
	}

	first, ok := firstMsgOf[containers.ContainerBatchStepMsg](cmd)
	if !ok {
		t.Fatal("registering the run started no target: the router must call Work and return its Cmd")
	}
	_, cmd = a.Update(first)

	if got := a.jobs.Snapshot()[0].Items[0].State; got != jobs.ItemDone {
		t.Errorf("first item = %q in the registry, want done: the step must reach the registry", got)
	}
	if got := containersFooter(a); !strings.Contains(got, "Stopping 2 of 4") {
		t.Errorf("containers footer = %q, want it on `Stopping 2 of 4`: the view never heard the step", got)
	}

	driveBatch(t, a, cmd)

	if got := containersFooter(a); !strings.Contains(got, "Stopped 4 of 4") {
		t.Errorf("containers footer = %q, want the bilan `Stopped 4 of 4` waiting for the user", got)
	}
	if run := a.jobs.Snapshot()[0]; run.State() != jobs.RunDone {
		t.Errorf("registry run = %q, want done", run.State())
	}
	if got := stopCalls(fake); len(got) != 4 {
		t.Errorf("stops = %q, want one per target", got)
	}
	for _, msg := range bare.received {
		if _, ok := msg.(containers.ContainerBatchStepMsg); ok {
			t.Errorf("the screen on display received %T, an answer that is not its own", msg)
		}
	}
	if a.currentView != command.ViewDashboard {
		t.Errorf("current view = %s: delivering the answers changed which view is on screen", a.currentView)
	}
}

// `K` in `:jobs` stops the batch: the context of the run is cancelled (once), the registry reads
// cancelled, and the target whose Cmd runs next builds no argv; the view, off screen, ends on a
// bilan that says the rest was not processed.
func TestKInJobsCancelsTheBatchAndTheRestIsNotProcessed(t *testing.T) {
	a, _, fake := batchSetup(t) // no `stop` declared: any argv fails the test
	cancelled := 0
	_, cmd := requestBatch(t, a, func() { cancelled++ })

	testutil.Msgs(a.switchView(command.ViewJobs))
	a.resize(a.width, a.height)
	view, isJobs := a.views[command.ViewJobs].(jobsview.Model)
	if !isJobs {
		t.Fatalf("the jobs view is a %T", a.views[command.ViewJobs])
	}
	if sc := view.GetShortcuts(); !testutil.ShortcutEnabled(sc, "K") {
		t.Fatal("K is greyed for a batch with targets still waiting")
	}

	_, keyCmd := a.Update(testutil.Key("K"))
	var posted bool
	for _, msg := range testutil.Msgs(keyCmd) {
		if cancel, is := msg.(jobs.CancelMsg); is {
			posted = true
			a.Update(cancel)
		}
	}
	if !posted {
		t.Fatal("K posted no jobs.CancelMsg for the batch")
	}

	if cancelled != 1 {
		t.Errorf("the batch's context was cancelled %d times, want once", cancelled)
	}
	if run := a.jobs.Snapshot()[0]; run.State() != jobs.RunCancelled {
		t.Errorf("registry run = %q, want cancelled", run.State())
	}

	// The Cmd of the first target, built before the cancellation, runs now: the context is dead,
	// so it asks the engine nothing and says the target was not processed.
	step, found := firstMsgOf[containers.ContainerBatchStepMsg](cmd)
	if !found {
		t.Fatal("the router returned no Cmd for the first target")
	}
	if step.Result.Status != docker.RemovalNotProcessed {
		t.Errorf("first target = %+v, want not processed", step.Result)
	}
	a.Update(step)

	if got := stopCalls(fake); len(got) != 0 {
		t.Errorf("stops after the cancellation = %q, want none", got)
	}
	got := containersFooter(a)
	if !strings.Contains(got, "cancelled") || !strings.Contains(got, "4 not processed") {
		t.Errorf("containers footer = %q, want the bilan to say `cancelled` and `4 not processed`", got)
	}
	if a.currentView != command.ViewJobs {
		t.Errorf("current view = %s, want :jobs, where the user is", a.currentView)
	}
}

// The routing alone, with no dependence on how the view builds its run: a step addressed to the
// containers view reaches the registry (written before the view hears it) and the containers
// view, and not the screen the user is on. Today it goes to the screen on display (the default
// branch of Update), which is the defect DEVDESK-953 names for `:oci`.
func TestABatchStepIsRoutedToTheRegistryAndNotToTheScreen(t *testing.T) {
	bare := &bareView{}
	a := routerAt(t, bare, 180, 40)
	a.createView(command.ViewContainers)
	id := "a1a1a1a1a1a1"
	run := jobs.NewRun(jobs.KindLifecycle, command.ViewContainers, "", "Stopping 2 containers", id, "b2b2b2b2b2b2")
	a.Update(jobs.StartMsg{Run: run})
	if len(a.jobs.Snapshot()) != 1 {
		t.Fatalf("setup: registry = %+v, want the run", a.jobs.Snapshot())
	}

	a.Update(containers.ContainerBatchStepMsg{
		Batch: 1, Index: 0,
		Result: docker.RemovalResult{Target: id, Status: docker.RemovalRemoved},
	})

	if got := a.jobs.Snapshot()[0].Items[0].State; got != jobs.ItemDone {
		t.Errorf("registry item = %q, want done: the step is a jobs.Reporter and must reach the registry", got)
	}
	for _, msg := range bare.received {
		if _, ok := msg.(containers.ContainerBatchStepMsg); ok {
			t.Errorf("the screen on display received %T, an answer addressed to the containers view", msg)
		}
	}
	if a.currentView != command.ViewDashboard {
		t.Errorf("current view = %s: routing the step changed which view is on screen", a.currentView)
	}
}
