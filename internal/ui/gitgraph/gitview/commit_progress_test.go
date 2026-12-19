package gitview

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-33b (DEVDESK-938, D244), step 3 meeting step 4: the line the footer derives while a COMMIT runs. The pure sentences
// are gitgraph.CommitProgress (internal/ui/gitgraph/commit_stop_test.go); the machinery that reads the clock is
// operation_progress_test.go; these tests hold that the commit's Write gives the machinery the line: commitWrite sets
// Write.Progress, which asks gitgraph.CommitProgress with the facts the view copied (whether the field named hooks,
// gitexec.WarnAfter(gitexec.Commit)) and OpProgress. Nothing here needs a symbol the other test file does not already name.
//
// Held with the seam the view starts git through (commitRun), so the commit is in flight for as long as the test wants and
// the clock (opClock) is the only thing that moves. Global state, so no t.Parallel.

// holdCommit makes the commit wait, in the seam, until release is closed; git then runs with the context the view gave it
// (cancelled or not). started closes when the seam is reached, that is, when the checks before git are over.
func holdCommit(t *testing.T) (started chan struct{}, release func()) {
	t.Helper()
	started = make(chan struct{})
	freed := make(chan struct{})
	old := commitRun
	commitRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		close(started)
		<-freed
		return old(ctx, s)
	}
	t.Cleanup(func() { commitRun = old })
	var once sync.Once
	release = func() { once.Do(func() { close(freed) }) }
	t.Cleanup(release)
	return started, release
}

// inFlightCommit types the message, presses enter and holds the commit in its seam. The Cmd of the write runs in a goroutine.
func inFlightCommit(t *testing.T, r *gitrepo.Repo) (*flow, chan GitOpResultMsg, func()) {
	t.Helper()
	started, release := holdCommit(t)
	f := typed(t, r, "msg")
	f.key("enter")
	if !f.started() {
		text, level := f.said()
		t.Fatalf("enter started no write (footer %q at %v)", text, level)
	}
	out := make(chan GitOpResultMsg, 1)
	go func() { out <- f.run.work().(GitOpResultMsg) }()
	waitStarted(t, started)
	return f, out, release
}

func TestTheFooterOfARunningCommitSaysTheElapsedTimeAndThatEscStopsIt(t *testing.T) {
	warnAfter := gitexec.WarnAfter(gitexec.Commit)
	if warnAfter != time.Minute {
		t.Fatalf("the warning threshold is %v: the story says one minute, and the view reads it from the executor", warnAfter)
	}
	type step struct {
		advance time.Duration
		text    string
		level   components.Level
	}
	for _, tc := range []struct {
		name  string
		build func(*testing.T) *gitrepo.Repo
		steps []step
	}{
		{"hooks named in the field", func(t *testing.T) *gitrepo.Repo { return withHook(t, stagedOnly, "pre-commit", shHook("exit 0")) }, []step{
			{0, "Running commit hooks — 0s · esc stops them", components.LevelInfo},
			{12 * time.Second, "Running commit hooks — 12s · esc stops them", components.LevelInfo},
			{warnAfter - 13*time.Second, "Running commit hooks — 59s · esc stops them", components.LevelInfo},
			{time.Second, "Commit hooks still running — 1m00s · esc stops them", components.LevelWarning},
			{4 * time.Second, "Commit hooks still running — 1m04s · esc stops them", components.LevelWarning},
		}},
		{"no hook", stagedOnly, []step{
			{0, "Committing — 0s · esc stops it", components.LevelInfo},
			{2 * time.Second, "Committing — 2s · esc stops it", components.LevelInfo},
			{warnAfter - 3*time.Second, "Committing — 59s · esc stops it", components.LevelInfo},
			{time.Second, "Commit still running — 1m00s · esc stops it", components.LevelWarning},
			{4 * time.Second, "Commit still running — 1m04s · esc stops it", components.LevelWarning},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := useOpClock(t)
			r := tc.build(t)
			f, out, release := inFlightCommit(t, r)

			for _, s := range tc.steps {
				clock.advance(s.advance)
				st := f.m.status() // no message, no Cmd: the clock alone moved
				if st.Text != s.text || st.Level != s.level || !st.Activity {
					t.Errorf("status %q at %v (activity %v), want %q at %v", st.Text, st.Level, st.Activity, s.text, s.level)
				}
				if got := f.m.footer.Text(); got != "" {
					t.Errorf("the line is a message of the footer (%q): it would expire", got)
				}
				if block := footerBlock(f.m); !strings.Contains(block, s.text) {
					t.Errorf("the footer does not show %q:\n%s", s.text, block)
				}
				if !f.m.WantsBlink() {
					t.Error("WantsBlink is false while the commit runs: the router's chain would not repaint the line")
				}
				if got, want := len(footerLines(f.m)), f.m.GetFooterHeight(); got != want {
					t.Errorf("the footer renders %d lines and budgets %d (Rule 124)", got, want)
				}
				if w := ansi.StringWidth(s.text); w > 80 {
					t.Errorf("%q is %d cells wide", s.text, w)
				}
			}

			// past the warning the commit is NOT stopped: git is still the same command, started once, with no limit
			if f.m.op.stopping {
				t.Error("the warning stopped the commit")
			}
			release()
			res := <-out
			f.m = f.g.settle(f.m, res)
			if res.Outcome != OutcomeDone {
				t.Fatalf("outcome %v (%+v): a commit that ran past the warning must be made", res.Outcome, res.Refusal)
			}
			if got := f.m.status().Text; strings.Contains(got, "esc stops") {
				t.Errorf("the line outlived the commit: %q", got)
			}
		})
	}
}

