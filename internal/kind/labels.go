package kind

import "github.com/anthnel/devdesk/internal/cluster"

// The labels the tool puts on the container of every node, measured by OC-58, section 4 and probe
// section 10: io.x-k8s.kind.cluster=<name> and io.x-k8s.kind.role=<role>.
const (
	labelCluster = "io.x-k8s.kind.cluster"
	labelRole    = "io.x-k8s.kind.role"
)

// roleOf reads the value of the role label: the three roles are measured (a cluster of two
// control planes has a third container, the load balancer, which carries the cluster label and
// publishes the API port), and anything else is RoleOther.
func roleOf(value string) cluster.Role {
	switch value {
	case "control-plane":
		return cluster.RoleControlPlane
	case "worker":
		return cluster.RoleWorker
	case "external-load-balancer":
		return cluster.RoleLoadBalancer
	}
	return cluster.RoleOther
}
