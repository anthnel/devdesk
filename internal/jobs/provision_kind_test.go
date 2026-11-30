package jobs

import (
	"slices"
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
//	jobs.go     const KindProvision Kind = "provision"  (last of Kinds(); Verb "Creating"; not Cancellable;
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
	if last := kinds[len(kinds)-1]; last != KindProvision {
		t.Errorf("the last kind is %q, want provision: it is appended, the order of the others is read by the footer", last)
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
	if KindProvision.Cancellable() {
		t.Error("KindProvision.Cancellable() = true: a creation that has started is not cut before OC-64 (the cluster would be half made)")
	}
}

// The D7 comment of Cancellable is the table the review reads: the new kind must be in it, with its
// reason, as every other kind is.
func TestTheCancellationTableDocumentsProvision(t *testing.T) {
	src := readSource(t, "jobs.go")
	if !containsLine(src, "provision") {
		t.Error("the D7 table of Kind.Cancellable (jobs.go) has no line for provision")
	}
}

// J3: the item is queued while the lane is held elsewhere, and a run with a queued item is
// Stoppable (the queue stops whatever the kind): `K` in `:jobs` cancels a creation that has not
// started, and nothing is launched. Once running, the one item is in flight of a kind that must not
// be cut: not stoppable, and the item neither.
func TestAQueuedProvisionCanBeStoppedARunningOneCannot(t *testing.T) {
	run := NewRun(KindProvision, command.ViewClusters, "ctx", "dev", "cluster:dev").WithDisplay("cluster:dev", "cluster 'dev'")

	if !run.Stoppable() {
		t.Error("a queued provision is not Stoppable: a creation waiting for the lane could not be cancelled")
	}
	if run.ItemStoppable(run.Items[0]) {
		t.Error("ItemStoppable is true for a provision: the item-level key is only for kinds that can be cut")
	}

	r := at(noon)
	id := r.Start(run)
	r.Advance(id, "cluster:dev", ItemRunning, "")
	started := r.Snapshot()[0]
	if started.Stoppable() {
		t.Error("a running provision is Stoppable: `K` would offer to cancel work that cannot be cut")
	}
	if started.ItemStoppable(started.Items[0]) {
		t.Error("a running provision item is ItemStoppable")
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

// A running provision refuses nothing at the registry (Cancel still stops a queue), but its context
// is not the one Create runs in: the registry cannot cut it (no item cancel is ever attached).
func TestCancellingARunningProvisionCutsNothingOfTheCreation(t *testing.T) {
	r := at(noon)
	id := r.Start(NewRun(KindProvision, command.ViewClusters, "ctx", "dev", "cluster:dev"))
	r.Advance(id, "cluster:dev", ItemRunning, "") // a started creation reports running with no Cancel
	r.Cancel(id)
	run := r.Snapshot()[0]
	if run.Items[0].State != ItemRunning {
		t.Errorf("a running provision item is %q after Cancel, want running: it reports its own outcome", run.Items[0].State)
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
