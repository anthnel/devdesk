package kind

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
)

// Stopping and starting a cluster are calls to the ENGINE, one per node, the nodes read by their label (the
// read List makes). Nothing is asked of the cluster tool, so neither call looks for it, and the dedicated
// kubeconfig is never opened, read or created: the cluster keeps its file, its API port and its data while
// its containers are stopped (measurement OC-58 section 2).

// nodeKubeconfig is the administrator's kubeconfig INSIDE a control-plane node, which the probe of the API
// server reads there. It is a path of the node's file system, never one of this machine.
const nodeKubeconfig = "/etc/kubernetes/admin.conf"

// readyPoll is how long Start waits between two probes of the API server: a seam.
var readyPoll = time.Second

// readyTimeout is the ceiling of the wait for the API server, in addition to the deadline of the caller: the
// shorter of the two ends the wait, so a caller whose context has no deadline cannot wait for good. It is
// three times the longest wait measured for a node to be Ready, with room for a slow machine (a seam).
var readyTimeout = 3 * time.Minute

// probeAPI is the probe of the API server: a seam, docker.ProbeAPIReady in production.
var probeAPI = docker.ProbeAPIReady

var _ cluster.Stopper = (*Backend)(nil)

// Stop stops the running nodes of the cluster, and the ones that are restarting (Start starts them too: a node that
// keeps restarting is no more stopped than one that runs), in the reverse of the start order. A cluster none of whose
// nodes runs is a success that calls nothing. In this order and nothing else: the context that ended, the zero
// name, preflight, the nodes of the cluster (none: ClassUnknown; a shape the capabilities refuse: ClassUnsupportedCluster;
// a paused one: ClassUnknown), then the engine.
func (b *Backend) Stop(ctx context.Context, name cluster.Name) error {
	nodes, err := b.powerNodes(ctx, cluster.OpStop, name)
	if err != nil {
		return err
	}
	return applyToNodes(ctx, cluster.OpStop, name, docker.BatchStop, docker.ApplyToContainers, stopOrder(nodes), func(n docker.LabeledContainer) bool { return n.State == "running" || n.State == "restarting" })
}

// Start starts the nodes of the cluster that do not run, in the start order, then returns once the API server
// answers: a container that runs proves nothing, the API server answers several seconds later. A cluster that
// runs already starts nothing and is still waited for. A cluster with no control-plane node is refused before
// anything is started: nothing could prove that its API server answers.
func (b *Backend) Start(ctx context.Context, name cluster.Name) error {
	nodes, err := b.powerNodes(ctx, cluster.OpStart, name)
	if err != nil {
		return err
	}
	ordered := startOrder(nodes)
	first := slices.IndexFunc(ordered, func(n docker.LabeledContainer) bool { return roleOf(n.Labels[labelRole]) == cluster.RoleControlPlane })
	if first < 0 {
		return cluster.NewError(cluster.ClassUnknown, cluster.OpStart, name, "no control-plane node", nil)
	}
	if err := applyToNodes(ctx, cluster.OpStart, name, docker.BatchStart, applyUntilRefused, ordered, func(n docker.LabeledContainer) bool { return n.State != "running" }); err != nil {
		return err
	}
	return waitReady(ctx, name, ordered[first].ID)
}

// powerNodes is what Stop and Start do before the engine is asked to change anything: it returns the nodes of
// the cluster, the label value equal to the name exactly.
func (b *Backend) powerNodes(ctx context.Context, op cluster.Operation, name cluster.Name) ([]docker.LabeledContainer, error) {
	if err := endedError(ctx, op, name); err != nil {
		return nil, err
	}
	if _, err := cluster.ParseName(name.String()); err != nil {
		return nil, err
	}
	if err := b.preflight(op, name); err != nil {
		return nil, err
	}
	all, err := docker.ListLabeledContainers(ctx, docker.LabelQuery{Filter: labelCluster, Keep: []string{labelCluster, labelRole}})
	if err != nil {
		return nil, withOperation(engineReadError(ctx, op, err), op, name)
	}
	var nodes []docker.LabeledContainer
	for _, c := range all {
		if c.Labels[labelCluster] == name.String() {
			nodes = append(nodes, c)
		}
	}
	if len(nodes) == 0 {
		return nil, cluster.NewError(cluster.ClassUnknown, op, name, "no node of the cluster", nil)
	}
	if refusal := capabilities.PowerRefusalFor(shapeOf(nodes)); refusal != cluster.PowerFits {
		return nil, cluster.NewError(cluster.ClassUnsupportedCluster, op, name, powerRefusalCauses[refusal], nil)
	}
	// Docker refuses to start a paused container and Podman refuses to stop one.
	if slices.ContainsFunc(nodes, func(n docker.LabeledContainer) bool { return n.State == "paused" }) {
		return nil, cluster.NewError(cluster.ClassUnknown, op, name, "a node is paused", nil)
	}
	return nodes, nil
}

