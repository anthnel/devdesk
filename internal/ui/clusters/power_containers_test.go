package clusters

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-70 (DEVDESK-888), criterion 4 as the view sees it: a node stopped or started from `:containers` is
// reflected the next time the list is read, because the state of a cluster is DERIVED from the containers the
// engine reports (cluster.Cluster.State), never stored and never remembered between two reads. Nothing is
// added to the view for it; these tests hold it, so that a later cache or a state kept on the row cannot
// silently break it. A read is what the router's answer starts, on every entry into the view and on `ctrl+r`.

func TestANodeStoppedFromContainersShowsPartialThenStoppedOnTheNextRead(t *testing.T) {
	fake := stoppable(clusterOf("dev", 3, 0))
	m := listedBy(t, newModel(t), fake, prereqOK())
	if got := stateOf(t, m, "dev"); got != string(cluster.StateRunning) {
		t.Fatalf("setup: dev reads %q, want running", got)
	}

	// One node stopped from the containers list.
	fake.SetClusters(clusterOf("dev", 2, 1))
	m = listedBy(t, m, fake, prereqOK())
	if got := stateOf(t, m, "dev"); got != string(cluster.StatePartial) {
		t.Errorf("with one node stopped dev reads %q, want partial", got)
	}
	if got := cellsOf(m)[0]; !contains(got, "2/3 running") {
		t.Errorf("the Nodes cell says %q, want it to count the nodes that run", got)
	}

	// All of them.
	fake.SetClusters(clusterOf("dev", 0, 3))
	m = listedBy(t, m, fake, prereqOK())
	if got := stateOf(t, m, "dev"); got != string(cluster.StateStopped) {
		t.Errorf("with every node stopped dev reads %q, want stopped", got)
	}

	// And started again, from the same list.
	fake.SetClusters(clusterOf("dev", 3, 0))
	m = listedBy(t, m, fake, prereqOK())
	if got := stateOf(t, m, "dev"); got != string(cluster.StateRunning) {
		t.Errorf("with every node running dev reads %q, want running", got)
	}
}

func contains(cells []string, want string) bool {
	for _, c := range cells {
		if c == want {
			return true
		}
	}
	return false
}
