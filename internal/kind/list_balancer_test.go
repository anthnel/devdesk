package kind

import (
	"context"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-59b3b (DEVDESK-970), step B4 (plan E47, E48): a cluster with two control planes has a third
// container, the load balancer of the tool (probe of OC-58, section 10): `<name>-external-load-balancer`,
// labelled with the cluster and with the role `external-load-balancer`, and it is the balancer that
// publishes the API port, not a control plane. List needs no change for it (nodeOf reads the bindings of
// every node, roleOf knows the role); these tests pin that, so a later change cannot lose it. They are
// green before the code of Create is written: they are the non-regression of the third node.

func TestListShowsTheLoadBalancerAndItsAPIPort(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := []nodeCtr{
			{nodeID(1), "dev-control-plane", "running", "dev", "control-plane", nil},
			{nodeID(2), "dev-control-plane2", "running", "dev", "control-plane", nil},
			{nodeID(3), "dev-external-load-balancer", "running", "dev", "external-load-balancer", api("127.0.0.1", "36331")},
		}
		install(t, shape, append(engineReads(shape, nodes), getClusters(shape, "dev\n")))

		got, err := open(t, shape).List(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		if len(got) != 1 || got[0].Name != "dev" || len(got[0].Nodes) != 3 {
			t.Fatalf("clusters = %+v, want one cluster of three nodes", got)
		}
		wantNames := []string{"dev-control-plane", "dev-control-plane2", "dev-external-load-balancer"}
		wantRoles := []cluster.Role{cluster.RoleControlPlane, cluster.RoleControlPlane, cluster.RoleLoadBalancer}
		for i, n := range got[0].Nodes {
			if n.Name != wantNames[i] || n.Role != wantRoles[i] || !n.Running {
				t.Errorf("node %d = %+v, want %s (%s, running), sorted by name", i, n, wantNames[i], wantRoles[i])
			}
		}
		if hp := got[0].Nodes[2].HostPorts; !sameHostPorts(hp, []cluster.HostPort{hostPort("127.0.0.1", 36331)}) {
			t.Errorf("the balancer publishes %+v, want the API port 127.0.0.1:36331/tcp", hp)
		}
		for _, n := range got[0].Nodes[:2] {
			if len(n.HostPorts) != 0 {
				t.Errorf("%s publishes %+v: the API port is the balancer's", n.Name, n.HostPorts)
			}
		}
		if got[0].State() != cluster.StateRunning {
			t.Errorf("State = %v, want running", got[0].State())
		}
	})
}

// The balancer carries the label of the cluster, so the engine views of OC-62 attribute its container
// to the cluster (the tool finds its nodes by `label=<cluster key>=<name>`, probe section 4).
func TestOwnsContainerRecognisesTheLoadBalancer(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		b := open(t, shape)
		name, ok := b.OwnsContainer(map[string]string{labelCluster: "dev", labelRole: "external-load-balancer"})
		if !ok || name != "dev" {
			t.Errorf("OwnsContainer(balancer) = (%q, %v), want (dev, true)", name, ok)
		}
		if _, ok := b.OwnsContainer(map[string]string{labelRole: "external-load-balancer"}); ok {
			t.Error("a container with a role and no cluster label is owned")
		}
	})
}

// One of the three nodes stopped: the cluster is partial, the balancer counts like the others.
func TestAStoppedLoadBalancerMakesAPartialCluster(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := []nodeCtr{
			{nodeID(1), "dev-control-plane", "running", "dev", "control-plane", nil},
			{nodeID(2), "dev-control-plane2", "running", "dev", "control-plane", nil},
			{nodeID(3), "dev-external-load-balancer", "exited", "dev", "external-load-balancer", api("127.0.0.1", "36331")},
		}
		install(t, shape, append(engineReads(shape, nodes), getClusters(shape, "dev\n")))

		got, err := open(t, shape).List(context.Background())
		if err != nil || len(got) != 1 {
			t.Fatalf("List = %v, %v", got, err)
		}
		if got[0].State() != cluster.StatePartial {
			t.Errorf("State = %v, want partial", got[0].State())
		}
		// A stopped node keeps the port it published (HostConfig).
		if hp := got[0].Nodes[2].HostPorts; len(hp) != 1 {
			t.Errorf("the stopped balancer publishes %+v, want its API port", hp)
		}
	})
}
