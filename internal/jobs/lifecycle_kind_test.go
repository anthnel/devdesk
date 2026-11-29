package jobs

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/command"
)

// OC-52 (DEVDESK-867), criterion 3: a stop, start, restart, pause, resume or delete applied to
// several containers is a run of its own kind, KindLifecycle, so that `:jobs` lists it, shows
// its progress, and `K` there stops it: the targets still waiting are not processed and the
// call in flight is cut (its context is the run's).
//
// KindLifecycle is declared by a RED STUB today (jobs.go): it is not in Kinds(), has no verb
// and answers "cannot be cut". Adding it to Kinds() also breaks, by design, the table of
// TestEveryKindAnswersWhetherItCanBeCancelled (jobs_test.go: it counts the kinds), which the
// coder updates with `KindLifecycle: true`.

func TestTheLifecycleKindIsDeclaredLikeEveryOther(t *testing.T) {
	if !slices.Contains(Kinds(), KindLifecycle) {
		t.Fatalf("Kinds() = %v does not hold KindLifecycle: a kind outside it has no icon and no verb in `:jobs`", Kinds())
	}
	if v := KindLifecycle.Verb(); v == "" || v == "Working" {
		t.Errorf("KindLifecycle.Verb() = %q, want a verb of its own (the default is a kind added without answering)", v)
	}
	if !KindLifecycle.Remembered() {
		t.Error("a failed container action is not remembered")
	}
}

// D7: the queue always stops, and what is in flight can be cut here: the engine call carries
// the run's context (dockerCmd.Ctx), so `K` on the last target is offered too.
func TestALifecycleRunCanBeCut(t *testing.T) {
	if !KindLifecycle.Cancellable() {
		t.Error("KindLifecycle.Cancellable() = false, want true (the engine call is bound to the run's context)")
	}
}

// What the router does on `K` in `:jobs` (or on esc in the view, which posts the same Cancel): the
// run's context is cancelled, the targets still queued are skipped with the cancelled detail,
// and the run reads cancelled, not done.
func TestCancellingALifecycleRunCutsItsContextAndSkipsTheQueue(t *testing.T) {
	r := New()
	id := r.Start(NewRun(KindLifecycle, command.ViewContainers, "ctx", "Stopping 4 containers",
		"1111aaaaaaaa", "2222bbbbbbbb", "3333cccccccc", "4444dddddddd"))
	cancelled := 0
	r.AttachRun(id, func() { cancelled++ })
	r.Advance(id, "1111aaaaaaaa", ItemDone, "")

	if !r.Cancel(id) {
		t.Fatal("Cancel refused a run that has targets left")
	}

	if cancelled != 1 {
		t.Errorf("the run's context was cancelled %d times, want once: the engine call in flight would go on", cancelled)
	}
	run := r.Snapshot()[0]
	for i, want := range []ItemState{ItemDone, ItemSkipped, ItemSkipped, ItemSkipped} {
		if got := run.Items[i].State; got != want {
			t.Errorf("item %d = %q, want %q", i, got, want)
		}
	}
	if run.Items[1].Detail != CancelledDetail {
		t.Errorf("skipped detail = %q, want %q", run.Items[1].Detail, CancelledDetail)
	}
	if run.State() != RunCancelled {
		t.Errorf("run state = %q, want %q", run.State(), RunCancelled)
	}
}

// With the last target in flight `K` is still offered (the kind is cuttable), so Rule 130's
// header does not grey it for a stop that has seconds left to run.
func TestAStopInFlightOnTheLastTargetIsStoppable(t *testing.T) {
	run := NewRun(KindLifecycle, command.ViewContainers, "ctx", "Stopping 2 containers", "1111aaaaaaaa", "2222bbbbbbbb")
	run.Items[0].State = ItemDone
	run.Items[1].State = ItemRunning

	if !run.Stoppable() {
		t.Error("a lifecycle run with its last target in flight is not Stoppable")
	}
}
