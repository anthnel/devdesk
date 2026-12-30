//go:build unix

package kind

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/clusterrouting"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// DEVDESK-1076, step 4: the install inside Create, after the kubeconfig is private. The tool is a
// stub (stub_runner_test.go), the engine reads of the name check are fakecli's, and everything
// done in or asked of the node goes through the seams of routing.go. Nothing calls t.Parallel.

var (
	routingNodeID = strings.Repeat("a", 64)
	otherNodeID   = strings.Repeat("b", 64)
	workerNodeID  = strings.Repeat("c", 64)
)

func labelled(id, clusterName, role string, ports ...docker.PublishedPort) docker.LabeledContainer {
	return docker.LabeledContainer{
		ID: id, Name: clusterName + "-" + role, State: "running",
		Labels: map[string]string{labelCluster: clusterName, labelRole: role}, PortBindings: ports,
	}
}

func published(host, node uint16) docker.PublishedPort {
	return docker.PublishedPort{HostIP: "127.0.0.1", HostPort: host, ContainerPort: node, Protocol: "tcp"}
}

// routingSeams records what the install asks, and answers from its fields.
type routingSeams struct {
	calls     []string
	nodes     []docker.LabeledContainer
	manifests [][]byte
	waits     []docker.NodeWait
	reasons   []string

	// on answers the call named (the key of calls); nil is a success.
	on map[string]func(ctx context.Context) (failed, err error)
}

func (s *routingSeams) answer(ctx context.Context, call string) (error, error) {
	s.calls = append(s.calls, call)
	if fn := s.on[call]; fn != nil {
		return fn(ctx)
	}
	return nil, nil
}

