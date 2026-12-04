package kind

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-70 (DEVDESK-888): Backend.Stop and Backend.Start. A stop and a start are calls to the ENGINE, one per node,
// the nodes read by their label (the read List makes: one `ps`, one grouped `inspect`); nothing is asked of the
// cluster tool, and the dedicated kubeconfig is never opened. A start returns once the API server answers,
// which only a probe made inside the node can say (docker.ProbeAPIReady, see power_ready_test.go).
//
// Needs, in internal/kind/power.go (a new file) and the two files it touches:
//
//	func (b *Backend) Stop(ctx context.Context, name cluster.Name) error
//	func (b *Backend) Start(ctx context.Context, name cluster.Name) error
//	func startOrder(nodes []docker.LabeledContainer) []docker.LabeledContainer // control-plane, load-balancer, worker, other; by name in each
//	func stopOrder(nodes []docker.LabeledContainer) []docker.LabeledContainer  // the exact reverse
//	var readyPoll = time.Second                                                // seam: the wait between two probes
//	var probeAPI = docker.ProbeAPIReady                                        // seam
//	capabilities.go: Operations gain OpStop and OpStart, PowerMaxNodes is 1; list.go: nodeOf reads Paused.
//
// Order of both methods: the ended context (nothing else is done), the zero name (cluster.ErrInvalidName),
// preflight, the nodes of the cluster (the label value equal to the name, exactly), no node (ClassUnknown),
// more nodes than PowerMaxNodes (ClassUnsupportedCluster: the restart of a cluster is measured on one node
// only), a paused node (ClassUnknown), and only then the engine. Neither runs findTool, the tool or a file
// call: the cluster tool may be absent from PATH. Start refuses, before it starts anything, a cluster with no
// control-plane node (nothing could prove the API server answers).

const apiKubeconfig = "/etc/kubernetes/admin.conf"

// node builds a node of clusterName: the name of its container follows its role.
func node(n int, clusterName, role, state string) nodeCtr {
	suffix := map[string]string{"control-plane": "control-plane", "worker": "worker", "external-load-balancer": "external-load-balancer", "": "node"}[role]
	return nodeCtr{id: nodeID(n), name: clusterName + "-" + suffix, state: state, cluster: clusterName, role: role, bindings: api("127.0.0.1", "36331")}
}

// oneNode is the cluster the story is about: ONE control-plane node.
func oneNode(state string) []nodeCtr { return []nodeCtr{node(1, "dev", "control-plane", state)} }

// installPower puts the engine ALONE on PATH (the tool is not needed to stop or start) and answers the read of
// the nodes, then the exchanges.
func installPower(t *testing.T, shape engine.Shape, nodes []nodeCtr, extra ...fakecli.Exchange) *fakecli.Fake {
	t.Helper()
	return install(t, shape, append(engineReads(shape, nodes), extra...), shape.Name)
}

func lifecycle(shape engine.Shape, verb, id, stderr string, exit int) fakecli.Exchange {
	return engineExchange(shape, []string{verb, id}, "", stderr, exit)
}

// journalOf is every process started, as "<tool> <argv>", in order.
func journalOf(f *fakecli.Fake) []string {
	var out []string
	for _, inv := range f.Invocations() {
		out = append(out, inv.Tool+" "+strings.Join(inv.Args, " "))
	}
	return out
}

// readsOf is the journal of the read of the nodes: what a call does before it acts.
func readsOf(shape engine.Shape, nodes []nodeCtr) []string {
	var out []string
	for _, ex := range engineReads(shape, nodes) {
		out = append(out, ex.Tool+" "+strings.Join(ex.Args, " "))
	}
	return out
}

func journalWant(shape engine.Shape, nodes []nodeCtr, then ...string) []string {
	out := readsOf(shape, nodes)
	for _, t := range then {
		out = append(out, shape.Name+" "+t)
	}
	return out
}

// useProbe replaces the probe and the wait between probes for the test.
func useProbe(t testing.TB, poll time.Duration, probe func(ctx context.Context, id, kubeconfig string) (bool, error)) {
	t.Helper()
	prevPoll, prevProbe := readyPoll, probeAPI
	readyPoll, probeAPI = poll, probe
	t.Cleanup(func() { readyPoll, probeAPI = prevPoll, prevProbe })
}

