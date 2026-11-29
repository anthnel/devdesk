package containers

import (
	"fmt"
	"testing"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/jobs"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// Review of OC-52 (DEVDESK-867): what the first version of the driver got wrong.

// `K` on a queued target in `:jobs` (CancelItem) skips it in the registry: the view must not
// run `stop` for it afterwards (the screen would say cancelled while the container is gone).
// The batch goes on with the next target, and the bilan says one was not processed.
func TestATargetCutOutFromJobsIsNeverAsked(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		ids := batchIDs()
		fake := installEngine(t, shape, batchStopOK(ids[0], ids[1], ids[3])...) // none declared for ids[2]
		m, b := startBatch(t, batchModel(t), docker.BatchStop, batchTargets())
		if !b.reg.CancelItem(b.id, ids[2]) {
			t.Fatal("the registry refused to cut a queued target")
		}
		m = feed(t, m, jobs.ChangedMsg{Runs: b.reg.Snapshot()})

		m = runToTheEnd(t, m, b)

		wantJournal(t, fake, stopJournal(ids[0], ids[1], ids[3])...)
		footerIsExactly(t, m, sharedcomponents.LevelWarning, "Stopped 3 of 4 — cancelled, 1 not processed")
	})
}

// Each target is announced as running when its call goes out, so a cancellation leaves the one
// in flight to report its own outcome: a container really stopped is not shown as cancelled.
func TestAnInFlightTargetReportsItsOwnOutcomeAfterACancel(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		ids := batchIDs()
		installEngine(t, shape, batchStopOK(ids[0])...)
		_, b := startBatch(t, batchModel(t), docker.BatchStop, batchTargets())
		var started ContainerBatchStartedMsg
		var answer ContainerBatchStepMsg
		for _, msg := range testutil.Msgs(b.start.Work("default")) {
			switch msg := msg.(type) {
			case ContainerBatchStartedMsg:
				started = msg
			case ContainerBatchStepMsg:
				answer = msg
			}
		}
		if started.Target != ids[0] {
			t.Fatalf("no ContainerBatchStartedMsg for the first target (got %+v)", started)
		}
		b.reg.Apply(started.Transition())

		b.reg.Cancel(b.id)
		b.reg.Apply(answer.Transition())

		run := b.reg.Snapshot()[0]
		if run.Items[0].State != jobs.ItemDone {
			t.Errorf("in-flight item = %q after the cancel and its answer, want done", run.Items[0].State)
		}
		if run.Items[1].State != jobs.ItemSkipped {
			t.Errorf("queued item = %q, want skipped", run.Items[1].State)
		}
	})
}

// `esc` cancels the run of ITS batch, not the first unfinished lifecycle run of the registry:
// a run a destroyed view left behind (older) must not take the cancellation.
func TestEscCancelsItsOwnRunAndNotAnOrphan(t *testing.T) {
	installEngine(t, runEngine(t, engine.Docker), batchStopOK(batchIDs()...)...)
	reg := jobs.New()
	orphan := reg.Start(jobs.NewRun(jobs.KindLifecycle, command.ViewContainers, "", "Stopping 4 containers", batchIDs()...))
	m := batchModel(t)
	m, cmd := step(t, m, BatchActionRequestMsg{Verb: docker.BatchStop, Targets: batchTargets()})
	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatal("no run requested")
	}
	own := reg.Start(start.Run)
	m = feed(t, m, jobs.ChangedMsg{Runs: reg.Snapshot()})

	_, escCmd := step(t, m, testutil.Key("esc"))

	cancel, ok := testutil.MsgOf[jobs.CancelMsg](escCmd)
	if !ok || cancel.ID != own || cancel.ID == orphan {
		t.Errorf("esc cancelled run %d (found %v), want its own run %d and not the orphan %d", cancel.ID, ok, own, orphan)
	}
}

