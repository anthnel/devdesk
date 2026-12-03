package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
)

// OC-64a1 (DEVDESK-882), step A6: the router's half of the cancellation of a cluster creation, through the
// real chain (the form of :clusters, the cluster lane, the fake backend and `K` of :jobs). Nothing new is
// needed of the router itself (plan D12): the messages of a creation already go through routeWork, whatever
// view is alive, and a creation is never abandoned by abandonBatches. What these tests prove is that the
// compensation, which runs inside the creation's Cmd, is not lost on the way: not by a context switch, not by
// a view that is off screen, and that what it leaves behind reaches the registry and the `:jobs` list.
//
// The backend reports an interruption (Fake.InterruptLeaves) and holds its creation (the bench's HoldCreate),
// so `K` finds a run that is running.

// cancelBench is a creation bench whose backend reports an interrupted creation.
func newCancelBench(t *testing.T) *creationBench {
	t.Helper()
	b := newCreationBench(t)
	b.fake.InterruptLeaves = true
	return b
}

// runningCreation puts a creation of dev-2 in the backend, held, and returns its run.
func runningCreation(t *testing.T, b *creationBench) jobs.Run {
	t.Helper()
	b.openForm()
	b.create()
	runs := b.provisions()
	if len(runs) != 1 || provisionState(t, runs, "cluster:dev-2") != jobs.ItemRunning {
		t.Fatalf("setup: the registry holds %+v, want one running creation of dev-2", runs)
	}
	return runs[0]
}

func provisionRun(t *testing.T, b *creationBench) jobs.Run {
	t.Helper()
	runs := b.provisions()
	if len(runs) == 0 {
		t.Fatal("no provision in the registry")
	}
	return runs[0]
}

func TestKOnARunningCreationCompensatesThroughTheRouter(t *testing.T) {
	b := newCancelBench(t)
	run := runningCreation(t, b)
	b.p.command("jobs")
	if !strings.Contains(clustersFrame(b.a), "provision") {
		t.Fatalf(":jobs does not list the creation:\n%s", clustersFrame(b.a))
	}

	b.p.key("K")
	b.p.settle()

	if got := b.fake.DeleteCalls(); got != 1 {
		t.Fatalf("Delete was called %d times, want one compensating delete", got)
	}
	var journal []string
	for _, c := range b.fake.Calls() {
		journal = append(journal, string(c.Op)+" "+c.Name)
	}
	if got := strings.Join(journal, ", "); got != "create dev-2, delete dev-2" {
		t.Errorf("the backend saw %q, want the creation, then its compensation on the same name", got)
	}
	if c := b.fake.Calls()[1]; filepath.Base(c.Kubeconfig) != "devdesk-dev-2.yaml" {
		t.Errorf("the compensation was given %q, want the dedicated kubeconfig of dev-2", c.Kubeconfig)
	}
	after := provisionRun(t, b)
	if after.ID != run.ID || after.State() != jobs.RunCancelled || !after.Finished() || after.Leftover() {
		t.Errorf("run %d reads %q (finished %v, leftover %v), want a cancelled run, settled and clean", after.ID, after.State(), after.Finished(), after.Leftover())
	}
	if got := after.Items[0]; got.State != jobs.ItemSkipped || got.Detail != jobs.CancelledDetail {
		t.Errorf("item = %s %q, want skipped with the cancelled detail", got.State, got.Detail)
	}
	if listed, _ := b.fake.List(t.Context()); len(listed) != 2 {
		t.Errorf("the backend lists %d clusters, want the two it had before: the one made by the creation is gone", len(listed))
	}
	// :jobs said what the key did, and says the run is over.
	frame := clustersFrame(b.a)
	if !strings.Contains(frame, "Cancelling — removing anything it made: cluster 'dev-2'") {
		t.Errorf(":jobs does not say what K did:\n%s", frame)
	}
	if !strings.Contains(frame, "cancelled") || strings.Contains(frame, "stopping") {
		t.Errorf(":jobs does not show the run as cancelled:\n%s", frame)
	}

	// The lane came back: the next creation takes it.
	b.p.command("clusters")
	b.p.key("N")
	b.create()
	runs := b.provisions()
	if len(runs) != 2 || runs[1].Items[0].State != jobs.ItemRunning {
		t.Errorf("a second creation is %+v after the cancel, want it running: the lane must be free", runs)
	}
}

