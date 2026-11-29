package app

import (
	"testing"

	"github.com/anthnel/devdesk/internal/jobs"
)

// Review of OC-52: the batch lives in the containers view. When the views are rebuilt in the
// middle of one (a context switch, a saved configuration), nothing is left to start the next
// target or to write the bilan: the run must not stay queued for the rest of the session with
// a context nobody cancels, and the next batch's `esc` must not find it.
func TestRebuildingTheViewsCancelsTheRunOfAbandonedBatch(t *testing.T) {
	a, _, _ := batchSetup(t, batchAppIDs()...)
	cancelled := 0
	requestBatch(t, a, func() { cancelled++ })
	if got := a.jobs.Snapshot(); len(got) != 1 || got[0].Finished() {
		t.Fatalf("setup: registry = %+v, want one unfinished run", got)
	}

	a.reinitializeViews()

	if cancelled != 1 {
		t.Errorf("the batch's context was cancelled %d times, want once", cancelled)
	}
	run := a.jobs.Snapshot()[0]
	if !run.Cancelled() {
		t.Errorf("registry run = %q, cancelled = %v, want it cancelled", run.State(), run.Cancelled())
	}
	for i, item := range run.Items {
		if !item.State.Terminal() && item.State != jobs.ItemRunning {
			t.Errorf("item %d = %q after the abandon, want it settled (or running, reporting its own outcome)", i, item.State)
		}
	}
}

func TestRebuildViewsAfterASavedConfigurationCancelsTheRunToo(t *testing.T) {
	a, _, _ := batchSetup(t, batchAppIDs()...)
	requestBatch(t, a, nil)

	a.rebuildViews()

	if run := a.jobs.Snapshot()[0]; !run.Cancelled() {
		t.Errorf("registry run = %q, want it cancelled", run.State())
	}
}
