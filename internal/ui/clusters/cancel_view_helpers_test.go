package clusters

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-64a2 (DEVDESK-988, plan D9, D10, D17 to D22): what `:clusters` says about a creation that was asked to
// stop. Everything is derived from the registry copy a jobs.ChangedMsg carries, from the list in memory and
// from the one availability of `D` (Rule 130); nothing is timed. These tests drive the view through
// messages only, so what the production code must provide is behaviour and these texts:
//
//	reasonBeingCancelled = "This cluster's creation is being cancelled — wait for it to end"
//	  (testable by name once it exists; the tests spell the sentence, so they compile before it does)
//
// The sentences are the plan's table of texts; every one is spelled here in full so a reviewer reads the
// contract in one place.

// The texts of 64a2, with the name `dev` unless a test says otherwise.
const (
	wantBeingCancelled = "This cluster's creation is being cancelled — wait for it to end"
	wantCancelledBilan = "Cancelled the creation of cluster 'dev'"
	wantLeftoverV1     = "Cluster 'dev' may be partially deleted — press D to finish"
	wantLeftoverV3     = "Cluster 'dev' may be partially deleted — press ctrl+r, then D on it"
	wantLeftoverV4     = "Cluster 'dev' may be partially deleted — delete it once D is available"
	wantCameBack       = "Cluster 'dev' came back after the cancellation — press D to delete it"
	wantCameBackGrey   = "Cluster 'dev' came back after the cancellation — delete it once D is available"
	wantWonTheRace     = "Cluster 'dev' was created before the cancellation arrived — D deletes it"
	wantReady          = "Cluster 'dev' is ready — Y copies the KUBECONFIG export"
)

// cancellingLine is the footer line of a creation that is being stopped.
func cancellingLine(name, elapsed string) string {
	return "Cancelling the creation of cluster '" + name + "' — " + elapsed + " · removing anything it made"
}

// cancelledRegistry is a registry with a creation of name that started running at startAt and was asked to
// stop `after` later, on the registry's clock. The item stays running: it reports its own end.
func cancelledRegistry(t *testing.T, contextName, name string, after time.Duration) (*registryAt, jobs.JobID) {
	t.Helper()
	reg := newRegistryAt(startAt)
	id := reg.provision(contextName, name)
	reg.start(id, name)
	reg.clock = startAt.Add(after)
	if !reg.Cancel(id) {
		t.Fatal("setup: the registry refused to cancel a running creation")
	}
	if run := reg.Snapshot()[0]; !run.Cancelled() || run.CancelledAt().IsZero() {
		t.Fatalf("setup: the run reads Cancelled()=%v at %v", run.Cancelled(), run.CancelledAt())
	}
	return reg, id
}

// received gives the view a message, runs the Cmd it answers with, and feeds every list read back, as the
// program would. It returns the model and every message the Cmd produced, in order. The delayed read of the
// view (clustersRelistMsg) is returned, not fed: a test decides when the 30 seconds are over.
func received(t *testing.T, m Model, msg tea.Msg) (Model, []tea.Msg) {
	t.Helper()
	useRelistAfter(t, time.Millisecond) // testutil.Msgs would sleep for the real 30 s
	m, cmd := step(t, m, msg)
	var out []tea.Msg
	for _, got := range testutil.Msgs(cmd) {
		out = append(out, got)
		if listed, ok := got.(ClustersListedMsg); ok {
			m = feed(t, m, listed)
		}
	}
	return m, out
}

// delayedRead is the clustersRelistMsg of a batch of messages.
func delayedRead(t *testing.T, msgs []tea.Msg) clustersRelistMsg {
	t.Helper()
	for _, msg := range msgs {
		if relist, ok := msg.(clustersRelistMsg); ok {
			return relist
		}
	}
	t.Fatalf("no delayed read was armed among %d messages", len(msgs))
	return clustersRelistMsg{}
}

// hasMsg reports whether a batch holds a message of type T.
func hasMsg[T any](msgs []tea.Msg) bool {
	_, ok := firstOf[T](msgs)
	return ok
}

// interrupted is what a creation killed while the tool ran returns.
func interrupted(name string) error { return cluster.NewInterrupted(cluster.OpCreate, mustParse(name)) }

// A scene is a view that has seen a creation of dev be asked to stop and end.
type scene struct {
	m    Model
	fake *clustertest.Fake
	reg  *registryAt
	id   jobs.JobID
	// created is the outcome the view received.
	created ClusterCreatedMsg
	// msgs is what handling the outcome produced (the immediate list read, the delayed read, any timer).
	msgs []tea.Msg
}

// cancelledCreation builds the view of a user who pressed `K` in `:jobs` on a creation of dev. The fake lists
// aa and bb before, and lists `after` once the outcome arrives (dev left partial, or not at all). The outcome
// is applied to the registry first (the router does it before it tells the view), then the view hears the
// outcome and the registry broadcast, in the order `registryFirst` says.
func cancelledCreation(t *testing.T, undone bool, undoErr error, after []cluster.Cluster, registryFirst bool) scene {
	t.Helper()
	aa, bb := clusterOf("aa", 1, 0), clusterOf("bb", 1, 0)
	fake := fakeBackend(aa, bb)
	m := fed(t, loadedOn(t, fake, rowOf(aa, cluster.OriginDevDesk), rowOf(bb, cluster.OriginDevDesk)))
	reg, id := cancelledRegistry(t, ctxName, "dev", 30*time.Second)
	useNow(t, startAt.Add(36*time.Second))
	m = feed(t, m, reg.changed(ctxName))

	created := ClusterCreatedMsg{
		Name: mustParse("dev"), Context: ctxName, Err: interrupted("dev"),
		Started: true, Undone: undone, UndoErr: undoErr,
	}
	if !reg.Apply(created.Transition()) {
		t.Fatal("setup: the registry did not take the outcome")
	}
	fake.SetClusters(append([]cluster.Cluster{aa, bb}, after...)...)

	var msgs []tea.Msg
	if registryFirst {
		m = feed(t, m, reg.changed(ctxName))
		m, msgs = received(t, m, created)
	} else {
		m, msgs = received(t, m, created)
		m = feed(t, m, reg.changed(ctxName))
	}
	return scene{m: m, fake: fake, reg: reg, id: id, created: created, msgs: msgs}
}

// failedUndo is a compensation that did not remove everything.
func failedUndo() error {
	return cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, mustParse("dev"), "", nil)
}

// devPartial is what a creation killed halfway leaves in the list.
func devPartial() cluster.Cluster { return clusterOf("dev", 0, 1) }

// words joins the words of a text, so a wrapped help reads as the sentence it is.
func words(s string) string { return strings.Join(strings.Fields(s), " ") }
