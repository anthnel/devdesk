package gitview

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-33b (DEVDESK-938, D244), step 3: the machinery of a write learns two things, and every other write keeps its words.
//
//  1. The line the footer derives while a write runs can carry the time elapsed (and, after esc, the time since esc), read
//     from a clock at every render: nothing is a timer and no message is needed for the text to move.
//  2. A write can say its own stop: when esc was pressed and the write was made all the same, it says its own success
//     sentence in place of `Done before the cancellation arrived`, and a failure it explains keeps its sentence in place
//     of `Cancelled`.
//
// The contract of production they hold (package gitview; red until the story's code exists):
//
//	type OpProgress struct {
//		Elapsed   time.Duration // since beginOperation, read from opNow() at the render
//		Stopping  bool          // esc was pressed (cancelOperation)
//		SinceStop time.Duration // since the first esc, when Stopping (a second esc does not restart it)
//	}
//	Write.Progress func(OpProgress) components.Status
//	    Pure, called at every render of the derived line (status()) while the operation runs, by the view and with no
//	    I/O. When set it wins over Write.Running; when nil, Running is said as before. The Status it returns is the line
//	    (Text, Level, Activity).
//	Write.WordsItsStop bool
//	    The write says its own stop: GitOpResultMsg.ownStop is set from it by doWrite (every path that builds a result), and
//	    postResult does not rewrite the sentence of a result that arrives after esc when ownStop: a done result says its
//	    Say/Done sentence at its own level (Write.Level, Warned), a failure says its registry sentence. Without it the
//	    D220 sentences stay (DetailDoneBeforeCancel, DetailCancelled).
//	var opNow = time.Now
//	    The one clock of the elapsed time. beginOperation stores started := opNow() and cancelOperation stopAt := opNow()
//	    (only the first esc); status() reads opNow() again. It is read nowhere else (TestTheElapsedTimeOfAWriteIsReadFromOneClock...).
//	gitview.SwapOpClockForTest(func() time.Time) (restore func())   // write_testing.go, panics outside a test binary,
//	                                     // for the tests of the router (internal/app); the tests of this package assign opNow.
//
// The user's answers (Q1 a: the result of the operation that is stopped keeps its number, is read and frees the place; only
// a result of another number is dropped) are what is held. Global state (opNow, the registry), so no t.Parallel.

// opClock is the clock the tests give the view: it moves only when the test says so.
type opClock struct{ ns atomic.Int64 }

func (c *opClock) advance(d time.Duration) { c.ns.Add(int64(d)) }

// useOpClock replaces the clock of the elapsed time for the life of the test.
func useOpClock(t *testing.T) *opClock {
	t.Helper()
	c := &opClock{}
	c.ns.Store(time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC).UnixNano())
	old := opNow
	opNow = func() time.Time { return time.Unix(0, c.ns.Load()).UTC() }
	t.Cleanup(func() { opNow = old })
	return c
}

// progressLine is the line a test write derives from the facts. Its text carries both durations so that a test reads
// them off the screen; it is a Warn from a minute, as the commit's is.
func progressLine(p OpProgress) components.Status {
	level := components.LevelInfo
	if p.Elapsed >= time.Minute {
		level = components.LevelWarning
	}
	text := "Working — " + p.Elapsed.String()
	if p.Stopping {
		text = "Winding down — " + p.SinceStop.String() + " of " + p.Elapsed.String()
	}
	return components.Status{Text: text, Level: level, Activity: true}
}

// waiter is a write that is held: started closes when its Run is called, and the Run ends when release is closed, or,
// when it obeys the stop, when its context ends first (what the executor does for a command a stop ended).
type waiter struct {
	started   chan struct{}
	release   chan struct{}
	once      sync.Once
	obeysStop bool
}

func newWaiter(t *testing.T, obeysStop bool) *waiter {
	t.Helper()
	w := &waiter{started: make(chan struct{}), release: make(chan struct{}), obeysStop: obeysStop}
	t.Cleanup(w.free)
	return w
}

// free lets the Run go; closing twice is harmless.
func (w *waiter) free() { w.once.Do(func() { close(w.release) }) }

