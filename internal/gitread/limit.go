package gitread

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// MaxInFlight is the most git commands the reads of this package have running at once, whatever
// number of reads ask. A read that needs several commands starts them together (see together), so
// opening a repository does not wait for one command to end before the next starts, and this bound
// is what keeps that from starting a dozen processes on a machine where starting one is slow.
//
// The bound is on the number of `gitexec.Run` in flight, and a Run starts its processes one after
// another (the check of the repository, the reading of its configuration, then the command), so
// at most MaxInFlight git processes run at once. The slot is held for the whole Run and never
// while waiting for another read, so the bound cannot make two reads wait for each other.
const MaxInFlight = 4

// gitRun is gitexec.Run and a variable only so that a test of the bound and of the order of the
// reads gives it a delay (SwapForTest); `run` is what the reads call, and it keeps the bound.
var gitRun = gitexec.Run

// run starts one git command, once a slot is free. It is a variable only so that a test sees
// every Spec a read builds (recordSpecs); a test never replaces it with something that starts
// another program, and one that wraps it keeps the bound.
var run = bounded

// slots holds one token for each Run in flight. A test of the bound swaps it (SwapForTest).
var slots = make(chan struct{}, MaxInFlight)

// bounded waits for a slot, runs the command and gives the slot back. The wait ends with the
// context, so a read of a generation that was cancelled never keeps a slot or a goroutine.
func bounded(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
	if err := ctx.Err(); err != nil {
		return gitexec.Result{}, err
	}
	sl := slots
	select {
	case sl <- struct{}{}:
	case <-ctx.Done():
		return gitexec.Result{}, ctx.Err()
	}
	defer func() { <-sl }()

	id := runIDs.Add(1)
	notify(Event{ID: id, Sub: s.Sub})
	if d := testLatency.Load(); d > 0 {
		wait(ctx, time.Duration(d))
	}
	res, err := gitRun(ctx, s)
	notify(Event{ID: id, Sub: s.Sub, Done: true, Elapsed: res.Elapsed, Failed: err != nil})
	return res, err
}

func wait(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

// together runs the functions at the same time and returns when every one has returned. The
// number of git commands that run at once is bounded by `run`, not by the number of functions.
// A function ends with the context of its read, so none outlives it.
//
// A function that panics does not end the process from a goroutine nobody can recover in: the
// panic is caught there, the others are waited for (their slots are given back by `bounded`),
// and the first panic, in the order of the functions, is raised again in the caller's goroutine,
// where the Cmd of the view was before the commands started together.
func together(fns ...func()) {
	var wg sync.WaitGroup
	wg.Add(len(fns))
	panics := make([]*caught, len(fns))
	for i, fn := range fns {
		go func() {
			defer wg.Done()
			defer func() {
				if v := recover(); v != nil {
					panics[i] = &caught{value: v}
				}
			}()
			fn()
		}()
	}
	wg.Wait()
	for _, c := range panics {
		if c != nil {
			panic(c.value)
		}
	}
}

// caught is a recovered panic: a pointer tells "no panic" from a panic of nil-like value.
type caught struct{ value any }

// Event is what Observe reports about one command: it starts, then it is done. Sub is the
// subcommand ("rev-parse", "for-each-ref"), a word the code wrote: no path, no name of a branch
// and no value ever reaches an Event.
type Event struct {
	// ID pairs the start of a command with its end.
	ID  uint64
	Sub string
	// Done is false for the start and true for the end.
	Done bool
	// Elapsed is how long the command took, on the end only: the checks of the repository
	// included, the wait for a free slot not.
	Elapsed time.Duration
	// Failed says the command ended with an error (a command that exits 1 to say "no" is one).
	Failed bool
}

var (
	runIDs   atomic.Uint64
	observer atomic.Pointer[func(Event)]
	// testLatency is the delay a test adds to every command, inside its slot.
	testLatency atomic.Int64
)

// Observe reports the start and the end of every command the reads run, to f, until the
// returned function is called. f is called from the goroutine of the read, inside its slot, and
// must return at once. One observer at a time: it is how the timing tool counts the commands
// and how a test counts the order they ran in.
func Observe(f func(Event)) (stop func()) {
	mine := &f
	observer.Store(mine)
	// a stop of an older observer does not remove the one that replaced it
	return func() { observer.CompareAndSwap(mine, nil) }
}

func notify(e Event) {
	if f := observer.Load(); f != nil {
		(*f)(e)
	}
}

// Seams is what a test changes about how the reads start git.
type Seams struct {
	// Latency is added to every command, inside its slot, as a git that is slow to start would.
	Latency time.Duration
	// Limit replaces MaxInFlight when it is above zero.
	Limit int
}

// SwapForTest changes the seams and returns the function that puts them back. It panics outside
// a test binary. The seams are global: a test that uses them does not call t.Parallel.
func SwapForTest(s Seams) (restore func()) {
	if !testing.Testing() {
		panic("gitread: SwapForTest outside a test")
	}
	oldSlots, oldLatency := slots, testLatency.Load()
	if s.Limit > 0 {
		slots = make(chan struct{}, s.Limit)
	}
	testLatency.Store(int64(s.Latency))
	return func() {
		slots = oldSlots
		testLatency.Store(oldLatency)
	}
}
