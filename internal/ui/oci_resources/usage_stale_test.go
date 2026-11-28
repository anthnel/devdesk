package ociresources

import (
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-25 (DEVDESK-823): a removal that ends while a usage read is in flight starts no
// second read at once (one read in flight), but marks the answer stale: the answer is
// kept and followed by a new read, so the snapshot is never older than the last removal
// and a `D` greyed by the old snapshot is released by the new one.
func TestARemovalDuringAUsageReadIsFollowedByANewRead(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		// The engine as the read in flight sees it: api and web use nginx.
		engineWith(t, shape, usageReplies(shape, usageMachine()))
		// Each tick Cmd re-arms the 10 s refresh tick when it is built, and draining it
		// sleeps that long: shorten it before the first step (Rule 128, "the timer really
		// does sleep").
		testutil.FastTimers(t, &refreshInterval)
		m := selectImageID(t, withUsage(t, usageImagesModel(t)), imgNginx)
		m, tick := step(t, m, RefreshTickMsg{}) // a read starts and runs against that engine
		inFlight, ok := firstUsageMsg(testutil.Msgs(tick))
		if !ok {
			t.Fatal("setup: the tick started no usage read")
		}

		// A removal ends before the answer reached the view; the containers are gone since.
		m, afterRemoval := step(t, m, ImageActionMsg{Action: "remove", ID: imgFree, Name: "cache:v2"})
		fake := engineWith(t, shape, usageReplies(shape, usageMachine()[2:]))
		if _, ok := firstUsageMsg(testutil.Msgs(afterRemoval)); ok {
			t.Error("the removal started a second usage read with one in flight")
		}
		if ps, _ := usageReads(fake); ps != 0 {
			t.Errorf("the removal ran %d `ps` with a read in flight, want none", ps)
		}

		// The answer arrives: it is kept (nginx still in use), and a new read starts.
		m, next := step(t, m, inFlight)
		if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Delete) {
			t.Error("setup: the stale snapshot should still grey D")
		}
		fresh, ok := firstUsageMsg(testutil.Msgs(next))
		if !ok {
			t.Fatal("the answer of a read that predates a removal started no new read")
		}
		if ps, inspect := usageReads(fake); ps != 1 || inspect != 1 {
			t.Errorf("the new read ran %d `ps` and %d `inspect`, want one of each", ps, inspect)
		}

		m = feed(t, m, fresh)
		if testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Delete) {
			t.Error("D is still greyed after the read that follows the removal")
		}
		// And it does not loop: that answer was current, the next tick reads once.
		_, again := step(t, m, RefreshTickMsg{})
		testutil.Msgs(again)
		if ps, _ := usageReads(fake); ps != 2 {
			t.Errorf("after the fresh answer a tick ran %d `ps` in all, want 2 (one read, no loop)", ps)
		}
	})
}