// write is the held write: a creation of a branch, with the machinery's words (Done, Say) of a story.
func (w *waiter) write(name string) Write {
	wr := branchWrite(name)
	wr.Say = func() string { return "Made " + name + " all the same" }
	wr.Run = func(ctx context.Context, repo string) (gitexec.Result, error) {
		close(w.started)
		if w.obeysStop {
			select {
			case <-ctx.Done():
				return gitexec.Result{}, ctx.Err()
			case <-w.release:
			}
			// Both channels can be ready when the test frees the write right after the stop (the select then picks
			// at random): a stop that was asked for wins, as it does for a command the executor ends.
			if err := ctx.Err(); err != nil {
				return gitexec.Result{}, err
			}
		} else {
			<-w.release
		}
		return makeBranchAtHead(context.WithoutCancel(ctx), repo, name)
	}
	return wr
}

// running is a write begun through the rig, its Cmd running in a goroutine, held in its Run.
type running struct {
	g   *rig
	w   *waiter
	out chan GitOpResultMsg
}

func hold(t *testing.T, g *rig, m Model, w *waiter, wr Write) (Model, *running) {
	t.Helper()
	m, f, busy := g.begin(m, wr)
	if f == nil {
		t.Fatalf("the write did not start (busy %v), footer %q", busy, footerNow(m))
	}
	r := &running{g: g, w: w, out: make(chan GitOpResultMsg, 1)}
	go func() {
		res, _ := f.work().(GitOpResultMsg)
		r.out <- res
	}()
	waitStarted(t, w.started)
	return m, r
}

// end frees the write, takes its result and settles it the way the router does.
func (r *running) end(t *testing.T, m Model) (Model, GitOpResultMsg) {
	t.Helper()
	r.w.free()
	select {
	case res := <-r.out:
		return r.g.settle(m, res), res
	case <-time.After(30 * time.Second):
		t.Fatal("the write did not end")
	}
	return m, GitOpResultMsg{}
}

// ── 1. The elapsed time is read at the render, from the one clock ───────────────────────────────────────────

func TestAWriteWithProgressSaysItsElapsedTimeFromTheClockAndNeedsNoMessage(t *testing.T) {
	clock := useOpClock(t)
	m := openedWritable(t, newRepo(t).Root)
	var seen []OpProgress
	w := newWaiter(t, true)
	wr := w.write("topic")
	wr.Running = "the label progress replaces"
	wr.Progress = func(p OpProgress) components.Status {
		seen = append(seen, p)
		return progressLine(p)
	}
	clock.advance(100 * time.Second) // the operation begins at any time of day: only the difference counts
	m, run := hold(t, newRig(t), m, w, wr)

	for _, step := range []struct {
		advance time.Duration
		text    string
		level   components.Level
	}{
		{0, "Working — 0s", components.LevelInfo},
		{12 * time.Second, "Working — 12s", components.LevelInfo},
		{47 * time.Second, "Working — 59s", components.LevelInfo},
		{time.Second, "Working — 1m0s", components.LevelWarning},
		{4 * time.Second, "Working — 1m4s", components.LevelWarning},
	} {
		clock.advance(step.advance)
		// nothing was fed to the view and no Cmd ran: the text moved by itself
		st := m.status()
		if st.Text != step.text || st.Level != step.level || !st.Activity {
			t.Errorf("status = %q at %v (activity %v), want %q at %v", st.Text, st.Level, st.Activity, step.text, step.level)
		}
		if block := footerBlock(m); !strings.Contains(block, step.text) {
			t.Errorf("the footer does not show %q:\n%s", step.text, block)
		}
		if !m.WantsBlink() {
			t.Error("the router would not keep the dot moving: WantsBlink is false while the write runs")
		}
	}
	if len(seen) == 0 || seen[0].Stopping || seen[0].SinceStop != 0 {
		t.Errorf("the first facts handed to Progress are %+v", seen)
	}
	if got := m.footer.Text(); got != "" {
		t.Errorf("the line is a message of the footer (%q), which expires: it must be the derived status", got)
	}

	m, res := run.end(t, m)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v", res.Outcome)
	}
	if got := m.status().Text; strings.Contains(got, "Working") {
		t.Errorf("the progress line outlived the write: %q", got)
	}
}

