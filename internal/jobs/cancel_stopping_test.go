package jobs

import (
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/command"
)

// OC-64a1 (DEVDESK-882), step A1: what the registry says about a run that was asked to stop and has
// not settled yet, and about one that settled with something left behind.
//
// Needs, to compile and go green (internal/jobs):
//
//	jobs.go     func (k Kind) Compensates() bool        provision only
//	            func (r Run) CancelledAt() time.Time    zero unless Registry.Cancel stamped it
//	            func (r Run) Leftover() bool            cancelled + Kind.Compensates() + a failed item
//	            Run.Stoppable() and Run.ItemStoppable() are false once r.cancelled (D8)
//	            KindProvision.Cancellable() is true (D1)
//	registry.go Cancel stamps run.cancelledAt with the registry clock the first time only (D14);
//	            CancelItem on a run with ONE item is Cancel(id) (D7); several items: unchanged

// The compensation is a property of the kind, answered for every kind: a kind added without
// answering is a hole this walk makes visible.
func TestOnlyAProvisionCompensates(t *testing.T) {
	want := map[Kind]bool{
		KindScan: false, KindSync: false, KindClone: false, KindPull: false, KindCreate: false,
		KindDelete: false, KindIndex: false, KindLifecycle: false, KindProvision: true, KindStop: false, KindStart: false,
		KindGitWrite: false,
	}
	kinds := Kinds()
	if len(kinds) != len(want) {
		t.Fatalf("Kinds() returns %d kinds, the table holds %d: a kind was added without answering Compensates", len(kinds), len(want))
	}
	for _, k := range kinds {
		expected, declared := want[k]
		if !declared {
			t.Errorf("kind %q is not in the Compensates table", k)
			continue
		}
		if got := k.Compensates(); got != expected {
			t.Errorf("%q.Compensates() = %v, want %v", k, got, expected)
		}
	}
}

// D7: stopping the only target of a run is stopping the run. The run reads cancelled instead of done
// with a skipped item, the queue's cancel and the item's cancel are each called once, and the item
// is left running: it reports its own outcome.
func TestCancelItemOnTheOnlyTargetCancelsTheRun(t *testing.T) {
	for _, kind := range []Kind{KindProvision, KindScan} {
		t.Run(string(kind), func(t *testing.T) {
			r := at(noon)
			id := r.Start(NewRun(kind, command.ViewClusters, "ctx", "x", "t"))
			queueCut, itemCut := 0, 0
			r.AttachRun(id, func() { queueCut++ })
			r.Apply(Transition{Kind: kind, Target: "t", State: ItemRunning, Cancel: func() { itemCut++ }})

			if !r.CancelItem(id, "t") {
				t.Fatal("CancelItem refused the only target")
			}
			run := r.Snapshot()[0]
			if !run.Cancelled() {
				t.Error("the run is not cancelled after its only target was stopped")
			}
			if queueCut != 1 || itemCut != 1 {
				t.Errorf("queue cancelled %d times and item %d times, want once each", queueCut, itemCut)
			}
			if got := run.Items[0].State; got != ItemRunning {
				t.Errorf("item = %q, want it left running until it reports", got)
			}
			if run.CancelledAt().IsZero() {
				t.Error("CancelledAt is zero: stopping the only target is the run's Cancel and stamps it")
			}

			// The item ends skipped: the run reads cancelled, not done.
			r.Advance(id, "t", ItemSkipped, CancelledDetail)
			if got := r.Snapshot()[0].State(); got != RunCancelled {
				t.Errorf("State = %q once the item is skipped, want cancelled", got)
			}
		})
	}
}

// D7, the other half: with several targets CancelItem keeps its meaning, the run is not cancelled.
func TestCancelItemOnOneOfSeveralTargetsLeavesTheRunUncancelled(t *testing.T) {
	r := at(noon)
	id := r.Start(kindRun(KindScan, ItemQueued, ItemQueued))
	queueCut := 0
	r.AttachRun(id, func() { queueCut++ })
	itemCut := 0
	r.Apply(Transition{Kind: KindScan, Target: "a", State: ItemRunning, Cancel: func() { itemCut++ }})

	if !r.CancelItem(id, "a") {
		t.Fatal("CancelItem refused one target of two")
	}
	run := r.Snapshot()[0]
	if run.Cancelled() {
		t.Error("the run is cancelled after one of two targets was stopped")
	}
	if queueCut != 0 {
		t.Errorf("the queue was cancelled %d times: the other target must go on", queueCut)
	}
	if itemCut != 1 {
		t.Errorf("the item was cancelled %d times, want once", itemCut)
	}
	if !run.CancelledAt().IsZero() {
		t.Error("CancelledAt is stamped for a run that was not cancelled")
	}
}

// D8: a run that was asked to stop is stopping; asking again changes nothing, so the key is greyed.
func TestACancelledRunIsNoLongerStoppable(t *testing.T) {
	for _, kind := range []Kind{KindScan, KindProvision} {
		t.Run(string(kind), func(t *testing.T) {
			r := at(noon)
			id := r.Start(NewRun(kind, command.ViewClusters, "ctx", "x", "t"))
			r.Apply(Transition{Kind: kind, Target: "t", State: ItemRunning, Cancel: func() {}})

			before := r.Snapshot()[0]
			if !before.Stoppable() || !before.ItemStoppable(before.Items[0]) {
				t.Fatalf("a running %s is not stoppable before the Cancel: the test proves nothing", kind)
			}

			r.Cancel(id)
			after := r.Snapshot()[0]
			if after.Finished() {
				t.Fatal("the run settled at once: the item is asked to stop, not declared stopped")
			}
			if after.Stoppable() {
				t.Error("a cancelled run that has not settled is still Stoppable")
			}
			if after.ItemStoppable(after.Items[0]) {
				t.Error("the item of a cancelled run is still ItemStoppable")
			}
		})
	}
}

