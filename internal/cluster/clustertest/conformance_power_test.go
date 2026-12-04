package clustertest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// OC-70 (DEVDESK-888): the conformance suite judges a Stopper the way it judges the other four methods.
//
// Needs, in internal/cluster/clustertest/conformance.go: checkStopper keeps its capability check and, for a
// backend that is a Stopper, calls Stop and Start with
//   - a context that was cancelled: an error that Is context.Canceled and is no *cluster.Error;
//   - a context whose deadline passed: a *cluster.Error of ClassTimeout that matches ErrTimeout and wraps
//     context.DeadlineExceeded;
//   - the zero Name: an error that Is cluster.ErrInvalidName;
// and checkErrorIsFixed reads every error it gets. (CheckBackend's own doc lists them.)

// lyingStopper is an honest Stopping fake whose Stop and Start a test replaces one at a time.
type lyingStopper struct {
	*clustertest.Stopping
	stop  func(context.Context, cluster.Name) error
	start func(context.Context, cluster.Name) error
}

func (l lyingStopper) Stop(ctx context.Context, n cluster.Name) error {
	if l.stop != nil {
		return l.stop(ctx, n)
	}
	return l.Stopping.Stop(ctx, n)
}

func (l lyingStopper) Start(ctx context.Context, n cluster.Name) error {
	if l.start != nil {
		return l.start(ctx, n)
	}
	return l.Stopping.Start(ctx, n)
}

var _ cluster.Stopper = lyingStopper{}

// The control: the wrapper, with nothing replaced, conforms. A failure below is the lie, not the wrapper.
func TestAnHonestStopperBehindTheWrapperConforms(t *testing.T) {
	if problems := problemsOf(t, func(testing.TB) cluster.Backend { return lyingStopper{Stopping: clustertest.NewStopping()} }); len(problems) != 0 {
		t.Errorf("CheckBackend reported on an honest Stopper: %q", problems)
	}
}

// liarOf builds a Stopper whose Stop (or Start) answers wrongly for the contexts `lies` picks and honestly for
// every other call, the zero name included. Each lie below is told for ONE kind of ended context at a time, so a
// suite that checks only the deadline, or only the cancellation, lets one of them through.
func liarOf(verb string, lies func(ctx context.Context) (error, bool)) func(testing.TB) cluster.Backend {
	return func(testing.TB) cluster.Backend {
		h := clustertest.NewStopping()
		wrap := func(honest func(context.Context, cluster.Name) error) func(context.Context, cluster.Name) error {
			return func(ctx context.Context, n cluster.Name) error {
				if err, lying := lies(ctx); lying && !n.IsZero() {
					return err
				}
				return honest(ctx, n)
			}
		}
		if verb == "Stop" {
			return lyingStopper{Stopping: h, stop: wrap(h.Stop)}
		}
		return lyingStopper{Stopping: h, start: wrap(h.Start)}
	}
}

func cancelledOnly(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }
func expiredOnly(ctx context.Context) bool   { return errors.Is(ctx.Err(), context.DeadlineExceeded) }

func TestCheckBackendCatchesAStopperThatLiesAboutAnEndedContext(t *testing.T) {
	wrongCancel := func(ctx context.Context) error {
		return cluster.NewError(cluster.ClassUnknown, cluster.OpStop, name(t, "dev"), "cancelled", ctx.Err())
	}
	lies := map[string]func(ctx context.Context) (error, bool){
		"ignores a cancellation":                       func(ctx context.Context) (error, bool) { return nil, cancelledOnly(ctx) },
		"ignores a deadline":                           func(ctx context.Context) (error, bool) { return nil, expiredOnly(ctx) },
		"answers a cancellation with a *cluster.Error": func(ctx context.Context) (error, bool) { return wrongCancel(ctx), cancelledOnly(ctx) },
		"answers a deadline with a *cluster.Error of another class": func(ctx context.Context) (error, bool) {
			return cluster.NewError(cluster.ClassUnknown, cluster.OpStop, name(t, "dev"), "late", ctx.Err()), expiredOnly(ctx)
		},
		"answers a deadline with a bare context.DeadlineExceeded": func(ctx context.Context) (error, bool) { return ctx.Err(), expiredOnly(ctx) },
		"answers a deadline with a ClassTimeout that does not wrap it": func(ctx context.Context) (error, bool) {
			return cluster.NewError(cluster.ClassTimeout, cluster.OpStop, name(t, "dev"), "late", nil), expiredOnly(ctx)
		},
	}
	for what, lie := range lies {
		for _, verb := range []string{"Stop", "Start"} {
			t.Run(verb+" "+what, func(t *testing.T) {
				if problems := problemsOf(t, liarOf(verb, lie)); len(problems) == 0 {
					t.Errorf("CheckBackend reported nothing for a %s that %s: the suite proves nothing", verb, what)
				}
			})
		}
	}
}

func TestCheckBackendCatchesAStopperThatAcceptsTheZeroName(t *testing.T) {
	for what, open := range map[string]func(testing.TB) cluster.Backend{
		"Stop": func(testing.TB) cluster.Backend {
			h := clustertest.NewStopping()
			return lyingStopper{Stopping: h, stop: func(ctx context.Context, n cluster.Name) error {
				if n.IsZero() && ctx.Err() == nil {
					return nil
				}
				return h.Stop(ctx, n)
			}}
		},
		"Start": func(testing.TB) cluster.Backend {
			h := clustertest.NewStopping()
			return lyingStopper{Stopping: h, start: func(ctx context.Context, n cluster.Name) error {
				if n.IsZero() && ctx.Err() == nil {
					return nil
				}
				return h.Start(ctx, n)
			}}
		},
	} {
		t.Run(what, func(t *testing.T) {
			if problems := problemsOf(t, open); len(problems) == 0 {
				t.Errorf("CheckBackend reported nothing for a %s that accepts the zero name", what)
			}
		})
	}
}

// The zero name is refused with ErrInvalidName, not with any error: a plain error that happens to say no
// is not the contract (a view tells a refused name from a failed engine by it).
func TestCheckBackendCatchesAStopperThatAnswersTheZeroNameWithAPlainError(t *testing.T) {
	open := func(testing.TB) cluster.Backend {
		h := clustertest.NewStopping()
		return lyingStopper{Stopping: h, start: func(ctx context.Context, n cluster.Name) error {
			if n.IsZero() && ctx.Err() == nil {
				return errors.New("no name")
			}
			return h.Start(ctx, n)
		}}
	}
	if problems := problemsOf(t, open); len(problems) == 0 {
		t.Error("CheckBackend reported nothing for a Stopper that answers the zero name with a plain error")
	}
}
