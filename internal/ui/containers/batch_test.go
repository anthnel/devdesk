package containers

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-52 (DEVDESK-867), the view's half. No key starts a batch in this story (OC-53, OC-54 and
// OC-55 will); the brick is started by a cross-view message that these tests send directly:
//
//	type BatchTarget struct{ ID, Name string }
//	type BatchActionRequestMsg struct { Verb docker.BatchVerb; Targets []BatchTarget }
//
// WHAT THE CODE IS EXPECTED TO DO (containers/batch.go is a RED STUB today: the view ignores
// the request, so every test below fails on its first assertion):
//
//   - Update(BatchActionRequestMsg) asks the engine NOTHING (Rule 110) and returns a Cmd whose
//     message is a jobs.StartMsg: Run{Kind: jobs.KindLifecycle, Origin: command.ViewContainers,
//     one item per target, Target = the frozen ID, Display = the name}, Work, and Cancel (a
//     context.CancelFunc: the context of the whole batch, which every engine call carries).
//     The router registers the run and calls Work(contextName), which returns the Cmd of the FIRST
//     target. This is the shape of the clone and of the pulls (one run, progress by messages).
//   - One Cmd per target, never one Cmd for the batch: the Cmd of target i runs
//     docker.ApplyToContainer(ctx, verb, id) and answers a ContainerBatchStepMsg; the view's
//     Update of that message returns the Cmd of target i+1, or, after the last, the list refresh.
//     That is what lets `:jobs` and the footer move between two engine calls.
//   - ContainerBatchStepMsg is a jobs.Reporter (routed by the router with routeWork, so the
//     registry hears it before the view does): Removed or Gone -> ItemDone, Refused ->
//     ItemFailed (Detail is DevDesk's words, never the engine's), NotProcessed -> ItemSkipped.
//   - While it runs, status() says `Stopping <n> of <total>` (n = the target being processed,
//     1-based), Activity true and WantsBlink() true: derived on every frame, never a timed footer
//     message (Rule 128); m.footer is empty until the bilan.
//   - The bilan is m.footer.Batch(verb, report, names): the grammar of components/batch_footer_test.go.
//   - esc, while a batch runs, posts jobs.CancelMsg{ID} for the run the view finds in its
//     registry snapshot (Kind == KindLifecycle, not Finished); the router's Registry.Cancel then
//     cancels the batch context. The step that comes after reports every remaining target as
//     docker.RemovalNotProcessed (no argv built) and the bilan says `cancelled`.
//   - A step of another batch, or after the end, is dropped.
//
// The engine is the test binary answering as docker or podman (fakecli, strict: an argv no
// exchange declares fails the test), on both engines. No t.Parallel (the seams are global).

var batchRows = []docker.Container{
	{ID: "a1a1a1a1a1a1", Name: "web", State: "running"},
	{ID: "b2b2b2b2b2b2", Name: "api", State: "running"},
	{ID: "c3c3c3c3c3c3", Name: "db", State: "running"},
	{ID: "d4d4d4d4d4d4", Name: "cache", State: "running"},
}

func batchTargets() []BatchTarget {
	out := make([]BatchTarget, 0, len(batchRows))
	for _, c := range batchRows {
		out = append(out, BatchTarget{ID: c.ID, Name: c.Name})
	}
	return out
}

func batchIDs() []string {
	var ids []string
	for _, c := range batchRows {
		ids = append(ids, c.ID)
	}
	return ids
}

func batchModel(t *testing.T) Model {
	t.Helper()
	return activityModel(t, 160, batchRows...)
}

// batchRun is what the router holds for one batch.
type batchRun struct {
	reg   *jobs.Registry
	id    jobs.JobID
	start jobs.StartMsg
}

