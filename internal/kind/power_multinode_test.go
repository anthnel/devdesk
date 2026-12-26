package kind

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-95 (DEVDESK-998): stop and start a cluster of one control plane and several workers.
//
// member is one node of dev, named as the tool names it.
func member(n int, name, role, state string) nodeCtr {
	return nodeCtr{id: nodeID(n), name: "dev-" + name, state: state, cluster: "dev", role: role}
}

// multi is dev with one control plane and three workers, read in an order that is not the one of the start.
// The states are those of worker3, worker2, worker and the control plane.
func multi(w3, w2, w, cp string) []nodeCtr {
	return []nodeCtr{
		member(4, "worker3", "worker", w3),
		member(3, "worker2", "worker", w2),
		member(2, "worker", "worker", w),
		member(1, "control-plane", "control-plane", cp),
	}
}

func allOf(state string) []nodeCtr { return multi(state, state, state, state) }

// lifecycleAll answers verb for each of the ids with success.
func lifecycleAll(shape engine.Shape, verb string, ids ...int) []fakecli.Exchange {
	var out []fakecli.Exchange
	for _, id := range ids {
		out = append(out, lifecycle(shape, verb, nodeID(id), "", 0))
	}
	return out
}

func verbs(verb string, ids ...int) []string {
	var out []string
	for _, id := range ids {
		out = append(out, verb+" "+nodeID(id))
	}
	return out
}

func wantJournal(t *testing.T, fake *fakecli.Fake, shape engine.Shape, nodes []nodeCtr, then ...string) {
	t.Helper()
	if got, want := journalOf(fake), journalWant(shape, nodes, then...); !slices.Equal(got, want) {
		t.Errorf("processes =\n%q\nwant\n%q", got, want)
	}
}

func TestStopOfSeveralNodesGoesWorkersFirstAndTheControlPlaneLast(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := allOf("running")
		fake := installPower(t, shape, nodes, lifecycleAll(shape, "stop", 4, 3, 2, 1)...)

		if err := openBackend(t, shape).Stop(context.Background(), mustNewName(t, "dev")); err != nil {
			t.Fatalf("Stop = %v", err)
		}
		wantJournal(t, fake, shape, nodes, verbs("stop", 4, 3, 2, 1)...)
	})
}

func TestStartOfSeveralNodesStartsTheControlPlaneFirstAndProbesIt(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := allOf("exited")
		fake := installPower(t, shape, nodes, lifecycleAll(shape, "start", 1, 2, 3, 4)...)
		var probed []string
		useProbe(t, time.Millisecond, func(_ context.Context, id, kubeconfig string) (bool, error) {
			probed = append(probed, id+" "+kubeconfig)
			return true, nil
		})

		if err := openBackend(t, shape).Start(context.Background(), mustNewName(t, "dev")); err != nil {
			t.Fatalf("Start = %v", err)
		}
		wantJournal(t, fake, shape, nodes, verbs("start", 1, 2, 3, 4)...)
		if want := []string{nodeID(1) + " " + apiKubeconfig}; !slices.Equal(probed, want) {
			t.Errorf("probes = %q, want %q: the control plane only", probed, want)
		}
	})
}

func TestAPartialClusterOfSeveralNodesActsOnTheNodesThatNeedIt(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		t.Run("start the one stopped worker", func(t *testing.T) {
			nodes := multi("running", "exited", "running", "running")
			fake := installPower(t, shape, nodes, lifecycleAll(shape, "start", 3)...)
			probes := 0
			useProbe(t, time.Millisecond, func(_ context.Context, id, _ string) (bool, error) {
				probes++
				if id != nodeID(1) {
					t.Errorf("probed %q, want the control plane", id)
				}
				return true, nil
			})

			if err := openBackend(t, shape).Start(context.Background(), mustNewName(t, "dev")); err != nil {
				t.Fatalf("Start = %v", err)
			}
			wantJournal(t, fake, shape, nodes, verbs("start", 3)...)
			if probes != 1 {
				t.Errorf("%d probe(s), want 1", probes)
			}
		})
		t.Run("stop the one running worker", func(t *testing.T) {
			nodes := multi("exited", "exited", "running", "exited")
			fake := installPower(t, shape, nodes, lifecycleAll(shape, "stop", 2)...)

			if err := openBackend(t, shape).Stop(context.Background(), mustNewName(t, "dev")); err != nil {
				t.Fatalf("Stop = %v", err)
			}
			wantJournal(t, fake, shape, nodes, verbs("stop", 2)...)
		})
	})
}

const engineRefusal = "Error response from daemon: cannot do that\n"

