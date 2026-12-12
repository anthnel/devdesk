package gitread

import (
	"context"
	"slices"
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
// The bound is on the number of `gitexec.Run` (and `gitexec.Inspect`) in flight, and a Run starts its
// processes one after another (the check of the repository, the reading of its configuration unless
// the form cannot start a filter driver, then the command; an Inspect is the check alone), so at most
// MaxInFlight git processes run at once. The slot is held for the whole Run and never
// while waiting for another read, so the bound cannot make two reads wait for each other.
//
// When more commands ask than there are slots, the commands of the reads that gate the opening
// of a repository (ReadState, ReadHead and ReadStatus: what the repository is, where HEAD is, and
// the status that waits for the first) are served before the others, and the others keep their
// order among themselves (see limiter).
const MaxInFlight = 4

// gitRun is gitexec.Run and a variable only so that a test of the bound and of the order of the
// reads gives it a delay (SwapForTest); `run` is what the reads call, and it keeps the bound.
var gitRun = gitexec.Run

// gitInspect is gitexec.Inspect, a variable for the same reason as gitRun.
var gitInspect = gitexec.Inspect

// inspect is what ReadState asks of the repository: the one `rev-parse` that checks it and says what
// kind it is (gitexec.Inspect), once a slot is free. It is a command of the bound like any `run`, and
// an Event reports it as a `rev-parse`.
var inspect = boundedInspect

// run starts one git command, once a slot is free. It is a variable only so that a test sees
// every Spec a read builds (recordSpecs); a test never replaces it with something that starts
// another program, and one that wraps it keeps the bound.
var run = bounded

// slots is the bound on the commands in flight. A test of the bound swaps it (SwapForTest).
var slots = newLimiter(MaxInFlight)

// Limit is the number of commands that may run at once now: MaxInFlight, unless the timing tool
// compares another bound (SetLimitForMeasurement).
func Limit() int { return slots.limit }

// SetLimitForMeasurement replaces the bound for the commands that start after it, and returns the
// function that puts the old one back. It is for the timing tool, which compares bounds on a
// machine to see what a higher one would buy: it is no setting of DevDesk, nothing reads it from
// the configuration or the environment, and no other code calls it (TestOnlyTheTimingToolSetsTheLimit).
// A value below one changes nothing. Call it before any read starts: it is not safe against reads
// already in flight.
func SetLimitForMeasurement(n int) (restore func()) {
	old := slots
	if n > 0 {
		slots = newLimiter(n)
	}
	return func() { slots = old }
}

// priority is the class of a command in the queue for a slot.
type priority int

const (
	// normal is every read that fills a level of the view.
	normal priority = iota
	// gating is a read whose answer the others wait for or that can end the whole opening.
	gating
)

type priorityKey struct{}

// gatingReads marks the context of a read that gates the opening, so that its commands go
// before the others in the queue for a slot.
func gatingReads(ctx context.Context) context.Context {
	return context.WithValue(ctx, priorityKey{}, gating)
}

func priorityOf(ctx context.Context) priority {
	if p, ok := ctx.Value(priorityKey{}).(priority); ok {
		return p
	}
	return normal
}

// limiter hands out at most `limit` slots. A command that asks while every slot is held waits in the
// queue of its priority; when a slot is given back, the oldest waiting command of the gating
// class takes it, and only when none waits the oldest of the others does. Inside a class the
// order is the order of asking. A waiting command that gives up (its context ended) leaves the
// queue and never holds a slot.
//
// The gating class is the commands of two or three reads that each end, so the others are
// delayed by at most those commands and never starved: once none of them waits, the others run.
type limiter struct {
	limit  int
	mu     sync.Mutex
	held   int
	queues [2][]*ticket
}

func newLimiter(limit int) *limiter { return &limiter{limit: limit} }

// ticket is a place in the queue. ready is closed when the slot is the holder's.
type ticket struct {
	ready chan struct{}
	p     priority
}

// enter asks for a slot: the ticket is ready at once when one is free, and queued otherwise. It
// does not block, so the order of the queue is the order of the calls.
func (l *limiter) enter(p priority) *ticket {
	t := &ticket{ready: make(chan struct{}), p: p}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held < l.limit {
		l.held++
		close(t.ready)
		return t
	}
	l.queues[p] = append(l.queues[p], t)
	return t
}

// leave gives a slot back and hands it to the first command in line.
func (l *limiter) leave() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.held--
	l.grant()
}

