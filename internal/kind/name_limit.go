package kind

import "github.com/anthnel/devdesk/internal/cluster"

// nameLimitWithBalancer is the longest name of a cluster that has a load balancer node. The tool
// adds one from two control planes, and its host name is <name>-external-load-balancer: 23
// characters after the name, so 40 is the longest name whose balancer fits a 63-byte host name
// (probe of OC-58, section 10). 41 to 48 may work (the engine accepted 41, not measured to the
// end): 40 is the careful figure, and a backend can raise it without a migration since the name
// of a cluster that exists is never judged again.
const nameLimitWithBalancer = 40

var _ cluster.NameLimiter = (*Backend)(nil)

// NameLimit is the longest name the profile accepts (cluster.CheckNameLimit): MaxNameLength for
// a cluster with one control plane (<name>-control-plane must fit), nameLimitWithBalancer from
// two control planes. Workers do not count (-workerN is shorter than -control-plane), a profile
// with no node is one control plane, and there is no tier between the two: the balancer does not
// exist with one control plane.
func (b *Backend) NameLimit(p cluster.Profile) int {
	planes := 0
	for _, n := range p.Nodes {
		if n.Role == cluster.RoleControlPlane {
			planes++
		}
	}
	if planes >= 2 {
		return nameLimitWithBalancer
	}
	return cluster.MaxNameLength
}