// Start stops at the first refusal: starting workers without their control plane is pointless.
func TestARefusedStartOfTheControlPlaneStartsNoWorker(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := allOf("exited")
		exchanges := append([]fakecli.Exchange{lifecycle(shape, "start", nodeID(1), engineRefusal, 1)},
			lifecycleAll(shape, "start", 2, 3, 4)...)
		fake := installPower(t, shape, nodes, exchanges...)
		useProbe(t, time.Millisecond, func(context.Context, string, string) (bool, error) {
			t.Error("probed after the control plane did not start")
			return true, nil
		})

		err := openBackend(t, shape).Start(context.Background(), mustNewName(t, "dev"))

		classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpStart)
		if !strings.Contains(classified.LogText(), "Error response from daemon") || strings.Contains(classified.UserMessage(), "daemon") {
			t.Errorf("LogText = %q, UserMessage = %q: the engine's line is for the log only", classified.LogText(), classified.UserMessage())
		}
		wantJournal(t, fake, shape, nodes, verbs("start", 1)...)
		assertNeutral(t, err)
	})
}

// Any refusal ends a start, a worker's too: the workers behind it are not started and nothing is probed.
func TestARefusedStartOfAWorkerStartsNothingBehindItAndDoesNotProbe(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := allOf("exited")
		exchanges := append([]fakecli.Exchange{lifecycle(shape, "start", nodeID(2), engineRefusal, 1)},
			lifecycleAll(shape, "start", 1, 3, 4)...)
		fake := installPower(t, shape, nodes, exchanges...)
		useProbe(t, time.Millisecond, func(context.Context, string, string) (bool, error) {
			t.Error("probed after a worker did not start")
			return true, nil
		})

		err := openBackend(t, shape).Start(context.Background(), mustNewName(t, "dev"))

		_ = wantClass(t, err, cluster.ClassUnknown, cluster.OpStart)
		wantJournal(t, fake, shape, nodes, verbs("start", 1, 2)...)
		assertNeutral(t, err)
	})
}

// A deadline during a `start` is a timeout of the start itself, not of the wait for the API server.
func TestADeadlineDuringAStartOfSeveralNodesIsATimeoutBeforeTheWait(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := allOf("exited")
		exchanges := append([]fakecli.Exchange{lifecycle(shape, "start", nodeID(2), engineRefusal, 1)},
			lifecycleAll(shape, "start", 1, 3, 4)...)
		fake := installPower(t, shape, nodes, exchanges...)
		useProbe(t, time.Millisecond, func(context.Context, string, string) (bool, error) {
			t.Error("probed after the time was over")
			return true, nil
		})
		ctx := journalDeadline{Context: context.Background(), fake: fake, line: "start " + nodeID(2)}

		err := openBackend(t, shape).Start(ctx, mustNewName(t, "dev"))

		classified := wantClass(t, err, cluster.ClassTimeout, cluster.OpStart)
		if classified.WaitingForAPI {
			t.Error("WaitingForAPI = true, want false: not every node was started")
		}
		wantJournal(t, fake, shape, nodes, verbs("start", 1, 2)...)
	})
}

// Stop keeps going after a refusal (stopping more is what was asked) and returns the first failure.
func TestARefusedStopOfAWorkerStillStopsTheOtherNodes(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := allOf("running")
		exchanges := append([]fakecli.Exchange{lifecycle(shape, "stop", nodeID(3), engineRefusal, 1)},
			lifecycleAll(shape, "stop", 4, 2, 1)...)
		fake := installPower(t, shape, nodes, exchanges...)

		err := openBackend(t, shape).Stop(context.Background(), mustNewName(t, "dev"))

		_ = wantClass(t, err, cluster.ClassUnknown, cluster.OpStop)
		wantJournal(t, fake, shape, nodes, verbs("stop", 4, 3, 2, 1)...)
		assertNeutral(t, err)
	})
}

func TestAnUnavailableEngineEndsTheStopOfSeveralNodes(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, probe := range engineDown {
			if probe.Engine != shape.Name {
				continue
			}
			nodes := allOf("running")
			fake := installPower(t, shape, nodes, lifecycle(shape, "stop", nodeID(4), probe.Stderr, 1))

			err := openBackend(t, shape).Stop(context.Background(), mustNewName(t, "dev"))

			_ = wantClass(t, err, cluster.ClassEngineUnavailable, cluster.OpStop)
			wantJournal(t, fake, shape, nodes, verbs("stop", 4)...)
			assertNeutral(t, err)
		}
	})
}

// journalDeadline is a context whose deadline has passed once the engine was asked for line. The call that
// is running ends normally; the next look at the context says the time is over. No clock, no goroutine.
type journalDeadline struct {
	context.Context
	fake *fakecli.Fake
	line string
}

