package clustertest_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
)

// OC-65a (DEVDESK-883), step A2: what a test needs of the fake to prove that a deletion goes through the
// cluster lane, as a creation does (OC-63a1). Without HoldDelete a test of "a deletion waits for a
// creation" would sleep; without DeleteCalls it could not tell "refused" from "never called".
//
// Needs, to compile and go green (internal/cluster/clustertest/fake.go):
//
//	Fake.HoldDelete chan struct{}                 // when non-nil, Delete waits after it recorded the
//	                                              // call, for a receive on the channel or its context
//	func (f *Fake) DeleteCalls() int              // every call of Delete, refused and cancelled ones
//	                                              // included (like CreateCalls), outside the journal
//	func (f *Fake) DeleteStarted() <-chan cluster.Name // the name, once the call is recorded; buffered

func devCluster() cluster.Cluster {
	n := mustDev()
	return cluster.Cluster{Name: "dev", Ref: n, Nodes: []cluster.Node{nodeOf("dev", true)}}
}

// awaitDeleteStarted waits, bounded, for the deletion to reach its barrier.
func awaitDeleteStarted(t *testing.T, f *clustertest.Fake) cluster.Name {
	t.Helper()
	select {
	case got := <-f.DeleteStarted():
		return got
	case <-time.After(heldBound):
		t.Fatal("Delete did not start")
		return cluster.Name{}
	}
}

func listedNames(t *testing.T, f *clustertest.Fake) []string {
	t.Helper()
	listed, err := f.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range listed {
		out = append(out, c.Name)
	}
	return out
}

func TestFakeHoldsDeleteUntilReleased(t *testing.T) {
	f := clustertest.New(devCluster())
	f.HoldDelete = make(chan struct{})
	dev := name(t, "dev")
	path := dedicated(t, dev)

	done := make(chan error, 1)
	go func() { done <- f.Delete(context.Background(), dev, path) }()

	if got := awaitDeleteStarted(t, f); got != dev { // the call is recorded: Delete is now at the barrier
		t.Errorf("DeleteStarted announced %q, want dev", got)
	}
	select {
	case err := <-done:
		t.Fatalf("Delete returned %v before HoldDelete was released", err)
	default:
	}
	if got := f.DeleteCalls(); got != 1 {
		t.Errorf("DeleteCalls() = %d while held, want 1: the call counts as soon as it starts", got)
	}
	if calls := f.Calls(); len(calls) != 1 || calls[0].Op != cluster.OpDelete || calls[0].Name != "dev" || calls[0].Kubeconfig != path {
		t.Errorf("journal = %+v while held, want the deletion recorded BEFORE the barrier", calls)
	}
	if got := listedNames(t, f); len(got) != 1 {
		t.Errorf("List = %v while the deletion is held, want the cluster still there: it goes once Delete returns", got)
	}

	select {
	case f.HoldDelete <- struct{}{}:
	case <-time.After(heldBound):
		t.Fatal("Delete never received from HoldDelete")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Delete = %v after the release", err)
		}
	case <-time.After(heldBound):
		t.Fatal("Delete did not return after HoldDelete was released")
	}
	if got := listedNames(t, f); len(got) != 0 {
		t.Errorf("List = %v after the release, want the cluster gone", got)
	}
}

// Releasing the barrier does not skip what the fake would do next: DeleteErr is still returned, and the
// cluster stays.
func TestFakeReleasedDeleteStillReturnsItsError(t *testing.T) {
	f := clustertest.New(devCluster())
	f.HoldDelete = make(chan struct{})
	f.DeleteErr = cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, name(t, "dev"), "", nil)
	dev := name(t, "dev")
	done := make(chan error, 1)
	go func() { done <- f.Delete(context.Background(), dev, dedicated(t, dev)) }()
	awaitDeleteStarted(t, f)
	f.HoldDelete <- struct{}{}
	select {
	case err := <-done:
		if cluster.ClassOf(err) != cluster.ClassUnknown || err == nil {
			t.Errorf("Delete = %v, want the configured DeleteErr", err)
		}
	case <-time.After(heldBound):
		t.Fatal("Delete did not return")
	}
	if got := listedNames(t, f); len(got) != 1 {
		t.Errorf("List = %v after a failed deletion, want the cluster kept", got)
	}
}