// powerRefusalCauses is what the log says of a shape that is neither stopped nor started.
var powerRefusalCauses = map[cluster.PowerRefusal]string{
	cluster.PowerNotDeclared:          "stop and start are not declared",
	cluster.PowerSeveralControlPlanes: "several control-plane nodes",
	cluster.PowerOtherRoles:           "a node of a role stop and start do not handle",
	cluster.PowerTooManyNodes:         "more nodes than the limit",
}

// shapeOf is the shape of the nodes read, their roles read as List reads them.
func shapeOf(containers []docker.LabeledContainer) cluster.PowerShape {
	nodes := make([]cluster.Node, len(containers))
	for i, c := range containers {
		nodes[i] = nodeOf(c)
	}
	return cluster.ShapeOfNodes(nodes)
}

// batch applies a verb to containers, one result for each one it asked the engine about.
type batch func(context.Context, docker.BatchVerb, []string) docker.RemovalReport

// applyUntilRefused is the batch of a start: ANY refusal ends it, a worker's as well as the control plane's,
// and nothing is asked behind the container that did not start.
func applyUntilRefused(ctx context.Context, verb docker.BatchVerb, ids []string) docker.RemovalReport {
	var report docker.RemovalReport
	for _, id := range ids {
		result := docker.ApplyToContainer(ctx, verb, id)
		report = append(report, result)
		if !done(result) {
			break
		}
	}
	return report
}

// done reports whether the engine did what was asked; a node it no longer knows counts as done.
func done(r docker.RemovalResult) bool {
	return r.Status == docker.RemovalRemoved || r.Status == docker.RemovalGone
}

// applyToNodes runs verb on the nodes of ordered that want selects, through internal/docker, which validates
// each identifier and builds the bare argv. The first refusal is the failure; apply says whether the nodes
// behind it are still tried, and the list read again says what is left.
func applyToNodes(ctx context.Context, op cluster.Operation, name cluster.Name, verb docker.BatchVerb, apply batch, ordered []docker.LabeledContainer, want func(docker.LabeledContainer) bool) error {
	var ids []string
	for _, n := range ordered {
		if want(n) {
			ids = append(ids, n.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	for _, result := range apply(ctx, verb, ids) {
		if done(result) {
			continue
		}
		if ended := endedError(ctx, op, name); ended != nil {
			return ended
		}
		return cluster.NewError(failureClass(result.Err), op, name, docker.LogText(result.Err), result.Err)
	}
	return nil
}

// failureClass is ClassEngineUnavailable for an engine that cannot be asked, ClassUnknown for anything else.
func failureClass(err error) cluster.Class {
	if docker.Unavailable(err) {
		return cluster.ClassEngineUnavailable
	}
	return cluster.ClassUnknown
}

// waitReady probes the API server through the control-plane node id, from the first moment and then every
// readyPoll, until it answers, the probe fails or the wait ends. The wait ends with the context of the caller or
// after readyTimeout, whichever comes first. The end of the wait is a timeout of the start for a deadline of
// either (the nodes run, only the proof is missing: Error.WaitingForAPI says so) and a bare cancellation
// otherwise.
func waitReady(ctx context.Context, name cluster.Name, id string) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	for {
		ready, err := probeAPI(ctx, id, nodeKubeconfig)
		if ready && err == nil {
			return nil
		}
		if ended := endedError(ctx, cluster.OpStart, name); ended != nil {
			var classified *cluster.Error
			if errors.As(ended, &classified) {
				classified.WaitingForAPI = true
			}
			return ended
		}
		if err != nil {
			return cluster.NewError(failureClass(err), cluster.OpStart, name, docker.LogText(err), err)
		}
		wait := time.NewTimer(readyPoll)
		select {
		case <-wait.C:
		case <-ctx.Done():
			wait.Stop()
		}
	}
}

// roleRank puts the roles in the order of a start: the control planes first (the API server and etcd must be
// back before anything joins them), then the load balancer that fronts them, then the workers, then any node
// whose role is not known.
func roleRank(n docker.LabeledContainer) int {
	switch roleOf(n.Labels[labelRole]) {
	case cluster.RoleControlPlane:
		return 0
	case cluster.RoleLoadBalancer:
		return 1
	case cluster.RoleWorker:
		return 2
	}
	return 3
}

// startOrder is the order the nodes are started in: by role, then by name. It is a function of roles and
// names, never of the order of the read, and returns a copy.
func startOrder(nodes []docker.LabeledContainer) []docker.LabeledContainer {
	out := slices.Clone(nodes)
	slices.SortStableFunc(out, func(a, b docker.LabeledContainer) int {
		if d := roleRank(a) - roleRank(b); d != 0 {
			return d
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// stopOrder is the exact reverse of startOrder: what depends on the others stops first.
func stopOrder(nodes []docker.LabeledContainer) []docker.LabeledContainer {
	out := startOrder(nodes)
	slices.Reverse(out)
	return out
}
