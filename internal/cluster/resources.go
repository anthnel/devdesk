package cluster

import "fmt"

// The estimate of the memory a creation needs, from the measurement of OC-58 (section 8) and settled
// in D197 (docs/backlog.md). The only figure read from the engine is MemTotal of `info`: it exists on
// both engines and on a remote one, where a local reading of this machine would be wrong.
const (
	// EngineBaselineMemory is the engine alone: 379 to 460 MiB measured, rounded up.
	EngineBaselineMemory = 512 << 20
	// IdleClusterMemory is what a cluster already there holds: +474 to +513 MiB per idle one-node
	// cluster, measured, rounded up.
	IdleClusterMemory = 512 << 20
	// NewClusterMemory is the cluster being created: one cluster plus a margin. The 700 MiB is the
	// measurement's suggestion, not a measure.
	NewClusterMemory = 700 << 20
	// NodeMemory is what each node beyond the first of a cluster is counted for: the measured footprint
	// of an idle one-node cluster (IdleClusterMemory) reused as an estimate for a worker or an extra
	// control-plane, not measured.
	NodeMemory = 512 << 20
	// MemoryFloor is what must stay free once the new cluster is there: the measurement's suggestion.
	MemoryFloor = 1 << 30
	// RunningClustersWarnAt is the number of running clusters from which the creation says so. It is a
	// Warn threshold, never a ceiling: no number of clusters refuses a creation.
	RunningClustersWarnAt = 2
)

// HostFacts is what the engine says of the machine it runs on. A figure that could not be read is 0:
// an unknown fact greys nothing and warns of nothing (D14). The zero value knows nothing.
type HostFacts struct {
	// Engine is the name of the engine the facts were read from.
	Engine   string
	CPUs     int
	MemTotal int64
	// Rootless, Cgroup and Controllers are Podman's (OC-61b1): whether the engine runs without root, the cgroup
	// version it sees (1 or 2, 0 unknown) and the controllers it may use (nil unknown, an empty list is a list
	// that was read and holds nothing). Docker leaves them unknown.
	Rootless    Known
	Cgroup      int
	Controllers []string
	// ContainerOS is the operating system of the containers the engine runs, read on Windows only, where
	// it is the mode of Docker Desktop (OC-87h). The zero value is "not read".
	ContainerOS ContainerOS
}

// ContainerOS is the operating system of the containers an engine runs. Only Windows blocks anything:
// the zero value, Linux and an answer that is neither are all "nothing in the way".
type ContainerOS int

const (
	ContainerOSUnknown ContainerOS = iota
	ContainerOSLinux
	ContainerOSWindows
	ContainerOSOther
)

// Known is a yes or no that may not have been read: the zero value is "not read", never "no".
type Known int

const (
	KnownUnknown Known = iota
	KnownYes
	KnownNo
)

// memoryShort reports whether the engine's memory, less its own baseline, the clusters already
// there (running or about to be) and the new one, leaves less than MemoryFloor. Each node beyond the
// first of a cluster counts for NodeMemory. otherNodes below otherClusters is read as otherClusters,
// newNodes below 1 as 1. A memory that is not known (0 or less) is never short.
func memoryShort(total int64, otherClusters, otherNodes, newNodes int) bool {
	if total <= 0 {
		return false
	}
	extraNodes := max(otherNodes-otherClusters, 0) + max(newNodes-1, 0)
	need := int64(EngineBaselineMemory) + int64(otherClusters)*IdleClusterMemory + NewClusterMemory +
		int64(extraNodes)*NodeMemory
	return total-need < MemoryFloor
}

// EvenControlPlanesWarning is the sentence of an even number n (at least 2) of control-planes.
func EvenControlPlanesWarning(n int) string {
	return fmt.Sprintf("%d control-planes give etcd no more fault tolerance than %d — use an odd number", n, n-1)
}

// RunningClustersWarning is the sentence of n clusters already running (n is at least RunningClustersWarnAt).
func RunningClustersWarning(n int) string {
	return fmt.Sprintf("%d clusters are already running — memory and CPU may run short", n)
}

// LowMemoryWarning is the sentence of an engine whose memory a new cluster would use up: total is the
// memory the engine reports, others the clusters running or being created (Running + Pending), while
// RunningClustersWarning counts the running ones only. It names no engine and no
// tool. With none or one other cluster it says so in the singular, never "0 clusters". A new cluster of
// several nodes says how many. The figure per node is said to be an estimate whenever it counts: that new
// cluster, or otherExtraNodes (the nodes of the other clusters beyond the first of each) above 0.
func LowMemoryWarning(total int64, others, newNodes, otherExtraNodes int) string {
	var already string
	switch others {
	case 0:
		already = "no cluster runs yet"
	case 1:
		already = "1 cluster already runs"
	default:
		already = fmt.Sprintf("%d clusters already run", others)
	}
	cluster, estimate := "a new one", ""
	if newNodes > 1 {
		cluster = fmt.Sprintf("a new cluster of %d nodes", newNodes)
	}
	if newNodes > 1 || otherExtraNodes > 0 {
		estimate = " (about 0.5 GiB per node, an estimate)"
	}
	return fmt.Sprintf("The engine has %.1f GiB of memory and %s: %s may leave less than 1 GiB%s — the creation may fail or slow this machine down",
		float64(total)/(1<<30), already, cluster, estimate)
}
