package kind

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/clusterrouting"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/netproxy"
)

// The routing of a creation (DEVDESK-1076): the manifests of internal/clusterrouting are applied
// inside the node that publishes the routing ports, with the node's own administrator kubeconfig.
// The dedicated kubeconfig of this machine is never opened, and nothing is deleted on a failure.

// applyDeadline bounds one apply: the definitions are large, the node may be slow.
const applyDeadline = 2 * time.Minute

// The commands run inside the node that carries the routing ports: seams.
var (
	applyInNode   = docker.ApplyInNode
	waitInNode    = docker.WaitInNode
	rolloutInNode = docker.RolloutInNode
	podReasons    = docker.PodWaitingReasonsInNode
)

// readRoutingNodes reads the labelled containers of every cluster: a seam.
var readRoutingNodes = func(ctx context.Context) ([]docker.LabeledContainer, error) {
	return docker.ListLabeledContainers(ctx, docker.LabelQuery{Filter: labelCluster, Keep: []string{labelCluster, labelRole}})
}

// routingProbe asks the HTTP port from this machine; enginePortsLocal says whether it can: seams.
var (
	routingProbe     = probeRoutingPort
	enginePortsLocal = docker.EnginePortsAreLocal
)

// How long the probe waits between two requests, and its ceiling: seams.
var (
	routingProbeInterval = time.Second
	routingProbeTimeout  = 30 * time.Second
	// routingProbeRequestTimeout bounds one request: one that hangs must not spend the whole ceiling.
	routingProbeRequestTimeout = 5 * time.Second
)

// planKinds is the install plan of each routing mode. A mode that is not here has an empty plan.
var planKinds = map[cluster.RoutingMode]clusterrouting.Kind{
	cluster.RoutingGatewayAPI: clusterrouting.KindGatewayAPI,
	cluster.RoutingIngress:    clusterrouting.KindIngress,
}

// waitConditions are the waits the client of the node takes as a condition.
var waitConditions = map[clusterrouting.WaitKind]string{
	clusterrouting.Established: "Established",
	clusterrouting.Accepted:    "Accepted",
	clusterrouting.Programmed:  "Programmed",
}

// installRouting installs the routing of the mode asked in the cluster that was just created. It returns nil, a
// *cluster.InterruptedError for a cancellation (the caller compensates, as for the tool), or a
// ClassRoutingFailed that leaves the cluster.
func installRouting(ctx context.Context, name cluster.Name, r cluster.Routing) error {
	start := time.Now()
	kind := planKinds[r.Mode]
	if len(clusterrouting.Plan(kind)) == 0 {
		return cluster.NewRoutingError(name, r.Mode, cluster.RoutingFailureUnknown, "no install plan for the mode", nil)
	}
	nodes, err := readRoutingNodes(ctx)
	if stop := routingStop(ctx, name, r.Mode, "read the nodes", cluster.RoutingFailureUnknown, nil, err); stop != nil {
		return stop
	}
	id := routingNode(nodes, name, r.HTTPPort)
	if id == "" {
		return cluster.NewRoutingError(name, r.Mode, cluster.RoutingFailureUnknown, "no node publishes the routing port", nil)
	}
	for _, step := range clusterrouting.Plan(kind) {
		failed, err := applyInNode(ctx, id, nodeKubeconfig, step.Manifest, applyDeadline)
		if stop := routingStop(ctx, name, r.Mode, "apply the "+step.Name, cluster.RoutingFailureUnknown, failed, err); stop != nil {
			return stop
		}
		for _, w := range step.Waits {
			if stop := awaitRouting(ctx, name, r.Mode, id, w); stop != nil {
				return stop
			}
		}
	}
	if !enginePortsLocal() {
		log.Printf("INFO [kind] create %s: probe of the HTTP port skipped, the engine publishes its ports elsewhere", name)
	} else {
		err := routingProbe(ctx, r.HTTPPort)
		if stop := routingStop(ctx, name, r.Mode, "probe the HTTP port", cluster.RoutingFailureNoAnswer, err, nil); stop != nil {
			return stop
		}
	}
	log.Printf("INFO [kind] create %s: %s installed in %s", name, r.Mode.Label(), time.Since(start).Round(time.Second))
	return nil
}

