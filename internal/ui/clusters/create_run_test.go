package clusters

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-63a1 (DEVDESK-880), step 6: the chain of a cluster creation, from the registration the view
// hands the router to the outcome message. Plan 63a J2 to J7. The chain is:
//
//	startCreation (Update: registers a QUEUED run, starts nothing)
//	  -> jobs.StartMsg{Work, Cancel}           the router admits the run and calls Work
//	  -> waitForLaneCmd: operations.Acquire(queue context)
//	  -> ClusterCreateStartedMsg               Reporter: running; Continuer: Next runs the creation
//	  -> runCreationCmd: defer release(); home; dedicated path; Create under createContext()
//	  -> ClusterCreatedMsg                     Reporter: done, failed or skipped
//
// The lane is released in the goroutine that ran Create, whatever happens, and never taken when the
// wait ended first. These tests build the value the form will build (confirmedFor); the form is 63a2.

// ── Registering ──────────────────────────────────────────────────────────────

func TestStartCreationRegistersAQueuedProvision(t *testing.T) {
	useLane(t)
	fake := fakeBackend()
	m := newModel(t)

	_, start := startOf(t, m, confirmedFor(t, fake, "dev", profileFor("dev")))

	run := start.Run
	if run.Kind != jobs.KindProvision || run.Origin != command.ViewClusters || run.Label != "dev" {
		t.Errorf("run = %s from %s labelled %q, want provision from the clusters view labelled dev", run.Kind, run.Origin, run.Label)
	}
	if len(run.Items) != 1 {
		t.Fatalf("the run holds %d items, want 1", len(run.Items))
	}
	item := run.Items[0]
	if item.Target != "cluster:dev" || item.Display != "cluster 'dev'" || item.State != jobs.ItemQueued {
		t.Errorf("item = %q (%q) %s, want cluster:dev (cluster 'dev') queued: nothing is running until the lane is held", item.Target, item.Display, item.State)
	}
	if start.Cancel == nil {
		t.Error("the registration has no Cancel: a creation still waiting for the lane could not be cancelled from :jobs")
	}
	if start.Work == nil {
		t.Error("the registration has no Work")
	}
	if start.Invocation != "" {
		t.Errorf("Invocation = %q: no MCP call creates a cluster", start.Invocation)
	}
	// Rule 110: Update and the Cmd that registers do nothing to the machine.
	if got := fake.CreateCalls(); got != 0 {
		t.Errorf("Create was called %d times by startCreation, want 0: nothing runs in Update", got)
	}
	if !laneIsFree(t) {
		t.Error("the lane is taken by startCreation: it is taken when the work runs, in a Cmd")
	}
}

// The queue context is created in Update and ends with Cancel: the Work of the registration sees it.
func TestTheCancelOfTheRegistrationEndsTheWaitForTheLane(t *testing.T) {
	useLane(t)
	fake := fakeBackend()
	_, start := startOf(t, newModel(t), confirmedFor(t, fake, "dev", profileFor("dev")))
	start.Cancel()

	msg := testutil.Msg(start.Work("ctx"))
	created, ok := msg.(ClusterCreatedMsg)
	if !ok {
		t.Fatalf("the work answered %T after Cancel, want ClusterCreatedMsg (nothing started)", msg)
	}
	if !errors.Is(created.Err, context.Canceled) {
		t.Errorf("Err = %v, want context.Canceled", created.Err)
	}
	if fake.CreateCalls() != 0 {
		t.Error("Create was called for a creation that was cancelled before it started")
	}
	if !laneIsFree(t) {
		t.Error("the lane was taken by a creation that was cancelled")
	}
}

