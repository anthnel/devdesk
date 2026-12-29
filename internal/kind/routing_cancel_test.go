//go:build unix

package kind

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// DEVDESK-1076, step 4: a creation cancelled during the install is an interrupted creation (the
// caller compensates, as for the tool, OC-64); a deadline is not.

var cutPoints = []string{"nodes", "apply definitions", "wait Established", "rollout", "wait Programmed", "probe"}

func upTo(call string) []string { return installOrder[:slices.Index(installOrder, call)+1] }

func TestACreationCancelledDuringTheInstallIsAnInterruption(t *testing.T) {
	for _, call := range cutPoints {
		t.Run(call, func(t *testing.T) {
			r := newRoutingRun(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r.seams.on[call] = func(ctx context.Context) (error, error) {
				cancel()
				return nil, ctx.Err()
			}

			err := r.create(t, ctx)

			var interrupted *cluster.InterruptedError
			if !errors.As(err, &interrupted) || interrupted.Op != cluster.OpCreate || interrupted.Name != r.w.name {
				t.Fatalf("Create = %v (%T), want an interrupted creation of %s", err, err, r.w.name)
			}
			if !errors.Is(err, context.Canceled) || errors.As(err, new(*cluster.Error)) {
				t.Errorf("Create = %v, want a cancellation and no classified failure", err)
			}
			if !slices.Equal(r.seams.calls, upTo(call)) {
				t.Errorf("calls = %q, want %q: nothing after the cancel", r.seams.calls, upTo(call))
			}
			if len(r.stub.calls) != 2 {
				t.Errorf("%d calls of the tool: the backend never compensates", len(r.stub.calls))
			}
			assertNeutral(t, err)
		})
	}
}

func TestADeadlineDuringTheInstallIsNotAnInterruption(t *testing.T) {
	for _, call := range cutPoints {
		t.Run(call, func(t *testing.T) {
			r := newRoutingRun(t)
			ctx := newExpiringContext()
			r.seams.on[call] = func(ctx2 context.Context) (error, error) {
				ctx.expire()
				return nil, context.DeadlineExceeded
			}

			err := r.create(t, ctx)

			_ = wantClass(t, err, cluster.ClassRoutingFailed, cluster.OpCreate)
			if _, why, _ := cluster.RoutingOf(err); why != cluster.RoutingFailureNotReady {
				t.Errorf("failure = %v, want RoutingFailureNotReady", why)
			}
			if !errors.Is(err, context.DeadlineExceeded) || cluster.Interrupted(err) || !cluster.ClusterLeft(err) {
				t.Errorf("Create = %v, want a deadline, the cluster left, no interruption", err)
			}
			if !slices.Equal(r.seams.calls, upTo(call)) {
				t.Errorf("calls = %q, want %q", r.seams.calls, upTo(call))
			}
		})
	}
}
