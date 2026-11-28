package ociresources

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-25 (DEVDESK-823), SECURITY: `network rm` does not protect a network a STOPPED
// container is attached to (probe of 2026-11-28: docker 29.10.1 and 28.5.2 answer exit 0
// and remove it; podman accepts `network rm <full id>` even attached), so the engine's
// refusal is not a net for networks. The usage is therefore read AGAIN inside the same
// Cmd, right before the argv, and the removal is REFUSED, with nothing run, when that
// read says the network is used or cannot say.
//
// The snapshot of the view is the usageMachine (lonely is free in it) and the confirmation
// opens. Then the world changes: a second fake engine answers the reads of the Cmd.
//
// ASSUMPTION to confirm (the brief says only "fixed sentence, nothing run"): the refused
// removal is the bilan in the OC-27 grammar, `1 network could not be removed (in use)` at
// Warning when a container is attached, `1 network could not be removed (see logs)` at Error
// when the read fails or says unknown.
//
// The prune of networks is not concerned here (DEVDESK-949).

func openLonelyConfirmation(t *testing.T, shape engine.Shape) Model {
	t.Helper()
	engineWith(t, shape, usageReplies(shape, usageMachine())) // the snapshot's engine
	m := selectNetworkName(t, withUsage(t, usageNetworksModel(t)), "lonely")
	m, _ = step(t, m, testutil.Key(keymap.Delete))
	if m.confirmModal == nil {
		t.Fatalf("setup: D opened no confirmation on a network the snapshot says is free; footer = %q", m.footer.Text())
	}
	return m
}

// A container attached since: the usage read right before the call sees it, `network rm` is
// not run, whichever engine answers.
func TestANetworkUsedSinceTheSnapshotIsNotRemoved(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := openLonelyConfirmation(t, shape)
		late := append(usageMachine(), usageCtr{id: ociID(30), name: "late", image: imgFree, networks: []string{"lonely"}})
		// Declared: nothing destructive. A `network rm` would fail the test twice (undeclared).
		fake := engineWith(t, shape, usageReplies(shape, late))

		m = confirmYes(t, m)

		if calls := destructive(fake); len(calls) != 0 {
			t.Errorf("ran %q although a container is attached to the network now", calls)
		}
		// At least one: the Cmd's own read (the refresh that follows a refusal adds another).
		if ps, inspect := usageReads(fake); ps < 1 || inspect < 1 {
			t.Errorf("the Cmd ran %d `ps` and %d `inspect`, want the usage read again inside the same Cmd as the removal", ps, inspect)
		}
		footerIs(t, m, sharedcomponents.LevelWarning)
		if got := m.footer.Text(); got != "1 network could not be removed (in use)" {
			t.Errorf("footer = %q, want \"1 network could not be removed (in use)\"", got)
		}
	})
}

// The usage cannot be read right before the call: that is unknown, not unused. Nothing is
// run, and none of the engine's words reaches the footer.
func TestANetworkWhoseUsageCannotBeReadIsNotRemoved(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := openLonelyConfirmation(t, shape)
		broken := usageReplies(shape, usageMachine())
		broken.inspect = fakecli.Reply{Exit: 1, Stderr: "Error: " + canary.Value + " exploded at https://u:" + canary.Value + "@registry.example\n"}
		fake := engineWith(t, shape, broken)

		m = confirmYes(t, m)

		if calls := destructive(fake); len(calls) != 0 {
			t.Errorf("ran %q although the usage could not be read: unknown is not unused", calls)
		}
		footerIs(t, m, sharedcomponents.LevelError)
		if got := m.footer.Text(); got != "1 network could not be removed (see logs)" {
			t.Errorf("footer = %q, want \"1 network could not be removed (see logs)\"", got)
		}
		canary.AssertAbsent(t, canary.Text("footer message", func() string { return m.footer.Text() }))
	})
}

// Still free at the second read: the usage is read first, then `network rm <id>` runs, once,
// bare. The order is the point: a read that came after the argv would protect nothing.
func TestANetworkStillFreeIsRemovedAfterTheRead(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := openLonelyConfirmation(t, shape)
		fake := engineWith(t, shape, usageReplies(shape, usageMachine()), exchange(fakecli.Reply{}, "network", "rm", netLonely))

		m = confirmYes(t, m)

		wantArgv(t, fake, []string{"network", "rm"}, netLonely)
		var order []string
		for _, inv := range fake.Invocations() {
			switch {
			case equalArgs(inv.Args, "ps", "-a", "-q", "--no-trunc"):
				order = append(order, "ps")
			case len(inv.Args) > 1 && inv.Args[0] == "inspect":
				order = append(order, "inspect")
			case equalArgs(inv.Args, "network", "rm", netLonely):
				order = append(order, "network rm")
			}
		}
		// The first three are the Cmd's own: the later `ps` and `inspect` are the refresh.
		if len(order) < 3 || !slices.Equal(order[:3], []string{"ps", "inspect", "network rm"}) {
			t.Errorf("order of the calls = %v, want the usage read (ps, inspect) BEFORE `network rm`", order)
		}
		if lvl := m.footer.Level(); lvl != sharedcomponents.LevelInfo {
			t.Errorf("footer level = %v (%q) after a removal that worked, want Info", lvl, m.footer.Text())
		}
	})
}