func swap[T any](t *testing.T, p *T, v T) {
	t.Helper()
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

func stepName(manifest []byte) string {
	for _, kind := range []clusterrouting.Kind{clusterrouting.KindGatewayAPI, clusterrouting.KindIngress} {
		for _, s := range clusterrouting.Plan(kind) {
			if bytes.Equal(s.Manifest, manifest) {
				return s.Name
			}
		}
	}
	return "unknown manifest"
}

func installRoutingSeams(t *testing.T) *routingSeams {
	t.Helper()
	s := &routingSeams{
		on: map[string]func(context.Context) (error, error){},
		nodes: []docker.LabeledContainer{
			// Another cluster publishing the same number must not be picked.
			labelled(otherNodeID, "other", "control-plane", published(18080, 80)),
			labelled(workerNodeID, "dev", "worker"),
			labelled(routingNodeID, "dev", "control-plane", published(18080, 80), published(18443, 443)),
		},
	}
	checkTarget := func(what, id, kubeconfig string) {
		if id != routingNodeID || kubeconfig != nodeKubeconfig {
			t.Errorf("%s on node %.4s with %q, want the node that publishes the HTTP port and %q", what, id, kubeconfig, nodeKubeconfig)
		}
	}
	swap(t, &readRoutingNodes, func(ctx context.Context) ([]docker.LabeledContainer, error) {
		if _, err := s.answer(ctx, "nodes"); err != nil {
			return nil, err
		}
		return s.nodes, nil
	})
	swap(t, &applyInNode, func(ctx context.Context, id, kubeconfig string, manifest []byte, deadline time.Duration) (error, error) {
		checkTarget("apply", id, kubeconfig)
		if deadline <= 0 || deadline > 10*time.Minute {
			t.Errorf("apply deadline = %v, want a bounded one", deadline)
		}
		s.manifests = append(s.manifests, manifest)
		return s.answer(ctx, "apply "+stepName(manifest))
	})
	swap(t, &waitInNode, func(ctx context.Context, id, kubeconfig string, w docker.NodeWait) (error, error) {
		checkTarget("wait", id, kubeconfig)
		s.waits = append(s.waits, w)
		return s.answer(ctx, "wait "+w.Condition)
	})
	swap(t, &rolloutInNode, func(ctx context.Context, id, kubeconfig, namespace, deployment string, timeout time.Duration) (error, error) {
		checkTarget("rollout", id, kubeconfig)
		if namespace != clusterrouting.Namespace || deployment != clusterrouting.Deployment || timeout != 300*time.Second {
			t.Errorf("rollout of %s/%s for %v", namespace, deployment, timeout)
		}
		return s.answer(ctx, "rollout")
	})
	swap(t, &podReasons, func(ctx context.Context, id, kubeconfig, namespace string) ([]string, error) {
		checkTarget("pod reasons", id, kubeconfig)
		if namespace != clusterrouting.Namespace {
			t.Errorf("pod reasons of %q", namespace)
		}
		_, err := s.answer(ctx, "reasons")
		return s.reasons, err
	})
	swap(t, &routingProbe, func(ctx context.Context, port uint16) error {
		if port != 18080 {
			t.Errorf("probe of port %d, want the HTTP port 18080", port)
		}
		_, err := s.answer(ctx, "probe")
		return err
	})
	swap(t, &enginePortsLocal, func() bool { return true })
	return s
}

var installOrder = []string{
	"nodes",
	"apply definitions", "wait Established",
	"apply controller", "rollout",
	"apply gateway", "wait Accepted", "wait Programmed",
	"probe",
}

// ingressOrder has no wait in the node: the class is proven by its apply, the controller by its rollout.
var ingressOrder = []string{"nodes", "apply ingress class", "apply controller", "rollout", "probe"}

// routedModes are the modes the backend installs, each with what it asks of the node (DEVDESK-1093).
var routedModes = []struct {
	name  string
	mode  cluster.RoutingMode
	kind  clusterrouting.Kind
	order []string
}{
	{"Gateway API", cluster.RoutingGatewayAPI, clusterrouting.KindGatewayAPI, installOrder},
	{"Ingress", cluster.RoutingIngress, clusterrouting.KindIngress, ingressOrder},
}

type routingRun struct {
	w     dedicatedWorld
	stub  *createStub
	seams *routingSeams
	mode  cluster.RoutingMode // the zero value is Gateway API
}

// newRoutingRun is a creation with Gateway API whose tool writes its kubeconfig and says done.
func newRoutingRun(t *testing.T) routingRun {
	t.Helper()
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	engineOnly(t, shape)
	return routingRun{w: w, stub: useCreateStub(t, "", toolWrites(w.path, 0o644, successText(shape))), seams: installRoutingSeams(t)}
}

func (r routingRun) create(t *testing.T, ctx context.Context) error {
	t.Helper()
	req := r.w.request(cluster.Profile{}, 0)
	req.Routing = gatewayRouting(18080, 18443)
	if r.mode != cluster.RoutingNone {
		req.Routing.Mode = r.mode
	}
	return open(t, engine.ShapeFor(engine.Docker)).Create(ctx, req, nil)
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	out := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(out) })
	return &buf
}

func TestCreateInstallsGatewayAPIInOrder(t *testing.T) {
	r := newRoutingRun(t)
	logged := captureLog(t)

	if err := r.create(t, context.Background()); err != nil {
		t.Fatalf("Create = %v (%s), want nil", err, cluster.LogText(err))
	}

	if !slices.Equal(r.seams.calls, installOrder) {
		t.Fatalf("calls = %q, want %q", r.seams.calls, installOrder)
	}
	var waits []docker.NodeWait
	for _, step := range clusterrouting.Plan(clusterrouting.KindGatewayAPI) {
		for _, w := range step.Waits {
			condition := map[clusterrouting.WaitKind]string{
				clusterrouting.Established: "Established", clusterrouting.Accepted: "Accepted", clusterrouting.Programmed: "Programmed",
			}[w.Kind]
			if condition != "" {
				waits = append(waits, docker.NodeWait{Condition: condition, Namespace: w.Namespace, Objects: w.Objects, Timeout: w.Timeout})
			}
		}
	}
	if fmt.Sprint(r.seams.waits) != fmt.Sprint(waits) {
		t.Errorf("waits = %v, want those of the plan %v", r.seams.waits, waits)
	}
	if creates := r.stub.creates(); len(creates) != 1 || !strings.Contains(string(creates[0].Stdin), "hostPort: 18080") {
		t.Errorf("creations = %d, want one whose configuration publishes 18080", len(creates))
	}
	wantFileIs(t, r.w.path, kubeconfigContent, 0o600)
	if !strings.Contains(logged.String(), "Gateway API installed") {
		t.Errorf("log = %q, want the line of the install", logged.String())
	}
}