// The run is stopping between the key and the end of the compensation; then it is cancelled.
func TestARunThatIsStoppingReadsStoppingUntilTheCompensationEnds(t *testing.T) {
	b := newCancelBench(t)
	b.fake.HoldDelete = make(chan struct{})
	runningCreation(t, b)
	b.p.command("jobs")

	b.p.key("K")

	if got := b.fake.DeleteCalls(); got != 1 {
		t.Fatalf("Delete was called %d times, want the compensation to be under way", got)
	}
	frame := clustersFrame(b.a)
	if !strings.Contains(frame, "stopping") {
		t.Errorf(":jobs does not say the run is stopping while the compensation runs:\n%s", frame)
	}
	if run := provisionRun(t, b); run.Finished() || !run.Cancelled() {
		t.Errorf("the run is finished=%v cancelled=%v while the compensation runs, want unsettled and cancelled", run.Finished(), run.Cancelled())
	}
	b.p.key("K") // pressing again changes nothing
	if got := b.fake.DeleteCalls(); got != 1 {
		t.Errorf("a second K made the backend delete %d times", got)
	}

	b.fake.HoldDelete <- struct{}{}
	b.p.settle()
	if run := provisionRun(t, b); !run.Finished() || run.State() != jobs.RunCancelled {
		t.Errorf("the run reads %q (finished %v) after the compensation, want cancelled and settled", run.State(), run.Finished())
	}
}

// The view of :clusters is off screen while `K` is pressed in :jobs: it still receives the outcome and reads
// the list again, so coming back shows the cluster gone.
func TestTheOutcomeOfACancelReachesTheViewOffScreen(t *testing.T) {
	b := newCancelBench(t)
	runningCreation(t, b)
	b.p.command("jobs")
	before := b.fake.ListCalls()

	b.p.key("K")
	b.p.settle()

	if got := b.fake.ListCalls(); got <= before {
		t.Errorf("the list was read %d times since the cancel, want a read after the compensation: the view off screen got the outcome", got-before)
	}
	b.p.command("clusters")
	// The view's footer says "Cancelled the creation of cluster 'dev-2'" (OC-64a2): that line is not a row.
	var rows []string
	for _, line := range strings.Split(clustersFrame(b.a), "\n") {
		if !strings.Contains(line, "Cancelled the creation of cluster") {
			rows = append(rows, line)
		}
	}
	if line := lineWith(strings.Join(rows, "\n"), "dev-2"); line != "" {
		t.Errorf("the list still shows %q after the compensation", line)
	}
}

// A context switch destroys every view; the compensation runs in a Cmd that holds the lane, so it goes on,
// and its outcome still reaches the registry.
func TestASwitchOfContextDoesNotAbandonACompensation(t *testing.T) {
	b := newCancelBench(t)
	run := runningCreation(t, b)

	b.p.run(b.a.reinitializeViews()) // what a context switch does
	b.p.settle()
	_, cmd := b.a.Update(jobs.CancelMsg{ID: run.ID}) // the cancel arrives after the views were rebuilt
	b.p.run(cmd)
	b.p.settle()
	b.p.settle()

	if got := b.fake.DeleteCalls(); got != 1 {
		t.Errorf("Delete was called %d times after a context switch, want the compensation to run once", got)
	}
	if after := provisionRun(t, b); after.State() != jobs.RunCancelled || !after.Finished() {
		t.Errorf("the run reads %q (finished %v), want cancelled and settled: the outcome must reach the registry", after.State(), after.Finished())
	}
}

// When the compensation fails the run reads cancelled and the target is remembered as a failure whose
// detail says what is left and where to finish it.
func TestAFailedCompensationIsRememberedAsAFailure(t *testing.T) {
	b := newCancelBench(t)
	b.fake.DeleteErr = cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, devTwo(t), "the tool was slow", nil)
	runningCreation(t, b)
	b.p.command("jobs")

	b.p.key("K")
	b.p.settle()

	run := provisionRun(t, b)
	if run.State() != jobs.RunCancelled || !run.Leftover() {
		t.Fatalf("the run reads %q (leftover %v), want cancelled with a leftover", run.State(), run.Leftover())
	}
	var found bool
	for _, f := range b.a.jobs.Failures() {
		if f.Kind == jobs.KindProvision && f.Target == "cluster:dev-2" {
			found = true
			if f.Detail != cluster.MsgCancelLeftover {
				t.Errorf("the failure says %q, want %q", f.Detail, cluster.MsgCancelLeftover)
			}
		}
	}
	if !found {
		t.Errorf("no failure of cluster:dev-2 in the memory: %+v", b.a.jobs.Failures())
	}
	frame := clustersFrame(b.a)
	if !strings.Contains(frame, "cancelled, partial") {
		t.Errorf(":jobs does not say cancelled, partial:\n%s", frame)
	}
	if listed, _ := b.fake.List(t.Context()); len(listed) != 3 {
		t.Errorf("the backend lists %d clusters, want the partial one the failed delete left (3)", len(listed))
	}
	// The compensation does not keep the lane even when it fails.
	b.p.command("clusters")
	b.p.key("N")
	b.create()
	if got := b.fake.CreateCalls(); got != 2 {
		t.Errorf("Create was called %d times, want 2: the lane was kept by a failed compensation", got)
	}
}