// ready is a probe that answers at once.
func ready(context.Context, string, string) (bool, error) { return true, nil }

type op struct {
	name string
	op   cluster.Operation
	call func(b *Backend, ctx context.Context, n cluster.Name) error
}

var powerOps = []op{
	{"Stop", cluster.OpStop, func(b *Backend, ctx context.Context, n cluster.Name) error { return b.Stop(ctx, n) }},
	{"Start", cluster.OpStart, func(b *Backend, ctx context.Context, n cluster.Name) error { return b.Start(ctx, n) }},
}

func TestStopStopsTheRunningNodeOfThatClusterOnly(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := []nodeCtr{
			node(1, "dev", "control-plane", "running"),
			node(2, "devx", "control-plane", "running"), // its name starts with the one asked: another cluster
			node(3, "ops", "control-plane", "running"),  // a cluster of three nodes, which has no say here
			node(4, "ops", "worker", "running"),
			node(5, "ops", "worker", "running"),
		}
		fake := installPower(t, shape, nodes, lifecycle(shape, "stop", nodeID(1), "", 0))

		err := openBackend(t, shape).Stop(context.Background(), mustNewName(t, "dev"))

		if err != nil {
			t.Fatalf("Stop = %v", err)
		}
		if got, want := journalOf(fake), journalWant(shape, nodes, "stop "+nodeID(1)); !slices.Equal(got, want) {
			t.Errorf("processes =\n%q\nwant\n%q\n(the read, then a bare `stop <id>` of the one node of dev: no option, no other cluster)", got, want)
		}
	})
}

func TestStartStartsTheStoppedNodeOfThatClusterOnlyThenWaitsForTheAPI(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := []nodeCtr{
			node(1, "dev", "control-plane", "exited"),
			node(2, "devx", "control-plane", "exited"),
			node(3, "ops", "control-plane", "exited"),
			node(4, "ops", "worker", "exited"),
		}
		fake := installPower(t, shape, nodes, lifecycle(shape, "start", nodeID(1), "", 0))
		var asked []string
		useProbe(t, time.Millisecond, func(_ context.Context, id, kubeconfig string) (bool, error) {
			asked = append(asked, id+" "+kubeconfig)
			return true, nil
		})

		err := openBackend(t, shape).Start(context.Background(), mustNewName(t, "dev"))

		if err != nil {
			t.Fatalf("Start = %v", err)
		}
		if got, want := journalOf(fake), journalWant(shape, nodes, "start "+nodeID(1)); !slices.Equal(got, want) {
			t.Errorf("processes =\n%q\nwant\n%q", got, want)
		}
		if want := []string{nodeID(1) + " " + apiKubeconfig}; !slices.Equal(asked, want) {
			t.Errorf("probes = %q, want %q: the control-plane node of dev, with its own kubeconfig", asked, want)
		}
	})
}

// Stopping what is stopped, and starting what runs, are not errors and call nothing of the lifecycle: a second
// press of the key, or a node stopped elsewhere, must be harmless.
func TestStopOfAStoppedClusterCallsNothingAfterTheRead(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, state := range []string{"exited", "created"} {
			t.Run(state, func(t *testing.T) {
				nodes := oneNode(state)
				fake := installPower(t, shape, nodes)

				err := openBackend(t, shape).Stop(context.Background(), mustNewName(t, "dev"))

				if err != nil {
					t.Fatalf("Stop = %v", err)
				}
				if got, want := journalOf(fake), journalWant(shape, nodes); !slices.Equal(got, want) {
					t.Errorf("processes = %q, want the read only %q", got, want)
				}
			})
		}
	})
}

func TestStartOfARunningClusterStartsNothingButStillWaitsForTheAPI(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := oneNode("running")
		fake := installPower(t, shape, nodes)
		probes := 0
		useProbe(t, time.Millisecond, func(context.Context, string, string) (bool, error) {
			probes++
			return probes == 2, nil
		})

		err := openBackend(t, shape).Start(context.Background(), mustNewName(t, "dev"))

		if err != nil {
			t.Fatalf("Start = %v", err)
		}
		if got, want := journalOf(fake), journalWant(shape, nodes); !slices.Equal(got, want) {
			t.Errorf("processes = %q, want the read only: no `start` for a node that runs", got)
		}
		if probes != 2 {
			t.Errorf("%d probe(s), want 2: a running node is not an API server that answers", probes)
		}
	})
}