// Without a routing nothing is asked of a node.
func TestCreateWithoutARoutingInstallsNothing(t *testing.T) {
	r := newRoutingRun(t)
	req := r.w.request(cluster.Profile{}, 0)

	if err := open(t, engine.ShapeFor(engine.Docker)).Create(context.Background(), req, nil); err != nil {
		t.Fatalf("Create = %v", err)
	}
	if len(r.seams.calls) != 0 {
		t.Errorf("calls = %q, want none", r.seams.calls)
	}
}

func TestTheProbeIsSkippedWhenTheEnginePortsAreElsewhere(t *testing.T) {
	r := newRoutingRun(t)
	enginePortsLocal = func() bool { return false } // restored by the swap of installRoutingSeams
	logged := captureLog(t)

	if err := r.create(t, context.Background()); err != nil {
		t.Fatalf("Create = %v", err)
	}
	if want := installOrder[:len(installOrder)-1]; !slices.Equal(r.seams.calls, want) {
		t.Errorf("calls = %q, want %q: no probe", r.seams.calls, want)
	}
	if !strings.Contains(logged.String(), "skipped") {
		t.Errorf("log = %q, want the probe said skipped", logged.String())
	}
}

const (
	leakedLine = "error: Get \"http://user:" + canary.Value + "@proxy.example.com:3128\": refused"
)

func commandFails(context.Context) (error, error) { return errors.New(leakedLine), nil }

func engineGone(context.Context) (error, error) {
	return nil, &docker.UnavailableError{Engine: engine.Docker, Label: "docker exec"}
}

