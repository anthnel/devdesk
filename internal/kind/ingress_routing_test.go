//go:build unix

package kind

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/clusterrouting"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// DEVDESK-1093: the Ingress install inside Create. The seams and the runs are those of routing_test.go.

func newIngressRun(t *testing.T) routingRun {
	t.Helper()
	r := newRoutingRun(t)
	r.mode = cluster.RoutingIngress
	return r
}

func TestCreateInstallsIngressInOrder(t *testing.T) {
	r := newIngressRun(t)

	if err := r.create(t, context.Background()); err != nil {
		t.Fatalf("Create = %v (%s), want nil", err, cluster.LogText(err))
	}

	if !slices.Equal(r.seams.calls, ingressOrder) {
		t.Fatalf("calls = %q, want %q", r.seams.calls, ingressOrder)
	}
	if len(r.seams.waits) != 0 {
		t.Errorf("waits in the node = %v, want none", r.seams.waits)
	}
	plan := clusterrouting.Plan(clusterrouting.KindIngress)
	if len(r.seams.manifests) != len(plan) {
		t.Fatalf("%d manifests applied, want %d", len(r.seams.manifests), len(plan))
	}
	for i, step := range plan {
		if !bytes.Equal(r.seams.manifests[i], step.Manifest) {
			t.Errorf("manifest %d is not the %q of the Ingress plan", i, step.Name)
		}
	}
	wantFileIs(t, r.w.path, kubeconfigContent, 0o600)
}

func TestTheLogOfAnInstallNamesItsMode(t *testing.T) {
	for _, m := range routedModes {
		t.Run(m.name, func(t *testing.T) {
			r := newRoutingRun(t)
			r.mode = m.mode
			logged := captureLog(t)

			if err := r.create(t, context.Background()); err != nil {
				t.Fatalf("Create = %v (%s)", err, cluster.LogText(err))
			}

			if got := logged.String(); !strings.Contains(got, "create dev: "+m.name+" installed in ") {
				t.Errorf("log = %q, want the install line of %s", got, m.name)
			}
			for _, other := range routedModes {
				if other.mode != m.mode && strings.Contains(logged.String(), other.name) {
					t.Errorf("log = %q names %s", logged.String(), other.name)
				}
			}
		})
	}
}