// A cluster the backend does not stop or start. The restart is measured on a cluster of ONE node (the nodes take
// an address again when they start, a control plane with several peers depends on theirs): the backend refuses
// the others before it touches anything, with an error of its own that a view can tell from a failure.
func TestAClusterOfSeveralNodesIsNeitherStoppedNorStarted(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tc := range []struct {
			name  string
			nodes []nodeCtr
		}{
			{"a control plane and a worker", []nodeCtr{node(1, "dev", "control-plane", "running"), node(2, "dev", "worker", "running")}},
			{"two nodes, none running", []nodeCtr{node(1, "dev", "control-plane", "exited"), node(2, "dev", "worker", "exited")}},
			{"a high-availability cluster and its balancer", []nodeCtr{
				node(1, "dev", "control-plane", "running"), node(2, "dev", "control-plane", "running"),
				node(3, "dev", "external-load-balancer", "running"),
			}},
			{"one node running and one stopped", []nodeCtr{node(1, "dev", "control-plane", "running"), node(2, "dev", "worker", "exited")}},
		} {
			for _, o := range powerOps {
				t.Run(tc.name+", "+o.name, func(t *testing.T) {
					fake := installPower(t, shape, tc.nodes)
					useProbe(t, time.Millisecond, func(context.Context, string, string) (bool, error) {
						t.Error("the API server was probed for a cluster that is refused")
						return true, nil
					})

					err := o.call(openBackend(t, shape), context.Background(), mustNewName(t, "dev"))

					classified := wantClass(t, err, cluster.ClassUnsupportedCluster, o.op)
					if !errors.Is(err, cluster.ErrClusterNotSupported) {
						t.Errorf("errors.Is(ErrClusterNotSupported) = false for %v", err)
					}
					if got := classified.UserMessage(); got != cluster.MsgPowerSeveralNodes {
						t.Errorf("UserMessage = %q, want %q", got, cluster.MsgPowerSeveralNodes)
					}
					if classified.Name != mustNewName(t, "dev") {
						t.Errorf("Name = %q, want dev", classified.Name)
					}
					if got, want := journalOf(fake), journalWant(shape, tc.nodes); !slices.Equal(got, want) {
						t.Errorf("processes = %q, want the read only: nothing may be stopped or started", got)
					}
					assertNeutral(t, err)
				})
			}
		}
	})
}

// The limit is the one the backend declares, and it counts the nodes of THIS cluster.
func TestTheNodeLimitIsTheDeclaredOneAndCountsThatClusterOnly(t *testing.T) {
	if got := openDocker(t).Capabilities().PowerMaxNodes; got != 1 {
		t.Errorf("PowerMaxNodes = %d, want 1: the restart is measured on one node only", got)
	}
	// A cluster of three nodes next to the one of one node does not refuse the latter (TestStopStops...).
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := []nodeCtr{node(1, "dev", "control-plane", "running"), node(2, "dev2", "control-plane", "running"), node(3, "dev2", "worker", "running")}
		installPower(t, shape, nodes, lifecycle(shape, "stop", nodeID(1), "", 0))
		if err := openBackend(t, shape).Stop(context.Background(), mustNewName(t, "dev")); err != nil {
			t.Errorf("Stop of dev, one node, next to dev2 of two = %v", err)
		}
	})
}

func TestACallOnAClusterWithNoNodeIsAFailureThatSaysSo(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for name, nodes := range map[string][]nodeCtr{
			"nothing is listed":        nil,
			"another cluster is there": {node(1, "devx", "control-plane", "running")}, // not a prefix match
		} {
			for _, o := range powerOps {
				t.Run(name+", "+o.name, func(t *testing.T) {
					fake := installPower(t, shape, nodes)

					err := o.call(openBackend(t, shape), context.Background(), mustNewName(t, "dev"))

					classified := wantClass(t, err, cluster.ClassUnknown, o.op)
					if !strings.Contains(classified.LogText(), "no node of the cluster") {
						t.Errorf("LogText = %q, want the cause %q", classified.LogText(), "no node of the cluster")
					}
					if got, want := journalOf(fake), journalWant(shape, nodes); !slices.Equal(got, want) {
						t.Errorf("processes = %q, want the read only", got)
					}
					assertNeutral(t, err)
				})
			}
		}
	})
}