func TestAnInstallThatFailsLeavesTheClusterAndSaysWhy(t *testing.T) {
	tests := []struct {
		name    string
		call    string
		answer  func(context.Context) (error, error)
		reasons []string
		nodes   func(s *routingSeams)
		why     cluster.RoutingFailure
		calls   int // how many calls of installOrder happen before the end (plus the reasons one)
		asked   bool
		logHas  string
	}{
		{name: "no node publishes the port", nodes: func(s *routingSeams) { s.nodes = s.nodes[:2] },
			why: cluster.RoutingFailureUnknown, calls: 1, logHas: "no node publishes the routing port"},
		{name: "the nodes cannot be read", call: "nodes", answer: engineGone, why: cluster.RoutingFailureEngine, calls: 1},
		{name: "engine gone at the apply", call: "apply definitions", answer: engineGone, why: cluster.RoutingFailureEngine, calls: 2},
		{name: "definitions not established", call: "wait Established", answer: commandFails, why: cluster.RoutingFailureNotReady, calls: 3},
		{name: "image refused", call: "rollout", answer: commandFails, reasons: []string{"ContainerCreating", "ErrImagePull"},
			why: cluster.RoutingFailureImagePull, calls: 5, asked: true},
		{name: "image backing off", call: "rollout", answer: commandFails, reasons: []string{"ImagePullBackOff"},
			why: cluster.RoutingFailureImagePull, calls: 5, asked: true},
		{name: "controller not ready", call: "rollout", answer: commandFails, reasons: []string{"ContainerCreating"},
			why: cluster.RoutingFailureNotReady, calls: 5, asked: true},
		{name: "engine gone at the rollout", call: "rollout", answer: engineGone, why: cluster.RoutingFailureEngine, calls: 5},
		{name: "class not accepted", call: "wait Accepted", answer: commandFails, why: cluster.RoutingFailureNotReady, calls: 7},
		{name: "gateway not programmed", call: "wait Programmed", answer: commandFails, why: cluster.RoutingFailureNotReady, calls: 8},
		{name: "no answer", call: "probe", answer: func(context.Context) (error, error) { return nil, errors.New("connection refused") },
			why: cluster.RoutingFailureNoAnswer, calls: 9},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRoutingRun(t)
			r.seams.reasons = tc.reasons
			if tc.call != "" {
				r.seams.on[tc.call] = tc.answer
			}
			if tc.nodes != nil {
				tc.nodes(r.seams)
			}

			err := r.create(t, context.Background())

			classified := wantClass(t, err, cluster.ClassRoutingFailed, cluster.OpCreate)
			if _, why, ok := cluster.RoutingOf(err); !ok || why != tc.why {
				t.Errorf("failure = %v (%v), want %v; log %q", why, ok, tc.why, classified.LogText())
			}
			if !cluster.ClusterLeft(err) || cluster.Interrupted(err) || classified.Name != r.w.name {
				t.Errorf("ClusterLeft %v, Interrupted %v, name %q", cluster.ClusterLeft(err), cluster.Interrupted(err), classified.Name)
			}
			want := slices.Clone(installOrder[:tc.calls])
			if tc.asked {
				want = append(want, "reasons")
			}
			if !slices.Equal(r.seams.calls, want) {
				t.Errorf("calls = %q, want %q", r.seams.calls, want)
			}
			if tc.logHas != "" && !strings.Contains(classified.LogText(), tc.logHas) {
				t.Errorf("LogText = %q, want %q", classified.LogText(), tc.logHas)
			}
			// Nothing is deleted and the file stays.
			if len(r.stub.calls) != 2 {
				t.Errorf("%d calls of the tool, want `get clusters` and the creation", len(r.stub.calls))
			}
			wantFileIs(t, r.w.path, kubeconfigContent, 0o600)
			canary.AssertAbsent(t,
				canary.Text("Error()", classified.Error),
				canary.Text("UserMessage()", classified.UserMessage),
				canary.Text("LogText()", classified.LogText),
			)
			assertNeutral(t, err)
		})
	}
}

// An apply that the node refused: the plan names no reason for it.
func TestAnApplyThatFailsStopsTheInstall(t *testing.T) {
	r := newRoutingRun(t)
	r.seams.on["apply controller"] = commandFails

	err := r.create(t, context.Background())

	classified := wantClass(t, err, cluster.ClassRoutingFailed, cluster.OpCreate)
	if _, why, _ := cluster.RoutingOf(err); why != cluster.RoutingFailureUnknown {
		t.Errorf("failure = %v", why)
	}
	if want := installOrder[:4]; !slices.Equal(r.seams.calls, want) {
		t.Errorf("calls = %q, want %q", r.seams.calls, want)
	}
	if !strings.Contains(classified.LogText(), "proxy.example.com:3128") {
		t.Errorf("LogText = %q, want the line of the command, redacted", classified.LogText())
	}
}

// The log says why the pods wait, ahead of what the command printed (only its first line is kept).
func TestARolloutThatFailsLogsWhyThePodsWait(t *testing.T) {
	r := newRoutingRun(t)
	r.seams.on["rollout"] = commandFails
	r.seams.reasons = []string{"CrashLoopBackOff", "CrashLoopBackOff"}

	err := r.create(t, context.Background())

	classified := wantClass(t, err, cluster.ClassRoutingFailed, cluster.OpCreate)
	if got := classified.LogText(); !strings.Contains(got, "(pods waiting: CrashLoopBackOff): error:") {
		t.Errorf("LogText = %q, want the reason once, then the line of the command", got)
	}
}

