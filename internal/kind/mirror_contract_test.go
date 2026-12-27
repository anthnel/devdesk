package kind

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// A real cluster with a registry directory (OC-90): the nodes read it without any patch of their runtime, on the
// control plane and on the worker. It runs after the lifecycle (file order), whose cluster is deleted by then: one
// real cluster at a time. The probe is behavioural, the runtime does not report the directory it reads
// (docs/measurements/2026-12-27-cluster-registry-mirror.md). No image is pulled: nothing listens on port 9.
func TestContractClusterMirror(t *testing.T) {
	c := requireEngine(t)
	ctx, cancel := c.context(30 * time.Minute)
	defer cancel()
	var req cluster.Request

	if !t.Run("create-mirror", func(t *testing.T) {
		c := c.in(t)
		var (
			list []cluster.Cluster
			err  error
		)
		c.observe("get", func() { list, err = c.b.List(ctx) })
		if err != nil {
			t.Fatalf("List() = %v", err)
		}
		if err := requireSentinelListed(list, c.s.RunID); err != nil {
			t.Fatal(err)
		}
		c.requireOnlyTheSentinel(list)
		req = c.requestMirror("m")
		if _, err := c.createRecorded("create-mirror", "the creation of a cluster with a registry directory on every node", req); err != nil {
			t.Fatalf("Create() = %v", err)
		}
	}) {
		return
	}

	t.Run("read-mirror", func(t *testing.T) {
		c := c.in(t)
		nodes := c.nodesOfRun(ctx, req.Name)
		if len(nodes) != 1+contractWorkers {
			t.Fatalf("%d node(s), want %d", len(nodes), 1+contractWorkers)
		}
		for _, role := range []cluster.Role{cluster.RoleControlPlane, cluster.RoleWorker} {
			if !slices.ContainsFunc(nodes, func(n cluster.Node) bool { return n.Role == role }) {
				t.Errorf("no node of role %v in %+v", role, nodes)
			}
		}
		for _, n := range nodes {
			c.requireReadOnlyMount(ctx, n.ContainerID, mirrorNodePath, req.Profile.Registries[0].ConfigDir)
			c.requireMirrorRead(ctx, n.ContainerID)
		}
	})

	t.Run("delete-mirror", func(t *testing.T) {
		c := c.in(t)
		var err error
		c.observe("delete", func() { err = c.b.Delete(ctx, req.Name, req.Kubeconfig) })
		if err != nil {
			t.Fatalf("Delete() = %v", err)
		}
		if _, err := os.Lstat(req.Kubeconfig); !os.IsNotExist(err) {
			t.Errorf("the dedicated kubeconfig is still there after the deletion: %v", err)
		}
		var list []cluster.Cluster
		c.observe("get", func() { list, err = c.b.List(ctx) })
		if err != nil {
			t.Fatalf("List() = %v", err)
		}
		c.requireOnlyTheSentinel(list)
		if !c.sentinelRuns() {
			t.Error("the node sentinel is not running after the deletion of the cluster of the run")
		}
	})
}