// Docker refuses to start a paused container and Podman refuses to stop one (OC-29, measurement 2026-11-28):
// the backend refuses first, on its own read, and the user is told to resume the node where it can be done.
func TestAPausedNodeRefusesStopAndStartBeforeAnyLifecycleCall(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := oneNode("paused")
		for _, o := range powerOps {
			t.Run(o.name, func(t *testing.T) {
				fake := installPower(t, shape, nodes)
				useProbe(t, time.Millisecond, ready)

				err := o.call(openBackend(t, shape), context.Background(), mustNewName(t, "dev"))

				classified := wantClass(t, err, cluster.ClassUnknown, o.op)
				if !strings.Contains(classified.LogText(), "a node is paused") {
					t.Errorf("LogText = %q, want the cause %q", classified.LogText(), "a node is paused")
				}
				if got, want := journalOf(fake), journalWant(shape, nodes); !slices.Equal(got, want) {
					t.Errorf("processes = %q, want the read only", got)
				}
				assertNeutral(t, err)
			})
		}
	})
}

// A start proves the API server answers, from the control-plane node: a cluster whose one node is a worker can
// be started by nobody who could prove it, so nothing is started.
func TestStartRefusesAClusterWithNoControlPlaneBeforeAnyLifecycleCall(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := []nodeCtr{node(1, "dev", "worker", "exited")}
		fake := installPower(t, shape, nodes)
		useProbe(t, time.Millisecond, func(context.Context, string, string) (bool, error) {
			t.Error("probed a cluster that has no control-plane node")
			return true, nil
		})

		err := openBackend(t, shape).Start(context.Background(), mustNewName(t, "dev"))

		classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpStart)
		if !strings.Contains(classified.LogText(), "no control-plane node") {
			t.Errorf("LogText = %q, want the cause %q", classified.LogText(), "no control-plane node")
		}
		if got, want := journalOf(fake), journalWant(shape, nodes); !slices.Equal(got, want) {
			t.Errorf("processes = %q, want the read only", got)
		}
		assertNeutral(t, err)
	})
}

// The engine's refusal is a failure with a fixed sentence; its words, redacted, are for the log.
func TestAnEngineRefusalIsClassUnknownWithTheCauseInTheLogOnly(t *testing.T) {
	const refusal = "Error response from daemon: cannot stop container: tried to kill container, but did not receive an exit event: https://user:secret@nexus.example.com:443/v2/kindest/node\n"
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tc := range []struct {
			o     op
			state string
			verb  string
		}{{powerOps[0], "running", "stop"}, {powerOps[1], "exited", "start"}} {
			t.Run(tc.o.name, func(t *testing.T) {
				nodes := oneNode(tc.state)
				fake := installPower(t, shape, nodes, lifecycle(shape, tc.verb, nodeID(1), refusal, 1))
				useProbe(t, time.Millisecond, func(context.Context, string, string) (bool, error) {
					t.Error("probed after the engine refused to start the node")
					return true, nil
				})

				err := tc.o.call(openBackend(t, shape), context.Background(), mustNewName(t, "dev"))

				classified := wantClass(t, err, cluster.ClassUnknown, tc.o.op)
				if got := classified.UserMessage(); got != cluster.MsgFailed {
					t.Errorf("UserMessage = %q, want %q", got, cluster.MsgFailed)
				}
				log := classified.LogText()
				if !strings.Contains(log, "Error response from daemon") || !strings.Contains(log, "nexus.example.com:443") {
					t.Errorf("LogText = %q, want the line of the engine, its host kept", log)
				}
				if strings.Contains(log, "secret") || strings.Contains(log, "user:") {
					t.Errorf("LogText = %q holds the credential of a URL", log)
				}
				for what, text := range map[string]string{"Error()": classified.Error(), "UserMessage()": classified.UserMessage()} {
					if strings.Contains(text, "daemon") || strings.Contains(text, "exit event") {
						t.Errorf("%s = %q holds the engine's words", what, text)
					}
				}
				if got, want := journalOf(fake), journalWant(shape, nodes, tc.verb+" "+nodeID(1)); !slices.Equal(got, want) {
					t.Errorf("processes = %q, want %q", got, want)
				}
				assertNeutral(t, err)
			})
		}
	})
}

