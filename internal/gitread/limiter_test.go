package gitread

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// The queue for a slot serves the commands of the reads that gate the opening first. `enter` does
// not block, so these tests ask in a known order and read who has the slot after each release:
// no goroutine, no clock.

func isReady(t *ticket) bool {
	select {
	case <-t.ready:
		return true
	default:
		return false
	}
}

func TestAFreeSlotIsTakenAtOnceWhateverTheClass(t *testing.T) {
	l := newLimiter(2)
	if a, b := l.enter(normal), l.enter(gating); !isReady(a) || !isReady(b) {
		t.Fatal("a command did not get a free slot at once")
	}
	if c := l.enter(gating); isReady(c) || l.waiting() != 1 {
		t.Errorf("a third command got a slot of two (waiting %d)", l.waiting())
	}
}

func TestAWaitingGatingCommandIsServedBeforeAWaitingOne(t *testing.T) {
	l := newLimiter(1)
	holder := l.enter(normal)
	first := l.enter(normal)  // asked first, not gating
	second := l.enter(normal) // asked second, not gating
	gate := l.enter(gating)   // asked last, gating
	if !isReady(holder) || isReady(first) || isReady(second) || isReady(gate) {
		t.Fatal("the queue is not as the test built it")
	}

	l.leave()
	if !isReady(gate) || isReady(first) || isReady(second) {
		t.Fatalf("after one release: gating %v, first %v, second %v; want the gating command alone", isReady(gate), isReady(first), isReady(second))
	}
	l.leave()
	if !isReady(first) || isReady(second) {
		t.Errorf("after two releases: first %v, second %v; want the older of the others", isReady(first), isReady(second))
	}
	l.leave()
	if !isReady(second) {
		t.Error("a command of the other class never ran once no gating command waited")
	}
	l.leave()
	if l.inUse() != 0 || l.waiting() != 0 {
		t.Errorf("%d held, %d waiting at the end", l.inUse(), l.waiting())
	}
}

func TestInsideAClassTheOrderIsTheOrderOfAsking(t *testing.T) {
	for _, p := range []priority{normal, gating} {
		l := newLimiter(1)
		l.enter(p)
		var line []*ticket
		for range 5 {
			line = append(line, l.enter(p))
		}
		for i := range line {
			l.leave()
			for j, other := range line {
				if got := isReady(other); got != (j <= i) {
					t.Fatalf("class %d, release %d: command %d ready = %v", p, i+1, j, got)
				}
			}
		}
	}
}

// A gating command that arrives while others wait goes in front of them, but a slot already
// handed over is not taken back.
func TestAGatingCommandDoesNotTakeASlotAlreadyGiven(t *testing.T) {
	l := newLimiter(1)
	l.enter(normal)
	waiting := l.enter(normal)
	l.leave()
	if !isReady(waiting) {
		t.Fatal("the waiting command did not get the slot")
	}
	late := l.enter(gating)
	if isReady(late) {
		t.Error("a gating command took the slot of a command that already had it")
	}
	l.leave()
	if !isReady(late) {
		t.Error("the gating command did not get the next slot")
	}
}

func TestAWaitingCommandThatGivesUpLeavesTheQueueAndHoldsNothing(t *testing.T) {
	l := newLimiter(1)
	l.enter(normal)
	gone := l.enter(gating)
	stays := l.enter(normal)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := l.wait(ctx, gone); err == nil {
		t.Fatal("a cancelled wait did not fail")
	}
	if l.waiting() != 1 {
		t.Fatalf("%d waiting after one gave up, want 1", l.waiting())
	}
	l.leave()
	if !isReady(stays) || isReady(gone) {
		t.Error("the slot went to the command that gave up, or not to the one that stayed")
	}
}