func TestFakeHeldDeleteEndsWithItsContext(t *testing.T) {
	dev := name(t, "dev")
	t.Run("cancelled", func(t *testing.T) {
		f := clustertest.New(devCluster())
		f.HoldDelete = make(chan struct{})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- f.Delete(ctx, dev, dedicated(t, dev)) }()
		awaitDeleteStarted(t, f)
		cancel()
		select {
		case err := <-done:
			var ce *cluster.Error
			if !errors.Is(err, context.Canceled) || errors.As(err, &ce) {
				t.Errorf("Delete = %v, want a bare context.Canceled", err)
			}
		case <-time.After(heldBound):
			t.Fatal("a held Delete did not return when its context was cancelled")
		}
		if got := listedNames(t, f); len(got) != 1 {
			t.Errorf("a cancelled deletion removed the cluster: %v", got)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		f := clustertest.New(devCluster())
		f.HoldDelete = make(chan struct{})
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- f.Delete(ctx, dev, dedicated(t, dev)) }()
		select {
		case err := <-done:
			var ce *cluster.Error
			if !errors.As(err, &ce) || ce.Class != cluster.ClassTimeout || ce.Op != cluster.OpDelete || !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Delete = %v, want a *cluster.Error of ClassTimeout, OpDelete, wrapping the deadline", err)
			}
		case <-time.After(heldBound):
			t.Fatal("a held Delete did not return when its deadline passed")
		}
		if got := listedNames(t, f); len(got) != 1 {
			t.Errorf("a deletion that timed out removed the cluster: %v", got)
		}
	})
}

func TestFakeWithoutHoldDeleteDoesNotWait(t *testing.T) {
	f := clustertest.New(devCluster())
	dev := name(t, "dev")
	done := make(chan error, 1)
	go func() { done <- f.Delete(context.Background(), dev, dedicated(t, dev)) }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Delete = %v", err)
		}
	case <-time.After(heldBound):
		t.Fatal("Delete waited with no HoldDelete")
	}
	select {
	case got := <-f.DeleteStarted():
		if got != dev {
			t.Errorf("DeleteStarted announced %q, want dev", got)
		}
	default:
		t.Error("DeleteStarted announced nothing for a deletion that ran")
	}
}

// DeleteCalls counts every call on entry: a refused one (zero name, a path that is not the dedicated one)
// and a cancelled one too, while the journal Calls() holds none of them.
func TestFakeCountsRefusedAndCancelledDeletes(t *testing.T) {
	f := clustertest.New(devCluster())
	dev := name(t, "dev")

	if err := f.Delete(context.Background(), cluster.Name{}, ""); err == nil {
		t.Fatal("Delete accepted the zero name")
	}
	if err := f.Delete(context.Background(), dev, "/home/me/.kube/config"); !errors.Is(err, cluster.ErrKubeconfigPath) {
		t.Fatalf("Delete with another file = %v, want ErrKubeconfigPath", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.Delete(cancelled, dev, dedicated(t, dev)); !errors.Is(err, context.Canceled) {
		t.Fatalf("Delete(cancelled) = %v", err)
	}
	if got := f.DeleteCalls(); got != 3 {
		t.Errorf("DeleteCalls() = %d, want 3: refused and cancelled calls are counted", got)
	}
	if got := f.Calls(); len(got) != 0 {
		t.Errorf("journal = %+v, want none: a call that was refused or ended is not recorded", got)
	}
	select {
	case got := <-f.DeleteStarted():
		t.Errorf("DeleteStarted announced %q for a call that never started", got)
	default:
	}
	if f.CreateCalls() != 0 {
		t.Error("a deletion was counted as a creation")
	}
	if err := f.Delete(context.Background(), dev, dedicated(t, dev)); err != nil {
		t.Fatal(err)
	}
	if got := f.DeleteCalls(); got != 4 {
		t.Errorf("DeleteCalls() = %d after a fourth call, want 4", got)
	}
}

func TestFakeDeleteCountersAreSafeForConcurrentUse(t *testing.T) {
	f := clustertest.New()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n := name(t, "c"+string(rune('a'+i)))
			_ = f.Delete(context.Background(), n, dedicated(t, n))
			_ = f.DeleteCalls()
		}()
	}
	wg.Wait()
	if f.DeleteCalls() != 20 || len(f.Calls()) != 20 {
		t.Errorf("DeleteCalls() = %d and %d journal entries, want 20 of each", f.DeleteCalls(), len(f.Calls()))
	}
}

// The suite every backend runs still passes on a fake that holds its deletions: it only calls Delete with
// an ended context, the zero name or a file that is not the dedicated one, which answer before the barrier.
func TestTheFakeStillConformsWithAHeldDelete(t *testing.T) {
	problems := problemsOf(t, func(testing.TB) cluster.Backend {
		f := clustertest.New()
		f.HoldDelete = make(chan struct{})
		return f
	})
	if len(problems) != 0 {
		t.Errorf("CheckBackend reported on the fake with HoldDelete set: %q", problems)
	}
}

func mustDev() cluster.Name {
	n, err := cluster.ParseNewName("dev")
	if err != nil {
		panic(err)
	}
	return n
}
