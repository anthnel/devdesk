package cluster_test

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-91 (DEVDESK-994), step 2: the memory estimate counts nodes. Every node beyond the first of a cluster,
// among the clusters already there and in the new one, is counted for NodeMemory, an estimate. The one-node
// arithmetic and sentence are those of OC-61b3 (resources_test.go).

// memoryWarnings is what Warnings says of the memory for a new cluster of newNodes nodes.
func memoryWarnings(newNodes int, c cluster.Checks) []cluster.Warning {
	p := cluster.Profile{Nodes: nodesOf(1, newNodes-1)}
	c.DefaultImagePinned = true // a node with no image is then no warning
	var out []cluster.Warning
	for _, w := range p.Warnings(c) {
		if strings.Contains(w.Text, "of memory") {
			out = append(out, w)
		}
	}
	return out
}

func TestNodeMemoryIsHalfAGiB(t *testing.T) {
	if int64(cluster.NodeMemory) != 512*mib {
		t.Errorf("NodeMemory = %d, want %d", int64(cluster.NodeMemory), 512*mib)
	}
}

func TestTheMemoryWarnCountsEveryNode(t *testing.T) {
	for _, tc := range []struct {
		name     string
		newNodes int
		checks   cluster.Checks
		enough   int64 // the smallest MemTotal with no warning
		others   int   // the clusters the sentence counts
		extra    int   // their nodes beyond the first
	}{
		{"one node, nothing else", 1, cluster.Checks{}, 2236 * mib, 0, 0},
		{"two nodes, nothing else", 2, cluster.Checks{}, 2748 * mib, 0, 0},
		{"four nodes, nothing else", 4, cluster.Checks{}, 3772 * mib, 0, 0},
		{"one node beside a cluster of three", 1, cluster.Checks{Running: 1, RunningNodes: 3}, 3772 * mib, 1, 2},
		{"four nodes beside a cluster of three", 4, cluster.Checks{Running: 1, RunningNodes: 3}, 5308 * mib, 1, 2},
		{"a pending creation counts as one node", 1, cluster.Checks{Running: 1, RunningNodes: 3, Pending: 1}, 4284 * mib, 2, 2},
		{"unread node counts are one per cluster", 1, cluster.Checks{Running: 2}, 3260 * mib, 2, 0},
		{"fewer nodes than clusters are one per cluster", 1, cluster.Checks{Running: 2, RunningNodes: 1}, 3260 * mib, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.checks
			c.MemTotal = tc.enough
			if got := memoryWarnings(tc.newNodes, c); len(got) != 0 {
				t.Errorf("MemTotal = %d MiB: %+v, want no memory warning", tc.enough/mib, got)
			}
			c.MemTotal = tc.enough - 1
			got := memoryWarnings(tc.newNodes, c)
			want := cluster.LowMemoryWarning(c.MemTotal, tc.others, tc.newNodes, tc.extra)
			if len(got) != 1 || got[0].Text != want || got[0].Field != "" {
				t.Errorf("one byte short: %+v, want %q with no field", got, want)
			}
			c.MemTotal = 0
			if got := memoryWarnings(tc.newNodes, c); len(got) != 0 {
				t.Errorf("unknown memory: %+v, want no memory warning", got)
			}
		})
	}
}

// The new cluster's nodes are those of its topology, control planes included.
func TestTheMemoryWarnCountsTheControlPlanesOfTheNewCluster(t *testing.T) {
	p := cluster.Profile{Nodes: nodesOf(3, 0)}
	c := cluster.Checks{DefaultImagePinned: true, MemTotal: 3000 * mib} // enough for one node, not for three
	got := joinedText(p.Warnings(c))
	if want := cluster.LowMemoryWarning(3000*mib, 0, 3, 0); !strings.Contains(got, want) {
		t.Errorf("warnings = %q, want %q", got, want)
	}
}

func TestTheMemorySentenceOfOneNodeIsUnchanged(t *testing.T) {
	const want = "The engine has 2.5 GiB of memory and 2 clusters already run: a new one may leave less than 1 GiB — the creation may fail or slow this machine down"
	for _, newNodes := range []int{-1, 0, 1} {
		if got := cluster.LowMemoryWarning(5*gib/2, 2, newNodes, 0); got != want {
			t.Errorf("LowMemoryWarning(2.5 GiB, 2, %d, 0) = %q, want %q", newNodes, got, want)
		}
	}
}

func TestTheMemorySentenceOfSeveralNodes(t *testing.T) {
	for _, tc := range []struct {
		others, newNodes int
		want             string
	}{
		{0, 2, "The engine has 2.0 GiB of memory and no cluster runs yet: a new cluster of 2 nodes may leave less than 1 GiB (about 0.5 GiB per node, an estimate) — the creation may fail or slow this machine down"},
		{1, 3, "The engine has 2.0 GiB of memory and 1 cluster already runs: a new cluster of 3 nodes may leave less than 1 GiB (about 0.5 GiB per node, an estimate) — the creation may fail or slow this machine down"},
		{5, 4, "The engine has 2.0 GiB of memory and 5 clusters already run: a new cluster of 4 nodes may leave less than 1 GiB (about 0.5 GiB per node, an estimate) — the creation may fail or slow this machine down"},
	} {
		if got := cluster.LowMemoryWarning(2*gib, tc.others, tc.newNodes, 0); got != tc.want {
			t.Errorf("LowMemoryWarning(2 GiB, %d, %d, 0) = %q, want %q", tc.others, tc.newNodes, got, tc.want)
		}
	}
}

// The figure of the other clusters' extra nodes is the same estimate, even for a new cluster of one node.
func TestTheMemorySentenceSaysTheEstimateForTheOtherClustersNodes(t *testing.T) {
	for _, tc := range []struct {
		newNodes, otherExtra int
		want                 string
	}{
		{1, 2, "The engine has 2.0 GiB of memory and 1 cluster already runs: a new one may leave less than 1 GiB (about 0.5 GiB per node, an estimate) — the creation may fail or slow this machine down"},
		{2, 2, "The engine has 2.0 GiB of memory and 1 cluster already runs: a new cluster of 2 nodes may leave less than 1 GiB (about 0.5 GiB per node, an estimate) — the creation may fail or slow this machine down"},
	} {
		if got := cluster.LowMemoryWarning(2*gib, 1, tc.newNodes, tc.otherExtra); got != tc.want {
			t.Errorf("LowMemoryWarning(2 GiB, 1, %d, %d) = %q, want %q", tc.newNodes, tc.otherExtra, got, tc.want)
		}
	}
}