// startBatch sends the request and registers the run the way handleStartJobs does.
func startBatch(t *testing.T, m Model, verb docker.BatchVerb, targets []BatchTarget) (Model, batchRun) {
	t.Helper()
	m, cmd := step(t, m, BatchActionRequestMsg{Verb: verb, Targets: targets})
	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatalf("the request produced no jobs.StartMsg (got %T)", testutil.Msg(cmd))
	}
	reg := jobs.New()
	id := reg.Start(start.Run)
	if start.Cancel != nil {
		reg.AttachRun(id, start.Cancel)
	}
	m = feed(t, m, jobs.ChangedMsg{Runs: reg.Snapshot()})
	return m, batchRun{reg: reg, id: id, start: start}
}

// nextStep runs the Cmd of one target (the engine is asked here) and returns its answer.
func nextStep(t *testing.T, cmd tea.Cmd) ContainerBatchStepMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("no command for the next target")
	}
	msg, ok := testutil.MsgOf[ContainerBatchStepMsg](cmd)
	if !ok {
		t.Fatalf("the command produced no ContainerBatchStepMsg (got %T)", testutil.Msg(cmd))
	}
	return msg
}

// apply delivers a step the way the router does: the registry first, then the view and the
// snapshot. It returns the model and the Cmd the view answered with (the next target).
func (b batchRun) apply(t *testing.T, m Model, msg ContainerBatchStepMsg) (Model, tea.Cmd) {
	t.Helper()
	b.reg.Apply(msg.Transition())
	m, cmd := step(t, m, msg)
	m = feed(t, m, jobs.ChangedMsg{Runs: b.reg.Snapshot()})
	return m, cmd
}

// runToTheEnd drives the whole batch: the first target's Cmd, then each answer's follow-up.
func runToTheEnd(t *testing.T, m Model, b batchRun) Model {
	t.Helper()
	cmd := b.start.Work("default")
	for i := 0; i < 100; i++ {
		msg, ok := testutil.MsgOf[ContainerBatchStepMsg](cmd)
		if !ok {
			return m
		}
		m, cmd = b.apply(t, m, msg)
	}
	t.Fatal("the batch never ended")
	return m
}

// batchStopOK answers `stop <id>` with success for each id.
func batchStopOK(ids ...string) []fakecli.Exchange {
	var out []fakecli.Exchange
	for _, id := range ids {
		out = append(out, verbOK("stop", id))
	}
	return out
}

func stopJournal(ids ...string) [][]string {
	var out [][]string
	for _, id := range ids {
		out = append(out, []string{"stop", id})
	}
	return out
}

// unavailableReply is the stderr of an engine that is not running, probed (the same texts as
// internal/docker/unavailable_probe_test.go: docker DK-A, podman PM-A).
func unavailableReply(shape engine.Shape) fakecli.Reply {
	if shape.Name == engine.Podman {
		return fakecli.Reply{Exit: 125, Stderr: "Cannot connect to Podman. Please verify your connection to the Linux system using `podman system connection list`, " +
			"or try `podman machine init` and `podman machine start` to manage a new Linux VM\n" +
			"Error: unable to connect to Podman socket: Get \"http://d/v6.2.1/libpod/_ping\": dial unix /run/user/2000/podman/podman.sock: connect: no such file or directory\n"}
	}
	return fakecli.Reply{Exit: 1, Stderr: "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\n"}
}

// ── The request: what Update does and does not do ────────────────────────────