// routingNode is the node of the cluster that publishes the HTTP port, "" when there is none.
func routingNode(nodes []docker.LabeledContainer, name cluster.Name, httpPort uint16) string {
	address := cluster.RoutingListenAddress().String()
	publishes := func(p docker.PublishedPort) bool {
		return p.HostIP == address && p.HostPort == httpPort && p.ContainerPort == cluster.RoutingNodeHTTPPort && p.Protocol == "tcp"
	}
	for _, n := range nodes {
		if n.Labels[labelCluster] == name.String() && slices.ContainsFunc(n.PortBindings, publishes) {
			return n.ID
		}
	}
	return ""
}

// awaitRouting is one wait of a step. A rollout that failed asks the node once why its pods wait,
// and says it in the stage of the cause.
func awaitRouting(ctx context.Context, name cluster.Name, mode cluster.RoutingMode, id string, w clusterrouting.Wait) error {
	why := cluster.RoutingFailureNotReady
	if w.Kind != clusterrouting.Rollout {
		condition := waitConditions[w.Kind]
		failed, err := waitInNode(ctx, id, nodeKubeconfig, docker.NodeWait{Condition: condition, Namespace: w.Namespace, Objects: w.Objects, Timeout: w.Timeout})
		return routingStop(ctx, name, mode, "wait for "+condition, why, failed, err)
	}
	deployment := strings.TrimPrefix(w.Objects[0], "deployment/")
	stage := "rollout of the controller"
	failed, err := rolloutInNode(ctx, id, nodeKubeconfig, w.Namespace, deployment, w.Timeout)
	if failed != nil && err == nil && ctx.Err() == nil {
		reasons, readErr := podReasons(ctx, id, nodeKubeconfig, w.Namespace)
		if readErr == nil && len(reasons) > 0 {
			if slices.Contains(reasons, "ErrImagePull") || slices.Contains(reasons, "ImagePullBackOff") {
				why = cluster.RoutingFailureImagePull
			}
			// Before what the command said: only the first line of a cause is kept.
			stage += " (pods waiting: " + strings.Join(slices.Compact(reasons), ", ") + ")"
		}
	}
	return routingStop(ctx, name, mode, stage, why, failed, err)
}

// routingStop is what ends the install after one stage, nil to go on: the end of the context
// first, then a command that could not be asked (err), then one that failed (failed, why).
//
// The error of a node command holds what it printed, unredacted: it is redacted here, whole and
// before any cut, and it is never wrapped.
func routingStop(ctx context.Context, name cluster.Name, mode cluster.RoutingMode, stage string, why cluster.RoutingFailure, failed, err error) error {
	switch ended := ctx.Err(); {
	case errors.Is(ended, context.Canceled):
		return cluster.NewInterrupted(cluster.OpCreate, name)
	case ended != nil:
		return cluster.NewRoutingError(name, mode, cluster.RoutingFailureNotReady, stage, ended)
	}
	said := failed
	if err != nil {
		said, why = err, cluster.RoutingFailureUnknown
		if docker.Unavailable(err) {
			why = cluster.RoutingFailureEngine
		}
	}
	if said == nil {
		return nil
	}
	redact := netproxy.ContainerForward().Redactor()
	return cluster.NewRoutingError(name, mode, why, redact(stage+": "+said.Error()), nil)
}

// noProxy keeps the probe of the loopback off any proxy.
func noProxy(*url.URL) (*url.URL, error) { return nil, nil }

// probeRoutingPort returns nil once http://127.0.0.1:<port>/ answered with any HTTP status.
func probeRoutingPort(ctx context.Context, port uint16) error {
	limited, cancel := context.WithTimeout(ctx, routingProbeTimeout)
	defer cancel()
	client := &http.Client{
		Transport:     netproxy.NewTransport(noProxy),
		Timeout:       routingProbeRequestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	target := "http://" + net.JoinHostPort(cluster.RoutingListenAddress().String(), strconv.Itoa(int(port))) + "/"
	for {
		req, err := http.NewRequestWithContext(limited, http.MethodGet, target, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			return nil
		}
		select {
		case <-limited.Done():
			if ended := ctx.Err(); ended != nil {
				return ended
			}
			return fmt.Errorf("no answer in %s: %w", routingProbeTimeout, err)
		case <-time.After(routingProbeInterval):
		}
	}
}