// The frames the router sends while a write runs are what repaint the line; the view returns nothing for them, and the
// text each frame shows is the clock's at that frame.
func TestAFrameRepaintsTheElapsedTimeAndStartsNothing(t *testing.T) {
	clock := useOpClock(t)
	m := openedWritable(t, newRepo(t).Root)
	w := newWaiter(t, true)
	wr := w.write("topic")
	wr.Progress = progressLine
	m, _ = hold(t, newRig(t), m, w, wr)

	for i, want := range []string{"Working — 0s", "Working — 1s", "Working — 2s"} {
		var cmd tea.Cmd
		m, cmd = feed(t, m, jobs.FrameMsg{Blink: i%2 == 0})
		if cmd != nil {
			t.Errorf("frame %d: the view returned a Cmd (a timer of its own?)", i)
		}
		if got := m.status().Text; got != want {
			t.Errorf("frame %d: status %q, want %q", i, got, want)
		}
		clock.advance(time.Second)
	}
}

// F, Z, the switch and the others have no Progress: their line is the label they give, whatever the clock says.
func TestAWriteWithoutProgressKeepsItsRunningLabel(t *testing.T) {
	clock := useOpClock(t)
	for name, tc := range map[string]struct {
		running string
		want    string
	}{
		"a label":    {"Fetching origin...", "Fetching origin..."},
		"no label":   {"", ""},
		"a long one": {"Pushing main to origin...", "Pushing main to origin..."},
	} {
		t.Run(name, func(t *testing.T) {
			m := openedWritable(t, newRepo(t).Root)
			w := newWaiter(t, true)
			wr := w.write("topic")
			wr.Running = tc.running
			m, run := hold(t, newRig(t), m, w, wr)
			for _, d := range []time.Duration{0, 12 * time.Second, 5 * time.Minute} {
				clock.advance(d)
				st := m.status()
				if tc.want != "" && (st.Text != tc.want || !st.Activity || st.Level != components.LevelInfo) {
					t.Errorf("after %v: status %q (activity %v, level %v), want %q", d, st.Text, st.Activity, st.Level, tc.want)
				}
				if tc.want == "" && strings.Contains(st.Text, "—") {
					t.Errorf("after %v: a write with no label and no progress says %q", d, st.Text)
				}
			}
			run.end(t, m)
		})
	}
}

// ── 2. esc stamps the time of the stop once, and the line says it ───────────────────────────────────────────

func TestEscStampsTheStopOnceAndTheLineCountsFromIt(t *testing.T) {
	clock := useOpClock(t)
	m := openedWritable(t, newRepo(t).Root)
	var last OpProgress
	w := newWaiter(t, true)
	wr := w.write("topic")
	wr.Progress = func(p OpProgress) components.Status { last = p; return progressLine(p) }
	m, run := hold(t, newRig(t), m, w, wr)

	clock.advance(10 * time.Second)
	m, cmd := press(t, m, "esc")
	if !m.op.stopping {
		t.Fatal("esc did not ask the write to stop")
	}
	marked := 0
	for _, msg := range msgsOf(cmd) {
		if _, ok := msg.(jobs.CancelTargetMsg); ok {
			marked++
		}
	}
	if marked != 1 {
		t.Errorf("the first esc marked the run %d time(s), want once", marked)
	}
	// the derived line says the stop: no message of three seconds stands in front of it
	if got := footerNow(m); got != "" {
		t.Errorf("a write with a derived line posted %q at esc: it would hide the line", got)
	}
	st := m.status()
	if st.Text != "Winding down — 0s of 10s" || !last.Stopping || last.SinceStop != 0 || last.Elapsed != 10*time.Second {
		t.Errorf("status %q, facts %+v", st.Text, last)
	}

	clock.advance(3 * time.Second)
	if got := m.status().Text; got != "Winding down — 3s of 13s" {
		t.Errorf("3 s after esc the line says %q", got)
	}

	// a second esc says the same and neither marks the run again nor restarts the count
	clock.advance(5 * time.Second)
	m, cmd = press(t, m, "esc")
	for _, msg := range msgsOf(cmd) {
		if _, ok := msg.(jobs.CancelTargetMsg); ok {
			t.Error("the second esc marked the run again")
		}
	}
	if got := footerNow(m); got != "" {
		t.Errorf("the second esc says %q", got)
	}
	if got := m.status().Text; got != "Winding down — 8s of 18s" {
		t.Errorf("after a second esc the line says %q: the count must go on from the first esc", got)
	}
	// the derived line is what the footer shows, at once and with no message to expire
	if block := footerBlock(m); !strings.Contains(block, "Winding down — 8s of 18s") {
		t.Errorf("the footer after the second esc:\n%s", block)
	}
	run.end(t, m)
}