// S9, the rollout and the read of the pods: neither lets the proxy credential into the cause.
func TestAFailedRolloutNeverLeaksACredential(t *testing.T) {
	for _, m := range routedModes {
		for name, readFails := range map[string]bool{"the pods are read": false, "the read of the pods fails": true} {
			t.Run(m.name+", "+name, func(t *testing.T) {
				t.Setenv("HTTPS_PROXY", "http://user:"+canary.Value+"@proxy.example.com:3128")
				r := newRoutingRun(t)
				r.mode = m.mode
				r.seams.on["rollout"] = commandFails // its stderr holds the proxy URL and its password
				if readFails {
					r.seams.on["reasons"] = commandFails
				}

				err := r.create(t, context.Background())

				classified := wantClass(t, err, cluster.ClassRoutingFailed, cluster.OpCreate)
				if !slices.Contains(r.seams.calls, "reasons") {
					t.Fatalf("calls = %q, want the pods asked", r.seams.calls)
				}
				canary.AssertAbsent(t,
					canary.Text("UserMessage()", classified.UserMessage),
					canary.Text("LogText()", classified.LogText),
				)
			})
		}
	}
}

// S9: a proxy credential reaches no argv, stdin, manifest or text of the error.
func TestAnInstallNeverLeaksACredential(t *testing.T) {
	cases := []struct {
		name string
		mode cluster.RoutingMode
		call string // the command of the node that fails
	}{
		{name: "Gateway API, a wait", mode: cluster.RoutingGatewayAPI, call: "wait Established"},
	}
	for _, m := range routedModes {
		cases = append(cases, struct {
			name string
			mode cluster.RoutingMode
			call string
		}{m.name + ", an apply", m.mode, "apply controller"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HTTPS_PROXY", "http://user:"+canary.Value+"@proxy.example.com:3128")
			r := newRoutingRun(t)
			r.mode = tc.mode
			r.seams.on[tc.call] = commandFails

			err := r.create(t, context.Background())

			classified := wantClass(t, err, cluster.ClassRoutingFailed, cluster.OpCreate)
			creates := r.stub.creates()
			if len(creates) != 1 || len(r.seams.manifests) == 0 {
				t.Fatalf("%d creations, %d manifests", len(creates), len(r.seams.manifests))
			}
			canary.AssertAbsent(t,
				canary.Lines("argv of the tool", func() []string { return creates[0].Args }),
				canary.Text("stdin of the tool", func() string { return string(creates[0].Stdin) }),
				canary.Text("manifest", func() string { return string(bytes.Join(r.seams.manifests, nil)) }),
				canary.Text("Error()", classified.Error),
				canary.Text("UserMessage()", classified.UserMessage),
				canary.Text("LogText()", classified.LogText),
			)
		})
	}
}

// The dedicated kubeconfig is never opened by the install: a FIFO put in its place once it is
// private would block whoever opens it.
func TestTheInstallNeverOpensTheDedicatedKubeconfig(t *testing.T) {
	for _, m := range routedModes {
		t.Run(m.name, func(t *testing.T) {
			r := newRoutingRun(t)
			r.mode = m.mode
			first := m.order[1]
			r.seams.on[first] = func(context.Context) (error, error) {
				if err := os.Remove(r.w.path); err != nil {
					return nil, err
				}
				return nil, syscall.Mkfifo(r.w.path, 0o600)
			}
			done := make(chan error, 1)
			go func() { done <- r.create(t, context.Background()) }()

			select {
			case err := <-done:
				if err != nil {
					t.Errorf("Create = %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Create blocked: something opened the dedicated kubeconfig")
			}
			if !slices.Contains(r.seams.calls, first) {
				t.Fatalf("calls = %q: nothing was installed, the FIFO was never put there", r.seams.calls)
			}
			if info, err := os.Lstat(r.w.path); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
				t.Errorf("the file was touched: %v, %v (calls %q)", info, err, r.seams.calls)
			}
		})
	}
}