// D14: Registry.Cancel stamps when the run was asked to stop, with the registry's clock, and it is
// what `:clusters` reads the seconds from.
func TestCancelStampsWhenTheRunWasAskedToStop(t *testing.T) {
	t0, t1 := noon, noon.Add(20*time.Second)
	now := t0
	r := New()
	r.SetClock(func() time.Time { return now })
	id := r.Start(NewRun(KindProvision, command.ViewClusters, "ctx", "dev", "cluster:dev"))
	r.Advance(id, "cluster:dev", ItemRunning, "")

	if got := r.Snapshot()[0].CancelledAt(); !got.IsZero() {
		t.Fatalf("CancelledAt = %v before any Cancel, want zero", got)
	}
	now = t1
	r.Cancel(id)
	if got := r.Snapshot()[0].CancelledAt(); !got.Equal(t1) {
		t.Errorf("CancelledAt = %v, want the time of the Cancel %v", got, t1)
	}

	// A queued run cancelled settles at once and is stamped too.
	now = t1.Add(time.Minute)
	queued := r.Start(NewRun(KindProvision, command.ViewClusters, "ctx", "dev2", "cluster:dev2"))
	r.Cancel(queued)
	for _, run := range r.Snapshot() {
		if run.ID == queued && !run.CancelledAt().Equal(now) {
			t.Errorf("CancelledAt of a queued run = %v, want %v", run.CancelledAt(), now)
		}
	}
}

func TestASecondCancelDoesNotMoveCancelledAt(t *testing.T) {
	t0, t1, t2 := noon, noon.Add(5*time.Second), noon.Add(50*time.Second)
	now := t0
	r := New()
	r.SetClock(func() time.Time { return now })
	id := r.Start(NewRun(KindProvision, command.ViewClusters, "ctx", "dev", "cluster:dev"))
	r.Advance(id, "cluster:dev", ItemRunning, "")

	now = t1
	r.Cancel(id)
	now = t2
	r.Cancel(id) // already asked to stop, not settled
	if got := r.Snapshot()[0].CancelledAt(); !got.Equal(t1) {
		t.Errorf("CancelledAt = %v after a second Cancel at %v, want the first %v", got, t2, t1)
	}

	// A Cancel on a settled run is refused and stamps nothing.
	other := r.Start(NewRun(KindProvision, command.ViewClusters, "ctx", "ok", "cluster:ok"))
	r.Advance(other, "cluster:ok", ItemDone, "")
	if r.Cancel(other) {
		t.Error("Cancel accepted a settled run")
	}
	for _, run := range r.Snapshot() {
		if run.ID == other && !run.CancelledAt().IsZero() {
			t.Errorf("CancelledAt = %v on a run that was never cancelled", run.CancelledAt())
		}
	}
}

// D15: a leftover is a cancelled run, of a kind that compensates, whose item failed: the cancellation
// came with a clean-up that did not work. Every other combination is not.
func TestALeftoverIsACancelledProvisionWithAFailedTarget(t *testing.T) {
	for _, tc := range []struct {
		name      string
		kind      Kind
		cancel    bool
		final     ItemState // "" leaves the item running
		want      bool
		wantState RunState
	}{
		{"cancelled provision, item failed", KindProvision, true, ItemFailed, true, RunCancelled},
		{"cancelled provision, item skipped", KindProvision, true, ItemSkipped, false, RunCancelled},
		{"cancelled provision, item done", KindProvision, true, ItemDone, false, RunCancelled},
		{"cancelled scan, item failed", KindScan, true, ItemFailed, false, RunCancelled},
		{"provision that failed on its own", KindProvision, false, ItemFailed, false, RunFailed},
		{"cancelled provision not settled", KindProvision, true, "", false, RunRunning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := at(noon)
			id := r.Start(NewRun(tc.kind, command.ViewClusters, "ctx", "x", "t"))
			r.Advance(id, "t", ItemRunning, "")
			if tc.cancel {
				r.Cancel(id)
			}
			if tc.final != "" {
				r.Advance(id, "t", tc.final, "May be partially deleted")
			}
			run := r.Snapshot()[0]
			if got := run.State(); got != tc.wantState {
				t.Fatalf("State = %q, want %q (the scenario is not what the test thinks)", got, tc.wantState)
			}
			if got := run.Leftover(); got != tc.want {
				t.Errorf("Leftover = %v, want %v", got, tc.want)
			}
		})
	}

	// A leftover is also a run with ONE failed item among several skipped ones.
	r := at(noon)
	id := r.Start(NewRun(KindProvision, command.ViewClusters, "ctx", "x", "a", "b"))
	r.Advance(id, "a", ItemRunning, "")
	r.Cancel(id)
	r.Advance(id, "a", ItemFailed, "")
	if !r.Snapshot()[0].Leftover() {
		t.Error("a cancelled provision with one failed item and one skipped is not a Leftover")
	}
}