// An engine that cannot be asked is typed (OC-24): the sentence of the engine layer is relayed, at the read and
// at the call alike, and nothing else is tried.
func TestAnUnavailableEngineIsClassEngineUnavailable(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, probe := range engineDown {
			if probe.Engine != shape.Name {
				continue
			}
			for _, o := range powerOps {
				t.Run("at the read, "+o.name, func(t *testing.T) {
					psArgv := []string{"ps", "-a", "-q", "--no-trunc", "--filter", "label=" + labelCluster}
					fake := install(t, shape, []fakecli.Exchange{engineExchange(shape, psArgv, "", probe.Stderr, 1)}, shape.Name)

					err := o.call(openBackend(t, shape), context.Background(), mustNewName(t, "dev"))

					classified := wantClass(t, err, cluster.ClassEngineUnavailable, o.op)
					var down *docker.UnavailableError
					if !errors.As(err, &down) || classified.UserMessage() != down.UserMessage() || down.UserMessage() == "" {
						t.Errorf("error = %v, want the sentence of the engine layer relayed", err)
					}
					if n := len(fake.Invocations()); n != 1 {
						t.Errorf("%d process(es) started, want the read that failed and nothing else", n)
					}
					assertNeutral(t, err)
				})
			}
			t.Run("at the call", func(t *testing.T) {
				nodes := oneNode("running")
				installPower(t, shape, nodes, lifecycle(shape, "stop", nodeID(1), probe.Stderr, 1))

				err := openBackend(t, shape).Stop(context.Background(), mustNewName(t, "dev"))

				classified := wantClass(t, err, cluster.ClassEngineUnavailable, cluster.OpStop)
				var down *docker.UnavailableError
				if !errors.As(err, &down) || classified.UserMessage() != down.UserMessage() {
					t.Errorf("error = %v, want the sentence of the engine layer relayed", err)
				}
				assertNeutral(t, err)
			})
		}
	})
}

// The context that ended is answered first, before the zero name or any read: the contract of every method.
func TestStopAndStartAnswerAnEndedContextBeforeAnyRead(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, o := range powerOps {
			t.Run(o.name, func(t *testing.T) {
				fake := install(t, shape, nil, shape.Name) // strict, no exchange
				b := openBackend(t, shape)
				dev := mustNewName(t, "dev")

				cancelled, cancel := context.WithCancel(context.Background())
				cancel()
				err := o.call(b, cancelled, dev)
				var classified *cluster.Error
				if !errors.Is(err, context.Canceled) || errors.As(err, &classified) {
					t.Errorf("cancelled: %v, want a bare context.Canceled", err)
				}

				expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
				defer stop()
				err = o.call(b, expired, dev)
				timeout := wantClass(t, err, cluster.ClassTimeout, o.op)
				if timeout.Name != dev || !errors.Is(err, cluster.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("deadline: %v, want a ClassTimeout of %s on dev that wraps DeadlineExceeded", err, o.op)
				}
				assertNeutral(t, err)

				if n := len(fake.Invocations()); n != 0 {
					t.Errorf("%d process(es) started for a context that ended: %v", n, journalOf(fake))
				}
			})
		}
	})
}

func TestStopAndStartRefuseTheZeroNameBeforeAnyRead(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, o := range powerOps {
			t.Run(o.name, func(t *testing.T) {
				fake := install(t, shape, nil, shape.Name)

				err := o.call(openBackend(t, shape), context.Background(), cluster.Name{})

				if !errors.Is(err, cluster.ErrInvalidName) {
					t.Errorf("%s of the zero name = %v, want an error that matches ErrInvalidName", o.name, err)
				}
				assertNeutral(t, err)
				if n := len(fake.Invocations()); n != 0 {
					t.Errorf("%d process(es) started for the zero name", n)
				}
			})
		}
	})
}