// The request registers one run of the lifecycle kind with one item per frozen target, hands the
// router a Work and a Cancel, and asks the engine nothing (Rule 110): it is the Cmd that does.
func TestARequestRegistersOneRunAndAsksTheEngineNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		m := batchModel(t)

		m, cmd := step(t, m, BatchActionRequestMsg{Verb: docker.BatchStop, Targets: batchTargets()})

		start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
		if !ok {
			t.Fatalf("the request produced no jobs.StartMsg (got %T)", testutil.Msg(cmd))
		}
		run := start.Run
		if run.Kind != jobs.KindLifecycle || run.Origin != command.ViewContainers {
			t.Errorf("run = kind %q from %q, want %q from %q", run.Kind, run.Origin, jobs.KindLifecycle, command.ViewContainers)
		}
		if len(run.Items) != 4 {
			t.Fatalf("run has %d items, want one per target", len(run.Items))
		}
		for i, c := range batchRows {
			it := run.Items[i]
			if it.Target != c.ID || it.Name() != c.Name || it.State.Terminal() {
				t.Errorf("item %d = %+v, want target %q shown as %q, not settled", i, it, c.ID, c.Name)
			}
		}
		if start.Work == nil || start.Cancel == nil {
			t.Errorf("Work = %v, Cancel = %v: the router needs both (the clone and the pulls give both)", start.Work != nil, start.Cancel != nil)
		}
		if calls := engineJournal(fake); len(calls) != 0 {
			t.Errorf("Update asked the engine %q: only the command does", calls)
		}
		if m.footer.Text() != "" {
			t.Errorf("footer = %q: the progress is derived on every frame, not a message with a timer (Rule 128)", m.footer.Text())
		}
	})
}

// The footer says `Stopping 1 of 4` at once, then `Stopping 2 of 4` when the first target is
// done, with the shared activity dot, and the view asks for the blink.
func TestTheProgressLineFollowsTheTargets(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		installEngine(t, shape, batchStopOK(batchIDs()...)...)
		m, b := startBatch(t, batchModel(t), docker.BatchStop, batchTargets())

		if st := m.status(); st.Text != "Stopping 1 of 4" || !st.Activity {
			t.Fatalf("status = %+v, want {Text: %q, Activity: true}", st, "Stopping 1 of 4")
		}
		if !m.WantsBlink() {
			t.Error("WantsBlink() = false while a batch runs: the dot would stay fixed")
		}

		cmd := b.start.Work("default")
		for want := 2; want <= 4; want++ {
			m, cmd = b.apply(t, m, nextStep(t, cmd))
			if st := m.status(); st.Text != BatchProgressWant(want) || !st.Activity {
				t.Errorf("after target %d status = %+v, want %q with the dot", want-1, st, BatchProgressWant(want))
			}
			if m.footer.Text() != "" {
				t.Errorf("footer = %q before the end", m.footer.Text())
			}
		}
	})
}

// BatchProgressWant is the text the criterion gives, written out so a change of the component
// that breaks it fails here too.
func BatchProgressWant(n int) string {
	return map[int]string{2: "Stopping 2 of 4", 3: "Stopping 3 of 4", 4: "Stopping 4 of 4"}[n]
}

// ── Criterion 1, 4 and 5: every target, the ID of the preview, both engines ──

// All four are stopped, one bare `stop <id>` each, in the order of the preview, and the bilan
// is the story's `Stopped 4 of 4` at level Info; the progress line is gone and the dot stops.
func TestABatchStopsEveryTargetInPreviewOrder(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, batchStopOK(batchIDs()...)...)
		m, b := startBatch(t, batchModel(t), docker.BatchStop, batchTargets())

		m = runToTheEnd(t, m, b)

		wantJournal(t, fake, stopJournal(batchIDs()...)...)
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Stopped 4 of 4")
		if m.WantsBlink() || m.status().Activity {
			t.Errorf("status = %+v after the end: the dot must stop", m.status())
		}
		if run := b.reg.Snapshot()[0]; run.State() != jobs.RunDone {
			t.Errorf("registry run = %q, want done", run.State())
		}
	})
}