func TestAnIngressInstallThatFailsLeavesTheClusterAndSaysWhy(t *testing.T) {
	tests := []struct {
		name    string
		call    string
		answer  func(context.Context) (error, error)
		reasons []string
		nodes   func(s *routingSeams)
		why     cluster.RoutingFailure
		calls   int // how many calls of ingressOrder happen before the end (plus the reasons one)
		asked   bool
	}{
		{name: "no node publishes the port", nodes: func(s *routingSeams) { s.nodes = s.nodes[:2] }, why: cluster.RoutingFailureUnknown, calls: 1},
		{name: "the nodes cannot be read", call: "nodes", answer: engineGone, why: cluster.RoutingFailureEngine, calls: 1},
		{name: "engine gone at the class", call: "apply ingress class", answer: engineGone, why: cluster.RoutingFailureEngine, calls: 2},
		{name: "class refused", call: "apply ingress class", answer: commandFails, why: cluster.RoutingFailureUnknown, calls: 2},
		{name: "controller refused", call: "apply controller", answer: commandFails, why: cluster.RoutingFailureUnknown, calls: 3},
		{name: "image refused", call: "rollout", answer: commandFails, reasons: []string{"ErrImagePull"},
			why: cluster.RoutingFailureImagePull, calls: 4, asked: true},
		{name: "controller not ready", call: "rollout", answer: commandFails, reasons: []string{"ContainerCreating"},
			why: cluster.RoutingFailureNotReady, calls: 4, asked: true},
		{name: "engine gone at the rollout", call: "rollout", answer: engineGone, why: cluster.RoutingFailureEngine, calls: 4},
		{name: "no answer", call: "probe", answer: func(context.Context) (error, error) { return nil, errors.New("connection refused") },
			why: cluster.RoutingFailureNoAnswer, calls: 5},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newIngressRun(t)
			r.seams.reasons = tc.reasons
			if tc.call != "" {
				r.seams.on[tc.call] = tc.answer
			}
			if tc.nodes != nil {
				tc.nodes(r.seams)
			}

			err := r.create(t, context.Background())

			classified := wantClass(t, err, cluster.ClassRoutingFailed, cluster.OpCreate)
			if mode, why, ok := cluster.RoutingOf(err); !ok || mode != cluster.RoutingIngress || why != tc.why {
				t.Errorf("RoutingOf = %v, %v, %v, want Ingress and %v; log %q", mode, why, ok, tc.why, classified.LogText())
			}
			if msg := classified.UserMessage(); !strings.Contains(msg, "Ingress") || strings.Contains(msg, "Gateway") {
				t.Errorf("UserMessage = %q, want it to name Ingress", msg)
			}
			if !cluster.ClusterLeft(err) || cluster.Interrupted(err) || classified.Name != r.w.name {
				t.Errorf("ClusterLeft %v, Interrupted %v, name %q", cluster.ClusterLeft(err), cluster.Interrupted(err), classified.Name)
			}
			want := slices.Clone(ingressOrder[:tc.calls])
			if tc.asked {
				want = append(want, "reasons")
			}
			if !slices.Equal(r.seams.calls, want) {
				t.Errorf("calls = %q, want %q", r.seams.calls, want)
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

// A mode with no plan never reaches the node. Create refuses such a mode before (the capabilities); this is
// the second lock, for a mode declared without its plan.
func TestAModeWithoutAPlanRunsNothingInTheNode(t *testing.T) {
	seams := installRoutingSeams(t)
	routing := gatewayRouting(18080, 18443)
	routing.Mode = cluster.RoutingMode(99)

	err := installRouting(context.Background(), mustNewName(t, "dev"), routing)

	classified := wantClass(t, err, cluster.ClassRoutingFailed, cluster.OpCreate)
	if _, why, _ := cluster.RoutingOf(err); why != cluster.RoutingFailureUnknown {
		t.Errorf("failure = %v, want RoutingFailureUnknown", why)
	}
	if !strings.Contains(classified.LogText(), "no install plan for the mode") {
		t.Errorf("LogText = %q, want the missing plan said", classified.LogText())
	}
	if len(seams.manifests) != 0 || slices.ContainsFunc(seams.calls, func(c string) bool { return c != "nodes" }) {
		t.Errorf("calls = %q, want nothing in the node", seams.calls)
	}
}

// A creation that did not end well says which install it skipped.
func TestASkippedInstallNamesItsMode(t *testing.T) {
	for _, m := range routedModes {
		t.Run(m.name, func(t *testing.T) {
			shape := useEngine(t, engine.Docker)
			w := newWorld(t)
			engineOnly(t, shape)
			useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
				return outcome{Stderr: []byte(successText(shape))}, nil // no kubeconfig: it cannot be made private
			})
			seams := installRoutingSeams(t)
			logged := captureLog(t)
			r := routingRun{w: w, seams: seams, mode: m.mode}

			err := r.create(t, context.Background())

			classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpCreate)
			if !classified.RoutingSkipped {
				t.Error("RoutingSkipped = false")
			}
			if len(seams.calls) != 0 {
				t.Errorf("calls = %q, want none", seams.calls)
			}
			if !strings.Contains(logged.String(), m.name+" install skipped") {
				t.Errorf("log = %q, want `%s install skipped`", logged.String(), m.name)
			}
		})
	}
}

// A backend that stops declaring Ingress refuses it before anything is started.
func TestCreateRefusesIngressWhenItIsNotDeclared(t *testing.T) {
	r := newIngressRun(t)
	swap(t, &capabilities.Routings, nil)

	err := r.create(t, context.Background())

	var refused *cluster.RoutingError
	if !errors.As(err, &refused) || refused.Reason != cluster.RoutingNotOfferedReason(cluster.RoutingIngress) {
		t.Errorf("Create = %v, want a *cluster.RoutingError that says Ingress is not offered", err)
	}
	if len(r.stub.calls) != 0 || len(r.seams.calls) != 0 {
		t.Errorf("tool calls %d, node calls %q, want none", len(r.stub.calls), r.seams.calls)
	}
}
