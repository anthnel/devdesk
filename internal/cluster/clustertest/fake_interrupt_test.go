package clustertest_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// OC-64a1 (DEVDESK-882), step A3: what a test needs of the fake to prove a cancelled creation is
// compensated (plan D3, D5; criterion 5: no node left once the compensation ran).
//
// Needs, to compile and go green (internal/cluster/clustertest/fake.go):
//
//	Fake.InterruptLeaves bool  // a Create whose context is CANCELLED while it waits (HoldCreate or
//	                           // BlockCreate) lists the cluster with one stopped node, as an engine that
//	                           // got as far as a node would, and returns cluster.NewInterrupted(OpCreate, name).
//	                           // Cut before the recording, or by a deadline, it answers as before.

// heldCreate starts a held Create on a cancellable context and returns what the test needs.
func heldCreate(t *testing.T, f *clustertest.Fake, name string) (cancel context.CancelFunc, done chan error) {
	t.Helper()
	f.HoldCreate = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done = make(chan error, 1)
	go func() { done <- f.Create(ctx, request(t, name), nil) }()
	select {
	case <-f.CreateStarted():
	case <-time.After(heldBound):
		t.Fatal("Create did not start")
	}
	return cancel, done
}

func TestAnInterruptedFakeCreationLeavesAPartialCluster(t *testing.T) {
	f := clustertest.New()
	f.InterruptLeaves = true
	cancel, done := heldCreate(t, f, "dev")

	cancel()
	var err error
	select {
	case err = <-done:
	case <-time.After(heldBound):
		t.Fatal("Create did not return after its context was cancelled")
	}
	if !cluster.Interrupted(err) {
		t.Fatalf("Create = %v, want an interruption: the context ended after the request was recorded", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Create = %v, want it to match context.Canceled too", err)
	}
	if !cluster.NodesMayRemain(err) {
		t.Error("an interrupted creation does not say nodes may remain")
	}

	listed, lerr := f.List(context.Background())
	if lerr != nil || len(listed) != 1 || listed[0].Name != "dev" {
		t.Fatalf("List = (%v, %v), want the cluster dev the interruption left", listed, lerr)
	}
	if nodes := listed[0].Nodes; len(nodes) != 1 || nodes[0].Running {
		t.Errorf("nodes of the left cluster = %+v, want ONE stopped node", nodes)
	}
	if got := listed[0].Ref; got != name(t, "dev") {
		t.Errorf("Ref of the left cluster = %v, want dev: Delete is addressed by it", got)
	}

	// The compensation is a Delete on the same name and the dedicated path; it removes what was left.
	if derr := f.Delete(context.Background(), name(t, "dev"), dedicated(t, name(t, "dev"))); derr != nil {
		t.Fatalf("Delete after the interruption = %v", derr)
	}
	if listed, _ := f.List(context.Background()); len(listed) != 0 {
		t.Errorf("List = %v after the compensating Delete, want none (criterion 5)", listed)
	}
}

// Without the option the fake keeps the delivered behavior: a bare cancellation, nothing added.
func TestWithoutInterruptLeavesTheFakeKeepsTheBareCancel(t *testing.T) {
	f := clustertest.New()
	cancel, done := heldCreate(t, f, "dev")

	cancel()
	err := <-done
	if err != context.Canceled {
		t.Fatalf("Create = %#v, want the bare context.Canceled", err)
	}
	if cluster.Interrupted(err) {
		t.Error("a bare cancellation reads as an interruption")
	}
	if listed, _ := f.List(context.Background()); len(listed) != 0 {
		t.Errorf("List = %v, want nothing added by a cancelled creation", listed)
	}
}

// A call cut before it recorded anything is cut before it began: bare cancel, nothing added, even
// with the option on (plan E1/E3 for the backend: compensate only what could have been made).
func TestInterruptLeavesDoesNotTouchACallCutBeforeItStarted(t *testing.T) {
	f := clustertest.New()
	f.InterruptLeaves = true
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := f.Create(ctx, request(t, "dev"), nil)
	if err != context.Canceled {
		t.Fatalf("Create on a cancelled context = %#v, want the bare context.Canceled", err)
	}
	if cluster.Interrupted(err) {
		t.Error("a creation cut before it started is an interruption: it would be compensated")
	}
	if listed, _ := f.List(context.Background()); len(listed) != 0 {
		t.Errorf("List = %v, want none", listed)
	}
	if f.CreateCalls() != 1 || len(f.Calls()) != 0 {
		t.Errorf("CreateCalls = %d, journal = %v, want the call counted and not journaled", f.CreateCalls(), f.Calls())
	}
}

// A deadline is not a cancellation (plan E10): the class of the delivered contract, no interruption.
func TestInterruptLeavesDoesNotMakeADeadlineAnInterruption(t *testing.T) {
	f := clustertest.New()
	f.InterruptLeaves = true
	f.HoldCreate = make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	err := f.Create(ctx, request(t, "dev"), nil)
	if cluster.Interrupted(err) {
		t.Errorf("Create = %v: a deadline is not an interruption (it is not compensated)", err)
	}
	if got := cluster.ClassOf(err); got != cluster.ClassTimeout {
		t.Errorf("ClassOf = %v, want timeout", got)
	}
}

// With the option on and no cancellation the creation succeeds as usual.
func TestInterruptLeavesChangesNothingForACreationThatIsNotCut(t *testing.T) {
	f := clustertest.New()
	f.InterruptLeaves = true
	f.HoldCreate = make(chan struct{}, 1)
	f.HoldCreate <- struct{}{}

	if err := f.Create(context.Background(), request(t, "dev"), nil); err != nil {
		t.Fatalf("Create = %v", err)
	}
	listed, _ := f.List(context.Background())
	if len(listed) != 1 || listed[0].State() != cluster.StateRunning {
		t.Errorf("List = %v, want a running dev", listed)
	}
}