// Criterion 1: one of four fails; the three others are processed and the footer names it, as
// the story's example does. The failure is Warn, the engine's words are nowhere.
func TestABatchGoesOnAfterOneFails(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		ids := batchIDs()
		exchanges := append(batchStopOK(ids[0], ids[2], ids[3]),
			fakecli.Exchange{Args: []string{"stop", ids[1]}, Reply: fakecli.Reply{Exit: 1, Stderr: "Error: ENGINE WORDS THAT MUST NOT SHOW\n"}})
		fake := installEngine(t, shape, exchanges...)
		m, b := startBatch(t, batchModel(t), docker.BatchStop, batchTargets())

		m = runToTheEnd(t, m, b)

		wantJournal(t, fake, stopJournal(ids...)...)
		footerIsExactly(t, m, sharedcomponents.LevelWarning, "Stopped 3 of 4 — 'api' could not be stopped")
		run := b.reg.Snapshot()[0]
		if run.Items[1].State != jobs.ItemFailed || run.Items[0].State != jobs.ItemDone {
			t.Errorf("registry items = %+v, want the second failed and the first done", run.Items)
		}
		if run.Items[1].Detail == "" || strings.Contains(run.Items[1].Detail, "ENGINE WORDS") {
			t.Errorf("failed detail = %q, want DevDesk's words and no engine text", run.Items[1].Detail)
		}
	})
}

// A container that disappeared between the preview and its turn is "already gone", counted as
// stopped, never a failure: Info, and the bilan says so. (NOT RECORDED for `stop`: the wording
// is the one probed for `rm`, goneReply.)
func TestAContainerGoneBetweenThePreviewAndItsTurnIsNotAFailure(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		ids := batchIDs()
		exchanges := append(batchStopOK(ids[0], ids[2], ids[3]),
			fakecli.Exchange{Args: []string{"stop", ids[1]}, Reply: goneReply(shape, ids[1])})
		fake := installEngine(t, shape, exchanges...)
		m, b := startBatch(t, batchModel(t), docker.BatchStop, batchTargets())

		m = runToTheEnd(t, m, b)

		wantJournal(t, fake, stopJournal(ids...)...)
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Stopped 4 of 4 — 1 already gone")
		if run := b.reg.Snapshot()[0]; run.Items[1].State != jobs.ItemDone || run.State() != jobs.RunDone {
			t.Errorf("registry = %+v, want a gone container settled as done", run.Items[1])
		}
	})
}

// The list is frozen by the caller: a reload that no longer holds the containers (they stopped
// being listed, or the user filtered) changes nothing about what is stopped, and the bilan still
// names them from the request.
func TestTheFrozenListSurvivesAReloadOfTheTable(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		ids := batchIDs()
		exchanges := append(batchStopOK(ids[0], ids[2], ids[3]),
			fakecli.Exchange{Args: []string{"stop", ids[1]}, Reply: fakecli.Reply{Exit: 1, Stderr: "Error: boom\n"}})
		fake := installEngine(t, shape, exchanges...)
		m, b := startBatch(t, batchModel(t), docker.BatchStop, batchTargets())
		m = feed(t, m, ContainersListMsg{Containers: []docker.Container{{ID: "f6f6f6f6f6f6", Name: "newcomer", State: "running"}}})

		m = runToTheEnd(t, m, b)

		wantJournal(t, fake, stopJournal(ids...)...)
		footerIsExactly(t, m, sharedcomponents.LevelWarning, "Stopped 3 of 4 — 'api' could not be stopped")
	})
}

// Criterion 4: a malformed ID never reaches the engine (the fake declares no argv for it, so an
// attempt fails the test) and is reported as a failure of its own, by its name.
func TestAMalformedIDNeverReachesTheEngine(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		ids := batchIDs()
		targets := batchTargets()
		targets[1] = BatchTarget{ID: "-f", Name: "api"}
		fake := installEngine(t, shape, batchStopOK(ids[0], ids[2], ids[3])...)
		m, b := startBatch(t, batchModel(t), docker.BatchStop, targets)

		m = runToTheEnd(t, m, b)

		wantJournal(t, fake, stopJournal(ids[0], ids[2], ids[3])...)
		footerIsExactly(t, m, sharedcomponents.LevelWarning, "Stopped 3 of 4 — 'api' could not be stopped")
	})
}