// The commit is started with no limit of its own: the one minute is a warning of the line, and Spec.Timeout, which is what
// stopped a commit at one minute before this story, is zero (the Commit profile's "none").
func TestACommitStartsWithNoTimeLimit(t *testing.T) {
	r := stagedOnly(t)
	spies := countCommits(t)
	f, res := committed(t, r, "msg")
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (footer %q)", res.Outcome, f.g.footer)
	}
	specs := spies.all()
	if len(specs) != 1 || specs[0].Timeout != 0 {
		t.Errorf("the commit started with %+v, want one start with Timeout 0", specs)
	}
}

// esc is the stop, and the line says so: `Stopping the commit — 2s`, counted from the key, derived at every render. The
// result of the stopped operation keeps its number and frees the place (Q1 a); what it said is step 4's.
func TestEscOnARunningCommitAsksItToStopAndTheLineSaysIt(t *testing.T) {
	clock := useOpClock(t)
	r := withHook(t, stagedOnly, "pre-commit", shHook("exit 0"))
	f, out, release := inFlightCommit(t, r)

	clock.advance(15 * time.Second)
	m, cmd := press(t, f.m, "esc")
	f.m = m
	if !f.m.op.stopping {
		t.Fatalf("esc did not ask the commit to stop (footer %q): a commit is not uninterruptible any more", footerNow(f.m))
	}
	if footerNow(f.m) == "A commit can't be interrupted once started" {
		t.Error("esc still says a commit cannot be interrupted")
	}
	marked := false
	for _, msg := range msgsOf(cmd) {
		if _, ok := msg.(jobs.CancelTargetMsg); ok {
			marked = true
		}
	}
	if !marked {
		t.Error("the registry was not asked to mark the run stopping")
	}
	if got := footerNow(f.m); got != "" {
		t.Errorf("esc posted %q: it would hide the line that says the stop", got)
	}
	if st := f.m.status(); st.Text != "Stopping the commit — 0s" || st.Level != components.LevelInfo || !st.Activity {
		t.Errorf("status %q at %v", st.Text, st.Level)
	}
	clock.advance(2 * time.Second)
	if got := f.m.status().Text; got != "Stopping the commit — 2s" {
		t.Errorf("2 s after esc the line says %q", got)
	}

	release()
	res := <-out
	f.m = f.g.settle(f.m, res)
	if f.m.Running() {
		t.Error("the result of the stopped commit did not free the place")
	}
	if runs := f.g.reg.Snapshot(); len(runs) != 1 || !runs[0].Finished() {
		t.Errorf("the run was not settled: %+v", runs)
	}
}

// The commit gives the machinery the words of its own stop, so a commit made despite esc is said as made (step 4 holds the
// sentences; here, the declaration the machinery reads).
func TestTheCommitWordsItsOwnStopAndGivesALine(t *testing.T) {
	r := stagedOnly(t)
	f := typed(t, r, "msg")
	w := f.m.commitWrite(f.m.commitTargetNow("msg"))
	if !w.WordsItsStop {
		t.Error("the commit does not word its own stop: a commit made despite esc would be called `Done before the cancellation arrived`")
	}
	if w.Progress == nil {
		t.Error("the commit has no Progress: the footer would say a label with no time")
	}
	if w.Uninterruptible || w.UninterruptibleNote != "" {
		t.Error("the commit is still uninterruptible")
	}
	if w.Op != keymap.ActCommit {
		t.Errorf("Op %q", w.Op)
	}
	if w.OnCancel == nil {
		t.Error("the commit has no sentence for a stop that made nothing (Commit stopped — nothing was committed)")
	}
}
