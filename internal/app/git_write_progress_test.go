package app

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitview"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-33b (DEVDESK-938, D244), step 3 at the router: the elapsed time of a git write is repainted by the router's one
// animation chain. The view arms no timer for it (Rules 110, 128): it reads a clock at every render, and what makes it
// render is the chain, which runs as long as a run of the registry is not settled (`a.jobs.Running() > 0`, cadence()),
// whatever app.motion says, since a static motion only pins the blink phase and the durations a view shows must go on moving
// (DEVDESK-341, TestARunningJobChainsAtTheBlinkInterval). A git write is a run from its admission to its result.
//
// The contract of production: gitview.SwapOpClockForTest(func() time.Time) (restore func()) in write_testing.go (it swaps
// the clock `opNow` of the elapsed time, and panics outside a test binary, as SwapPlatformForTest does), and
// gitview.Write.Progress / gitview.OpProgress (gitview's operation_progress_test.go holds their meaning). Global state (the
// clock, the registry, animationEvery), so no t.Parallel.

func TestTheRouterRepaintsTheElapsedTimeOfAGitWriteUnderStaticMotionAndStopsWhenItEnds(t *testing.T) {
	b := newWriteBench(t)
	stubAnimationEvery(t, time.UnixMilli(1000)) // a tick is answered at once, and its interval recorded by the chain itself
	b.a.setMotionStatic(true)

	var now atomic.Int64
	now.Store(time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC).UnixNano())
	t.Cleanup(gitview.SwapOpClockForTest(func() time.Time { return time.Unix(0, now.Load()).UTC() }))

	// the control: nothing runs, the view may blink, and a static motion keeps the chain down
	if d, ok := b.a.wantedCadence(); ok {
		t.Fatalf("the chain is wanted (%v) with nothing running under a static motion: the control proves nothing", d)
	}

	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	t.Cleanup(free)
	w := branchWrite("topic", func(ctx context.Context, repo string) (gitexec.Result, error) {
		close(started)
		select {
		case <-ctx.Done():
			return gitexec.Result{}, ctx.Err()
		case <-release:
			return gitexec.Result{}, nil
		}
	})
	w.Progress = func(p gitview.OpProgress) components.Status {
		return components.Status{Text: "Working — " + p.Elapsed.String(), Activity: true}
	}

	var work tea.Cmd
	for _, msg := range testutil.Msgs(b.start(t, w)) {
		if start, ok := msg.(jobs.StartMsg); ok {
			_, work = b.a.Update(start)
		}
	}
	answer := make(chan tea.Msg, 1)
	go func() {
		for _, msg := range testutil.Msgs(work) {
			if _, ok := msg.(gitview.GitOpResultMsg); ok {
				answer <- msg
			}
		}
	}()
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("the write never started")
	}

	if b.a.jobs.Running() != 1 {
		t.Fatalf("the registry runs %d run(s), want the write's", b.a.jobs.Running())
	}
	if !b.a.anim.ticking {
		t.Fatal("a git write runs and the router started no animation chain: the elapsed time would never be repainted")
	}
	if d, ok := b.a.wantedCadence(); !ok || d != animationBlinkInterval {
		t.Errorf("cadence (%v, %v), want the blink interval %v while a write runs, static motion included", d, ok, animationBlinkInterval)
	}

	for i := 1; i <= 3; i++ {
		now.Add(int64(5 * time.Second))
		cmd := tickAt(b.a, int64(1000+500*i))
		if _, renewed := testutil.MsgOf[animationTickMsg](cmd); !renewed {
			t.Fatalf("tick %d did not renew the chain while the write runs", i)
		}
		want := "Working — " + (time.Duration(i) * 5 * time.Second).String()
		if got := gitFooter(b.view(t)); !strings.Contains(got, want) {
			t.Errorf("tick %d: the footer of the git view is %q, want it to say %q", i, got, want)
		}
	}

	free()
	var result tea.Msg
	select {
	case result = <-answer:
	case <-time.After(30 * time.Second):
		t.Fatal("the write did not end")
	}
	b.a.Update(result)
	if b.a.jobs.Running() != 0 || b.view(t).Running() {
		t.Fatalf("the write is still running after its result (registry %d)", b.a.jobs.Running())
	}
	cmd := tickAt(b.a, 5000)
	if _, renewed := testutil.MsgOf[animationTickMsg](cmd); renewed {
		t.Error("the chain went on after the write ended: nothing animates any more")
	}
	if got := gitFooter(b.view(t)); strings.Contains(got, "Working") {
		t.Errorf("the line outlived the write: %q", got)
	}
}
