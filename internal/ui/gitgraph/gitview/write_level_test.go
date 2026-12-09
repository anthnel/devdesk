package gitview

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-29b (DEVDESK-1006): a write that was made can say its success at the level it calls for. The bilan of a prune is
// one write whose outcome is always Done (the lot ran) and whose sentence is at Info when everything went, Warn when
// something was refused for a reason the user can fix, and Error when something could not be explained. The contract
// the tests hold, for the code to be written against (gitview/write.go, operation.go):
//
//	type Write struct { ...; Level func() components.Level }   // called after Run returned no error, as Say and Warned are
//	type GitOpResultMsg struct { ...; level components.Level } // the level the write gave; the zero value is Info
//
// postResult says an OutcomeDone at the HIGHER of the level the write gave and Warn when Write.Warned said so. A write that
// sets neither is at Info, as before (D's Warned, and every GG-22 to GG-29 sentence, keep their levels). Level is read
// from the closure Run left, so it may depend on what Run did; it is not called for a write that was refused by the
// check, that failed or that was cancelled, which keep their own levels. The outcome stays OutcomeDone whatever the
// level: the run of the registry is done, the sentence is what carries the failure of some of its parts.

func TestAWriteThatGivesALevelIsSaidAtThatLevel(t *testing.T) {
	for name, level := range map[string]components.Level{
		"info": components.LevelInfo, "warn": components.LevelWarning, "error": components.LevelError,
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			m := openedWritable(t, r.Root)
			w := branchWrite("leveled-" + name)
			w.Level = func() components.Level { return level }
			g := newRig(t)
			_, res := g.run(m, w)
			if res.Outcome != OutcomeDone {
				t.Fatalf("outcome %v, want Done whatever the level", res.Outcome)
			}
			if res.level != level {
				t.Errorf("the result carries level %v, want %v", res.level, level)
			}
			if g.footer != "Created the branch" || g.level != level {
				t.Errorf("footer %q at %v, want the write's own sentence at %v", g.footer, g.level, level)
			}
			if !branchExists(r, "leveled-"+name) {
				t.Error("the branch was not made")
			}
			// the registry hears a finished run, not a failure, even for a sentence at Error
			if tr := res.Transition(); tr.State != jobs.ItemDone {
				t.Errorf("the run ends %v, want done", tr.State)
			}
		})
	}
}

func TestTheHigherOfWarnedAndLevelWins(t *testing.T) {
	const none = components.Level(-1)
	for name, tc := range map[string]struct {
		warned bool
		level  components.Level
		want   components.Level
	}{
		"nothing said":                {false, none, components.LevelInfo},
		"warned alone":                {true, none, components.LevelWarning},
		"info and not warned":         {false, components.LevelInfo, components.LevelInfo},
		"warned beats an info level":  {true, components.LevelInfo, components.LevelWarning},
		"warn alone":                  {false, components.LevelWarning, components.LevelWarning},
		"warned and a warn level":     {true, components.LevelWarning, components.LevelWarning},
		"an error level alone":        {false, components.LevelError, components.LevelError},
		"an error level beats warned": {true, components.LevelError, components.LevelError},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			m := openedWritable(t, r.Root)
			w := branchWrite("higher")
			if tc.warned {
				w.Warned = func() bool { return true }
			}
			if tc.level != none {
				w.Level = func() components.Level { return tc.level }
			}
			g := newRig(t)
			g.run(m, w)
			if g.level != tc.want {
				t.Errorf("said at %v, want %v", g.level, tc.want)
			}
		})
	}
}

// What Run left in the closure decides the level, as it decides the sentence: the lot knows how it went only once it ran.
func TestTheLevelIsReadAfterRunFromWhatRunLeft(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	var order []string
	var refused bool
	w := branchWrite("after-run")
	run := w.Run
	w.Run = func(ctx context.Context, repo string) (gitexec.Result, error) {
		order = append(order, "run")
		refused = true
		return run(ctx, repo)
	}
	w.Say = func() string { order = append(order, "say"); return "Did it" }
	w.Level = func() components.Level {
		order = append(order, "level")
		if refused {
			return components.LevelWarning
		}
		return components.LevelInfo
	}
	g := newRig(t)
	g.run(m, w)
	if got := len(order); got != 3 || order[0] != "run" {
		t.Errorf("order %v: Level and Say are read after Run, once each", order)
	}
	if g.level != components.LevelWarning || g.footer != "Did it" {
		t.Errorf("footer %q at %v", g.footer, g.level)
	}
}

// Level is for a write that was made. A write the check refused, that failed or that was cancelled has its own
// level and never asks.
func TestALevelIsNotAskedOfAWriteThatDidNotSucceed(t *testing.T) {
	var asked atomic.Int32
	level := func() components.Level { asked.Add(1); return components.LevelWarning }
	t.Run("refused by the check", func(t *testing.T) {
		r := newRepo(t)
		m := openedWritable(t, r.Root)
		lockAt(t, r, "refs/heads/locked-level.lock")
		w := branchWrite("locked-level")
		w.Level = level
		g := newRig(t)
		_, res := g.run(m, w)
		if res.Outcome != OutcomeRefused && res.Outcome != OutcomeFailed {
			t.Errorf("outcome %v", res.Outcome)
		}
	})
	t.Run("failed", func(t *testing.T) {
		r := newRepo(t)
		m := openedWritable(t, r.Root)
		w := branchWrite("failing-level")
		w.Run = func(context.Context, string) (gitexec.Result, error) { return gitexec.Result{}, errors.New("boom") }
		w.Level = level
		g := newRig(t)
		_, res := g.run(m, w)
		if res.Outcome != OutcomeFailed || g.level != components.LevelError {
			t.Errorf("outcome %v, footer %q at %v: a failure keeps its own level", res.Outcome, g.footer, g.level)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		r := newRepo(t)
		m := openedWritable(t, r.Root)
		w := branchWrite("cancelled-level")
		w.Run = func(context.Context, string) (gitexec.Result, error) { return gitexec.Result{}, context.Canceled }
		w.Level = level
		g := newRig(t)
		_, res := g.run(m, w)
		if res.Outcome != OutcomeCancelled || g.level != components.LevelInfo {
			t.Errorf("outcome %v, footer %q at %v", res.Outcome, g.footer, g.level)
		}
	})
	if n := asked.Load(); n != 0 {
		t.Errorf("Level was asked %d times of a write that did not succeed", n)
	}
}

// A notice of the check still goes in front of the sentence, and the level of the write is the one the sentence is said
// at (the notices of the registry are Info: they never lower it).
func TestALevelDoesNotLoseTheNoticeInFrontOfTheSentence(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	w := branchWrite("leveled-notice")
	w.Level = func() components.Level { return components.LevelWarning }
	w.Notes = func() []gitgraph.Refusal { return []gitgraph.Refusal{gitgraph.ReasonLFSMayDownload} }
	g := newRig(t)
	g.run(m, w)
	if want := gitgraph.ReasonLFSMayDownload.Text + " — Created the branch"; g.footer != want || g.level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", g.footer, g.level, want)
	}
}

// A write that sets no level is said as it always was: the sentence at Info.
func TestAWriteWithNoLevelIsStillSaidAtInfo(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	_, res := g.run(m, branchWrite("no-level"))
	if res.level != components.LevelInfo || g.level != components.LevelInfo || g.footer != "Created the branch" {
		t.Errorf("level %v, footer %q at %v", res.level, g.footer, g.level)
	}
}