// A delete is `stop <id>` then `rm <id>` for each target, in that order, never forced.
func TestADeleteBatchStopsThenRemovesEachTarget(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		ids := batchIDs()[:2]
		var exchanges []fakecli.Exchange
		var want [][]string
		for _, id := range ids {
			exchanges = append(exchanges, verbOK("stop", id), verbOK("rm", id))
			want = append(want, []string{"stop", id}, []string{"rm", id})
		}
		fake := installEngine(t, shape, exchanges...)
		m, b := startBatch(t, batchModel(t), docker.BatchDelete, batchTargets()[:2])

		m = runToTheEnd(t, m, b)

		wantJournal(t, fake, want...)
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Deleted 2 of 2")
	})
}

// ── Criterion 3: cancelling ──────────────────────────────────────────────────

// esc while the batch runs posts the cancellation of ITS run (found in the registry snapshot);
// the router's Registry.Cancel then cancels the batch context, and the next target's Cmd builds
// no argv: the journal holds only what was done before. The bilan says it, for the whole rest.
func TestEscCancelsTheBatchAndTheRemainingTargetsAreNotProcessed(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		ids := batchIDs()
		// Only the first stop is declared: any other argv fails the test.
		fake := installEngine(t, shape, batchStopOK(ids[0])...)
		m, b := startBatch(t, batchModel(t), docker.BatchStop, batchTargets())
		m, next := b.apply(t, m, nextStep(t, b.start.Work("default")))

		m, escCmd := step(t, m, testutil.Key("esc"))

		cancel, ok := testutil.MsgOf[jobs.CancelMsg](escCmd)
		if !ok || cancel.ID != b.id {
			t.Fatalf("esc produced %+v (found %v), want jobs.CancelMsg{ID: %d}", cancel, ok, b.id)
		}
		if !b.reg.Cancel(cancel.ID) { // what the router does with the message
			t.Fatal("the registry refused to cancel the run")
		}
		m = feed(t, m, jobs.ChangedMsg{Runs: b.reg.Snapshot()})

		answer := nextStep(t, next)
		if answer.Result.Status != docker.RemovalNotProcessed || !errors.Is(answer.Result.Err, context.Canceled) {
			t.Errorf("the next target = %+v, want not processed with context.Canceled", answer.Result)
		}
		m, after := b.apply(t, m, answer)

		wantJournal(t, fake, stopJournal(ids[0])...)
		footerIsExactly(t, m, sharedcomponents.LevelWarning, "Stopped 1 of 4 — cancelled, 3 not processed")
		if _, more := testutil.MsgOf[ContainerBatchStepMsg](after); more {
			t.Error("the view went on asking for targets after the cancellation")
		}
		if m.status().Activity || m.WantsBlink() {
			t.Errorf("status = %+v after the end", m.status())
		}
		if run := b.reg.Snapshot()[0]; run.State() != jobs.RunCancelled {
			t.Errorf("registry run = %q, want cancelled", run.State())
		}
	})
}

// esc with no batch running does not post a cancellation (it keeps the meaning it had).
func TestEscWithoutABatchCancelsNothing(t *testing.T) {
	installEngine(t, runEngine(t, engine.Docker))
	m := batchModel(t)

	_, cmd := step(t, m, testutil.Key("esc"))

	if msg, ok := testutil.MsgOf[jobs.CancelMsg](cmd); ok {
		t.Errorf("esc posted %+v with no batch to cancel", msg)
	}
}

// ── An engine that goes away (OC-24) ─────────────────────────────────────────

// The second `stop` finds the engine away: the others are not processed (no argv built for
// them), and the footer is the FIXED sentence of docker.UnavailableMessage, at level Error.
func TestAnEngineThatGoesAwayEndsTheBatchWithItsFixedSentence(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		ids := batchIDs()
		exchanges := append(batchStopOK(ids[0]), fakecli.Exchange{Args: []string{"stop", ids[1]}, Reply: unavailableReply(shape)})
		fake := installEngine(t, shape, exchanges...)
		m, b := startBatch(t, batchModel(t), docker.BatchStop, batchTargets())

		m = runToTheEnd(t, m, b)

		wantJournal(t, fake, stopJournal(ids[0], ids[1])...)
		sentence := (&docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: shape.Name}).UserMessage()
		// One target was done before the engine went away: Warning (Error when none was).
		footerIs(t, m, sharedcomponents.LevelWarning, sentence, "2 not processed")
		if run := b.reg.Snapshot()[0]; run.Items[2].State != jobs.ItemSkipped || run.Items[3].State != jobs.ItemSkipped {
			t.Errorf("registry items 2 and 3 = %q, %q, want skipped", run.Items[2].State, run.Items[3].State)
		}
	})
}

