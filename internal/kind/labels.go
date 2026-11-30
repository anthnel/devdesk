package kind

import "github.com/anthnel/devdesk/internal/cluster"

// The labels the tool puts on the container of every node, measured by OC-58, section 4:
// io.x-k8s.kind.cluster=<name> and io.x-k8s.kind.role=control-plane. Only control-plane was
// measured (a one-node cluster).
const (
	labelCluster = "io.x-k8s.kind.cluster"
	labelRole    = "io.x-k8s.kind.role"
)

// roleOf reads the value of the role label. Only "control-plane" is measured: the other two
// are the tool's own words, and anything else is RoleOther.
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