// ── 3. A write that words its own stop ──────────────────────────────────────────────────────────────────────

// A write that was made although esc was pressed says its own sentence when it asks to (a commit says what it committed),
// and keeps the plain `Done before the cancellation arrived` of D220 when it does not (every other write).
func TestADoneResultAfterAStopSaysTheWritesOwnSentenceOnlyWhenItWordsItsStop(t *testing.T) {
	for _, tc := range []struct {
		name  string
		words bool
		want  string
	}{
		{"the write words its stop", true, "Made topic all the same"},
		{"D220 unchanged for the others", false, DetailDoneBeforeCancel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t)
			m := openedWritable(t, r.Root)
			w := newWaiter(t, false) // the write goes on to its end: git finished before the signal mattered
			wr := w.write("topic")
			wr.WordsItsStop = tc.words
			g := newRig(t)
			m, run := hold(t, g, m, w, wr)
			m, _ = press(t, m, "esc")
			if !m.op.stopping {
				t.Fatal("esc did not ask the write to stop")
			}
			m, res := run.end(t, m)

			if res.Outcome != OutcomeDone || res.ownStop != tc.words {
				t.Fatalf("outcome %v, ownStop %v", res.Outcome, res.ownStop)
			}
			if g.footer != tc.want || g.level != components.LevelInfo {
				t.Errorf("footer %q at %v, want %q at Info", g.footer, g.level, tc.want)
			}
			if m.Running() {
				t.Error("the result did not free the place")
			}
			if !branchExists(r, "topic") {
				t.Error("the write was not made: the case proves nothing")
			}
			// the registry says the run was made whatever the words
			if runs := g.reg.Snapshot(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
				t.Errorf("runs = %+v, want one done", runs)
			}
		})
	}
}

// The level the write gives its success (Level, Warned: a commit made while a hook was stopped is a Warn) holds after a
// stop; D220's sentence is always Info.
func TestADoneResultAfterAStopKeepsTheLevelTheWriteGivesIt(t *testing.T) {
	for _, tc := range []struct {
		name  string
		words bool
		level func() components.Level
		want  components.Level
	}{
		{"words its stop, Level Warn", true, func() components.Level { return components.LevelWarning }, components.LevelWarning},
		{"words its stop, no Level", true, nil, components.LevelInfo},
		{"does not, Level Warn is not read", false, func() components.Level { return components.LevelWarning }, components.LevelInfo},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := openedWritable(t, newRepo(t).Root)
			w := newWaiter(t, false)
			wr := w.write("topic")
			wr.WordsItsStop, wr.Level = tc.words, tc.level
			g := newRig(t)
			m, run := hold(t, g, m, w, wr)
			m, _ = press(t, m, "esc")
			run.end(t, m)
			if g.level != tc.want {
				t.Errorf("level %v (footer %q), want %v", g.level, g.footer, tc.want)
			}
		})
	}
}

