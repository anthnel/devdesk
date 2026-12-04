package kind

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-70 (DEVDESK-888): the deadlines of a start. The wait for the API server has a ceiling of its own, so a caller
// whose context has no deadline cannot wait for good, and the sentence that says "the API server did not answer"
// is said only when the deadline fell while the backend waited for it.

func useReadyTimeout(t testing.TB, d time.Duration) {
	t.Helper()
	prev := readyTimeout
	readyTimeout = d
	t.Cleanup(func() { readyTimeout = prev })
}

func TestTheWaitForTheAPIHasACeilingOfItsOwn(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installPower(t, shape, oneNode("running"))
		probes := 0
		useProbe(t, 5*time.Millisecond, func(context.Context, string, string) (bool, error) {
			probes++
			return false, nil
		})
		useReadyTimeout(t, 100*time.Millisecond)
		began := time.Now()

		err := openBackend(t, shape).Start(context.Background(), mustNewName(t, "dev")) // no deadline

		classified := wantClass(t, err, cluster.ClassTimeout, cluster.OpStart)
		if !errors.Is(err, cluster.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error = %v, want it to match ErrTimeout and wrap context.DeadlineExceeded", err)
		}
		if got := classified.UserMessage(); got != cluster.MsgStartTimeout {
			t.Errorf("UserMessage = %q, want %q: the ceiling fell while waiting for the API", got, cluster.MsgStartTimeout)
		}
		if took := time.Since(began); took > 3*time.Second {
			t.Errorf("Start took %v, want it to end with the ceiling", took)
		}
		if probes < 2 {
			t.Errorf("%d probe(s), want the wait to have gone on until the ceiling", probes)
		}
		assertNeutral(t, err)
	})
}

// The shortest of the two deadlines wins, the caller's here; and a cancellation is still the caller's own.
func TestTheShorterDeadlineOfTheWaitWins(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installPower(t, shape, oneNode("running"))
		useProbe(t, 5*time.Millisecond, func(context.Context, string, string) (bool, error) { return false, nil })
		useReadyTimeout(t, time.Hour)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
		defer cancel()
		began := time.Now()

		err := openBackend(t, shape).Start(ctx, mustNewName(t, "dev"))

		_ = wantClass(t, err, cluster.ClassTimeout, cluster.OpStart)
		if took := time.Since(began); took > 3*time.Second {
			t.Errorf("Start took %v, want it to end with the deadline of the caller", took)
		}
	})
}

// A deadline that fell before the wait says the generic sentence: the nodes may not even be started.
func TestADeadlineBeforeTheWaitDoesNotSayTheAPIDidNotAnswer(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := install(t, shape, nil, shape.Name) // strict, no exchange: nothing may be read
		expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer stop()

		err := openBackend(t, shape).Start(expired, mustNewName(t, "dev"))

		classified := wantClass(t, err, cluster.ClassTimeout, cluster.OpStart)
		if got := classified.UserMessage(); got != cluster.MsgTimeout {
			t.Errorf("UserMessage = %q, want %q", got, cluster.MsgTimeout)
		}
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d process(es) started for a deadline that passed", n)
		}
	})
}

// A node that restarts runs no more than one that exited, and a stop must reach it: `start` already does.
func TestStopStopsARestartingNode(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := oneNode("restarting")
		fake := installPower(t, shape, nodes, lifecycle(shape, "stop", nodeID(1), "", 0))

		err := openBackend(t, shape).Stop(context.Background(), mustNewName(t, "dev"))

		if err != nil {
			t.Fatalf("Stop = %v", err)
		}
		if got, want := journalOf(fake), journalWant(shape, nodes, "stop "+nodeID(1)); !slices.Equal(got, want) {
			t.Errorf("processes =\n%q\nwant\n%q", got, want)
		}
	})
}
