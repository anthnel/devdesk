package cluster_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-64a1 (DEVDESK-882), step A3 (D3, D16): a call whose context ended AFTER the backend began a
// change of the machine says so with *cluster.InterruptedError; a call cut BEFORE keeps the bare
// context.Canceled of the delivered contract. The view compensates on the first and never on the
// second (plan D5), so the two must stay distinguishable by Interrupted(err).
//
// Needs, to compile and go green (internal/cluster):
//
//	interrupted.go (new)
//	    type InterruptedError struct{ Op Operation; Name Name }
//	    func NewInterrupted(op Operation, name Name) *InterruptedError
//	    func (e *InterruptedError) Error() string  // "the cluster operation was cancelled after it started"
//	    func (e *InterruptedError) Unwrap() error  // context.Canceled
//	    func Interrupted(err error) bool           // errors.As on *InterruptedError
//	errors.go
//	    const MsgCancelLeftover = "May be partially deleted; delete it from :clusters"
//	    NodesMayRemain(err) is true for an InterruptedError; UserMessage(err) is "" for it
//	    (a cancellation: the caller says "Cancelled"); LogText(err) is its Error(); ClassOf is ClassUnknown

func TestAnInterruptionIsACancellation(t *testing.T) {
	dev := mustName(t, "dev")
	err := cluster.NewInterrupted(cluster.OpCreate, dev)

	if !errors.Is(err, context.Canceled) {
		t.Error("errors.Is(interrupted, context.Canceled) is false: every caller that tests for a cancellation must still see one")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Error("an interruption reads as a deadline")
	}
	if !cluster.Interrupted(err) {
		t.Error("Interrupted(err) is false for the error NewInterrupted built")
	}
	if got, want := err.Error(), "the cluster operation was cancelled after it started"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if err.Op != cluster.OpCreate || err.Name != dev {
		t.Errorf("Op = %q, Name = %v, want create and dev", err.Op, err.Name)
	}

	// Interrupted sees through wrapping, once or several times, and through a join.
	for name, wrapped := range map[string]error{
		"wrapped once":  fmt.Errorf("creating: %w", err),
		"wrapped twice": fmt.Errorf("a: %w", fmt.Errorf("b: %w", err)),
		"joined":        errors.Join(errors.New("other"), err),
	} {
		if !cluster.Interrupted(wrapped) {
			t.Errorf("Interrupted is false for the interruption %s", name)
		}
		if !errors.Is(wrapped, context.Canceled) {
			t.Errorf("errors.Is(Canceled) is false for the interruption %s", name)
		}
	}
}

// The bare cancellation is the contract of a call cut before it began: not an interruption, so
// nothing is compensated.
func TestABareCancelIsNotAnInterruption(t *testing.T) {
	for name, err := range map[string]error{
		"nil":                     nil,
		"a bare cancellation":     context.Canceled,
		"a wrapped cancellation":  fmt.Errorf("creating: %w", context.Canceled),
		"a deadline":              context.DeadlineExceeded,
		"a classified timeout":    cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, mustName(t, "dev"), "", context.DeadlineExceeded),
		"an unclassified failure": errors.New("boom"),
		"a classified failure":    cluster.NewError(cluster.ClassUnknown, cluster.OpCreate, mustName(t, "dev"), "x", nil),
	} {
		t.Run(name, func(t *testing.T) {
			if cluster.Interrupted(err) {
				t.Errorf("Interrupted(%v) = true, want false", err)
			}
		})
	}
}

// An interruption may leave nodes the engine is still creating: the caller reads the list again.
func TestAnInterruptionMayLeaveNodes(t *testing.T) {
	err := cluster.NewInterrupted(cluster.OpCreate, mustName(t, "dev"))
	if !cluster.NodesMayRemain(err) {
		t.Error("NodesMayRemain(interruption) = false: the tool was killed while it created nodes")
	}
	if !cluster.NodesMayRemain(fmt.Errorf("creating: %w", err)) {
		t.Error("NodesMayRemain is false for a wrapped interruption")
	}
	// The existing contract is untouched: a bare cancellation leaves nothing the caller must look for.
	if cluster.NodesMayRemain(context.Canceled) {
		t.Error("NodesMayRemain(context.Canceled) = true")
	}
}

// A cancellation is no failure: it has no sentence (the caller says "Cancelled"), its log text is
// its fixed words, and it belongs to no class.
func TestAnInterruptionIsNeverShownAsAFailure(t *testing.T) {
	err := cluster.NewInterrupted(cluster.OpCreate, mustName(t, "dev"))
	wrapped := fmt.Errorf("creating: %w", err)

	for name, e := range map[string]error{"direct": err, "wrapped": wrapped} {
		if got := cluster.UserMessage(e); got != "" {
			t.Errorf("UserMessage(%s) = %q, want none: a cancellation is not a failure", name, got)
		}
		if got := cluster.ClassOf(e); got != cluster.ClassUnknown {
			t.Errorf("ClassOf(%s) = %v, want unknown", name, got)
		}
	}
	if got := cluster.LogText(err); got != err.Error() {
		t.Errorf("LogText = %q, want Error() %q", got, err.Error())
	}
	for _, text := range []string{err.Error(), cluster.LogText(err)} {
		if toolWord.MatchString(text) {
			t.Errorf("%q names the cluster tool", text)
		}
	}
	for _, class := range []error{cluster.ErrTimeout, cluster.ErrNameTaken, cluster.ErrToolNotFound} {
		if errors.Is(err, class) {
			t.Errorf("an interruption matches the sentinel %v", class)
		}
	}
}

func TestTheLeftoverSentenceIsTheDocumentedOne(t *testing.T) {
	const want = "May be partially deleted; delete it from :clusters"
	if cluster.MsgCancelLeftover != want {
		t.Errorf("MsgCancelLeftover = %q, want %q", cluster.MsgCancelLeftover, want)
	}
	if toolWord.MatchString(cluster.MsgCancelLeftover) {
		t.Error("MsgCancelLeftover names the cluster tool")
	}
}
