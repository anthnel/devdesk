package cluster

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// OC-63a1 (DEVDESK-880), step 3: the lane serializes the operations that change clusters. One at a
// time, first come first served, the others wait (plan 63a J2, D194 point 5). Listing never takes it.
//
// Needs, to compile and go green (internal/cluster/lane.go):
//
//	type Lane struct{ ... }                    // safe for concurrent use
//	func NewLane() *Lane
//	func (l *Lane) Acquire(ctx context.Context) (release func(), err error)
//	func (l *Lane) waiting() int               // UNEXPORTED, read by these tests only: how many Acquire
//	                                           // calls are queued and not granted yet. It is what lets
//	                                           // a test put goroutines in a known arrival order without
//	                                           // a sleep (plan step 3: "un acces de test du paquet").
//
// The tests decide by channels and by waiting(), never by sleeping: the bounds below only end a
// test that would hang.

const laneBound = 2 * time.Second

// waitWaiting polls waiting() until it is n; the deadline only ends a hung test.
func waitWaiting(t *testing.T, l *Lane, n int) {
	t.Helper()
	deadline := time.Now().Add(laneBound)
	for l.waiting() != n {
		if time.Now().After(deadline) {
			t.Fatalf("waiting() = %d, want %d", l.waiting(), n)
		}
		runtime.Gosched()
	}
}

func mustAcquire(t *testing.T, l *Lane) func() {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), laneBound)
	defer cancel()
	release, err := l.Acquire(ctx)
	if err != nil {
		t.Fatalf("Acquire = %v, want the lane", err)
	}
	if release == nil {
		t.Fatal("Acquire returned no release function")
	}
	return release
}

// acquired is the outcome of one Acquire running in its own goroutine.
type acquired struct {
	release func()
	err     error
}

func acquireInBackground(l *Lane, ctx context.Context) <-chan acquired {
	out := make(chan acquired, 1)
	go func() {
		release, err := l.Acquire(ctx)
		out <- acquired{release, err}
	}()
	return out
}

func recv(t *testing.T, ch <-chan acquired, what string) acquired {
	t.Helper()
	select {
	case got := <-ch:
		return got
	case <-time.After(laneBound):
		t.Fatalf("%s: nothing after %v", what, laneBound)
		return acquired{}
	}
}

func TestAFreeLaneIsGrantedAtOnce(t *testing.T) {
	l := NewLane()
	release := mustAcquire(t, l)
	release()
	mustAcquire(t, l)() // and again: a released lane is free
	if l.waiting() != 0 {
		t.Errorf("waiting() = %d on a lane nobody waits for", l.waiting())
	}
}

func TestLaneGrantsOneAtATimeInArrivalOrder(t *testing.T) {
	l := NewLane()
	releaseA := mustAcquire(t, l)

	const waiters = 4
	order := make(chan int, waiters)
	letGo := make([]chan struct{}, waiters+1)
	for i := 1; i <= waiters; i++ {
		letGo[i] = make(chan struct{})
		go func(i int) {
			release, err := l.Acquire(context.Background())
			if err != nil {
				t.Errorf("waiter %d: Acquire = %v", i, err)
				return
			}
			order <- i
			<-letGo[i]
			release()
		}(i)
		waitWaiting(t, l, i) // waiter i is in the queue before waiter i+1 starts: the arrival order is known
	}

	releaseA()
	for want := 1; want <= waiters; want++ {
		select {
		case got := <-order:
			if got != want {
				t.Fatalf("the lane went to waiter %d, want waiter %d (first come, first served)", got, want)
			}
		case <-time.After(laneBound):
			t.Fatalf("waiter %d never got the lane", want)
		}
		if got := l.waiting(); got != waiters-want {
			t.Errorf("waiting() = %d while waiter %d holds the lane, want %d: more than one was granted", got, want, waiters-want)
		}
		select {
		case extra := <-order:
			t.Fatalf("waiter %d was granted while waiter %d still holds the lane", extra, want)
		default:
		}
		close(letGo[want])
	}
}

// The holder is the only one: whoever asks while it holds waits, whatever the context.
func TestAHeldLaneIsNotGrantedToAnotherAsker(t *testing.T) {
	l := NewLane()
	release := mustAcquire(t, l)
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := l.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Acquire on a held lane = %v, want the deadline: the lane is held", err)
	}
	if l.waiting() != 0 {
		t.Errorf("waiting() = %d after the asker gave up, want 0", l.waiting())
	}
}

func TestReleaseTwiceDoesNothing(t *testing.T) {
	l := NewLane()
	releaseA := mustAcquire(t, l)
	releaseA()
	releaseB := mustAcquire(t, l) // B holds the lane now
	releaseC := acquireInBackground(l, context.Background())
	waitWaiting(t, l, 1)

	releaseA() // a stale second release of A: B still holds the lane
	if l.waiting() != 1 {
		t.Fatalf("waiting() = %d after a stale release, want 1: the second release of A handed B's lane to the waiter", l.waiting())
	}
	select {
	case got := <-releaseC:
		t.Fatalf("the waiter was granted the lane by a stale release (err %v)", got.err)
	default:
	}

	releaseB()
	got := recv(t, releaseC, "the waiter after B released")
	if got.err != nil {
		t.Fatalf("the waiter: %v", got.err)
	}
	got.release()
}

