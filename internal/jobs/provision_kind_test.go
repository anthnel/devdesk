package jobs

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
)

// OC-63a1 (DEVDESK-880), step 2: a cluster creation is a run of its own kind, KindProvision, so that
// `:jobs` lists it ("provision"), shows it queued while another cluster operation holds the lane,
// and `K` there stops it as long as it has not started. Plan 63a J1, J3, J6, J7.
//
// Needs, to compile and go green (internal/jobs):
//
//	jobs.go     const KindProvision Kind = "provision"  (before stop and start in Kinds(); Verb "Creating"; Cancellable;
//	            the D7 table gains the line `provision  no  until OC-64: ...`)
//	            Item.RunningSince time.Time
//	registry.go advance and Start stamp RunningSince the first time an item is running
//	message.go  type Continuer interface{ Next() tea.Cmd }
//
// The irreversible part: the value "provision" is read by the MCP server (field kind).

func TestTheProvisionKindIsDeclaredLikeEveryOther(t *testing.T) {
	kinds := Kinds()
	if !slices.Contains(kinds, KindProvision) {
		t.Fatalf("Kinds() = %v does not hold KindProvision", kinds)
	}
	// Kinds are appended, never inserted: the order is read by the footer. Provision was the last of the
	// kinds until the stop and the start of a cluster were added after it (OC-70), then the git write (GG-11).
	i := slices.Index(kinds, KindProvision)
	if want := []Kind{KindProvision, KindStop, KindStart, KindGitWrite}; !slices.Equal(kinds[i:], want) {
		t.Errorf("the kinds from provision on are %v, want %v: stop, start and the git write come after provision", kinds[i:], want)
	}
	if string(KindProvision) != "provision" {
		t.Errorf("KindProvision = %q, want %q (the MCP field kind and the footer sentences are built from it)", KindProvision, "provision")
	}
	if got := KindProvision.Verb(); got != "Creating" {
		t.Errorf("KindProvision.Verb() = %q, want Creating (the default is a kind added without answering)", got)
	}
	if !KindProvision.Remembered() {
		t.Error("a failed creation is not remembered: its row would not say it failed")
	}
	if !KindProvision.Cancellable() {
		t.Error("KindProvision.Cancellable() = false: a creation that has started is cut by its context, then compensated (OC-64, D1)")
	}
}

// The D7 comment of Cancellable is the table the review reads: the new kind must be in it, with its
// reason, as every other kind is.
func TestTheCancellationTableDocumentsProvision(t *testing.T) {
	src := readSource(t, "jobs.go")
	if !containsLine(src, "provision") {
		t.Error("the D7 table of Kind.Cancellable (jobs.go) has no line for provision")
	}
	// OC-64 (D1): the line says yes, and says what the cut is followed by.
	var line string
	for _, l := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "//"))
		if strings.HasPrefix(trimmed, "provision ") && strings.Contains(trimmed, "OC-64") {
			line = trimmed
		}
	}
	if !strings.HasPrefix(line, "provision  yes") {
		t.Errorf("the D7 line of provision reads %q, want it to start with %q (a creation is cut since OC-64)", line, "provision  yes")
	}
	if !strings.Contains(line, "compensating delete") {
		t.Errorf("the D7 line of provision reads %q, want it to say the cut is followed by a compensating delete", line)
	}
}

// J3 and OC-64 (D1): a creation is stoppable queued or running: the queue stops, and a running one
// is cut by its context, then compensated. The item-level key is offered too, since the kind
// answers yes; a settled item is never stoppable.
func TestAProvisionCanBeStoppedQueuedOrRunning(t *testing.T) {
	run := NewRun(KindProvision, command.ViewClusters, "ctx", "dev", "cluster:dev").WithDisplay("cluster:dev", "cluster 'dev'")

	if !run.Stoppable() {
		t.Error("a queued provision is not Stoppable: a creation waiting for the lane could not be cancelled")
	}
	if !run.ItemStoppable(run.Items[0]) {
		t.Error("ItemStoppable is false for a queued provision: the kind is cancellable since OC-64")
	}

	r := at(noon)
	id := r.Start(run)
	r.Advance(id, "cluster:dev", ItemRunning, "")
	started := r.Snapshot()[0]
	if !started.Stoppable() {
		t.Error("a running provision is not Stoppable: `K` could not stop a creation that is running (OC-64)")
	}
	if !started.ItemStoppable(started.Items[0]) {
		t.Error("a running provision item is not ItemStoppable")
	}

	r.Advance(id, "cluster:dev", ItemDone, "")
	done := r.Snapshot()[0]
	if done.Stoppable() || done.ItemStoppable(done.Items[0]) {
		t.Error("a settled provision is Stoppable: there is nothing left to stop")
	}
}

