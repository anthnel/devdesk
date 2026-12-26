package cluster

import "slices"

// PowerShape is a cluster as stop and start see it: its nodes by role.
// Others counts the load balancer and any unknown role.
type PowerShape struct{ ControlPlanes, Workers, Others int }

// PowerRefusal says why a backend cannot stop and start a cluster of a shape; PowerFits is none.
type PowerRefusal int

// The refusals, in the order PowerRefusalFor checks them.
const (
	PowerFits PowerRefusal = iota
	PowerNotDeclared
	PowerNoNode
	PowerSeveralControlPlanes
	PowerOtherRoles
	PowerTooManyNodes
)

// ShapeOfNodes is the shape of a listed cluster.
func ShapeOfNodes(nodes []Node) PowerShape {
	var s PowerShape
	for _, n := range nodes {
		switch n.Role {
		case RoleControlPlane:
			s.ControlPlanes++
		case RoleWorker:
			s.Workers++
		default:
			s.Others++
		}
	}
	return s
}

// PowerShape is the shape of a profile. A profile has no load balancer node: the tool adds it.
func (p Profile) PowerShape() PowerShape {
	controlPlanes, workers := p.Topology()
	return PowerShape{ControlPlanes: controlPlanes, Workers: workers}
}

// Nodes is the number of nodes of the shape.
func (s PowerShape) Nodes() int { return s.ControlPlanes + s.Workers + s.Others }

// PowerRefusalFor says why a cluster of this shape cannot be stopped and started, checked in the order of the
// PowerRefusal constants. A limit of zero and a nil PowerRoles limit nothing.
func (c Capabilities) PowerRefusalFor(s PowerShape) PowerRefusal {
	switch {
	case !c.Supports(OpStop) || !c.Supports(OpStart):
		return PowerNotDeclared
	case s.Nodes() == 0:
		return PowerNoNode
	case c.PowerMaxControlPlanes > 0 && s.ControlPlanes > c.PowerMaxControlPlanes:
		return PowerSeveralControlPlanes
	case !c.handlesRoles(s):
		return PowerOtherRoles
	case c.PowerMaxNodes > 0 && s.Nodes() > c.PowerMaxNodes:
		return PowerTooManyNodes
	}
	return PowerFits
}

// handlesRoles reports whether PowerRoles covers every node of the shape. The shape does not say which role
// Others holds, so a declared list never covers them.
func (c Capabilities) handlesRoles(s PowerShape) bool {
	if c.PowerRoles == nil {
		return true
	}
	return s.Others == 0 &&
		(s.ControlPlanes == 0 || slices.Contains(c.PowerRoles, RoleControlPlane)) &&
		(s.Workers == 0 || slices.Contains(c.PowerRoles, RoleWorker))
}