// grant gives the free slots to the waiting commands, gating class first. The lock is held.
func (l *limiter) grant() {
	for l.held < l.limit {
		var next *ticket
		for p := len(l.queues) - 1; p >= 0 && next == nil; p-- {
			if q := l.queues[p]; len(q) > 0 {
				next, l.queues[p] = q[0], q[1:]
			}
		}
		if next == nil {
			return
		}
		l.held++
		close(next.ready)
	}
}

// wait blocks until the ticket has its slot, or the context ends. A context that ends leaves the
// queue; a slot that was handed over in the meantime is given back, so a command that gave up
// holds nothing.
func (l *limiter) wait(ctx context.Context, t *ticket) error {
	select {
	case <-t.ready:
		return nil
	case <-ctx.Done():
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-t.ready:
		l.held--
		l.grant()
	default:
		l.queues[t.p] = slices.DeleteFunc(l.queues[t.p], func(o *ticket) bool { return o == t })
	}
	return ctx.Err()
}

// inUse is the number of slots held, and waiting the number of commands in line.
func (l *limiter) inUse() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.held
}

func (l *limiter) waiting() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.queues[normal]) + len(l.queues[gating])
}

// bounded waits for a slot, runs the command and gives the slot back. The wait ends with the
// context, so a read of a generation that was cancelled never keeps a slot or a goroutine.
func bounded(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
	var res gitexec.Result
	err := slotted(ctx, s.Sub, func() (time.Duration, int, error) {
		var err error
		res, err = gitRun(ctx, s)
		return res.Elapsed, res.Processes, err
	})
	return res, err
}

// boundedInspect is bounded for gitexec.Inspect.
func boundedInspect(ctx context.Context, repo string) (gitexec.Inspection, error) {
	var got gitexec.Inspection
	err := slotted(ctx, "rev-parse", func() (time.Duration, int, error) {
		var err error
		got, err = gitInspect(ctx, repo)
		return got.Elapsed, got.Processes, err
	})
	return got, err
}

// slotted is what a command of the bound is: the wait for a slot, the events that say it started
// and ended, the delay a test adds, and the command itself, which reports how long it took, how many
// processes it started and how it ended.
func slotted(ctx context.Context, sub string, do func() (elapsed time.Duration, processes int, err error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	sl := slots
	if err := sl.wait(ctx, sl.enter(priorityOf(ctx))); err != nil {
		return err
	}
	defer sl.leave()

	id := runIDs.Add(1)
	notify(Event{ID: id, Sub: sub})
	if d := testLatency.Load(); d > 0 {
		wait(ctx, time.Duration(d))
	}
	elapsed, processes, err := do()
	notify(Event{ID: id, Sub: sub, Done: true, Elapsed: elapsed, Failed: err != nil, Processes: processes})
	return err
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
	// Processes is how many git processes the command started, on the end only
	// (gitexec.Result.Processes): the executor counts them, nothing here assumes a number.
	Processes int
}

var (
	runIDs   atomic.Uint64
	observer atomic.Pointer[func(Event)]
	// testLatency is the delay a test adds to every command, inside its slot.
	testLatency atomic.Int64
)

// Observe reports the start and the end of every command the reads run, to f, until the
// returned function is called. f is called from the goroutine of the command, inside its slot, and
// must return at once; the commands of one read can run together (ReadState, ReadHead), so f can
// be called from several goroutines at once and guards what it keeps. One observer at a time: it is how the timing tool counts the commands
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
	restoreLimit := SetLimitForMeasurement(s.Limit)
	oldLatency := testLatency.Load()
	testLatency.Store(int64(s.Latency))
	return func() {
		restoreLimit()
		testLatency.Store(oldLatency)
	}
}
