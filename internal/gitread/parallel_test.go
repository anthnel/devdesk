package gitread

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The reads that need several commands start them together, and no more than MaxInFlight run at
// once whatever the number of reads asking (GG-37). The tests give every command a delay inside
// its slot, so that commands which could overlap do, and read what ran from Observe: the
// order the commands started and ended in, not the clock.

// trace records the events of Observe.
type trace struct {
	mu     sync.Mutex
	events []Event
	live   int
	peak   int
}

func observed(t *testing.T) *trace {
	t.Helper()
	tr := &trace{}
	stop := Observe(func(e Event) {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		tr.events = append(tr.events, e)
		if e.Done {
			tr.live--
			return
		}
		tr.live++
		tr.peak = max(tr.peak, tr.live)
	})
	t.Cleanup(stop)
	return tr
}

func (tr *trace) all() []Event {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return append([]Event(nil), tr.events...)
}

func (tr *trace) starts() int {
	n := 0
	for _, e := range tr.all() {
		if !e.Done {
			n++
		}
	}
	return n
}

func (tr *trace) maxLive() int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.peak
}

func TestTheCommandsOfOneReadStartTogether(t *testing.T) {
	r := gitrepo.New(t)
	reads := []struct {
		name string
		runs int
		read func(context.Context) error
	}{
		{"state", 2, func(ctx context.Context) error { _, err := ReadState(ctx, r.Root); return err }},
		{"head", 2, func(ctx context.Context) error { _, err := ReadHead(ctx, r.Root); return err }},
		// one command for the three namespaces
		{"refs", 1, func(ctx context.Context) error { _, err := ReadRefs(ctx, r.Root, RefsRequest{}); return err }},
		// and the three kinds of a repository that is over the caps, one command each
		{"refs, kind by kind", 3, func(ctx context.Context) error { _, err := readEachKind(ctx, r.Root, MaxRefs); return err }},
	}
	for _, tc := range reads {
		t.Run(tc.name, func(t *testing.T) {
			defer SwapForTest(Seams{Latency: 150 * time.Millisecond})()
			tr := observed(t)
			if err := tc.read(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := tr.starts(); got != tc.runs {
				t.Fatalf("%d commands, want %d", got, tc.runs)
			}
			if got := Depth(tr.all()); got != 1 {
				t.Errorf("the %d commands of the read ran %d deep, want all at once", tc.runs, got)
			}
			if got := tr.maxLive(); got != tc.runs {
				t.Errorf("at most %d ran at once, want %d", got, tc.runs)
			}
		})
	}
}

// Many reads at once never have more than MaxInFlight commands running, and do reach it.
func TestNoMoreThanMaxInFlightRunAtOnce(t *testing.T) {
	r := gitrepo.New(t)
	defer SwapForTest(Seams{Latency: 40 * time.Millisecond})()
	tr := observed(t)

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(3)
		go func() { defer wg.Done(); _, _ = ReadRefs(t.Context(), r.Root, RefsRequest{}) }()
		go func() { defer wg.Done(); _, _ = ReadState(t.Context(), r.Root) }()
		go func() { defer wg.Done(); _, _ = ReadHead(t.Context(), r.Root) }()
	}
	wg.Wait()

	// the state is two commands, the head two, the references one
	if got := tr.starts(); got != 4*(1+2+2) {
		t.Fatalf("%d commands ran, want %d", got, 4*(1+2+2))
	}
	if got := tr.maxLive(); got != MaxInFlight {
		t.Errorf("%d commands ran at once at most, want exactly MaxInFlight = %d", got, MaxInFlight)
	}
	if MaxInFlight != 4 {
		t.Errorf("MaxInFlight is %d: the opening of a repository is bounded to 4 processes", MaxInFlight)
	}
	// 20 commands through 4 slots take at least 5 turns one after another
	if got := Depth(tr.all()); got < 5 {
		t.Errorf("depth %d: commands ran past the bound", got)
	}
}

// A command waits for a slot, not for the end of the one that holds it before it is asked.
func TestACommandStartsAsSoonAsASlotIsFree(t *testing.T) {
	r := gitrepo.New(t)
	defer SwapForTest(Seams{Latency: 30 * time.Millisecond, Limit: 1})()
	tr := observed(t)
	if _, err := readEachKind(t.Context(), r.Root, MaxRefs); err != nil {
		t.Fatal(err)
	}
	if got := tr.maxLive(); got != 1 {
		t.Errorf("%d ran at once with one slot", got)
	}
	if got := Depth(tr.all()); got != 3 {
		t.Errorf("depth %d, want the three commands one after another", got)
	}
}

