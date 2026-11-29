package containers

import (
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/jobs"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// OC-53 (DEVDESK-868): a caller that found a frozen container already gone while it resolved the
// full IDs marks its target Gone. The target gets no argv, its result is RemovalGone, the item of
// the run is done, and the bilan counts it (`already gone`).

func goneTargets() []BatchTarget {
	targets := batchTargets()
	targets[1].Gone = true
	return targets
}

// A Gone target is never sent to the engine, whatever its ID holds, and the others run in order.
func TestAGoneTargetGetsNoArgvAndIsCountedInTheBilan(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		ids := batchIDs()
		fake := installEngine(t, shape, batchStopOK(ids[0], ids[2], ids[3])...)
		m, b := startBatch(t, batchModel(t), docker.BatchStop, goneTargets())

		m = runToTheEnd(t, m, b)

		wantJournal(t, fake, stopJournal(ids[0], ids[2], ids[3])...)
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Stopped 4 of 4 — 1 already gone")
		run := b.reg.Snapshot()[0]
		if it := run.Items[1]; it.State != jobs.ItemDone || it.Detail != batchDetailGone {
			t.Errorf("item of the gone target = %q (%q), want done, %q", it.State, it.Detail, batchDetailGone)
		}
	})
}

// For a verb whose goal is not the container being absent, a gone container is information, not
// a success: the bilan does not count it as started.
func TestAGoneTargetIsNotCountedAsStarted(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		ids := batchIDs()
		fake := installEngine(t, shape, verbOK("start", ids[0]), verbOK("start", ids[2]), verbOK("start", ids[3]))
		m, b := startBatch(t, batchModel(t), docker.BatchStart, goneTargets())

		m = runToTheEnd(t, m, b)

		wantJournal(t, fake, []string{"start", ids[0]}, []string{"start", ids[2]}, []string{"start", ids[3]})
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Started 3 of 4 — 1 already gone")
	})
}