func TestTheWorkReportsRunningOnceTheLaneIsHeld(t *testing.T) {
	useLane(t)
	isolateHome(t)
	fake := fakeBackend()
	_, start := startOf(t, newModel(t), confirmedFor(t, fake, "dev", profileFor("dev")))

	started := startedBy(t, start)

	tr := started.Transition()
	if tr.Kind != jobs.KindProvision || tr.Target != "cluster:dev" || tr.State != jobs.ItemRunning {
		t.Errorf("Transition = %s %q %s, want provision cluster:dev running", tr.Kind, tr.Target, tr.State)
	}
	if tr.Cancel == nil {
		t.Error("the running transition carries no Cancel: a started creation could not be stopped from :jobs (OC-64, D2)")
	}
	if tr.Discover {
		t.Error("the running transition says Discover: the item was registered with the run")
	}
	if started.Next() == nil {
		t.Error("Next() = nil: the creation would never go out")
	}
	if !laneIsHeld(t) {
		t.Error("the lane is free between the start message and the creation: another operation could slip in")
	}
	if fake.CreateCalls() != 0 {
		t.Error("Create was called by the wait: it is the next step's")
	}

	created := createdBy(t, started)
	if created.Err != nil {
		t.Fatalf("Create = %v", created.Err)
	}
	if !laneIsFree(t) {
		t.Error("the lane is still held after the creation")
	}
}

// ── The creation itself ──────────────────────────────────────────────────────

func TestNextCreatesWithTheDedicatedPathAndTheDefaultWait(t *testing.T) {
	useLane(t)
	home := isolateHome(t)
	fake := fakeBackend()
	profile := profileFor("dev")
	_, start := startOf(t, modelAtHome(t), confirmedFor(t, fake, "dev", profile))

	created := createdBy(t, startedBy(t, start))

	if created.Err != nil || created.Name != mustParse("dev") {
		t.Fatalf("outcome = %+v, want dev with no error", created)
	}
	if tr := created.Transition(); tr.State != jobs.ItemDone || tr.Target != "cluster:dev" || tr.Kind != jobs.KindProvision {
		t.Errorf("Transition = %+v, want provision cluster:dev done", tr)
	}
	reqs := fake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("Create saw %d requests, want 1", len(reqs))
	}
	req := reqs[0]
	if req.Name != mustParse("dev") {
		t.Errorf("Name = %q, want dev", req.Name)
	}
	if want := filepath.Join(home, ".kube", "devdesk-dev.yaml"); req.Kubeconfig != want {
		t.Errorf("Kubeconfig = %q, want the dedicated path %q", req.Kubeconfig, want)
	}
	if req.Wait != cluster.DefaultWait {
		t.Errorf("Wait = %v, want the default %v", req.Wait, cluster.DefaultWait)
	}
	if !reflect.DeepEqual(req.Profile, profile) {
		t.Errorf("Profile = %+v, want the frozen profile %+v", req.Profile, profile)
	}
	if !laneIsFree(t) {
		t.Error("the lane is not free after a successful creation")
	}
}

// The path comes from the home directory at the time Create runs, through the seam: a view that
// kept it from the list would be reading what a backend reported, which is never an authority.
func TestTheDedicatedPathIsComputedFromTheHomeSeam(t *testing.T) {
	useLane(t)
	home := t.TempDir()
	calls := useHome(t, home, nil)
	fake := fakeBackend()
	_, start := startOf(t, newModel(t), confirmedFor(t, fake, "dev-2", profileFor("dev-2")))

	createdBy(t, startedBy(t, start))

	if *calls != 1 {
		t.Errorf("the home directory was asked %d times, want once", *calls)
	}
	if got, want := fake.Requests()[0].Kubeconfig, filepath.Join(home, ".kube", "devdesk-dev-2.yaml"); got != want {
		t.Errorf("Kubeconfig = %q, want %q", got, want)
	}
}