// Cancelling a read ends it, the commands that wait for a slot included, and gives every slot back:
// no goroutine is left behind.
func TestACancelledReadKeepsNoSlotAndNoGoroutine(t *testing.T) {
	r := gitrepo.New(t)
	defer SwapForTest(Seams{Latency: time.Minute, Limit: 1})()
	ctx, cancel := context.WithCancel(t.Context())

	done := make(chan error, 1)
	go func() { _, err := readEachKind(ctx, r.Root, MaxRefs); done <- err }()
	// one command holds the slot, two wait for it
	deadline := time.Now().Add(10 * time.Second)
	for slots.inUse() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a cancelled read answered")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the read did not end with its context")
	}
	if n := slots.inUse(); n != 0 {
		t.Errorf("%d slots still held", n)
	}
}

func TestDepthOfOverlappingAndSuccessiveCommands(t *testing.T) {
	ev := func(id uint64, done bool) Event { return Event{ID: id, Sub: "x", Done: done} }
	// 1 and 2 overlap, 3 starts after both ended, 4 starts while 3 runs
	events := []Event{ev(1, false), ev(2, false), ev(1, true), ev(2, true), ev(3, false), ev(4, false), ev(3, true), ev(4, true)}
	if got := Depth(events); got != 2 {
		t.Errorf("depth = %d, want 2", got)
	}
	if got := Depth(nil); got != 0 {
		t.Errorf("depth of nothing = %d", got)
	}
}

// The processes are what the executor said each command started, not a number the package assumes.
func TestProcessesAreCountedFromWhatTheCommandsReport(t *testing.T) {
	end := func(id uint64, processes int) Event { return Event{ID: id, Sub: "x", Done: true, Processes: processes} }
	start := func(id uint64) Event { return Event{ID: id, Sub: "x"} }
	// 1 (3 processes) and 2 (2) overlap, 3 (2) starts after both ended, 4 (3) overlaps 3
	events := []Event{start(1), start(2), end(2, 2), end(1, 3), start(3), start(4), end(3, 2), end(4, 3)}
	if got := ProcessCount(events); got != 10 {
		t.Errorf("ProcessCount = %d, want 10", got)
	}
	if got := ProcessDepth(events); got != 6 { // 1 then 4: 3 + 3
		t.Errorf("ProcessDepth = %d, want 6", got)
	}
	if got := Depth(events); got != 2 {
		t.Errorf("Depth = %d, want 2", got)
	}
	// a command with no end reported counts no process, and is taken as ended last
	if got := ProcessCount([]Event{start(1)}); got != 0 {
		t.Errorf("ProcessCount of a command that never ended = %d", got)
	}
	if got := ProcessDepth(nil); got != 0 {
		t.Errorf("ProcessDepth of nothing = %d", got)
	}
}

// A function that panics ends neither the process nor the others: they finish, their slots are
// given back, and the panic is raised again in the caller, where a Cmd can be recovered.
func TestAPanicInOneCommandOfARead(t *testing.T) {
	defer SwapForTest(Seams{Limit: 2})()
	finished := make(chan string, 2)
	var got any
	func() {
		defer func() { got = recover() }()
		together(
			func() { panic("boom") },
			func() {
				// runs a command through the bound, with a slot to give back
				_, _ = run(t.Context(), gitexec.Spec{})
				finished <- "a"
			},
			func() { finished <- "b" },
		)
	}()
	if got != "boom" {
		t.Fatalf("recovered %v, want the panic of the function raised again", got)
	}
	if len(finished) != 2 {
		t.Errorf("%d of the other functions finished, want 2", len(finished))
	}
	if n := slots.inUse(); n != 0 {
		t.Errorf("%d slots still held", n)
	}
}

// A panic inside a command (here the observer's) gives its slot back too.
func TestAPanicInsideACommandGivesItsSlotBack(t *testing.T) {
	defer SwapForTest(Seams{Limit: 1})()
	stop := Observe(func(Event) { panic("observer") })
	defer stop()
	func() {
		defer func() { _ = recover() }()
		_, _ = run(t.Context(), gitexec.Spec{})
	}()
	if n := slots.inUse(); n != 0 {
		t.Errorf("%d slots held after a panic", n)
	}
}

// The stop of an older observer does not remove the one that replaced it.
func TestTheStopOfAnOlderObserverKeepsTheNewOne(t *testing.T) {
	var old, current int
	stopOld := Observe(func(Event) { old++ })
	stopNew := Observe(func(Event) { current++ })
	stopOld()
	notify(Event{})
	if old != 0 || current != 1 {
		t.Errorf("old %d, new %d: the old stop removed the new observer", old, current)
	}
	stopNew()
	notify(Event{})
	if current != 1 {
		t.Error("the observer is still called after its own stop")
	}
}
