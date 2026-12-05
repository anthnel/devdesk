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
)

// OC-70 (DEVDESK-888), criterion 3: Start returns nil only once the API server answers. A container that runs
// proves nothing (it runs 0.6 s after `start`, the API server answers 6 to 8 s later and is Ready 11 to 13 s
// later: OC-58 section 2), so the backend probes the control-plane node every readyPoll, from the first moment,
// until the probe says ready, the probe fails, or the context ends. The probe is docker.ProbeAPIReady (its own
// tests: internal/docker/apiserver_probe_test.go); here it is the seam probeAPI.

func TestStartWaitsUntilTheAPIIsReady(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installPower(t, shape, oneNode("exited"), lifecycle(shape, "start", nodeID(1), "", 0))
		var answers = []bool{false, false, true}
		probes := 0
		useProbe(t, time.Millisecond, func(context.Context, string, string) (bool, error) {
			probes++
			return answers[probes-1], nil // a fourth probe would panic: it must stop at the first answer
		})

		err := openBackend(t, shape).Start(context.Background(), mustNewName(t, "dev"))

		if err != nil {
			t.Fatalf("Start = %v", err)
		}
		if probes != 3 {
			t.Errorf("%d probes, want 3: two that say not yet, one that says ready", probes)
		}
	})
}

// The first probe is made at once: a wait that sleeps first would add a second to every start for nothing.
func TestStartProbesBeforeItWaits(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installPower(t, shape, oneNode("running"))
		useProbe(t, time.Hour, ready)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		began := time.Now()

		err := openBackend(t, shape).Start(ctx, mustNewName(t, "dev"))

		if err != nil {
			t.Fatalf("Start = %v", err)
		}
		if took := time.Since(began); took > 3*time.Second {
			t.Errorf("Start took %v with a probe that answers at once: it waited before the first probe", took)
		}
	})
}

// And it waits between two probes: a loop with no pause would hammer the node with `exec`s.
func TestStartWaitsBetweenTwoProbes(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installPower(t, shape, oneNode("running"))
		const poll = 40 * time.Millisecond
		probes := 0
		useProbe(t, poll, func(context.Context, string, string) (bool, error) {
			probes++
			return probes == 3, nil
		})
		began := time.Now()

		if err := openBackend(t, shape).Start(context.Background(), mustNewName(t, "dev")); err != nil {
			t.Fatalf("Start = %v", err)
		}

		if took := time.Since(began); took < 2*poll {
			t.Errorf("3 probes in %v, want at least two waits of %v between them", took, poll)
		}
	})
}

// The wait is bounded by the caller: a deadline that passes while the API server does not answer is a timeout of
// the start, with the sentence that says what is missing (the nodes run; the list says so). The deadline falls
// from the second probe, by the test's own hand, so no clock decides where it falls.
func TestStartTimesOutWithTheAPISentence(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := oneNode("exited")
		fake := installPower(t, shape, nodes, lifecycle(shape, "start", nodeID(1), "", 0))
		ctx := newExpiringContext()
		probes := 0
		useProbe(t, time.Millisecond, func(probeCtx context.Context, _, _ string) (bool, error) {
			probes++
			if probes == 2 {
				ctx.expire()
				<-probeCtx.Done() // the ceiling's context follows the caller's: the deadline is in force
			}
			return false, nil
		})

		err := openBackend(t, shape).Start(ctx, mustNewName(t, "dev"))

		classified := wantClass(t, err, cluster.ClassTimeout, cluster.OpStart)
		if !errors.Is(err, cluster.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error = %v, want it to match ErrTimeout and wrap context.DeadlineExceeded", err)
		}
		if got := classified.UserMessage(); got != cluster.MsgStartTimeout {
			t.Errorf("UserMessage = %q, want %q", got, cluster.MsgStartTimeout)
		}
		if probes != 2 {
			t.Errorf("%d probe(s), want 2: the wait went on until the deadline fell, and stopped there", probes)
		}
		if got, want := journalOf(fake), journalWant(shape, nodes, "start "+nodeID(1)); !slices.Equal(got, want) {
			t.Errorf("processes = %q, want %q: the node was started, and nothing is undone", got, want)
		}
		assertNeutral(t, err)
	})
}

func TestStartCancelledWhileWaitingIsABareCancel(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installPower(t, shape, oneNode("running"))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		probes := 0
		useProbe(t, 5*time.Millisecond, func(context.Context, string, string) (bool, error) {
			probes++
			if probes == 2 {
				cancel()
			}
			return false, nil
		})

		err := openBackend(t, shape).Start(ctx, mustNewName(t, "dev"))

		var classified *cluster.Error
		if !errors.Is(err, context.Canceled) || errors.As(err, &classified) {
			t.Errorf("Start = %v, want a bare context.Canceled", err)
		}
		if probes > 3 {
			t.Errorf("%d probes: the wait went on after the cancellation", probes)
		}
		assertNeutral(t, err)
	})
}