// J3 end to end on the registry: cancelling a queued provision skips it with the cancelled detail
// and calls the queue's cancel (the context the work waits on), so the Cmd that waits for the lane
// returns without taking it.
func TestCancellingAQueuedProvisionSkipsItAndCutsItsQueueContext(t *testing.T) {
	r := at(noon)
	id := r.Start(NewRun(KindProvision, command.ViewClusters, "ctx", "dev", "cluster:dev"))
	cut := 0
	r.AttachRun(id, func() { cut++ })

	if !r.Cancel(id) {
		t.Fatal("Cancel refused a queued provision")
	}
	if cut != 1 {
		t.Errorf("the queue context was cancelled %d times, want once", cut)
	}
	run := r.Snapshot()[0]
	if got := run.Items[0]; got.State != ItemSkipped || got.Detail != CancelledDetail {
		t.Errorf("item = %q %q, want skipped %q", got.State, got.Detail, CancelledDetail)
	}
	if run.State() != RunCancelled {
		t.Errorf("run state = %q, want cancelled", run.State())
	}
}

// OC-64 (D2): the running item of a creation carries the cancel of the queue's context (the one
// Create derives from), so cancelling the run cuts it, once, and leaves the item running: it
// reports its own outcome, after the compensation.
func TestCancellingARunningProvisionCutsItsContext(t *testing.T) {
	r := at(noon)
	id := r.Start(NewRun(KindProvision, command.ViewClusters, "ctx", "dev", "cluster:dev"))
	queueCut, itemCut := 0, 0
	r.AttachRun(id, func() { queueCut++ })
	r.Apply(Transition{Kind: KindProvision, Target: "cluster:dev", State: ItemRunning, Cancel: func() { itemCut++ }})

	if !r.Cancel(id) {
		t.Fatal("Cancel refused a running provision")
	}
	if queueCut != 1 || itemCut != 1 {
		t.Errorf("queue cancelled %d times and item %d times, want once each", queueCut, itemCut)
	}
	run := r.Snapshot()[0]
	if run.Items[0].State != ItemRunning {
		t.Errorf("a running provision item is %q after Cancel, want running: it reports its own outcome", run.Items[0].State)
	}
	if !run.Cancelled() || run.Finished() {
		t.Errorf("Cancelled = %v, Finished = %v, want a cancelled run that is not settled yet", run.Cancelled(), run.Finished())
	}

	// The compensation succeeded: the item is skipped, the run reads cancelled with no leftover.
	r.Advance(id, "cluster:dev", ItemSkipped, CancelledDetail)
	done := r.Snapshot()[0]
	if done.State() != RunCancelled || done.Leftover() {
		t.Errorf("State = %q, Leftover = %v after a clean compensation, want cancelled and no leftover", done.State(), done.Leftover())
	}
}

// J6: RunningSince is stamped by the registry's clock the FIRST time an item is running, so the
// elapsed time of the footer does not count the wait for the lane.
func TestRunningSinceIsStampedOnceByTheRegistryClock(t *testing.T) {
	t0, t1, t2, t3 := noon, noon.Add(40*time.Second), noon.Add(100*time.Second), noon.Add(200*time.Second)
	now := t0
	r := New()
	r.SetClock(func() time.Time { return now })

	id := r.Start(NewRun(KindProvision, command.ViewClusters, "ctx", "dev", "cluster:dev"))
	if got := r.Snapshot()[0].Items[0].RunningSince; !got.IsZero() {
		t.Fatalf("RunningSince = %v while queued, want zero", got)
	}

	now = t1
	r.Advance(id, "cluster:dev", ItemRunning, "")
	if got := r.Snapshot()[0].Items[0].RunningSince; !got.Equal(t1) {
		t.Errorf("RunningSince = %v after the item started at %v", got, t1)
	}

	now = t2
	r.Advance(id, "cluster:dev", ItemRunning, "a step") // a second running report must not restart the clock
	if got := r.Snapshot()[0].Items[0].RunningSince; !got.Equal(t1) {
		t.Errorf("RunningSince = %v after a second running report at %v, want the first time %v", got, t2, t1)
	}

	now = t3
	r.Advance(id, "cluster:dev", ItemDone, "")
	if got := r.Snapshot()[0].Items[0].RunningSince; !got.Equal(t1) {
		t.Errorf("RunningSince = %v once done, want it kept at %v", got, t1)
	}
}