// ── What is dropped ──────────────────────────────────────────────────────────

// A second request while a batch runs is refused with a Warn and starts nothing: one batch at
// a time per view (PROPOSED, see the questions: the status line and esc address one run).
func TestASecondBatchWhileOneRunsIsRefused(t *testing.T) {
	installEngine(t, runEngine(t, engine.Docker), batchStopOK(batchIDs()...)...)
	m, _ := startBatch(t, batchModel(t), docker.BatchStop, batchTargets())

	m, cmd := step(t, m, BatchActionRequestMsg{Verb: docker.BatchStart, Targets: batchTargets()})

	if _, ok := testutil.MsgOf[jobs.StartMsg](cmd); ok {
		t.Error("a second run was started while the first one runs")
	}
	if m.footer.Level() != sharedcomponents.LevelWarning || m.footer.Text() == "" {
		t.Errorf("footer = %q at %v, want a Warn that says why", m.footer.Text(), m.footer.Level())
	}
}

// A step that belongs to no running batch (the answer of one that ended, or of another view's
// run) changes nothing: no bilan, no next target.
func TestAStepOfNoRunningBatchIsDropped(t *testing.T) {
	installEngine(t, runEngine(t, engine.Docker))
	m := batchModel(t)

	m, cmd := step(t, m, ContainerBatchStepMsg{Batch: 999, Index: 0, Result: docker.RemovalResult{Target: batchRows[0].ID, Status: docker.RemovalRemoved}})

	if m.footer.Text() != "" {
		t.Errorf("footer = %q: a stray step made a bilan", m.footer.Text())
	}
	if _, ok := testutil.MsgOf[ContainerBatchStepMsg](cmd); ok {
		t.Error("a stray step asked for another target")
	}
}

// ── jobs.Reporter ────────────────────────────────────────────────────────────

// What the registry hears about each outcome: the target is the frozen ID, the kind is the
// lifecycle's, and the item ends done (done or gone), failed (refused) or skipped (not
// processed). Whatever the engine said never reaches the registry's detail.
func TestAStepTellsTheRegistryWhatHappened(t *testing.T) {
	id := batchRows[1].ID
	tests := []struct {
		name   string
		result docker.RemovalResult
		want   jobs.ItemState
	}{
		{"removed", docker.RemovalResult{Target: id, Status: docker.RemovalRemoved}, jobs.ItemDone},
		{"gone", docker.RemovalResult{Target: id, Status: docker.RemovalGone}, jobs.ItemDone},
		{"refused", docker.RemovalResult{Target: id, Status: docker.RemovalRefused, Reason: docker.ReasonOther, Err: errors.New("ENGINE WORDS")}, jobs.ItemFailed},
		{"not processed", docker.RemovalResult{Target: id, Status: docker.RemovalNotProcessed, Err: context.Canceled}, jobs.ItemSkipped},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r jobs.Reporter = ContainerBatchStepMsg{Batch: 1, Result: tt.result}

			got := r.Transition()

			if got.Kind != jobs.KindLifecycle || got.Target != id || got.State != tt.want {
				t.Errorf("Transition() = %+v, want kind %q, target %q, state %q", got, jobs.KindLifecycle, id, tt.want)
			}
			if strings.Contains(got.Detail, "ENGINE WORDS") {
				t.Errorf("detail = %q holds the engine's text", got.Detail)
			}
			if tt.want == jobs.ItemFailed && got.Detail == "" {
				t.Error("a failed target has no detail: `:jobs` would say nothing")
			}
		})
	}
}