// A creation cancelled while it waits for the lane is not compensated: nothing was made.
func TestAQueuedCreationCancelledFromJobsIsNotCompensated(t *testing.T) {
	b := newCancelBench(t)
	runningCreation(t, b)
	b.p.key("N") // dev-3 waits behind dev-2
	b.create()
	runs := b.provisions()
	if len(runs) != 2 {
		t.Fatalf("setup: %d runs, want 2", len(runs))
	}
	_, cmd := b.a.Update(jobs.CancelMsg{ID: runs[1].ID})
	b.p.run(cmd)
	b.p.settle()

	if got := b.fake.DeleteCalls(); got != 0 {
		t.Errorf("Delete was called %d times for a creation that never started", got)
	}
	if got := provisionState(t, b.provisions(), "cluster:dev-3"); got != jobs.ItemSkipped {
		t.Errorf("dev-3 is %q, want skipped", got)
	}
	if got := provisionState(t, b.provisions(), "cluster:dev-2"); got != jobs.ItemRunning {
		t.Errorf("dev-2 is %q, want it left running", got)
	}
}

// mcp.

// The MCP server cannot stop a creation that has started: the decision to delete what it made is the user's,
// taken in :jobs where the effect is said (plan D11).
func TestMCPCannotCancelAStartedClusterCreation(t *testing.T) {
	a := router(t, &bareView{})
	cut, itemCut := 0, 0
	id := a.jobs.Start(jobs.NewRun(jobs.KindProvision, "", "default", "dev", "cluster:dev").WithDisplay("cluster:dev", "cluster 'dev'"))
	a.jobs.AttachRun(id, func() { cut++ })
	a.jobs.Apply(jobs.Transition{Kind: jobs.KindProvision, Target: "cluster:dev", State: jobs.ItemRunning, Cancel: func() { itemCut++ }})

	reply := make(chan error, 1)
	a.handleMCPCancelRequest(mcpCancelRequestMsg{id: id, reply: reply})

	err := <-reply
	want := "job " + itoa(int(id)) + " is a cluster creation that has started: it cannot be stopped from here — stop it from the :jobs view in DevDesk"
	if err == nil || err.Error() != want {
		t.Fatalf("the answer is %v, want the error %q", err, want)
	}
	run := a.jobs.Snapshot()[0]
	if run.Cancelled() || run.Items[0].State != jobs.ItemRunning {
		t.Errorf("the run is cancelled=%v, item %q: the registry must be unchanged by a refused cancel", run.Cancelled(), run.Items[0].State)
	}
	if cut != 0 || itemCut != 0 {
		t.Errorf("a context was cut (%d, %d): a refused cancel must reach nothing", cut, itemCut)
	}
}

// One that still waits for the lane is only a queue: stopping it makes and deletes nothing.
func TestMCPCanCancelAQueuedClusterCreation(t *testing.T) {
	a := router(t, &bareView{})
	cut := 0
	id := a.jobs.Start(jobs.NewRun(jobs.KindProvision, "", "default", "dev", "cluster:dev"))
	a.jobs.AttachRun(id, func() { cut++ })

	reply := make(chan error, 1)
	a.handleMCPCancelRequest(mcpCancelRequestMsg{id: id, reply: reply})

	if err := <-reply; err != nil {
		t.Fatalf("a creation that has not started was refused: %v", err)
	}
	run := a.jobs.Snapshot()[0]
	if !run.Cancelled() || run.Items[0].State != jobs.ItemSkipped || cut != 1 {
		t.Errorf("run cancelled=%v item=%q queue cut %d times, want a cancelled, skipped run and one cut", run.Cancelled(), run.Items[0].State, cut)
	}
}

// A creation that has settled keeps the general refusal: the sentence about starting is for a run in flight.
func TestAFinishedClusterCreationKeepsTheGeneralRefusal(t *testing.T) {
	a := router(t, &bareView{})
	id := a.jobs.Start(jobs.NewRun(jobs.KindProvision, "", "default", "dev", "cluster:dev"))
	a.jobs.Apply(jobs.Transition{Kind: jobs.KindProvision, Target: "cluster:dev", State: jobs.ItemRunning})
	a.jobs.Apply(jobs.Transition{Kind: jobs.KindProvision, Target: "cluster:dev", State: jobs.ItemDone})

	reply := make(chan error, 1)
	a.handleMCPCancelRequest(mcpCancelRequestMsg{id: id, reply: reply})

	err := <-reply
	if err == nil || strings.Contains(err.Error(), "has started") {
		t.Errorf("the answer is %v, want the refusal for a run that has settled", err)
	}
}

// A run of another kind in flight is stopped as before.
func TestMCPStillCancelsARunningScan(t *testing.T) {
	a := router(t, &bareView{})
	id := a.jobs.Start(jobs.NewRun(jobs.KindScan, "", "default", "~/work", "~/work/a"))
	a.jobs.Apply(jobs.Transition{Kind: jobs.KindScan, Target: "~/work/a", State: jobs.ItemRunning, Cancel: func() {}})

	reply := make(chan error, 1)
	a.handleMCPCancelRequest(mcpCancelRequestMsg{id: id, reply: reply})

	if err := <-reply; err != nil {
		t.Errorf("a running scan was refused: %v", err)
	}
}

func devTwo(t *testing.T) cluster.Name {
	t.Helper()
	n, err := cluster.ParseNewName("dev-2")
	if err != nil {
		t.Fatal(err)
	}
	return n
}