func TestRunningSinceStaysZeroForAnItemThatNeverRan(t *testing.T) {
	for name, final := range map[string]ItemState{"skipped": ItemSkipped, "failed": ItemFailed, "done without running": ItemDone} {
		t.Run(name, func(t *testing.T) {
			r := at(noon)
			id := r.Start(NewRun(KindProvision, command.ViewClusters, "ctx", "dev", "cluster:dev"))
			r.Advance(id, "cluster:dev", final, "")
			if got := r.Snapshot()[0].Items[0].RunningSince; !got.IsZero() {
				t.Errorf("RunningSince = %v for an item that went queued to %s, want zero", got, final)
			}
		})
	}
}

// An item admitted already running (NewImmediateRun) is stamped by Start, at admission.
func TestAnImmediateRunIsStampedAtAdmission(t *testing.T) {
	r := at(noon)
	r.Start(NewImmediateRun(KindDelete, command.ViewContainers, "ctx", "web", "abc123abc123"))
	if got := r.Snapshot()[0].Items[0].RunningSince; !got.Equal(noon) {
		t.Errorf("RunningSince = %v for an item admitted running at %v", got, noon)
	}
}

// A queued item of the same run is not running: only the one that started is stamped.
func TestRunningSinceIsPerItem(t *testing.T) {
	now := noon
	r := New()
	r.SetClock(func() time.Time { return now })
	id := r.Start(NewRun(KindLifecycle, command.ViewContainers, "ctx", "Stopping", "a1a1a1a1a1a1", "b2b2b2b2b2b2"))
	now = noon.Add(time.Minute)
	r.Advance(id, "a1a1a1a1a1a1", ItemRunning, "")
	items := r.Snapshot()[0].Items
	if !items[0].RunningSince.Equal(noon.Add(time.Minute)) || !items[1].RunningSince.IsZero() {
		t.Errorf("RunningSince = %v and %v, want the start of the first item and zero for the queued one", items[0].RunningSince, items[1].RunningSince)
	}
}

// The snapshot is a copy: writing to it does not change the registry (D1).
func TestSnapshotCopiesRunningSince(t *testing.T) {
	r := at(noon)
	id := r.Start(NewRun(KindProvision, command.ViewClusters, "ctx", "dev", "cluster:dev"))
	r.Advance(id, "cluster:dev", ItemRunning, "")
	snap := r.Snapshot()
	snap[0].Items[0].RunningSince = time.Time{}
	if got := r.Snapshot()[0].Items[0].RunningSince; !got.Equal(noon) {
		t.Errorf("RunningSince = %v after the snapshot was edited, want %v", got, noon)
	}
}

// J7: Continuer is an interface of its own, next to Reporter: a message may be both, and the router
// asks each question separately.
type reportsAndContinues struct{ next tea.Cmd }

func (reportsAndContinues) Transition() Transition {
	return Transition{Kind: KindProvision, Target: "cluster:dev", State: ItemRunning}
}
func (m reportsAndContinues) Next() tea.Cmd { return m.next }

var (
	_ Reporter  = reportsAndContinues{}
	_ Continuer = reportsAndContinues{}
)

func TestContinuerIsAnInterfaceOfItsOwn(t *testing.T) {
	var msg tea.Msg = reportsAndContinues{next: func() tea.Msg { return "next" }}
	if _, ok := msg.(Reporter); !ok {
		t.Error("the test message is not a Reporter")
	}
	c, ok := msg.(Continuer)
	if !ok {
		t.Fatal("the test message is not a Continuer")
	}
	if got := c.Next()(); got != "next" {
		t.Errorf("Next()() = %v, want the next command's message", got)
	}
	// A message that only reports is not a Continuer: the router does not run a step it does not have.
	var plain tea.Msg = struct{ Reporter }{reportsAndContinues{}}
	if _, ok := plain.(Continuer); ok {
		t.Error("a Reporter alone satisfies Continuer")
	}
}
