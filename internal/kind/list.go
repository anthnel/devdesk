package kind

import (
	"context"
	"errors"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
)

// List reads the clusters (readClusters) once the engine is the right one and the tool is on
// PATH.
func (b *Backend) List(ctx context.Context) ([]cluster.Cluster, error) {
	const op = cluster.OpList
	if err := endedError(ctx, op, cluster.Name{}); err != nil {
		return nil, err
	}
	if err := b.preflight(op, cluster.Name{}); err != nil {
		return nil, err
	}
	if _, err := findTool(op); err != nil {
		return nil, err
	}
	return b.readClusters(ctx, op)
}

// readClusters reads the engine first (the nodes, by their label, ONE `ps` and ONE grouped
// `inspect` through internal/docker), then the tool (`get clusters`, one process): the cost does
// not depend on the number of clusters. The clusters are the union of the names the tool lists
// and the values of the label, so a node the tool does not know and a cluster with no node both
// show. An engine that cannot be asked is ClassEngineUnavailable with the sentence of the engine
// layer, and the tool is not started. op is the operation the errors carry: a creation reads the
// clusters to know whether its name is free. The caller has run preflight and findTool.
func (b *Backend) readClusters(ctx context.Context, op cluster.Operation) ([]cluster.Cluster, error) {
	nodes, err := docker.ListLabeledContainers(ctx, docker.LabelQuery{Filter: labelCluster, Keep: []string{labelCluster, labelRole}})
	if err != nil {
		return nil, engineReadError(ctx, op, err)
	}
	out, err := b.run(ctx, invocation{Op: op, Args: getClustersArgv()}, cluster.Name{})
	if err != nil {
		return nil, err
	}
	if out.StdoutCut {
		// A list cut in the middle of a name would show a cluster that does not exist.
		return nil, cluster.NewError(cluster.ClassUnknown, op, cluster.Name{}, "the list of clusters is too long to be read", nil)
	}
	return groupNodes(parseClusterNames(out.Stdout), nodes), nil
}

// engineReadError classifies a failed read of the engine: the end of the context, an engine
// that cannot be asked (its sentence is relayed), or anything else.
func engineReadError(ctx context.Context, op cluster.Operation, err error) error {
	if ended := endedError(ctx, op, cluster.Name{}); ended != nil {
		return ended
	}
	class := cluster.ClassUnknown
	var unavailable *docker.UnavailableError
	if errors.As(err, &unavailable) {
		class = cluster.ClassEngineUnavailable
	}
	return cluster.NewError(class, op, cluster.Name{}, docker.LogText(err), err)
}

// parseClusterNames reads the output of `get clusters`: one name per line, trimmed, each name
// once. A line that is not a name is dropped: an empty one, a line of the preamble Podman adds
// to every call (isPreamble), and any line with a space or a tab in it, because a name never
// has one (the tool refuses it): it is a sentence of the tool, such as the one it says when it has
// no cluster. Which stream the preamble reaches for `get clusters` is not measured (OC-58), so
// the parser is hardened whatever the stream, and a stdout with only prose is an empty list, no
// error.
func parseClusterNames(stdout []byte) []string {
	var names []string
	for line := range strings.Lines(string(stdout)) {
		name := strings.TrimSpace(line)
		if name == "" || isPreamble(name) || strings.ContainsAny(name, " \t") || slices.Contains(names, name) {
			continue
		}
		names = append(names, name)
	}
	return names
}

// groupNodes builds the clusters: one per name the tool listed and per value of the cluster
// label, sorted by name, the nodes grouped by the exact value of the label and sorted by name.
// A container with no cluster label is a node of nothing. Ref is the name the cluster rules
// accept for the tool, or the zero Name for one they refuse (the cluster is listed, its
// actions are greyed).
func groupNodes(names []string, nodes []docker.LabeledContainer) []cluster.Cluster {
	byName := map[string][]cluster.Node{}
	for _, name := range names {
		byName[name] = nil
	}
	for _, c := range nodes {
		name := c.Labels[labelCluster]
		if name == "" {
			continue
		}
		byName[name] = append(byName[name], nodeOf(c))
	}
	clusters := make([]cluster.Cluster, 0, len(byName))
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		ref, err := cluster.ParseName(name)
		if err != nil {
			ref = cluster.Name{}
		}
		members := byName[name]
		slices.SortFunc(members, func(a, b cluster.Node) int { return strings.Compare(a.Name, b.Name) })
		clusters = append(clusters, cluster.Cluster{Name: name, Ref: ref, Nodes: members})
	}
	return clusters
}

// nodeOf reads a container as a node. A node runs only when State.Status says "running": a
// paused node reads Running true under Podman, so the engine's own flag is not used, and it is
// Paused (OC-70) because the engines refuse to stop or to start it. The ports
// are those of HostConfig, which a stopped node keeps.
func nodeOf(c docker.LabeledContainer) cluster.Node {
	node := cluster.Node{
		Name: c.Name, ContainerID: c.ID, Role: roleOf(c.Labels[labelRole]), Running: c.State == "running", Paused: c.State == "paused",
	}
	for _, p := range c.PortBindings {
		if addr, ok := hostAddress(p.HostIP); ok {
			node.HostPorts = append(node.HostPorts, cluster.HostPort{Address: addr, Port: p.HostPort, Protocol: p.Protocol})
		}
	}
	return node
}

// hostAddress reads the host side of a binding: the engine leaves it empty for "every
// interface". An address that is not one is left out rather than guessed.
func hostAddress(ip string) (netip.Addr, bool) {
	if ip == "" {
		return netip.IPv4Unspecified(), true
	}
	addr, err := netip.ParseAddr(ip)
	return addr, err == nil
}
