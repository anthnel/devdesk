package cluster_test

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-95 (DEVDESK-998): a cluster is judged for stop and start on its SHAPE, the nodes by role, never on the
// number of its containers: a profile of three control planes has a load balancer (four containers) and two
// control planes have one too (three).

const (
	cp    = cluster.RoleControlPlane
	wk    = cluster.RoleWorker
	lb    = cluster.RoleLoadBalancer
	other = cluster.RoleOther
)

// multiCaps is the declaration of a backend that stops one control plane and up to three workers.
func multiCaps() cluster.Capabilities {
	c := testedCaps(cluster.OpDetect, cluster.OpList, cluster.OpStop, cluster.OpStart)
	c.PowerMaxNodes = 4
	c.PowerMaxControlPlanes = 1
	c.PowerRoles = []cluster.Role{cp, wk}
	return c
}

func nodesOfRoles(roles ...cluster.Role) []cluster.Node {
	var out []cluster.Node
	for _, r := range roles {
		out = append(out, cluster.Node{Role: r})
	}
	return out
}

func TestShapeOfNodesCountsByRole(t *testing.T) {
	for _, tc := range []struct {
		name  string
		roles []cluster.Role
		want  cluster.PowerShape
	}{
		{"no node", nil, cluster.PowerShape{}},
		{"one control plane", []cluster.Role{cp}, cluster.PowerShape{ControlPlanes: 1}},
		{"with workers", []cluster.Role{wk, cp, wk}, cluster.PowerShape{ControlPlanes: 1, Workers: 2}},
		{"balancer and unknown", []cluster.Role{cp, cp, lb, other, "new"}, cluster.PowerShape{ControlPlanes: 2, Others: 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := cluster.ShapeOfNodes(nodesOfRoles(tc.roles...))
			if got != tc.want {
				t.Errorf("ShapeOfNodes = %+v, want %+v", got, tc.want)
			}
			if got.Nodes() != len(tc.roles) {
				t.Errorf("Nodes() = %d, want %d", got.Nodes(), len(tc.roles))
			}
		})
	}
}

func TestPowerRefusalForJudgesTheShape(t *testing.T) {
	for _, tc := range []struct {
		name  string
		roles []cluster.Role
		want  cluster.PowerRefusal
	}{
		{"one node", []cluster.Role{cp}, cluster.PowerFits},
		{"three workers", []cluster.Role{cp, wk, wk, wk}, cluster.PowerFits},
		{"four workers", []cluster.Role{cp, wk, wk, wk, wk}, cluster.PowerTooManyNodes},
		{"two control planes and a balancer", []cluster.Role{cp, cp, lb}, cluster.PowerSeveralControlPlanes},
		{"three control planes and a balancer, four containers", []cluster.Role{cp, cp, cp, lb}, cluster.PowerSeveralControlPlanes},
		{"a balancer", []cluster.Role{cp, lb}, cluster.PowerOtherRoles},
		{"an unknown role", []cluster.Role{cp, other}, cluster.PowerOtherRoles},
		{"no node", nil, cluster.PowerNoNode},
		// The backend's own "no control-plane node" refusal is not a matter of shape.
		{"a worker alone", []cluster.Role{wk}, cluster.PowerFits},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := cluster.ShapeOfNodes(nodesOfRoles(tc.roles...))
			if got := multiCaps().PowerRefusalFor(s); got != tc.want {
				t.Errorf("PowerRefusalFor(%+v) = %d, want %d", s, got, tc.want)
			}
			if got := multiCaps().CanStopStart(s); got != (tc.want == cluster.PowerFits) {
				t.Errorf("CanStopStart(%+v) = %v, want %v", s, got, tc.want == cluster.PowerFits)
			}
		})
	}
}

func TestTheShapeOfAProfile(t *testing.T) {
	profile := func(roles ...cluster.Role) cluster.Profile {
		var p cluster.Profile
		for _, r := range roles {
			p.Nodes = append(p.Nodes, cluster.NodeSpec{Role: r})
		}
		return p
	}
	for _, tc := range []struct {
		name  string
		p     cluster.Profile
		shape cluster.PowerShape
		want  cluster.PowerRefusal
	}{
		{"no node is one control plane", cluster.Profile{}, cluster.PowerShape{ControlPlanes: 1}, cluster.PowerFits},
		{"three workers", profile().WithWorkers(3), cluster.PowerShape{ControlPlanes: 1, Workers: 3}, cluster.PowerFits},
		{"three control planes", profile(cp, cp, cp), cluster.PowerShape{ControlPlanes: 3}, cluster.PowerSeveralControlPlanes},
		{"four workers", profile(cp, wk, wk, wk, wk), cluster.PowerShape{ControlPlanes: 1, Workers: 4}, cluster.PowerTooManyNodes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.p.PowerShape(); got != tc.shape {
				t.Errorf("PowerShape() = %+v, want %+v", got, tc.shape)
			}
			if got := multiCaps().PowerRefusalFor(tc.p.PowerShape()); got != tc.want {
				t.Errorf("PowerRefusalFor = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestPowerRefusalForWithoutLimitsAndWithoutTheOperations(t *testing.T) {
	big := cluster.PowerShape{ControlPlanes: 3, Workers: 9, Others: 2}
	unlimited := testedCaps(cluster.OpStop, cluster.OpStart)
	if got := unlimited.PowerRefusalFor(big); got != cluster.PowerFits {
		t.Errorf("no limit declared: %d, want PowerFits", got)
	}
	if got := unlimited.PowerRefusalFor(cluster.PowerShape{}); got != cluster.PowerNoNode {
		t.Errorf("no limit, no node: %d, want PowerNoNode", got)
	}
	for name, ops := range map[string][]cluster.Operation{
		"no stop": {cluster.OpStart}, "no start": {cluster.OpStop}, "neither": {cluster.OpList},
	} {
		caps := testedCaps(ops...)
		for _, s := range []cluster.PowerShape{big, {}, {ControlPlanes: 1}} {
			if got := caps.PowerRefusalFor(s); got != cluster.PowerNotDeclared {
				t.Errorf("%s, %+v: %d, want PowerNotDeclared (checked first)", name, s, got)
			}
		}
	}
}