// A step still in flight for an old batch is not taken for a target of the new one, even with
// the same number: the batch identifier is global to the process, and the container is checked.
func TestAStepOfAnotherBatchOrAnotherContainerIsDropped(t *testing.T) {
	installEngine(t, runEngine(t, engine.Docker), batchStopOK(batchIDs()...)...)
	_, first := startBatch(t, batchModel(t), docker.BatchStop, batchTargets())
	m2, second := startBatch(t, batchModel(t), docker.BatchStop, batchTargets())
	oldStep := nextStep(t, first.start.Work("default"))
	newStep := nextStep(t, second.start.Work("default"))
	if oldStep.Batch == newStep.Batch {
		t.Fatalf("two batches share the identifier %d: a model rebuilt in the middle of one would restart at 0", oldStep.Batch)
	}

	m2, cmd := step(t, m2, oldStep)
	if _, again := testutil.MsgOf[ContainerBatchStepMsg](cmd); again || len(m2.batch.results) != 0 {
		t.Error("a step of an older batch was taken for a target of the new one")
	}

	wrong := newStep
	wrong.Result.Target = batchIDs()[1]
	m2, cmd = step(t, m2, wrong)
	if _, again := testutil.MsgOf[ContainerBatchStepMsg](cmd); again || len(m2.batch.results) != 0 {
		t.Error("a step that names another container than the one at its index was accepted")
	}
}

// The request is refused with a fixed Warn and no run: too many containers, a verb outside the
// six. A repeated ID is one target.
func TestARequestThatCannotRunStartsNothing(t *testing.T) {
	installEngine(t, runEngine(t, engine.Docker))
	many := make([]BatchTarget, 0, 501)
	for i := range 501 {
		many = append(many, BatchTarget{ID: fmt.Sprintf("%012x", i+1), Name: "c"})
	}
	tests := []struct {
		name    string
		verb    docker.BatchVerb
		targets []BatchTarget
		warn    string
	}{
		{"too many", docker.BatchStop, many, "Too many containers for one action (max 500)"},
		{"unknown verb", "kill", batchTargets(), "This action cannot be applied to several containers"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, cmd := step(t, batchModel(t), BatchActionRequestMsg{Verb: tt.verb, Targets: tt.targets})

			if _, ok := testutil.MsgOf[jobs.StartMsg](cmd); ok {
				t.Error("a run was started")
			}
			if m.batch != nil {
				t.Error("the view holds a batch")
			}
			footerIsExactly(t, m, sharedcomponents.LevelWarning, tt.warn)
		})
	}
}

func TestARepeatedTargetIsOneItem(t *testing.T) {
	installEngine(t, runEngine(t, engine.Docker))
	targets := append(batchTargets(), batchTargets()[0])

	_, cmd := step(t, batchModel(t), BatchActionRequestMsg{Verb: docker.BatchStop, Targets: targets})

	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok || len(start.Run.Items) != 4 {
		t.Fatalf("run = %+v (found %v), want 4 items", start.Run.Items, ok)
	}
}

// An abandoned run still has its in-flight target (it reports its own outcome), so it reads
// unfinished, and it holds the same targets as the next batch. It is cancelled, and `esc` must
// not take it for the new batch's run.
func TestEscDoesNotTakeACancelledRunWithTheSameTargetsForItsOwn(t *testing.T) {
	installEngine(t, runEngine(t, engine.Docker), batchStopOK(batchIDs()...)...)
	reg := jobs.New()
	orphan := reg.Start(jobs.NewRun(jobs.KindLifecycle, command.ViewContainers, "", "Stopping 4 containers", batchIDs()...))
	reg.Advance(orphan, batchIDs()[0], jobs.ItemRunning, "")
	reg.Cancel(orphan)
	m := batchModel(t)
	m, cmd := step(t, m, BatchActionRequestMsg{Verb: docker.BatchStop, Targets: batchTargets()})
	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatal("no run requested")
	}
	own := reg.Start(start.Run)
	m = feed(t, m, jobs.ChangedMsg{Runs: reg.Snapshot()})

	_, escCmd := step(t, m, testutil.Key("esc"))

	cancel, ok := testutil.MsgOf[jobs.CancelMsg](escCmd)
	if !ok || cancel.ID != own {
		t.Errorf("esc cancelled run %d (found %v), want its own run %d, not the cancelled orphan %d", cancel.ID, ok, own, orphan)
	}
}
