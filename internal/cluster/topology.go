package cluster

import "slices"

// MaxFormWorkers is the most workers the creation form offers (OC-91: the user's decision, not measured).
const MaxFormWorkers = 3

// Topology counts the nodes of p by role; a profile with no node is one control-plane.
func (p Profile) Topology() (controlPlanes, workers int) {
	if len(p.Nodes) == 0 {
		return 1, 0
	}
	for _, n := range p.Nodes {
		switch n.Role {
		case RoleControlPlane:
			controlPlanes++
		case RoleWorker:
			workers++
		}
	}
	return controlPlanes, workers
}

// WorkersEditable reports whether the form may override the workers of p: one control-plane and at most
// MaxFormWorkers workers.
func (p Profile) WorkersEditable() bool {
	cp, w := p.Topology()
	return cp == 1 && w <= MaxFormWorkers
}

// WithWorkers returns a copy of p with n workers; p is never modified. When p is not editable, or n is
// outside 0..MaxFormWorkers, or n is p's own count, the copy is p as written. Otherwise the control-plane
// comes first, then the first own workers of p, then added ones with the image of the control-plane.
func (p Profile) WithWorkers(n int) Profile {
	out := p.Clone()
	if _, own := p.Topology(); !p.WorkersEditable() || n < 0 || n > MaxFormWorkers || n == own {
		return out
	}
	controlPlane := NodeSpec{Role: RoleControlPlane}
	if i := slices.IndexFunc(p.Nodes, func(s NodeSpec) bool { return s.Role == RoleControlPlane }); i >= 0 {
		controlPlane = p.Nodes[i]
	}
	nodes := []NodeSpec{controlPlane}
	for _, s := range p.Nodes {
		if s.Role == RoleWorker && len(nodes) <= n {
			nodes = append(nodes, s)
		}
	}
	for len(nodes) <= n {
		nodes = append(nodes, NodeSpec{Role: RoleWorker, Image: controlPlane.Image})
	}
	out.Nodes = nodes
	return out
}
