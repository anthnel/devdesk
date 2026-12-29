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

var cutPoints = map[cluster.RoutingMode][]string{
	cluster.RoutingGatewayAPI: {"nodes", "apply definitions", "wait Established", "rollout", "wait Programmed", "probe"},
	cluster.RoutingIngress:    {"nodes", "apply ingress class", "apply controller", "rollout", "probe"},
}

func upTo(order []string, call string) []string { return order[:slices.Index(order, call)+1] }

func TestACreationCancelledDuringTheInstallIsAnInterruption(t *testing.T) {
	for _, m := range routedModes {
		for _, call := range cutPoints[m.mode] {
			t.Run(m.name+", "+call, func(t *testing.T) {
				r := newRoutingRun(t)
				r.mode = m.mode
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
				if want := upTo(m.order, call); !slices.Equal(r.seams.calls, want) {
					t.Errorf("calls = %q, want %q: nothing after the cancel", r.seams.calls, want)
				}
				if len(r.stub.calls) != 2 {
					t.Errorf("%d calls of the tool: the backend never compensates", len(r.stub.calls))
				}
				assertNeutral(t, err)
			})
		}
	}
}

func TestADeadlineDuringTheInstallIsNotAnInterruption(t *testing.T) {
	for _, m := range routedModes {
		for _, call := range cutPoints[m.mode] {
			t.Run(m.name+", "+call, func(t *testing.T) {
				r := newRoutingRun(t)
				r.mode = m.mode
				ctx := newExpiringContext()
				r.seams.on[call] = func(context.Context) (error, error) {
					ctx.expire()
					return nil, context.DeadlineExceeded
				}

				err := r.create(t, ctx)

				_ = wantClass(t, err, cluster.ClassRoutingFailed, cluster.OpCreate)
				if mode, why, _ := cluster.RoutingOf(err); mode != m.mode || why != cluster.RoutingFailureNotReady {
					t.Errorf("RoutingOf = %v, %v, want %v and RoutingFailureNotReady", mode, why, m.mode)
				}
				if !errors.Is(err, context.DeadlineExceeded) || cluster.Interrupted(err) || !cluster.ClusterLeft(err) {
					t.Errorf("Create = %v, want a deadline, the cluster left, no interruption", err)
				}
				if want := upTo(m.order, call); !slices.Equal(r.seams.calls, want) {
					t.Errorf("calls = %q, want %q", r.seams.calls, want)
				}
			})
		}
	}
}