// A probe that cannot answer ends the wait at once, and says why: an engine that cannot be asked is typed, any
// other failure is a failure of the start with its cause in the log.
func TestAProbeThatFailsEndsTheStart(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		t.Run("an engine that cannot be asked", func(t *testing.T) {
			installPower(t, shape, oneNode("running"))
			down := &docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: shape.Name, Label: shape.Name + " exec"}
			probes := 0
			useProbe(t, time.Millisecond, func(context.Context, string, string) (bool, error) {
				probes++
				return false, down
			})

			err := openBackend(t, shape).Start(context.Background(), mustNewName(t, "dev"))

			classified := wantClass(t, err, cluster.ClassEngineUnavailable, cluster.OpStart)
			if got := classified.UserMessage(); got != down.UserMessage() || got == "" {
				t.Errorf("UserMessage = %q, want the sentence of the engine layer %q", got, down.UserMessage())
			}
			if probes != 1 {
				t.Errorf("%d probes, want 1: the wait ends at the first failure", probes)
			}
			assertNeutral(t, err)
		})
		t.Run("any other failure", func(t *testing.T) {
			installPower(t, shape, oneNode("running"))
			probes := 0
			useProbe(t, time.Millisecond, func(context.Context, string, string) (bool, error) {
				probes++
				return false, errors.New("exploded: https://user:secret@nexus.example.com/x")
			})

			err := openBackend(t, shape).Start(context.Background(), mustNewName(t, "dev"))

			classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpStart)
			if log := classified.LogText(); !strings.Contains(log, "exploded") || strings.Contains(log, "secret") {
				t.Errorf("LogText = %q, want the cause, its credential gone", log)
			}
			if probes != 1 {
				t.Errorf("%d probes, want 1", probes)
			}
			assertNeutral(t, err)
		})
	})
}

// The probe seam is docker.ProbeAPIReady, and what it runs is one `exec` in the control-plane node: the whole
// chain, through the engine, with the argv of the story (criterion 3) and nothing else.
func TestStartUsesTheRealProbeThroughTheEngine(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := oneNode("exited")
		probe := engineExchange(shape, []string{"exec", nodeID(1), "kubectl", "--kubeconfig", apiKubeconfig, "get", "--raw", "/readyz"}, "ok\n", "", 0)
		fake := installPower(t, shape, nodes, lifecycle(shape, "start", nodeID(1), "", 0), probe)

		err := openBackend(t, shape).Start(context.Background(), mustNewName(t, "dev"))

		if err != nil {
			t.Fatalf("Start = %v", err)
		}
		want := journalWant(shape, nodes, "start "+nodeID(1), "exec "+nodeID(1)+" kubectl --kubeconfig "+apiKubeconfig+" get --raw /readyz")
		if got := journalOf(fake); !slices.Equal(got, want) {
			t.Errorf("processes =\n%q\nwant\n%q", got, want)
		}
		if n := len(invocationsOf(fake, toolBinary)); n != 0 {
			t.Errorf("the cluster tool was started %d time(s)", n)
		}
	})
}

// A probe that says "not yet" through the engine (exit 1) is not an error of the start: the wait goes on.
func TestStartKeepsWaitingOnTheNotYetOfTheRealProbe(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := oneNode("running")
		notYet := engineExchange(shape, []string{"exec", nodeID(1), "kubectl", "--kubeconfig", apiKubeconfig, "get", "--raw", "/readyz"},
			"", "Error from server (Forbidden): forbidden\n", 1)
		installPower(t, shape, nodes, notYet)
		ctx := newExpiringContext()
		probes := 0
		// The real probe runs; the deadline falls after its second "not yet", by the test's hand.
		useProbe(t, time.Millisecond, func(probeCtx context.Context, id, kubeconfig string) (bool, error) {
			isReady, err := docker.ProbeAPIReady(probeCtx, id, kubeconfig)
			probes++
			if probes == 2 {
				ctx.expire()
				<-probeCtx.Done()
			}
			return isReady, err
		})

		err := openBackend(t, shape).Start(ctx, mustNewName(t, "dev"))

		_ = wantClass(t, err, cluster.ClassTimeout, cluster.OpStart)
		if probes != 2 {
			t.Errorf("%d probe(s), want 2: a \"not yet\" is no error, the wait goes on until the deadline", probes)
		}
	})
}
