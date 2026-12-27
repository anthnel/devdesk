package kind

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/enginefixture"
)

// A second real cluster, with workers, from its creation to its deletion, stopped and started in between. It runs after the lifecycle (file
// order), whose cluster is deleted by then: one real cluster at a time, two per run.
func TestContractClusterWorkers(t *testing.T) {
	c := requireEngine(t)
	ctx, cancel := c.context(30 * time.Minute)
	defer cancel()
	var (
		before  enginefixture.Exchange
		req     cluster.Request
		volumes int
	)

	if !t.Run("create-workers", func(t *testing.T) {
		c := c.in(t)
		var (
			list []cluster.Cluster
			err  error
		)
		before = c.observe("get", func() { list, err = c.b.List(ctx) })
		if err != nil {
			t.Fatalf("List() = %v", err)
		}
		if err := requireSentinelListed(list, c.s.RunID); err != nil {
			t.Fatal(err)
		}
		c.requireOnlyTheSentinel(list)
		req = c.requestWorkers("w", contractWorkers)
		volumes = c.nodeVolumes()
		start := time.Now()
		_, err = c.createRecorded("create-workers", "the creation of a cluster with workers, from the default profile", req)
		if err != nil {
			t.Fatalf("Create() = %v", err)
		}
		t.Logf("creation took %s", time.Since(start)) // every attempt included
		info, statErr := os.Lstat(req.Kubeconfig)     // by size only, never read (D194)
		switch {
		case statErr != nil:
			t.Errorf("the dedicated kubeconfig is not there: %v", statErr)
		case !info.Mode().IsRegular() || info.Mode().Perm() != 0o600:
			t.Errorf("the dedicated kubeconfig has mode %v, want a regular file of 0600", info.Mode())
		case info.Size() <= cluster.ResidueMaxBytes:
			t.Errorf("the dedicated kubeconfig has %d bytes, want more than %d", info.Size(), cluster.ResidueMaxBytes)
		}
	}) {
		return
	}

	if !t.Run("list-workers", func(t *testing.T) {
		c := c.in(t)
		var (
			list []cluster.Cluster
			err  error
		)
		c.exchange("list-workers", "the list with a cluster with workers and the node sentinel", "get", nil, func() { list, err = c.b.List(ctx) })
		if err != nil {
			t.Fatalf("List() = %v", err)
		}
		i := slices.IndexFunc(list, func(l cluster.Cluster) bool { return l.Name == req.Name.String() })
		if i < 0 {
			t.Fatalf("List() = %d cluster(s), none is %s", len(list), req.Name)
		}
		var controlPlanes, workers int
		for _, n := range list[i].Nodes {
			if !n.Running {
				t.Errorf("node %+v is not running", n)
			}
			switch n.Role {
			case cluster.RoleControlPlane:
				controlPlanes++
				var api bool
				for _, p := range n.HostPorts {
					api = api || (p.Address.IsLoopback() && p.Port != 0)
					if !p.Address.IsLoopback() {
						t.Errorf("the control plane publishes %+v outside the loopback", p)
					}
				}
				if !api {
					t.Errorf("the control plane publishes %+v, want the API server on the loopback", n.HostPorts)
				}
			case cluster.RoleWorker:
				workers++
				if len(n.HostPorts) != 0 {
					t.Errorf("a worker publishes %+v, want no host port", n.HostPorts)
				}
			}
		}
		if len(list[i].Nodes) != 1+contractWorkers || controlPlanes != 1 || workers != contractWorkers {
			t.Errorf("nodes of %s = %+v, want 1 control plane and %d worker(s)", req.Name, list[i].Nodes, contractWorkers)
		}
	}) {
		return
	}

	// Stop and start run no cluster tool: they keep no fixture, the assertions are their evidence.
	var (
		apiPorts []cluster.HostPort // of the control plane, as listed before the stop
		file     os.FileInfo        // the dedicated kubeconfig before the stop, never read (D194)
	)
	if !t.Run("stop-workers", func(t *testing.T) {
		c := c.in(t)
		stopper := c.stopper()
		apiPorts = c.controlPlanePorts(c.nodesOfRun(ctx, req.Name))
		info, err := os.Lstat(req.Kubeconfig)
		if err != nil {
			t.Fatalf("the dedicated kubeconfig: %v", err)
		}
		file = info
		stopCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		start := time.Now()
		if err := stopper.Stop(stopCtx, req.Name); err != nil {
			t.Fatalf("Stop() = %v", err)
		}
		t.Logf("stop took %s", time.Since(start))
		nodes := c.nodesOfRun(ctx, req.Name)
		if len(nodes) != 1+contractWorkers {
			t.Errorf("%d node(s) after the stop, want %d", len(nodes), 1+contractWorkers)
		}
		for _, n := range nodes {
			if n.Running {
				t.Errorf("node %+v still runs after the stop", n)
			}
		}
		if !c.sentinelRuns() {
			t.Error("the node sentinel is not running after the stop of the cluster of the run")
		}
		c.requireSameFile(file, req.Kubeconfig)
	}) {
		return
	}

	if !t.Run("start-workers", func(t *testing.T) {
		c := c.in(t)
		stopper := c.stopper()
		startCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		defer cancel()
		start := time.Now()
		if err := stopper.Start(startCtx, req.Name); err != nil {
			t.Fatalf("Start() = %v", err)
		}
		t.Logf("start took %s", time.Since(start))
		nodes := c.nodesOfRun(ctx, req.Name)
		var controlPlanes, workers int
		for _, n := range nodes {
			if !n.Running {
				t.Errorf("node %+v is not running after the start", n)
			}
			switch n.Role {
			case cluster.RoleControlPlane:
				controlPlanes++
			case cluster.RoleWorker:
				workers++
				if len(n.HostPorts) != 0 {
					t.Errorf("a worker publishes %+v, want no host port", n.HostPorts)
				}
			}
		}
		if len(nodes) != 1+contractWorkers || controlPlanes != 1 || workers != contractWorkers {
			t.Errorf("nodes after the start = %+v, want 1 control plane and %d worker(s)", nodes, contractWorkers)
		}
		if got := c.controlPlanePorts(nodes); !slices.Equal(got, apiPorts) {
			t.Errorf("the control plane publishes %+v after the start, %+v before the stop", got, apiPorts)
		}
		c.requireSameFile(file, req.Kubeconfig)
	}) {
		return
	}

	t.Run("delete-workers", func(t *testing.T) {
		c := c.in(t)
		var err error
		c.exchange("delete-workers", "the deletion of a cluster with workers", "delete", sameDeletedNodes, func() { err = c.b.Delete(ctx, req.Name, req.Kubeconfig) })
		if err != nil {
			t.Fatalf("Delete() = %v", err)
		}
		if _, err := os.Lstat(req.Kubeconfig); !os.IsNotExist(err) {
			t.Errorf("the dedicated kubeconfig is still there after the deletion: %v", err)
		}
		if msg, enforced := volumesLeftBehind(c.s.Engine.Tool, volumes, c.nodeVolumes()); msg != "" {
			if enforced {
				t.Error(msg)
			} else {
				t.Logf("%s (not enforced on %s)", msg, c.s.Engine.Tool)
			}
		}
		var list []cluster.Cluster
		after := c.observe("get", func() { list, err = c.b.List(ctx) })
		if err != nil {
			t.Fatalf("List() = %v", err)
		}
		if slices.ContainsFunc(list, func(l cluster.Cluster) bool { return l.Name == req.Name.String() }) {
			t.Errorf("%s is still listed after its deletion", req.Name)
		}
		if err := requireSentinelListed(list, c.s.RunID); err != nil {
			t.Error(err)
		}
		if string(after.Stdout) != string(before.Stdout) {
			t.Errorf("the list after the deletion differs from the list before the creation: %q, %q", after.Stdout, before.Stdout)
		}
		if !c.sentinelRuns() {
			t.Error("the node sentinel is not running after the deletion of the cluster of the run")
		}
	})
}
