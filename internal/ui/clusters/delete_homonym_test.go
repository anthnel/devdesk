package clusters

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// OC-65b (DEVDESK-883), security finding (a homonym): the confirmation froze the cluster dev as it was, but a
// list can arrive while it is open, and a cluster of the same name is not necessarily the same cluster (one
// deleted and created again, or another one created by someone else under the name). The name typed is the
// only thing the user confirms, so when the Yes comes the view compares the frozen target with the row of the
// same name in the last list it holds: a row that is gone, a different origin or a different number of nodes
// is a cluster the user did not read about. The confirmation then refuses, says so at Warn, closes, and builds
// no confirmedDeletion; an unchanged row is deleted as before.
//
// The sentence is fixed here (no word of the cluster tool, G10; the name goes through components.Printable):
//
//	Cluster 'dev' changed — open the deletion again
//
// Limit, written and accepted: a cluster of the same name, the same origin and the same number of nodes
// cannot be told apart from the first one by what the list holds.

const msgChangedDev = "Cluster 'dev' changed — open the deletion again"

func TestAChangedClusterIsNotDeletedUnderTheNameOfTheFrozenOne(t *testing.T) {
	devWith := func(running, stopped int, origin cluster.Origin) ClusterRow {
		return rowOf(clusterOf("dev", running, stopped), origin)
	}
	others := func() []ClusterRow {
		return []ClusterRow{rowWith("ci", 0, 2, cluster.OriginOther), rowWith("part", 1, 2, cluster.OriginDevDesk)}
	}
	for _, tc := range []struct {
		name string
		rows []ClusterRow // the list that arrives while the confirmation of dev (DevDesk, 3 nodes) is open
	}{
		{"its row is gone", others()},
		{"the list is empty", nil},
		{"its origin is now another's", append(others(), devWith(3, 0, cluster.OriginOther))},
		{"its origin is now unknown", append(others(), devWith(3, 0, cluster.OriginUnknown))},
		{"it has fewer nodes", append(others(), devWith(2, 0, cluster.OriginDevDesk))},
		{"it has more nodes", append(others(), devWith(3, 1, cluster.OriginDevDesk))},
		{"it has no node", append(others(), devWith(0, 0, cluster.OriginDevDesk))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			m, fake := deleteBase(t, deleteRows()...)
			m = openDelete(t, m, "dev")
			m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: tc.rows})
			if m.deleteModal == nil || m.deleteTarget == nil {
				t.Fatal("setup: the list closed the confirmation: it is frozen, the refusal comes with the answer")
			}

			m = typeText(t, m, "dev")
			m, after := answering(t, m, "enter", "enter")

			if _, ok := firstOf[jobs.StartMsg](after); ok {
				t.Error("a deletion was registered for a cluster that is not the one the confirmation described")
			}
			if len(m.deleting) != 0 {
				t.Errorf("the view holds %v as being deleted", m.deleting)
			}
			if m.deleteModal != nil || m.deleteTarget != nil {
				t.Error("the confirmation is still open after the refusal")
			}
			if got := m.footer.Text(); got != msgChangedDev || m.footer.Level() != components.LevelWarning {
				t.Errorf("the footer says %q at level %v, want %q at Warn", got, m.footer.Level(), msgChangedDev)
			}
			if toolWord.MatchString(m.footer.Text()) {
				t.Errorf("%q names the cluster tool", m.footer.Text())
			}
			noDeletionReached(t, fake)
		})
	}
}

// A refused confirmation is not a dead end: where the cluster is still listed, `D` opens a new one that says
// what it is now.
func TestAfterTheRefusalTheDeletionOpensAgainOnWhatTheClusterIsNow(t *testing.T) {
	useLane(t)
	m, fake := deleteBase(t, deleteRows()...)
	m = openDelete(t, m, "dev")
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: []ClusterRow{rowOf(clusterOf("dev", 2, 0), cluster.OriginDevDesk)}})
	m = typeText(t, m, "dev")
	m, _ = answering(t, m, "enter", "enter")
	if m.deleteModal != nil {
		t.Fatal("setup: the confirmation is still open")
	}

	m = openDelete(t, m, "dev")
	if text := joined(m.Render()); !strings.Contains(text, "Its 2 nodes, the workloads they run and their data are destroyed.") {
		t.Errorf("the new confirmation does not say the cluster has 2 nodes now:\n%s", stripped(m.Render()))
	}
	m, start := confirmDeletion(t, m, "dev")
	if got := start.Run.Items[0].Target; got != "cluster:dev" {
		t.Errorf("the deletion is registered on %q, want cluster:dev", got)
	}
	noDeletionReached(t, fake)
}

// What does not touch dev does not stop its deletion: a list where only the others changed, with the row of
// dev equal to the frozen one, deletes as before.
func TestAListThatLeavesTheClusterAsItWasStillDeletesIt(t *testing.T) {
	useLane(t)
	m, fake := deleteBase(t, deleteRows()...)
	m = openDelete(t, m, "dev")
	rows := []ClusterRow{
		rowWith("ci", 0, 5, cluster.OriginDevDesk), rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk), rowWith("new", 1, 0, cluster.OriginOther),
	}
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rows})
	m, start := confirmDeletion(t, m, "dev")
	if got := start.Run.Items[0].Target; got != "cluster:dev" {
		t.Errorf("the deletion is registered on %q, want cluster:dev", got)
	}
	if m.footer.IsSet() {
		t.Errorf("the footer says %q for a deletion that went ahead", m.footer.Text())
	}
	noDeletionReached(t, fake)
}