func TestAWaiterThatGivesUpLeavesTheQueue(t *testing.T) {
	l := NewLane()
	releaseA := mustAcquire(t, l)

	ctxB, cancelB := context.WithCancel(context.Background())
	b := acquireInBackground(l, ctxB)
	waitWaiting(t, l, 1)
	c := acquireInBackground(l, context.Background())
	waitWaiting(t, l, 2)

	cancelB()
	if got := recv(t, b, "B after its cancel"); !errors.Is(got.err, context.Canceled) {
		t.Fatalf("B = %v, want context.Canceled", got.err)
	}
	waitWaiting(t, l, 1)

	releaseA()
	got := recv(t, c, "C after A released")
	if got.err != nil {
		t.Fatalf("C: %v", got.err)
	}
	got.release()
	mustAcquire(t, l)() // the lane is free again: nothing was left behind by B
}

// The queue stays first come first served when someone in the middle gives up.
func TestTheOrderHoldsWhenTheMiddleOneLeaves(t *testing.T) {
	l := NewLane()
	releaseA := mustAcquire(t, l)

	b := acquireInBackground(l, context.Background())
	waitWaiting(t, l, 1)
	ctxC, cancelC := context.WithCancel(context.Background())
	c := acquireInBackground(l, ctxC)
	waitWaiting(t, l, 2)
	d := acquireInBackground(l, context.Background())
	waitWaiting(t, l, 3)

	cancelC()
	if got := recv(t, c, "C"); !errors.Is(got.err, context.Canceled) {
		t.Fatalf("C = %v, want context.Canceled", got.err)
	}
	waitWaiting(t, l, 2)

	releaseA()
	gotB := recv(t, b, "B")
	if gotB.err != nil {
		t.Fatal(gotB.err)
	}
	select {
	case got := <-d:
		t.Fatalf("D was granted (err %v) before B released", got.err)
	default:
	}
	gotB.release()
	gotD := recv(t, d, "D")
	if gotD.err != nil {
		t.Fatal(gotD.err)
	}
	gotD.release()
}

func TestAnEndedContextReturnsAtOnce(t *testing.T) {
	t.Run("on a free lane", func(t *testing.T) {
		l := NewLane()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		release, err := l.Acquire(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Acquire(cancelled) = %v, want context.Canceled", err)
		}
		if release != nil {
			t.Error("a release function came with the error")
		}
		mustAcquire(t, l)() // the lane was not taken
	})
	t.Run("an expired deadline", func(t *testing.T) {
		l := NewLane()
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		if _, err := l.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Acquire(expired) = %v, want context.DeadlineExceeded", err)
		}
		mustAcquire(t, l)()
	})
	t.Run("on a held lane it does not even queue", func(t *testing.T) {
		l := NewLane()
		held := mustAcquire(t, l)
		defer held()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := l.Acquire(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("Acquire(cancelled) = %v, want context.Canceled", err)
		}
		if l.waiting() != 0 {
			t.Errorf("waiting() = %d: a cancelled asker joined the queue", l.waiting())
		}
	})
}

// A release that races the end of a waiter's context: the grant is either taken (the waiter holds
// the lane and gives it back) or given back by Acquire itself. Either way the lane is never lost.
// Run under -race: `mise run test-race`.
func TestAGrantRacingTheEndGivesTheLaneBack(t *testing.T) {
	for i := range 1000 {
		l := NewLane()
		releaseA := mustAcquire(t, l)
		ctxB, cancelB := context.WithCancel(context.Background())
		b := acquireInBackground(l, ctxB)
		waitWaiting(t, l, 1)

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); <-start; releaseA() }()
		go func() { defer wg.Done(); <-start; cancelB() }()
		close(start)
		wg.Wait()

		got := recv(t, b, "B")
		if got.err == nil {
			got.release() // B won the race and holds the lane: it gives it back
		}
		ctx, cancel := context.WithTimeout(context.Background(), laneBound)
		release, err := l.Acquire(ctx)
		cancel()
		if err != nil {
			t.Fatalf("round %d: the lane is lost after a grant raced a cancel (B: %v): %v", i, got.err, err)
		}
		release()
	}
}

// Many goroutines, one holder at a time: the lane is a mutual exclusion, and this runs under -race.
func TestAtMostOneHolderAtATime(t *testing.T) {
	l := NewLane()
	var inside, worst atomic.Int32
	var guarded int // written under the lane only: -race fails if two holders ever overlap
	var wg sync.WaitGroup
	for range 60 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := l.Acquire(context.Background())
			if err != nil {
				t.Errorf("Acquire = %v", err)
				return
			}
			n := inside.Add(1)
			for {
				w := worst.Load()
				if n <= w || worst.CompareAndSwap(w, n) {
					break
				}
			}
			guarded++
			runtime.Gosched()
			inside.Add(-1)
			release()
		}()
	}
	wg.Wait()
	if worst.Load() != 1 {
		t.Errorf("%d holders at once, want 1", worst.Load())
	}
	if guarded != 60 {
		t.Errorf("%d of 60 goroutines held the lane", guarded)
	}
}

// Two lanes do not know each other: the process-wide one is a variable of the view, a test makes
// its own.
func TestLanesAreIndependent(t *testing.T) {
	a, b := NewLane(), NewLane()
	releaseA := mustAcquire(t, a)
	defer releaseA()
	mustAcquire(t, b)()
}

// A release may come from another goroutine than the one that acquired (the creation chain acquires
// in one Cmd and releases in the next).
func TestReleaseMayRunOnAnotherGoroutine(t *testing.T) {
	l := NewLane()
	release := mustAcquire(t, l)
	done := make(chan struct{})
	go func() { release(); close(done) }()
	<-done
	mustAcquire(t, l)()
}
