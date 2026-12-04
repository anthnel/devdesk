package cluster

import "fmt"

// HolderKind says who holds a host port a profile publishes (OC-61b2). The zero value is "unknown"
// and has no sentence: nothing is invented for a holder this code does not know.
type HolderKind int

const (
	// HolderProxy is DevDesk's own proxy of named forward routes (network.proxy_port).
	HolderProxy HolderKind = iota + 1
	// HolderCluster is a node of a cluster that is already listed.
	HolderCluster
	// HolderMachine is any other socket of this machine. Its owner is never named.
	HolderMachine
)

// PortHolder is what holds a port. It is a fact of this machine, read by the caller (never by the
// backend's declaration), so Profile.Warnings stays pure.
type PortHolder struct {
	Kind HolderKind
	// Cluster is the listed name of the cluster, for HolderCluster only: untrusted text, drawn
	// through printable by its sentence.
	Cluster string
}

// PortUsedByClusterWarning says a node of a listed cluster already publishes the port.
func PortUsedByClusterWarning(port uint16, name string) string {
	return fmt.Sprintf("Port %d is already used by cluster '%s'", port, printable(name))
}

// PortInUseWarning says a socket of this machine already holds the port.
func PortInUseWarning(port uint16) string {
	return fmt.Sprintf("Port %d is already in use on this machine", port)
}

// PortIsProxyPortWarning says the port is the one DevDesk's proxy serves on.
func PortIsProxyPortWarning(port uint16) string {
	return fmt.Sprintf("Port %d is DevDesk's proxy port (network.proxy_port)", port)
}

// holderWarning is the sentence of a holder, "" for a kind that is not known.
func holderWarning(port uint16, h PortHolder) string {
	switch h.Kind {
	case HolderProxy:
		return PortIsProxyPortWarning(port)
	case HolderCluster:
		return PortUsedByClusterWarning(port, h.Cluster)
	case HolderMachine:
		return PortInUseWarning(port)
	}
	return ""
}
