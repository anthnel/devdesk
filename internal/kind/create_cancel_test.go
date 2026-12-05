//go:build unix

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

// OC-64a1 (DEVDESK-882), step A4 (D3, D5 of the plan): the backend never compensates, it only SAYS
// that the creation had started. A context that ends while the `create` invocation is running makes
// Create answer *cluster.InterruptedError (errors.Is context.Canceled stays true: it is a
// cancellation); a context that ends before the tool was launched, a deadline, and every other
// operation keep the answers of the delivered contract. The view compensates on the first and on
// nothing else, so a creation cut before it began never deletes a homonym's kubeconfig.
//
// Needs (internal/kind): outcome.Started (runner.go), kept by start() when the context ended, and in
// create.go: after start(createArgv), an ended-by-cancel context with Started becomes
// cluster.NewInterrupted(cluster.OpCreate, name); helper_test.go's assertNeutral already accepts it
// (it matches context.Canceled).

// cutCreate runs Create with a stub that cancels the context during the `create` invocation and
// reports started as its outcome.Started. The reads are answered as usual.
func cutCreate(t *testing.T, started bool) (dedicatedWorld, *createStub, error) {
	t.Helper()
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	engineOnly(t, shape)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stub := useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
		cancel()
		return outcome{Started: started}, ctx.Err()
	})
	return w, stub, open(t, shape).Create(ctx, w.request(cluster.Profile{}, 0), nil)
}

func TestACreationCutWhileTheToolRunsIsAnInterruption(t *testing.T) {
	w := newWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	elapsed, h, fake, err := createAgainstTheHelper(t, ctx, w, func(h *helperCommand) { h.cancelWhenRunning(t, cancel) })

	if !cluster.Interrupted(err) {
		t.Fatalf("Create after a cancel during the tool = %v (%T), want an *cluster.InterruptedError", err, err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Create = %v, want it to match context.Canceled too: it is a cancellation", err)
	}
	var interrupted *cluster.InterruptedError
	if !errors.As(err, &interrupted) || interrupted.Op != cluster.OpCreate || interrupted.Name != w.name {
		t.Errorf("interruption = %+v, want op create and the name of the cluster", interrupted)
	}
	if errors.As(err, new(*cluster.Error)) {
		t.Errorf("an interruption is classified (%v): it is a cancellation, not a failure of the tool", err)
	}
	if !cluster.NodesMayRemain(err) {
		t.Error("an interrupted creation does not say nodes may remain")
	}
	if elapsed > 2*time.Second {
		t.Errorf("Create took %v to answer a cancel, want less than 2s (criterion 6: no orphan process)", elapsed)
	}
	if h.cmd == nil || h.cmd.ProcessState == nil {
		t.Fatalf("the process was not waited for after the kill: %+v", h.cmd)
	}
	// The backend itself runs no delete, no stop and touches no file: compensating is the caller's.
	wantNoDeleteAndNoFile(t, fake, w)
	assertNeutral(t, err)
}

func TestACreationCutBeforeTheToolStartsIsABareCancel(t *testing.T) {
	t.Run("the context ended at the entry", func(t *testing.T) {
		shape := useEngine(t, engine.Docker)
		w := newWorld(t)
		fake := engineOnly(t, shape)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := open(t, shape).Create(ctx, w.request(cluster.Profile{}, 0), nil)

		if err != context.Canceled { // the contract is the BARE value
			t.Fatalf("Create on an ended context = %#v, want the bare context.Canceled", err)
		}
		if cluster.Interrupted(err) {
			t.Error("a creation that never began is an interruption: the caller would delete what it did not make")
		}
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d tool or engine calls for a context that had ended", n)
		}
		wantNoFile(t, w)
	})

	t.Run("the context ended and the process was never launched", func(t *testing.T) {
		w, stub, err := cutCreate(t, false)

		if err != context.Canceled { // the contract is the BARE value
			t.Fatalf("Create = %#v, want the bare context.Canceled: the tool never started", err)
		}
		if cluster.Interrupted(err) || cluster.NodesMayRemain(err) {
			t.Error("a creation cut before the tool started claims it may have left nodes")
		}
		if len(stub.creates()) != 1 {
			t.Fatalf("%d creations tried, want the one the stub cut", len(stub.creates()))
		}
		wantNoFile(t, w)
	})

	t.Run("the same cut with a process that did start is the interruption", func(t *testing.T) {
		w, _, err := cutCreate(t, true)

		if !cluster.Interrupted(err) || !errors.Is(err, context.Canceled) {
			t.Fatalf("Create = %v, want an interruption: the tool had started", err)
		}
		wantNoFile(t, w) // the backend leaves the file layer alone after a cut
		assertNeutral(t, err)
	})
}