// A write that words its stop and ends without having done its work says what it says for a cancellation (OnCancel) and
// is a cancelled outcome, with the place freed; one without OnCancel says the plain `Cancelled`.
func TestACancelledResultOfAWriteThatWordsItsStopSaysOnCancel(t *testing.T) {
	for _, tc := range []struct {
		name     string
		onCancel func() string
		want     string
	}{
		{"its sentence", func() string { return "Stopped — nothing was made" }, "Stopped — nothing was made"},
		{"the plain one", nil, DetailCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t)
			m := openedWritable(t, r.Root)
			w := newWaiter(t, true)
			wr := w.write("topic")
			wr.WordsItsStop, wr.OnCancel = true, tc.onCancel
			g := newRig(t)
			m, run := hold(t, g, m, w, wr)
			m, _ = press(t, m, "esc")
			m, res := run.end(t, m)
			if res.Outcome != OutcomeCancelled || g.footer != tc.want || g.level != components.LevelInfo {
				t.Errorf("outcome %v, footer %q at %v, want a cancellation saying %q", res.Outcome, g.footer, g.level, tc.want)
			}
			if m.Running() || branchExists(r, "topic") {
				t.Error("the place is still held, or the write was made")
			}
		})
	}
}

// A failure the write explains with a sentence of the registry (a lock it met) is said as that sentence after a stop when
// the write words its stop, and as the plain `Cancelled` of D220 when it does not.
func TestAFailureAfterAStopKeepsItsRegistrySentenceOnlyWhenTheWriteWordsItsStop(t *testing.T) {
	reason := gitgraph.LockHeld("index.lock")
	for _, tc := range []struct {
		name  string
		words bool
		want  string
		level components.Level
	}{
		{"the write words its stop", true, reason.Text, reason.Level},
		{"D220 unchanged for the others", false, DetailCancelled, components.LevelInfo},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := openedWritable(t, newRepo(t).Root)
			w := newWaiter(t, true)
			wr := w.write("topic")
			wr.WordsItsStop = tc.words
			wr.Run = func(ctx context.Context, repo string) (gitexec.Result, error) {
				close(w.started)
				<-ctx.Done()
				return gitexec.Result{}, &refusalError{refusal: reason, failed: true, cause: errors.New("git said so")}
			}
			g := newRig(t)
			m, run := hold(t, g, m, w, wr)
			m, _ = press(t, m, "esc")
			m, res := run.end(t, m)
			if res.Outcome != OutcomeFailed || res.Refusal.Code != reason.Code {
				t.Fatalf("outcome %v, refusal %q", res.Outcome, res.Refusal.Code)
			}
			if g.footer != tc.want || g.level != tc.level {
				t.Errorf("footer %q at %v, want %q at %v", g.footer, g.level, tc.want, tc.level)
			}
			if m.Running() {
				t.Error("the result did not free the place")
			}
		})
	}
}

// ── 4. A result of another number is dropped, whatever it says ──────────────────────────────────────────────

// The view the router builds again (a context switch) has no operation: the late result of the old view's write, a stopped
// one that words its stop included, is not taken by it, and it is not taken by an operation the new view began since.
func TestTheResultOfAStoppedWriteIsDroppedByAViewThatWasBuiltAgain(t *testing.T) {
	r := newRepo(t)
	m1 := openedWritable(t, r.Root)
	w := newWaiter(t, false)
	wr := w.write("topic")
	wr.WordsItsStop = true
	g := newRig(t)
	m1, run := hold(t, g, m1, w, wr)
	_, _ = press(t, m1, "esc") // the stop of the old view: its model is not read again
	w.free()
	res := <-run.out
	if res.Outcome != OutcomeDone || !res.ownStop {
		t.Fatalf("setup: outcome %v ownStop %v", res.Outcome, res.ownStop)
	}

	// 1. a view with no operation
	m2 := openedWritable(t, r.Root)
	before := footerNow(m2)
	next, cmd := feed(t, m2, res)
	if cmd != nil || footerNow(next) != before || next.Running() {
		t.Errorf("a view with no operation took the result: footer %q, cmd %v", footerNow(next), cmd != nil)
	}

	// 2. a view whose own operation is under way
	w2 := newWaiter(t, true)
	m3 := openedWritable(t, r.Root)
	m3, run2 := hold(t, newRig(t), m3, w2, w2.write("other"))
	before = footerNow(m3)
	next, cmd = feed(t, m3, res)
	if cmd != nil || !next.Running() || next.op.stopping || footerNow(next) != before {
		t.Errorf("the late result touched the operation that runs: running %v stopping %v footer %q", next.Running(), next.op.stopping, footerNow(next))
	}
	// and the registry settles the old run all the same: the router applies the transition first, whatever the view does
	g.reg.Apply(res.Transition())
	if runs := g.reg.Snapshot(); len(runs) != 1 || !runs[0].Finished() {
		t.Errorf("the old run was not settled: %+v", runs)
	}
	run2.end(t, next)
}