// The lane comes back whatever the outcome (plan J4, risk: a lane held for ever blocks every later
// creation and deletion of the session).
func TestTheLaneIsReleasedWhateverTheOutcome(t *testing.T) {
	type outcome struct {
		name      string
		setup     func(t *testing.T, fake *clustertest.Fake)
		wantCalls int
		check     func(t *testing.T, created ClusterCreatedMsg)
	}
	portTaken := cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, mustParse("dev"), "port is already allocated", nil)
	for _, tc := range []outcome{
		{
			name:      "the creation succeeds",
			setup:     func(*testing.T, *clustertest.Fake) {},
			wantCalls: 1,
			check: func(t *testing.T, c ClusterCreatedMsg) {
				if c.Err != nil {
					t.Errorf("Err = %v", c.Err)
				}
			},
		},
		{
			name:      "the tool refuses",
			setup:     func(_ *testing.T, f *clustertest.Fake) { f.CreateErr = portTaken },
			wantCalls: 1,
			check: func(t *testing.T, c ClusterCreatedMsg) {
				if !errors.Is(c.Err, cluster.ErrPortTaken) {
					t.Errorf("Err = %v, want the class of the backend", c.Err)
				}
			},
		},
		{
			name: "the home directory cannot be found",
			setup: func(t *testing.T, _ *clustertest.Fake) {
				useHome(t, "", errors.New("$HOME is not defined"))
			},
			wantCalls: 0,
			check: func(t *testing.T, c ClusterCreatedMsg) {
				if cluster.ClassOf(c.Err) != cluster.ClassUnknown || c.Err == nil {
					t.Fatalf("Err = %v, want a failure of class unknown", c.Err)
				}
				if got := cluster.LogText(c.Err); !strings.Contains(got, "the home directory cannot be found") {
					t.Errorf("LogText = %q, want the cause named for the log", got)
				}
				if got := cluster.UserMessage(c.Err); got != cluster.MsgFailed {
					t.Errorf("UserMessage = %q, want the fixed %q", got, cluster.MsgFailed)
				}
			},
		},
		{
			name: "the creation context already expired",
			setup: func(t *testing.T, _ *clustertest.Fake) {
				useCreateContext(t, func(parent context.Context) (context.Context, context.CancelFunc) {
					return context.WithDeadline(parent, time.Now().Add(-time.Second))
				})
			},
			wantCalls: 1,
			check: func(t *testing.T, c ClusterCreatedMsg) {
				if cluster.ClassOf(c.Err) != cluster.ClassTimeout {
					t.Errorf("Err = %v, want a timeout", c.Err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			isolateHome(t)
			fake := fakeBackend()
			tc.setup(t, fake)
			_, start := startOf(t, newModel(t), confirmedFor(t, fake, "dev", profileFor("dev")))

			created := createdBy(t, startedBy(t, start))

			tc.check(t, created)
			if got := fake.CreateCalls(); got != tc.wantCalls {
				t.Errorf("Create was called %d times, want %d", got, tc.wantCalls)
			}
			if !laneIsFree(t) {
				t.Error("the lane is still held: every later creation would wait for ever")
			}
		})
	}
}

// panicker is a backend whose Create panics.
type panicker struct{ *clustertest.Fake }

func (panicker) Create(context.Context, cluster.Request, func(cluster.Step)) error { panic("boom") }

// A panic in Create does not keep the lane: it is released by a defer, in the goroutine that ran Create.
func TestTheLaneIsReleasedWhenCreatePanics(t *testing.T) {
	useLane(t)
	isolateHome(t)
	b := panicker{fakeBackend()}
	_, start := startOf(t, newModel(t), confirmedFor(t, b, "dev", profileFor("dev")))
	started := startedBy(t, start)

	func() {
		defer func() { _ = recover() }() // whether the chain converts it to an error or lets it go
		testutil.Msg(started.Next())
	}()

	if !laneIsFree(t) {
		t.Error("a panic in Create left the lane held")
	}
}

// ── The lane in order ────────────────────────────────────────────────────────

func TestASecondCreationWaitsForTheFirst(t *testing.T) {
	useLane(t)
	isolateHome(t)
	fake := fakeBackend()
	fake.HoldCreate = make(chan struct{})
	m := newModel(t)

	_, startA := startOf(t, m, confirmedFor(t, fake, "dev", profileFor("dev")))
	startedA := startedBy(t, startA)
	doneA := make(chan any, 1)
	go func() { doneA <- testutil.Msg(startedA.Next()) }()
	select {
	case <-fake.CreateStarted(): // A is inside Create, held by the barrier
	case <-time.After(2 * time.Second):
		t.Fatal("the first creation never reached Create")
	}

	_, startB := startOf(t, m, confirmedFor(t, fake, "dev-2", profileFor("dev-2")))
	startedB := make(chan any, 1)
	go func() { startedB <- testutil.Msg(startB.Work("ctx")) }()
	select {
	case got := <-startedB:
		t.Fatalf("the second creation went out (%T) while the first holds the lane", got)
	case <-time.After(100 * time.Millisecond):
	}
	if got := fake.CreateCalls(); got != 1 {
		t.Fatalf("Create was called %d times while the first runs, want 1", got)
	}

	fake.HoldCreate <- struct{}{} // release A
	select {
	case got := <-doneA:
		if created, ok := got.(ClusterCreatedMsg); !ok || created.Err != nil || created.Name != mustParse("dev") {
			t.Fatalf("the first creation answered %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the first creation never ended")
	}
	var started ClusterCreateStartedMsg
	select {
	case got := <-startedB:
		var ok bool
		if started, ok = got.(ClusterCreateStartedMsg); !ok {
			t.Fatalf("the second creation answered %T, want ClusterCreateStartedMsg", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the second creation never got the lane after the first ended")
	}
	if got := fake.CreateCalls(); got != 1 {
		t.Errorf("Create was called %d times before the second ran its step, want 1", got)
	}

	doneB := make(chan any, 1)
	go func() { doneB <- testutil.Msg(started.Next()) }()
	<-fake.CreateStarted()
	fake.HoldCreate <- struct{}{}
	select {
	case <-doneB:
	case <-time.After(2 * time.Second):
		t.Fatal("the second creation never ended")
	}
	var names []string
	for _, call := range fake.Calls() {
		names = append(names, call.Name)
	}
	if !reflect.DeepEqual(names, []string{"dev", "dev-2"}) {
		t.Errorf("creations in order = %v, want [dev dev-2]", names)
	}
}

// A creation that waits for the lane is cancelled from :jobs without anything being started (plan J3,
// OC-64 criterion 2 for free).
func TestCancellingAQueuedCreationStartsNothing(t *testing.T) {
	useLane(t)
	isolateHome(t)
	fake := fakeBackend()
	fake.HoldCreate = make(chan struct{})
	m := newModel(t)

	_, startA := startOf(t, m, confirmedFor(t, fake, "dev", profileFor("dev")))
	startedA := startedBy(t, startA)
	doneA := make(chan any, 1)
	go func() { doneA <- testutil.Msg(startedA.Next()) }()
	<-fake.CreateStarted()

	_, startB := startOf(t, m, confirmedFor(t, fake, "dev-2", profileFor("dev-2")))
	answerB := make(chan any, 1)
	go func() { answerB <- testutil.Msg(startB.Work("ctx")) }()
	time.Sleep(20 * time.Millisecond) // lets B queue; the outcome is the same if it has not yet
	startB.Cancel()

	var created ClusterCreatedMsg
	select {
	case got := <-answerB:
		var ok bool
		if created, ok = got.(ClusterCreatedMsg); !ok {
			t.Fatalf("the cancelled creation answered %T, want ClusterCreatedMsg", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a cancelled creation is still waiting for the lane")
	}
	if !errors.Is(created.Err, context.Canceled) {
		t.Errorf("Err = %v, want context.Canceled", created.Err)
	}
	if tr := created.Transition(); tr.State != jobs.ItemSkipped || tr.Detail != jobs.CancelledDetail || tr.Target != "cluster:dev-2" {
		t.Errorf("Transition = %+v, want cluster:dev-2 skipped with the cancelled detail", tr)
	}

	fake.HoldCreate <- struct{}{} // A ends
	<-doneA
	if got := fake.CreateCalls(); got != 1 {
		t.Errorf("Create was called %d times, want 1: the cancelled creation must never run", got)
	}
	if !laneIsFree(t) {
		t.Error("the lane was taken by the cancelled creation after the first one ended")
	}
}

// ── What the outcome says to the registry ────────────────────────────────────

func TestTheOutcomeOfACreationIsAReporter(t *testing.T) {
	dev := mustParse("dev")
	for _, tc := range []struct {
		name       string
		err        error
		wantState  jobs.ItemState
		wantDetail string
	}{
		{"success", nil, jobs.ItemDone, ""},
		{"cancelled", context.Canceled, jobs.ItemSkipped, jobs.CancelledDetail},
		{"cancelled and wrapped", fmt.Errorf("waiting: %w", context.Canceled), jobs.ItemSkipped, jobs.CancelledDetail},
		{"port taken", cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, dev, "", nil), jobs.ItemFailed, cluster.MsgPortTaken},
		{"name taken", cluster.NewError(cluster.ClassNameTaken, cluster.OpCreate, dev, "", nil), jobs.ItemFailed, cluster.NameTakenMessage(dev)},
		{"timeout", cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, dev, "", nil), jobs.ItemFailed, cluster.MsgTimeout},
		{"a bare deadline", context.DeadlineExceeded, jobs.ItemFailed, cluster.MsgTimeout},
		{"an error of no class never leaks its text", errors.New("marker-xyz at /home/me/.kube"), jobs.ItemFailed, cluster.MsgFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := ClusterCreatedMsg{Name: dev, Err: tc.err}.Transition()
			if tr.Kind != jobs.KindProvision || tr.Target != "cluster:dev" {
				t.Errorf("Transition addresses %s %q, want provision cluster:dev", tr.Kind, tr.Target)
			}
			if tr.State != tc.wantState || tr.Detail != tc.wantDetail {
				t.Errorf("Transition = %s %q, want %s %q", tr.State, tr.Detail, tc.wantState, tc.wantDetail)
			}
			if tr.Cancel != nil || tr.Discover {
				t.Errorf("Transition = %+v: an outcome carries neither a Cancel nor a Discover", tr)
			}
		})
	}
}

// Both messages the router routes are Reporters, and only the first is a Continuer.
func TestTheCreationMessagesImplementTheRouterInterfaces(t *testing.T) {
	var _ jobs.Reporter = ClusterCreateStartedMsg{}
	var _ jobs.Continuer = ClusterCreateStartedMsg{}
	var _ jobs.Reporter = ClusterCreatedMsg{}
	var msg any = ClusterCreatedMsg{}
	if _, ok := msg.(jobs.Continuer); ok {
		t.Error("ClusterCreatedMsg is a Continuer: nothing follows an outcome")
	}
}

// The Transition of a started creation reads the name it was frozen with, not a zero value.
func TestTheStartedMessageCarriesTheFrozenName(t *testing.T) {
	useLane(t)
	isolateHome(t)
	_, start := startOf(t, newModel(t), confirmedFor(t, fakeBackend(), "ci", profileFor("ci")))
	started := startedBy(t, start)
	if got := started.Transition().Target; got != "cluster:ci" {
		t.Errorf("Target = %q, want cluster:ci", got)
	}
	createdBy(t, started)
}

// A creation of a profile the backend refuses is reported, never swallowed, and still frees the lane.
func TestARequestTheBackendRefusesIsReported(t *testing.T) {
	useLane(t)
	isolateHome(t)
	fake := fakeBackend()
	bad := profileFor("dev")
	bad.Nodes = []cluster.NodeSpec{{Role: cluster.RoleWorker}} // no control plane: Request.Validate refuses
	_, start := startOf(t, newModel(t), confirmedFor(t, fake, "dev", bad))

	created := createdBy(t, startedBy(t, start))

	if created.Err == nil {
		t.Fatal("a profile with no control plane was created")
	}
	if tr := created.Transition(); tr.State != jobs.ItemFailed || tr.Detail != cluster.ReasonProfileNoControlPlane {
		t.Errorf("Transition = %s %q, want failed with the fixed reason", tr.State, tr.Detail)
	}
	if !laneIsFree(t) {
		t.Error("the lane is held after a refused request")
	}
}
