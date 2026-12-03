package clustertest_test

import (
	"context"
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// OC-64b (DEVDESK-882): what the fake does to let a test prove that a compensation checks, after the settle,
// that the node of a killed creation did not appear after its delete (the orphan engine client of the
// measurement creates it up to a few seconds after the tool was killed).
//
// Fake.ReappearAfterDelete is the number of successful Delete calls, counted from the first, after each of
// which the named cluster is listed again with ONE stopped control-plane node, whether or not it was listed
// before the call (the late node is made by a process the delete never saw). A Delete that fails (DeleteErr,
// a refused path, an ended context) does not count and makes nothing appear. Zero, the default, is a fake
// that removes for good. The reappearing node is visible to List at once: a test that models "after the
// settle" calls List after Delete.

func TestAFakeThatReappearsListsTheClusterAgainAfterEachOfTheFirstDeletes(t *testing.T) {
	dev := name(t, "dev")
	path := dedicated(t, dev)
	f := clustertest.New(devCluster())
	f.ReappearAfterDelete = 2

	for i := 1; i <= 2; i++ {
		if err := f.Delete(context.Background(), dev, path); err != nil {
			t.Fatalf("Delete %d = %v", i, err)
		}
		listed, err := f.List(context.Background())
		if err != nil || len(listed) != 1 || listed[0].Name != "dev" {
			t.Fatalf("after Delete %d List = (%v, %v), want dev listed again", i, listed, err)
		}
		if nodes := listed[0].Nodes; len(nodes) != 1 || nodes[0].Running || nodes[0].Role != cluster.RoleControlPlane {
			t.Errorf("after Delete %d the nodes are %+v, want ONE stopped control-plane node", i, nodes)
		}
		if listed[0].Ref != dev {
			t.Errorf("after Delete %d Ref = %v, want dev: Delete is addressed by it", i, listed[0].Ref)
		}
	}

	if err := f.Delete(context.Background(), dev, path); err != nil {
		t.Fatalf("Delete 3 = %v", err)
	}
	if got := listedNames(t, f); len(got) != 0 {
		t.Errorf("after Delete 3 List = %v, want none: only the first two deletes are followed by a late node", got)
	}
}

func TestAFakeThatReappearsListsAClusterTheDeleteNeverSaw(t *testing.T) {
	dev := name(t, "dev")
	f := clustertest.New() // the creation was killed before the node existed: nothing to find
	f.ReappearAfterDelete = 1

	if err := f.Delete(context.Background(), dev, dedicated(t, dev)); err != nil {
		t.Fatal(err)
	}
	if got := listedNames(t, f); !slices.Equal(got, []string{"dev"}) {
		t.Errorf("List = %v, want dev: the late node appears although the delete found nothing", got)
	}
	if got := f.DeleteCalls(); got != 1 {
		t.Errorf("DeleteCalls = %d, want 1", got)
	}
}

func TestAFailedDeleteDoesNotConsumeAReappearance(t *testing.T) {
	dev := name(t, "dev")
	path := dedicated(t, dev)
	f := clustertest.New(devCluster())
	f.ReappearAfterDelete = 1
	f.DeleteErr = cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, dev, "", nil)

	if err := f.Delete(context.Background(), dev, path); err == nil {
		t.Fatal("Delete = nil, want DeleteErr")
	}
	if got := listedNames(t, f); !slices.Equal(got, []string{"dev"}) {
		t.Fatalf("List = %v after a failed delete, want the cluster untouched", got)
	}

	f.DeleteErr = nil
	if err := f.Delete(context.Background(), dev, path); err != nil {
		t.Fatal(err)
	}
	if got := listedNames(t, f); !slices.Equal(got, []string{"dev"}) {
		t.Errorf("List = %v after the first successful delete, want dev again: the failed call did not use up the reappearance", got)
	}
}

func TestAFakeThatDoesNotReappearRemovesForGood(t *testing.T) {
	dev := name(t, "dev")
	f := clustertest.New(devCluster())

	if err := f.Delete(context.Background(), dev, dedicated(t, dev)); err != nil {
		t.Fatal(err)
	}
	if got := listedNames(t, f); len(got) != 0 {
		t.Errorf("List = %v, want none: ReappearAfterDelete is zero by default", got)
	}
}