// A backend opened for one engine does not talk to another (D11): the same rule as every other call.
func TestStopAndStartRefuseAnEngineThatChangedSinceTheBackendWasOpened(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, o := range powerOps {
			t.Run(o.name, func(t *testing.T) {
				fake := install(t, shape, nil, shape.Name)
				b := openBackend(t, shape)
				other := engine.Podman
				if shape.Name == engine.Podman {
					other = engine.Docker
				}
				engine.SetCurrent(engine.ShapeFor(other))
				t.Cleanup(func() { engine.SetCurrent(shape) })

				err := o.call(b, context.Background(), mustNewName(t, "dev"))

				_ = wantClass(t, err, cluster.ClassUnknown, o.op)
				assertNeutral(t, err)
				if n := len(fake.Invocations()); n != 0 {
					t.Errorf("%d process(es) started after the engine changed", n)
				}
			})
		}
	})
}

// criterion 2, the tool: stopping and starting ask nothing of it. It is installed here with no exchange at all,
// so that a single run of it fails the test; and the other tests of this file leave it off PATH altogether.
func TestStopAndStartDoNotRunTheTool(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stopNodes, startNodes := oneNode("running"), oneNode("exited")
		for _, tc := range []struct {
			o     op
			nodes []nodeCtr
			verb  string
		}{{powerOps[0], stopNodes, "stop"}, {powerOps[1], startNodes, "start"}} {
			t.Run(tc.o.name, func(t *testing.T) {
				fake := install(t, shape, append(engineReads(shape, tc.nodes), lifecycle(shape, tc.verb, nodeID(1), "", 0))) // the tool AND the engine
				useProbe(t, time.Millisecond, ready)

				if err := tc.o.call(openBackend(t, shape), context.Background(), mustNewName(t, "dev")); err != nil {
					t.Fatalf("%s = %v", tc.o.name, err)
				}
				if n := len(invocationsOf(fake, toolBinary)); n != 0 {
					t.Errorf("the cluster tool was started %d time(s), want none", n)
				}
				if len(invocationsOf(fake, shape.Name)) == 0 {
					t.Error("the engine was never asked")
				}
			})
		}
	})
}

// Criterion 4, on the side of the backend: a node stopped from :containers makes its cluster partial, then
// stopped, because the state is derived from the nodes read each time (never stored), and a paused node is
// not running and says so.
func TestAClusterWithANodeStoppedElsewhereListsPartialThenStopped(t *testing.T) {
	two := func(first, second string) []docker.LabeledContainer {
		return []docker.LabeledContainer{
			{ID: nodeID(1), Name: "dev-control-plane", State: first, Labels: map[string]string{labelCluster: "dev", labelRole: "control-plane"}},
			{ID: nodeID(2), Name: "dev-worker", State: second, Labels: map[string]string{labelCluster: "dev", labelRole: "worker"}},
		}
	}
	for _, tc := range []struct {
		name          string
		first, second string
		want          cluster.State
	}{
		{"both run", "running", "running", cluster.StateRunning},
		{"one was stopped from the container list", "running", "exited", cluster.StatePartial},
		{"the other one too", "exited", "exited", cluster.StateStopped},
		{"one is paused", "running", "paused", cluster.StatePartial},
		{"the only one that runs is paused", "paused", "exited", cluster.StateStopped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := groupNodes(nil, two(tc.first, tc.second))
			if len(got) != 1 || got[0].State() != tc.want {
				t.Errorf("clusters = %+v, want one in state %q", got, tc.want)
			}
		})
	}
}

func TestAPausedNodeIsNotRunningAndIsPaused(t *testing.T) {
	for _, tc := range []struct {
		state              string
		wantRunning, wantP bool
	}{
		{"running", true, false},
		{"paused", false, true},
		{"exited", false, false},
		{"created", false, false},
		{"restarting", false, false},
		{"dead", false, false},
		{"", false, false},
	} {
		t.Run(tc.state, func(t *testing.T) {
			got := nodeOf(docker.LabeledContainer{ID: nodeID(1), Name: "dev-control-plane", State: tc.state, Labels: map[string]string{labelRole: "control-plane"}})
			if got.Running != tc.wantRunning || got.Paused != tc.wantP {
				t.Errorf("state %q: Running = %v, Paused = %v, want %v and %v", tc.state, got.Running, got.Paused, tc.wantRunning, tc.wantP)
			}
		})
	}
}
