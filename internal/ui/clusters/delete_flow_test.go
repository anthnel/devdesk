package clusters

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/jobs"
)

// OC-65b (DEVDESK-883), step B3, the whole path of the view: D, the name typed again, enter twice, the lane,
// Backend.Delete exactly once on the frozen name with the dedicated kubeconfig, the bilan, the list read
// again. The router half is internal/app/cluster_delete_modal_test.go.

// flowModel is a model that knows the registry (the context of the router) and the rows, on a fake that holds
// the clusters of rows.
func flowModel(t *testing.T, names ...string) (Model, *clustertest.Fake) {
	t.Helper()
	useLane(t)
	var clusters []cluster.Cluster
	var rows []ClusterRow
	for _, n := range names {
		clusters = append(clusters, clusterOf(n, 1, 0))
		rows = append(rows, rowWith(n, 1, 0, cluster.OriginDevDesk))
	}
	fake := fakeBackend(clusters...)
	return settled(t, fake, rows...), fake
}

// runDeletion takes a registration through the lane and the backend, as the router does, and returns the
// outcome.
func runDeletion(t *testing.T, start jobs.StartMsg) ClusterDeletedMsg {
	t.Helper()
	return deletedBy(t, deletionStartedBy(t, start))
}

// Criteria 3 and 4: from the key to the bilan, one Delete, the name of the row, the dedicated kubeconfig and
// nothing else, then the list without the row.
func TestADeletionFromTheKeyToTheBilan(t *testing.T) {
	home := t.TempDir()
	useHome(t, home, nil)
	m, fake := flowModel(t, "dev", "prod")

	m = openDelete(t, m, "dev")
	m, start := confirmDeletion(t, m, "dev")
	if fake.DeleteCalls() != 0 {
		t.Fatal("the backend was reached before the router ran the registration")
	}
	deleted := runDeletion(t, start)
	if deleted.Err != nil {
		t.Fatalf("Delete = %v", deleted.Err)
	}

	calls := fake.Calls()
	if len(calls) != 1 {
		t.Fatalf("the backend was called %d times (%v), want exactly one Delete", len(calls), calls)
	}
	if want := (clustertest.Call{Op: cluster.OpDelete, Name: "dev", Kubeconfig: dedicatedPath(home, "dev")}); calls[0] != want {
		t.Errorf("the call is %+v, want %+v: one cluster, its own kubeconfig, never ~/.kube/config", calls[0], want)
	}

	m, cmd := step(t, m, deleted)
	if got := m.footer.Text(); got != "Deleted cluster 'dev'" {
		t.Errorf("the bilan is %q, want %q", got, "Deleted cluster 'dev'")
	}
	m, _ = run(t, m, cmd)
	if names := namesOf(m); len(names) != 1 || names[0] != "prod" {
		t.Errorf("the rows after the read are %v, want only prod: the line of the deleted cluster is gone, the other is untouched", names)
	}
	if !laneIsFree(t) {
		t.Error("the lane is still held after the deletion")
	}
}

func TestACancelledConfirmationStartsNoDeletionEvenWhenTheFlowWouldHaveSucceeded(t *testing.T) {
	m, fake := flowModel(t, "dev", "prod")
	m = openDelete(t, m, "dev")
	m = typeText(t, m, "dev")
	m, after := answering(t, m, "enter", "esc")
	if _, ok := firstOf[jobs.StartMsg](after); ok {
		t.Error("esc on the action registered a deletion")
	}
	if m.deleteModal != nil {
		t.Error("the confirmation is still open")
	}
	noDeletionReached(t, fake)
}

// The name is free after the deletion: the creation form proposes it again, and does not refuse it for a
// kubeconfig the deletion removed.
func TestTheCreationFormFreesTheNameAfterADeletion(t *testing.T) {
	useLane(t)
	useReadDedicated(t, func(string) (map[string]cluster.DedicatedFile, error) { return nil, nil })
	isolateHome(t)
	fake := formBackend(clusterOf("dev", 1, 0), clusterOf("prod", 1, 0))
	m := readyOn(t, nil, fake, rowWith("dev", 1, 0, cluster.OriginDevDesk), rowWith("prod", 1, 0, cluster.OriginDevDesk))
	m = fed(t, m)

	m = openDelete(t, m, "dev")
	m, start := confirmDeletion(t, m, "dev")
	deleted := runDeletion(t, start)
	m, cmd := step(t, m, deleted)
	m, _ = run(t, m, cmd)
	if names := namesOf(m); len(names) != 1 || names[0] != "prod" {
		t.Fatalf("setup: the rows are %v, want only prod", names)
	}

	m = openedChecked(t, m)
	if got := m.form.name.Value(); got != "dev" {
		t.Errorf("the creation form proposes %q after dev was deleted, want dev", got)
	}
	if errs := m.nameErrors("dev"); len(errs) != 0 {
		t.Errorf("the name dev is refused after its deletion: %v", errs)
	}
}

// After a deletion the cursor stays on the neighbour of the row that went, never on the top of the list; and
// a cursor the user moved meanwhile is not moved back.
func TestTheCursorStaysOnTheNeighbourAfterADeletion(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rows  []string
		onto  string   // the row the cursor is on when the confirmation opens
		move  []string // keys pressed while the deletion runs
		after string   // the row the cursor is on once the list came back
	}{
		{"the next row takes the place", []string{"a-1", "dev", "prod"}, "dev", nil, "prod"},
		{"the last row leaves the one before", []string{"a-1", "b", "dev"}, "dev", nil, "b"},
		{"a cursor the user moved stays where it was put", []string{"a-1", "dev", "prod"}, "dev", []string{"up"}, "a-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, fake := flowModel(t, tc.rows...)
			m = openDelete(t, m, tc.onto)
			m, start := confirmDeletion(t, m, tc.onto)
			for _, k := range tc.move {
				m, _ = press(t, m, k)
			}
			deleted := runDeletion(t, start)
			m, cmd := step(t, m, deleted)
			m, _ = run(t, m, cmd)
			for _, n := range namesOf(m) {
				if n == tc.onto {
					t.Fatalf("setup: %s is still listed (%v) after %d calls", tc.onto, namesOf(m), len(fake.Calls()))
				}
			}
			row, ok := m.table.Selected()
			if !ok || row.Cluster.Name != tc.after {
				t.Errorf("the cursor is on %q (%v), want %q", row.Cluster.Name, ok, tc.after)
			}
		})
	}
}

// Rule 110: nothing of the flow reads the machine in Update, whatever the number of rows.
func TestTheFlowReadsNothingInUpdate(t *testing.T) {
	m, fake := flowModel(t, "dev", "prod")
	reads := fake.ListCalls()
	m = openDelete(t, m, "dev")
	_, _ = confirmDeletion(t, m, "dev")
	if fake.ListCalls() != reads || fake.DeleteCalls() != 0 || len(fake.Calls()) != 0 {
		t.Errorf("the flow reached the backend inside Update: %d reads, %d deletes", fake.ListCalls()-reads, fake.DeleteCalls())
	}
}
