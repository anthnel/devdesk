package clustertest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// OC-95 (DEVDESK-998): the fake refuses by the SHAPE of the cluster, like the real backend.
func TestTheStoppingFakeRefusesByShape(t *testing.T) {
	shaped := func(t *testing.T, n string, roles ...cluster.Role) cluster.Cluster {
		c := cluster.Cluster{Name: n, Ref: name(t, n)}
		for _, r := range roles {
			c.Nodes = append(c.Nodes, cluster.Node{Name: n, Role: r, Running: true})
		}
		return c
	}
	const cp, wk, lb = cluster.RoleControlPlane, cluster.RoleWorker, cluster.RoleLoadBalancer
	s := clustertest.NewStopping(
		shaped(t, "multi", cp, wk, wk, wk),
		shaped(t, "ha", cp, cp, lb), // within four containers
		shaped(t, "balanced", cp, lb),
	)
	s.Caps.PowerMaxNodes = 4
	s.Caps.PowerMaxControlPlanes = 1
	s.Caps.PowerRoles = []cluster.Role{cp, wk}

	for _, refused := range []string{"ha", "balanced"} {
		if err := s.Stop(context.Background(), name(t, refused)); !errors.Is(err, cluster.ErrClusterNotSupported) {
			t.Errorf("Stop(%s) = %v, want ErrClusterNotSupported", refused, err)
		}
	}
	if err := s.Stop(context.Background(), name(t, "multi")); err != nil {
		t.Errorf("Stop(multi) = %v", err)
	}
}
