package clusters

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// OC-70 (DEVDESK-888): a pick is judged on what the choice described. The name is not a proof that the cluster is
// the same one, so the last list is compared on everything the choice or the confirmation said about it: the
// state, the nodes and their containers, the origin; and the backend that answered when the choice opened must
// still be the one that is asked, and still able to stop the cluster.

// withContainerIDs gives the nodes of a row other container identifiers: a cluster deleted and created again
// under the same name, in the same state and with as many nodes.
func withContainerIDs(r ClusterRow, id string) ClusterRow {
	nodes := append([]cluster.Node(nil), r.Cluster.Nodes...)
	for i := range nodes {
		nodes[i].ContainerID = strings.Repeat(id, 12)
	}
	r.Cluster.Nodes = nodes
	return r
}

func TestAPickOnAClusterWhoseOriginOrNodesChangedIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows []ClusterRow // the list that arrives while the choice of dev (one node, running, DevDesk's) is open
	}{
		{"its origin is not the one the choice said", []ClusterRow{withOrigin(soloRow("dev", true), cluster.OriginOther), soloRow("prod", true)}},
		{"its origin could not be read now", []ClusterRow{withOrigin(soloRow("dev", true), cluster.OriginUnknown), soloRow("prod", true)}},
		{"same name, same state, same count, other containers", []ClusterRow{withContainerIDs(soloRow("dev", true), "b"), soloRow("prod", true)}},
	} {
		for _, button := range []string{btnStop, btnDelete} {
			t.Run(tc.name+" / "+button, func(t *testing.T) {
				m, fake := gestureBase(t, 1, devAndProd()...)
				m = kOpens(t, m, "dev")
				m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: tc.rows})
				if !powerChoiceOpen(m, "dev") {
					t.Fatal("setup: the list closed the choice: it is frozen")
				}

				m, seen := pick(t, m, button)

				if _, ok := registrationIn(seen); ok {
					t.Error("a run was registered for a cluster that is not the one described")
				}
				if m.deleteModal != nil {
					t.Error("the confirmation of a deletion opened on a stale origin or stale containers")
				}
				if got := m.footer.Text(); got != wantChoiceChangedDev || m.footer.Level() != components.LevelWarning {
					t.Errorf("the footer says %q at %v, want %q at Warn", got, m.footer.Level(), wantChoiceChangedDev)
				}
				nothingRan(t, fake, "a cluster that changed")
			})
		}
	}
}

// The same cluster, listed again unchanged, is still acted on: the comparison is not a refusal in disguise.
func TestAPickOnAnUnchangedListedAgainClusterStillRuns(t *testing.T) {
	m, _ := gestureBase(t, 1, devAndProd()...)
	m = kOpens(t, m, "dev")
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: devAndProd()})
	_, seen := pick(t, m, btnStop)
	if _, ok := registrationIn(seen); !ok {
		t.Errorf("a list that says the same registered no run (footer %q)", m.footer.Text())
	}
}

// The backend that is asked is the one the choice was opened for: an answer of the router that brought another
// backend, or capabilities that no longer allow this cluster, refuses the stop, and nothing is called on either.
func TestAPickIsRefusedWhenTheBackendOrItsLimitChanged(t *testing.T) {
	twoNodes := rowOf(clusterOf("dev", 2, 0), cluster.OriginDevDesk)
	for _, tc := range []struct {
		name  string
		first int // PowerMaxNodes the choice opened with
		after func(t *testing.T, m Model) (Model, *clustertest.Stopping)
	}{
		{"another backend answers", 1, func(t *testing.T, m Model) (Model, *clustertest.Stopping) {
			other := clustertest.NewStopping(soloRow("dev", true).Cluster)
			other.Caps = gestureCaps(1)
			other.ToolResult = cluster.Tool{Path: toolPath, Version: toolVersion}
			p := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: other.Caps, Detected: true, Tool: other.ToolResult})
			return feed(t, m, answerOf(other, p)), other
		}},
		{"the same backend now handles fewer nodes", 5, func(t *testing.T, m Model) (Model, *clustertest.Stopping) {
			caps := gestureCaps(1)
			p := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: caps, Detected: true, Tool: cluster.Tool{Path: toolPath, Version: toolVersion}})
			m = feed(t, m, answerOf(m.backend, p))
			return m, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := soloRow("dev", true)
			if tc.first > 1 {
				row = twoNodes
			}
			m, fake := gestureBase(t, tc.first, row)
			m = kOpens(t, m, "dev")
			var other *clustertest.Stopping
			m, other = tc.after(t, m)
			if !powerChoiceOpen(m, "dev") {
				t.Fatal("setup: the answer closed the choice: it is frozen")
			}

			m, seen := pick(t, m, btnStop)

			if _, ok := registrationIn(seen); ok {
				t.Error("a run was registered although the backend or its limit changed")
			}
			if got := m.footer.Text(); got != wantChoiceChangedDev || m.footer.Level() != components.LevelWarning {
				t.Errorf("the footer says %q at %v, want %q at Warn", got, m.footer.Level(), wantChoiceChangedDev)
			}
			nothingRan(t, fake, "the backend of the opening")
			if other != nil {
				nothingRan(t, other, "the backend that answered later")
			}
		})
	}
}

// OC-95 (DEVDESK-998): the frozen cluster of one control plane and three workers is now one of four workers.
func TestAPickOnAClusterThatGainedAWorkerIsRefused(t *testing.T) {
	m, fake := gestureBase(t, 4, rowOf(clusterOf("dev", 4, 0), cluster.OriginDevDesk))
	m = kOpens(t, m, "dev")
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: []ClusterRow{rowOf(clusterOf("dev", 5, 0), cluster.OriginDevDesk)}})

	m, seen := pick(t, m, btnStop)

	if _, ok := registrationIn(seen); ok {
		t.Error("a run was registered for a cluster that is not the one described")
	}
	if got := m.footer.Text(); got != wantChoiceChangedDev || m.footer.Level() != components.LevelWarning {
		t.Errorf("the footer says %q at %v, want %q at Warn", got, m.footer.Level(), wantChoiceChangedDev)
	}
	nothingRan(t, fake, "a cluster that changed")
}