// ── 5. The elapsed time is read from one clock and starts no timer ──────────────────────────────────────────

// Rules 110 and 128: the line is derived, so nothing in the files of the machinery or of the commit reads the real time or
// starts a tick, a timer or a sleep; the one reading of the clock is the seam `var opNow = time.Now`. A view that armed a
// timer for the line would need a message to move it; the router's chain (internal/app) repaints it instead.
func TestTheElapsedTimeOfAWriteIsReadFromOneClockAndStartsNoTimer(t *testing.T) {
	forbidden := map[string]map[string]bool{
		"time": {"Now": true, "Since": true, "Until": true, "Tick": true, "NewTicker": true, "NewTimer": true,
			"After": true, "AfterFunc": true, "Sleep": true},
		"tea": {"Tick": true, "Every": true},
	}
	seam := 0
	for _, file := range []string{"write.go", "operation.go", "status.go", "commit.go", "commit_hooks.go"} {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		// the one place the real clock may be named: `var opNow = time.Now`
		allowed := map[token.Pos]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok || len(spec.Names) != 1 || spec.Names[0].Name != "opNow" || len(spec.Values) != 1 {
				return true
			}
			if sel, ok := spec.Values[0].(*ast.SelectorExpr); ok {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "time" && sel.Sel.Name == "Now" {
					allowed[sel.Pos()] = true
					seam++
				}
			}
			return true
		})
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			x, ok := sel.X.(*ast.Ident)
			if ok && forbidden[x.Name][sel.Sel.Name] && !allowed[sel.Pos()] {
				t.Errorf("%s: %s.%s: the elapsed time of a write is read through opNow() at the render, and no timer is started (Rules 110, 128)",
					fset.Position(sel.Pos()), x.Name, sel.Sel.Name)
			}
			return true
		})
	}
	if seam != 1 {
		t.Errorf("`var opNow = time.Now` is declared %d time(s) in the files of the machinery, want exactly once", seam)
	}
}

// ── 6. Every other write keeps its words ────────────────────────────────────────────────────────────────────

// F, the switch, the creation and the deletion of a branch, the push, the stage: none of them has a Progress or words its
// stop, so a stop still reads as D220 says, whatever the clock does.
func TestTheOtherWritesKeepTheirSentencesAfterAStop(t *testing.T) {
	useOpClock(t)
	for _, tc := range []struct {
		op keymap.GitAction
	}{
		{keymap.ActFetch}, {keymap.ActPublish}, {keymap.ActSwitchBranch}, {keymap.ActCreateBranch}, {keymap.ActDeleteBranch},
		{keymap.ActStage}, {keymap.ActUnstage},
	} {
		t.Run(string(tc.op), func(t *testing.T) {
			if _, declared := gitgraph.ActionRuns(tc.op); !declared {
				t.Skipf("%s declares no commands", tc.op)
			}
			m := openedWritable(t, newRepo(t).Root)
			w := newWaiter(t, false)
			wr := w.write("topic")
			wr.Op, wr.Running = tc.op, "Working..."
			g := newRig(t)
			m, run := hold(t, g, m, w, wr)
			if got := m.status().Text; got != "Working..." {
				t.Errorf("the line is %q", got)
			}
			m, _ = press(t, m, "esc")
			if got := footerNow(m); got != noteCancelling {
				t.Errorf("esc says %q", got)
			}
			_, res := run.end(t, m)
			if res.ownStop {
				t.Error("a write that does not word its stop carries ownStop")
			}
			if g.footer != DetailDoneBeforeCancel || g.level != components.LevelInfo {
				t.Errorf("footer %q at %v, want %q at Info (D220)", g.footer, g.level, DetailDoneBeforeCancel)
			}
		})
	}
}