// The commands of the reads that gate the opening are the ones marked, and no others.
func TestOnlyTheReadsThatGateTheOpeningAreServedFirst(t *testing.T) {
	var mu sync.Mutex
	var seen []priority
	old := run
	run = func(ctx context.Context, _ gitexec.Spec) (gitexec.Result, error) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, priorityOf(ctx))
		return gitexec.Result{}, context.Canceled
	}
	t.Cleanup(func() { run = old })
	oldInspect := inspect
	inspect = func(ctx context.Context, _ string) (gitexec.Inspection, error) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, priorityOf(ctx))
		return gitexec.Inspection{}, context.Canceled
	}
	t.Cleanup(func() { inspect = oldInspect })

	repo := "/does/not/matter"
	reads := map[string]struct {
		read func(context.Context)
		want priority
	}{
		"state":     {func(c context.Context) { _, _ = ReadState(c, repo) }, gating},
		"head":      {func(c context.Context) { _, _ = ReadHead(c, repo) }, gating},
		"status":    {func(c context.Context) { _, _ = ReadStatus(c, repo, StatusRequest{}) }, gating},
		"commits":   {func(c context.Context) { _, _ = ReadCommits(c, repo, CommitsRequest{}) }, normal},
		"refs":      {func(c context.Context) { _, _ = ReadRefs(c, repo, RefsRequest{}) }, normal},
		"stashes":   {func(c context.Context) { _, _ = ReadStashes(c, repo) }, normal},
		"worktrees": {func(c context.Context) { _, _ = ReadWorktrees(c, repo) }, normal},
	}
	for name, tc := range reads {
		mu.Lock()
		seen = nil
		mu.Unlock()
		tc.read(t.Context())
		mu.Lock()
		got := append([]priority(nil), seen...)
		mu.Unlock()
		if len(got) == 0 {
			t.Errorf("%s started no command", name)
		}
		for _, p := range got {
			if p != tc.want {
				t.Errorf("%s: a command has priority %d, want %d", name, p, tc.want)
			}
		}
	}
}

// The priority travels with the context of a read, and a context that has none is normal.
func TestAContextWithoutAPriorityIsNormal(t *testing.T) {
	if priorityOf(t.Context()) != normal {
		t.Error("a bare context is not normal")
	}
	if priorityOf(gatingReads(t.Context())) != gating {
		t.Error("a marked context is not gating")
	}
}

// With one slot, the real queue serves a gating command before an older one of the other class.
func TestTheBoundServesAGatingCommandFirst(t *testing.T) {
	defer SwapForTest(Seams{Limit: 1})()
	var order []string
	var mu sync.Mutex
	entered := make(chan struct{})
	release := make(chan struct{})
	old := gitRun
	gitRun = func(_ context.Context, s gitexec.Spec) (gitexec.Result, error) {
		mu.Lock()
		order = append(order, s.Sub)
		first := len(order) == 1
		mu.Unlock()
		if first {
			close(entered)
			<-release
		}
		return gitexec.Result{}, nil
	}
	t.Cleanup(func() { gitRun = old })

	var wg sync.WaitGroup
	start := func(ctx context.Context, sub string) {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = bounded(ctx, gitexec.Spec{Sub: sub}) }()
	}
	start(t.Context(), "holder")
	<-entered
	start(t.Context(), "other")
	waitForQueue(t, 1)
	start(gatingReads(t.Context()), "gating")
	waitForQueue(t, 2)
	close(release)
	wg.Wait()

	if got := strings.Join(order, " "); got != "holder gating other" {
		t.Errorf("order = %q, want the gating command before the older one", got)
	}
}

// waitForQueue yields until n commands are in line, and fails the test after ten seconds. The
// goroutines are started by the test and reach the queue without waiting for anything else, so this
// spins for a moment, not for a clock.
func waitForQueue(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for slots.waiting() < n {
		if time.Now().After(deadline) {
			t.Fatalf("%d commands in line after 10 s, want %d", slots.waiting(), n)
		}
		runtime.Gosched()
	}
}

// The limit of a measurement is the bound for the commands that start after it, and is put back.
func TestTheLimitOfAMeasurementIsPutBack(t *testing.T) {
	if Limit() != MaxInFlight {
		t.Fatalf("Limit() = %d, want MaxInFlight", Limit())
	}
	restore := SetLimitForMeasurement(7)
	if Limit() != 7 {
		t.Errorf("Limit() = %d, want 7", Limit())
	}
	restore()
	if Limit() != MaxInFlight {
		t.Errorf("Limit() = %d after restore", Limit())
	}
	defer SetLimitForMeasurement(0)()
	if Limit() != MaxInFlight {
		t.Errorf("a limit of 0 changed the bound to %d", Limit())
	}
}

// The measurement seam is the timing tool's alone: no other code of the module sets the bound, so
// it is no setting of DevDesk.
func TestOnlyTheTimingToolSetsTheLimit(t *testing.T) {
	root := filepath.Join("..", "..")
	var users []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n != "." && n != ".." && strings.HasPrefix(n, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(src), "SetLimitForMeasurement") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "SetLimitForMeasurement" {
				users = append(users, filepath.ToSlash(path))
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if !strings.HasSuffix(u, "internal/gitread/cmd/gitread-timing/main.go") {
			t.Errorf("%s sets the bound of the reads: only the timing tool may", u)
		}
	}
	if len(users) == 0 {
		t.Error("the timing tool does not use the seam: the guard sees nothing")
	}
}