// A creation that did not end well installs nothing.
func TestNoInstallAfterAFailedCreation(t *testing.T) {
	shapeName := engine.Docker
	tests := map[string]struct {
		tool  func(t *testing.T, w dedicatedWorld, shape engine.Shape) func(context.Context, []string, invocation) (outcome, error)
		class cluster.Class
	}{
		"the wait of the tool expired": {class: cluster.ClassTimeout,
			tool: func(t *testing.T, w dedicatedWorld, shape engine.Shape) func(context.Context, []string, invocation) (outcome, error) {
				return toolWrites(w.path, 0o644, kindPrinted(shape, tableEntry(t, "wait expired, 0.33, "+shape.Name)))
			}},
		"the kubeconfig cannot be made private": {class: cluster.ClassUnknown,
			tool: func(_ *testing.T, _ dedicatedWorld, shape engine.Shape) func(context.Context, []string, invocation) (outcome, error) {
				return func(context.Context, []string, invocation) (outcome, error) {
					return outcome{Stderr: []byte(successText(shape))}, nil
				}
			}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			shape := useEngine(t, shapeName)
			w := newWorld(t)
			engineOnly(t, shape)
			useCreateStub(t, "", tc.tool(t, w, shape))
			seams := installRoutingSeams(t)
			logged := captureLog(t)
			r := routingRun{w: w, seams: seams}

			err := r.create(t, context.Background())

			classified := wantClass(t, err, tc.class, cluster.OpCreate)
			// Only the unsecured file needs the flag: an expired wait is told by ClusterLeft.
			if want := tc.class != cluster.ClassTimeout; classified.RoutingSkipped != want {
				t.Errorf("RoutingSkipped = %v, want %v", classified.RoutingSkipped, want)
			}
			if len(seams.calls) != 0 {
				t.Errorf("calls = %q, want none", seams.calls)
			}
			if !strings.Contains(logged.String(), "install skipped") {
				t.Errorf("log = %q, want `install skipped`", logged.String())
			}
		})
	}
}

// A mode the capabilities do not list is refused before anything is started.
func TestCreateRefusesAModeItDoesNotDeclare(t *testing.T) {
	r := newRoutingRun(t)
	swap(t, &capabilities.Routings, nil)

	err := r.create(t, context.Background())

	var refused *cluster.RoutingError
	if !errors.As(err, &refused) || refused.Reason != cluster.RoutingNotOfferedReason(cluster.RoutingGatewayAPI) {
		t.Errorf("Create = %v, want a *cluster.RoutingError that says the mode is not offered", err)
	}
	if len(r.stub.calls) != 0 || len(r.seams.calls) != 0 {
		t.Errorf("tool calls %d, node calls %q, want none", len(r.stub.calls), r.seams.calls)
	}
}

// The conflicts of the profile are refused before anything (user decisions 1 and 2).
func TestCreateRefusesARoutingTheProfileForbids(t *testing.T) {
	for name, profile := range map[string]cluster.Profile{
		"node port 80":       {Ports: []cluster.PortMapping{{HostPort: 9000, NodePort: 80}}},
		"host port":          {Ports: []cluster.PortMapping{{HostPort: 18080, NodePort: 30000}}},
		"two control planes": {Nodes: []cluster.NodeSpec{controlPlane(""), controlPlane("")}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoutingRun(t)
			req := r.w.request(profile, 0)
			req.Routing = gatewayRouting(18080, 18443)

			err := open(t, engine.ShapeFor(engine.Docker)).Create(context.Background(), req, nil)

			if !errors.Is(err, cluster.ErrInvalidRouting) {
				t.Errorf("Create = %v, want ErrInvalidRouting", err)
			}
			if len(r.stub.calls) != 0 || len(r.seams.calls) != 0 {
				t.Errorf("tool calls %d, node calls %q, want none", len(r.stub.calls), r.seams.calls)
			}
		})
	}
}

// A routing port another process holds is named like a port of the profile.
func TestARoutingPortAlreadyTakenIsClassified(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	engineOnly(t, shape)
	useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
		return outcome{ExitCode: 1, Stderr: []byte("rootlessport listen tcp 127.0.0.1:18443: bind: address already in use\n")}, nil
	})
	seams := installRoutingSeams(t)
	r := routingRun{w: w, seams: seams}

	err := r.create(t, context.Background())

	_ = wantClass(t, err, cluster.ClassPortTaken, cluster.OpCreate)
	if len(seams.calls) != 0 {
		t.Errorf("calls = %q, want none", seams.calls)
	}
}