// A deadline is not a cancellation (plan E10): the class of the delivered contract, and the caller
// does not compensate it ("a slow cluster is not a broken one").
func TestADeadlineDuringCreateIsStillATimeout(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	engineOnly(t, shape)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	useCreateStub(t, "", func(ctx context.Context, _ []string, _ invocation) (outcome, error) {
		<-ctx.Done()
		return outcome{Started: true}, ctx.Err()
	})

	err := open(t, shape).Create(ctx, w.request(cluster.Profile{}, 0), nil)

	classified := wantClass(t, err, cluster.ClassTimeout, cluster.OpCreate)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, cluster.ErrTimeout) {
		t.Errorf("Create = %v, want ErrTimeout wrapping context.DeadlineExceeded", err)
	}
	if cluster.Interrupted(err) {
		t.Error("a deadline reads as an interruption: it would be compensated")
	}
	if classified.ClusterLeft {
		t.Error("ClusterLeft is set for the deadline of DevDesk: the tool was killed, what stands is not known")
	}
	wantNoFile(t, w)
}

// Only a creation can be interrupted: a list, a delete or a detection cut while the tool runs keep the
// bare cancellation of the delivered contract (a delete is retried by the user, never compensated).
func TestOnlyCreateReportsAnInterruption(t *testing.T) {
	cut := func(cancel context.CancelFunc, ctx context.Context) func(context.Context, []string, invocation) (outcome, error) {
		return func(context.Context, []string, invocation) (outcome, error) {
			cancel()
			return outcome{Started: true}, ctx.Err()
		}
	}

	t.Run("list", func(t *testing.T) {
		shape := useEngine(t, engine.Docker)
		engineOnly(t, shape)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		useRunner(t, &stubRunner{fn: cut(cancel, ctx)})

		_, err := open(t, shape).List(ctx)
		assertNotInterrupted(t, err)
	})

	t.Run("delete", func(t *testing.T) {
		shape := useEngine(t, engine.Docker)
		w := newWorld(t)
		w.residue(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		useRunner(t, &stubRunner{fn: cut(cancel, ctx)})

		err := open(t, shape).Delete(ctx, w.name, w.path)
		assertNotInterrupted(t, err)
		if got := readFile(t, w.path); got != measuredEmptiedKubeconfig {
			t.Errorf("the dedicated file after a cancelled delete is %q, want it untouched", got)
		}
	})

	t.Run("detect", func(t *testing.T) {
		shape := useEngine(t, engine.Docker)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		useRunner(t, &stubRunner{fn: cut(cancel, ctx)})

		_, err := open(t, shape).Detect(ctx)
		assertNotInterrupted(t, err)
	})
}

func assertNotInterrupted(t *testing.T, err error) {
	t.Helper()
	if err != context.Canceled { // the contract is the BARE value
		t.Fatalf("error = %#v, want the bare context.Canceled", err)
	}
	if cluster.Interrupted(err) {
		t.Error("the operation reports an interruption: only Create does")
	}
}

// The journal of the creation holds no delete: the reads, then the one `create`.
func TestAnInterruptedCreationRunsNoDelete(t *testing.T) {
	_, stub, err := cutCreate(t, true)
	if !cluster.Interrupted(err) {
		t.Fatalf("Create = %v, want an interruption", err)
	}
	for _, call := range stub.calls {
		if slices.Contains(call.Args, "delete") {
			t.Errorf("the backend ran %q after the interruption: it never compensates", call.Args)
		}
	}
}