func (c journalDeadline) Err() error {
	if slices.ContainsFunc(c.fake.Invocations(), func(i fakecli.Invocation) bool { return strings.Join(i.Args, " ") == c.line }) {
		return context.DeadlineExceeded
	}
	return nil
}

// A deadline during the second `stop` ends the call: the nodes left are not processed.
func TestADeadlineDuringTheSecondStopOfSeveralNodesIsATimeout(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := allOf("running")
		fake := installPower(t, shape, nodes, lifecycleAll(shape, "stop", 4, 3, 2, 1)...)
		ctx := journalDeadline{Context: context.Background(), fake: fake, line: "stop " + nodeID(3)}

		err := openBackend(t, shape).Stop(ctx, mustNewName(t, "dev"))

		_ = wantClass(t, err, cluster.ClassTimeout, cluster.OpStop)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error = %v, want it to wrap context.DeadlineExceeded", err)
		}
		wantJournal(t, fake, shape, nodes, verbs("stop", 4, 3)...)
	})
}

func TestADeadlineWhileWaitingForTheAPIOfSeveralNodesSaysSo(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := allOf("exited")
		installPower(t, shape, nodes, lifecycleAll(shape, "start", 1, 2, 3, 4)...)
		ctx := newExpiringContext()
		useProbe(t, time.Millisecond, func(context.Context, string, string) (bool, error) {
			ctx.expire()
			return false, nil
		})

		err := openBackend(t, shape).Start(ctx, mustNewName(t, "dev"))

		classified := wantClass(t, err, cluster.ClassTimeout, cluster.OpStart)
		if !classified.WaitingForAPI {
			t.Error("WaitingForAPI = false, want true: every node was started")
		}
	})
}

func TestTheShapesStopAndStartRefuseBeyondOneControlPlaneAndThreeWorkers(t *testing.T) {
	cpn := func(i int, name string) nodeCtr { return member(i, name, "control-plane", "running") }
	lbn := func(i int) nodeCtr { return member(i, "external-load-balancer", "external-load-balancer", "running") }
	wkn := func(i int, name string) nodeCtr { return member(i, name, "worker", "running") }
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tc := range []struct {
			name, cause string
			nodes       []nodeCtr
		}{
			{"two control planes and a balancer", "several control-plane nodes",
				[]nodeCtr{cpn(1, "control-plane"), cpn(2, "control-plane2"), lbn(3)}},
			{"three control planes and a balancer", "several control-plane nodes",
				[]nodeCtr{cpn(1, "control-plane"), cpn(2, "control-plane2"), cpn(3, "control-plane3"), lbn(4)}},
			{"a balancer", "a node of a role stop and start do not handle",
				[]nodeCtr{cpn(1, "control-plane"), lbn(2)}},
			{"an unknown role", "a node of a role stop and start do not handle",
				[]nodeCtr{cpn(1, "control-plane"), member(2, "node", "", "running")}},
			{"four workers", "more nodes than the limit",
				[]nodeCtr{cpn(1, "control-plane"), wkn(2, "worker"), wkn(3, "worker2"), wkn(4, "worker3"), wkn(5, "worker4")}},
		} {
			for _, o := range powerOps {
				t.Run(tc.name+", "+o.name, func(t *testing.T) {
					fake := installPower(t, shape, tc.nodes)
					useProbe(t, time.Millisecond, ready)

					err := o.call(openBackend(t, shape), context.Background(), mustNewName(t, "dev"))

					classified := wantClass(t, err, cluster.ClassUnsupportedCluster, o.op)
					if !strings.Contains(classified.LogText(), tc.cause) {
						t.Errorf("LogText = %q, want the cause %q", classified.LogText(), tc.cause)
					}
					if got := classified.UserMessage(); got != cluster.MsgPowerUnsupported {
						t.Errorf("UserMessage = %q, want %q", got, cluster.MsgPowerUnsupported)
					}
					wantJournal(t, fake, shape, tc.nodes)
					assertNeutral(t, err)
				})
			}
		}
	})
}

func TestAPausedWorkerRefusesStopAndStartOfSeveralNodes(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := multi("running", "paused", "running", "running")
		for _, o := range powerOps {
			t.Run(o.name, func(t *testing.T) {
				fake := installPower(t, shape, nodes)
				useProbe(t, time.Millisecond, ready)

				err := o.call(openBackend(t, shape), context.Background(), mustNewName(t, "dev"))

				classified := wantClass(t, err, cluster.ClassUnknown, o.op)
				if !strings.Contains(classified.LogText(), "a node is paused") {
					t.Errorf("LogText = %q, want the cause %q", classified.LogText(), "a node is paused")
				}
				wantJournal(t, fake, shape, nodes)
			})
		}
	})
}
