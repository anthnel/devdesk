//go:build unix

package kind

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-64a1 (DEVDESK-882), re-review: reading the exit of a tool that exited by itself BEFORE the end of the
// context is for a creation only (its caller compensates on what it answers). A list, a detection or a
// deletion whose tool failed by itself as the context ended keeps the answer it always had: the bare
// cancellation, or a ClassTimeout for a deadline, which the callers read (a list that was cancelled posts no
// error, a deletion that timed out is read again 30 s later).

// failsAsTheContextEnds is a stub that makes the tool exit 1 by itself and the context end at the same time.
func failsAsTheContextEnds(ctx context.Context, end func(), wait bool) func(context.Context, []string, invocation) (outcome, error) {
	return func(context.Context, []string, invocation) (outcome, error) {
		if wait {
			<-ctx.Done()
		} else {
			end()
		}
		return outcome{Started: true, ExitCode: 1, Stderr: []byte("ERROR: the tool failed\n")}, nil
	}
}

func TestAFailureThatComesWithTheEndOfTheContextKeepsItsOldAnswerOutsideCreate(t *testing.T) {
	type operation struct {
		name string
		run  func(t *testing.T, b cluster.Backend, ctx context.Context) error
	}
	ops := []operation{
		{"list", func(t *testing.T, b cluster.Backend, ctx context.Context) error { _, err := b.List(ctx); return err }},
		{"detect", func(t *testing.T, b cluster.Backend, ctx context.Context) error { _, err := b.Detect(ctx); return err }},
		{"delete", func(t *testing.T, b cluster.Backend, ctx context.Context) error {
			w := newWorld(t)
			w.residue(t)
			return b.Delete(ctx, w.name, w.path)
		}},
	}
	for _, op := range ops {
		t.Run(op.name+" cancelled", func(t *testing.T) {
			shape := useEngine(t, engine.Docker)
			engineOnly(t, shape)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			useRunner(t, &stubRunner{fn: failsAsTheContextEnds(ctx, cancel, false)})

			err := op.run(t, open(t, shape), ctx)

			if err != context.Canceled { // the contract is the BARE value
				t.Fatalf("%s = %#v, want the bare context.Canceled: the tool failed as the context ended", op.name, err)
			}
		})
		t.Run(op.name+" deadline", func(t *testing.T) {
			shape := useEngine(t, engine.Docker)
			engineOnly(t, shape)
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			useRunner(t, &stubRunner{fn: failsAsTheContextEnds(ctx, cancel, true)})

			err := op.run(t, open(t, shape), ctx)

			if cluster.ClassOf(err) != cluster.ClassTimeout || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("%s = %v, want a ClassTimeout wrapping DeadlineExceeded: the tool failed as the deadline passed", op.name, err)
			}
		})
	}
}
