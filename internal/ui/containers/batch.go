package containers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/jobs"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// OC-52 (DEVDESK-867): the driver of an action applied to several containers. No key starts
// it in this story: OC-53, OC-54 and OC-55 send a BatchActionRequestMsg with a list they
// froze when their preview opened. One batch is one run of the jobs registry (KindLifecycle)
// and one Cmd per target, so `:jobs` and the footer move between two engine calls and `esc`
// (or `K` in `:jobs`) can stop it: every call carries the run's context.

// BatchTarget is one container of a frozen list: its ID and the name shown. Gone says the
// caller found the container already gone when it resolved the IDs (OC-53): it gets no argv,
// its result is RemovalGone, and ID is then only a key (never sent to the engine).
type BatchTarget struct {
	ID, Name string
	Gone     bool
}

// BatchActionRequestMsg asks the containers view to apply Verb to Targets (a list frozen
// by the caller at preview time).
type BatchActionRequestMsg struct {
	Verb    docker.BatchVerb
	Targets []BatchTarget
}

// ContainerBatchStepMsg is the outcome of one target of the running batch.
type ContainerBatchStepMsg struct {
	Batch  uint64 // identifies the batch; a step of another one is dropped
	Index  int    // position in the frozen list
	Result docker.RemovalResult
}

// Detail words of a target `:jobs` shows: DevDesk's own, never the engine's text.
const (
	batchDetailRunning      = "Still running"
	batchDetailFailed       = "Failed — check logs"
	batchDetailGone         = "Already gone"
	batchDetailNotProcessed = "Not processed"
	batchBusyMessage        = "An action on several containers is already running"
)

// Transition is what the registry hears about the target (jobs.Reporter). A target stays
// queued in `:jobs` until its result arrives: a Reporter carries one transition per message.
func (m ContainerBatchStepMsg) Transition() jobs.Transition {
	t := jobs.Transition{Kind: jobs.KindLifecycle, Target: m.Result.Target}
	switch m.Result.Status {
	case docker.RemovalRemoved:
		t.State = jobs.ItemDone
	case docker.RemovalGone:
		t.State, t.Detail = jobs.ItemDone, batchDetailGone
	case docker.RemovalRefused:
		t.State, t.Detail = jobs.ItemFailed, refusalDetail(m.Result)
	default:
		t.State, t.Detail = jobs.ItemSkipped, batchDetailNotProcessed
		if errors.Is(m.Result.Err, context.Canceled) {
			t.Detail = jobs.CancelledDetail
		}
	}
	return t
}

// refusalDetail is the Detail of a refused target: one of DevDesk's words.
func refusalDetail(r docker.RemovalResult) string {
	if message, ok := docker.UnavailableMessage(r.Err); ok {
		return message
	}
	if r.Reason == docker.ReasonRunning {
		return batchDetailRunning
	}
	return batchDetailFailed
}

// ContainerBatchStartedMsg says the call for one target of the running batch is going out:
// the registry then reads the item as running, so a cancellation leaves it to report its own
// outcome (a container that really was stopped is not shown as cancelled).
type ContainerBatchStartedMsg struct {
	Batch  uint64
	Index  int
	Target string
}

// Transition is what the registry hears: the target is running.
func (m ContainerBatchStartedMsg) Transition() jobs.Transition {
	return jobs.Transition{Kind: jobs.KindLifecycle, Target: m.Target, State: jobs.ItemRunning}
}

var (
	_ jobs.Reporter = ContainerBatchStepMsg{}
	_ jobs.Reporter = ContainerBatchStartedMsg{}
)

// maxBatchTargets caps one batch: the registry looks a target up by walking the runs, and a
// footer that names hundreds of containers says nothing.
const maxBatchTargets = 500

// Footer sentences of a request that starts nothing.
const (
	batchTooManyMessage = "Too many containers for one action (max 500)"
	batchVerbMessage    = "This action cannot be applied to several containers"
)

// batchSeq numbers the batches of the process. It is global, not a field of the model: a view
// rebuilt in the middle of a batch (a context switch, a saved configuration) would restart a
// per-model counter at 0, and a step still in flight for the old batch 1 would be taken for
// the first target of the new batch 1.
var batchSeq atomic.Uint64

// runningBatch is the state of the batch the view is running. Only Update writes it (Rule 110).
type runningBatch struct {
	id      uint64
	verb    docker.BatchVerb
	targets []BatchTarget
	names   map[string]string    // ID to name, built once
	results docker.RemovalReport // one per target already answered, in order
	ctx     context.Context
	cancel  context.CancelFunc
	// runID is the registry's run for this batch, learned from the first snapshot that holds
	// it (0 until then). `esc` cancels this run and no other.
	runID jobs.JobID
	// halt is why the targets behind a refusal are not asked: the engine said it cannot be
	// asked, and asking again would only repeat the answer.
	halt error
}

// stepCmd is the Cmd of the target at index: the engine is asked here, never in Update. It
// also announces the target as running (a concurrent message: if the answer wins the race
// the registry has no non-terminal item left and drops it). A batch whose engine went away
// answers without asking.
func (b *runningBatch) stepCmd(index int) tea.Cmd {
	ctx, verb, id, halt, batch := b.ctx, b.verb, b.targets[index].ID, b.halt, b.id
	if b.targets[index].Gone {
		return func() tea.Msg {
			return ContainerBatchStepMsg{Batch: batch, Index: index,
				Result: docker.RemovalResult{Target: id, Status: docker.RemovalGone}}
		}
	}
	work := func() tea.Msg {
		if halt != nil {
			return ContainerBatchStepMsg{Batch: batch, Index: index,
				Result: docker.RemovalResult{Target: id, Status: docker.RemovalNotProcessed, Err: halt}}
		}
		return ContainerBatchStepMsg{Batch: batch, Index: index, Result: docker.ApplyToContainer(ctx, verb, id)}
	}
	if halt != nil {
		return work
	}
	started := func() tea.Msg { return ContainerBatchStartedMsg{Batch: batch, Index: index, Target: id} }
	return tea.Batch(started, work)
}

// errTargetSkipped is the Err of a target the user cut out of a running batch from `:jobs`.
var errTargetSkipped = fmt.Errorf("skipped from :jobs: %w", context.Canceled)

// handleBatchRequest answers BatchActionRequestMsg: it asks the router for one run and asks
// the engine nothing. One batch at a time: the status line and `esc` address one run. A
// request is refused, with a fixed Warn and no run, for a verb outside the table and for
// more than maxBatchTargets containers. A repeated ID is applied once. The callers (OC-53,
// OC-54, OC-55) must freeze FULL IDs, not the short ones of `ps` (docker.ResolveContainerIDs):
// see network.md.
func (m Model) handleBatchRequest(msg BatchActionRequestMsg) (tea.Model, tea.Cmd) {
	switch {
	case m.batch != nil:
		return m, m.footer.Warn(batchBusyMessage)
	case !docker.IsBatchVerb(msg.Verb):
		return m, m.footer.Warn(batchVerbMessage)
	}
	var targets []BatchTarget
	var ids []string
	names := map[string]string{}
	for _, t := range msg.Targets {
		if _, dup := names[t.ID]; !dup {
			names[t.ID] = t.Name
			targets = append(targets, t)
			ids = append(ids, t.ID)
		}
	}
	if len(targets) == 0 {
		return m, nil
	}
	if len(targets) > maxBatchTargets {
		return m, m.footer.Warn(batchTooManyMessage)
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &runningBatch{id: batchSeq.Add(1), verb: msg.Verb, targets: targets, names: names, ctx: ctx, cancel: cancel}
	m.batch = b

	run := jobs.NewRun(jobs.KindLifecycle, command.ViewContainers, "", sharedcomponents.BatchRunLabel(msg.Verb, len(targets)), ids...)
	for i, t := range targets {
		run.Items[i].Display = sharedcomponents.Printable(t.Name)
	}
	start := jobs.StartMsg{
		Run:    run,
		Work:   func(string) tea.Cmd { return b.stepCmd(0) },
		Cancel: cancel,
	}
	return m, func() tea.Msg { return start }
}

// handleBatchStep takes the answer of one target and starts the next, or ends the batch. A
// step of another batch, after the end, out of order, or naming another container than the
// one at its index, is dropped.
func (m Model) handleBatchStep(msg ContainerBatchStepMsg) (tea.Model, tea.Cmd) {
	b := m.batch
	if b == nil || msg.Batch != b.id || msg.Index != len(b.results) || msg.Index >= len(b.targets) ||
		msg.Result.Target != b.targets[msg.Index].ID {
		return m, nil
	}
	b.results = append(b.results, msg.Result)
	switch {
	case msg.Result.Status == docker.RemovalNotProcessed && errors.Is(msg.Result.Err, context.Canceled):
		// Cancelled: the registry already skipped the queue, so the rest is reported here
		// and no argv is built for it.
		b.fillNotProcessed(msg.Result.Err)
	case msg.Result.Status == docker.RemovalRefused && docker.Unavailable(msg.Result.Err):
		b.halt = msg.Result.Err
	}
	b.skipSettled(m.jobs)
	if next := len(b.results); next < len(b.targets) {
		return m, b.stepCmd(next)
	}
	return m.finishBatch()
}

// fillNotProcessed reports every target not answered yet as not processed.
func (b *runningBatch) fillNotProcessed(why error) {
	for _, t := range b.targets[len(b.results):] {
		b.results = append(b.results, docker.RemovalResult{Target: t.ID, Status: docker.RemovalNotProcessed, Err: why})
	}
}

// skipSettled reports as not processed, with no argv, the next targets the registry already
// settled: the user cut them out from `:jobs` (CancelItem skips a queued item). It reads the
// last snapshot, so a cut that reaches the registry between this read and the launch of the
// target is not seen: that target runs, and the registry, which has it as skipped, drops its
// outcome.
func (b *runningBatch) skipSettled(runs []jobs.Run) {
	run, ok := b.run(runs)
	if !ok {
		return
	}
	for len(b.results) < len(b.targets) {
		id := b.targets[len(b.results)].ID
		if !slices.ContainsFunc(run.Items, func(it jobs.Item) bool { return it.Target == id && it.State.Terminal() }) {
			return
		}
		b.results = append(b.results, docker.RemovalResult{Target: id, Status: docker.RemovalNotProcessed, Err: errTargetSkipped})
	}
}

// run finds the registry's run for this batch in a snapshot.
func (b *runningBatch) run(runs []jobs.Run) (jobs.Run, bool) {
	for _, run := range runs {
		if b.runID != 0 && run.ID == b.runID {
			return run, true
		}
	}
	return jobs.Run{}, false
}

// learnRun finds this batch's run in a snapshot the first time it holds it: an unfinished
// lifecycle run of this view over exactly the targets of the batch, the newest one that
// was not cancelled (a run the view abandoned is cancelled by the router, see abandonBatches,
// and must not be taken for the new batch's).
func (b *runningBatch) learnRun(runs []jobs.Run) {
	if b.runID != 0 {
		return
	}
	for _, run := range jobs.Unfinished(runs) {
		if run.Kind != jobs.KindLifecycle || run.Origin != command.ViewContainers || run.Cancelled() || len(run.Items) != len(b.targets) {
			continue
		}
		same := true
		for i, it := range run.Items {
			same = same && it.Target == b.targets[i].ID
		}
		if same {
			b.runID = run.ID
		}
	}
}

// finishBatch writes the bilan in the footer and refreshes the list.
func (m Model) finishBatch() (tea.Model, tea.Cmd) {
	b := m.batch
	m.batch = nil
	b.cancel() // releases the context; a no-op when the run was cancelled
	for _, r := range b.results {
		if r.Status == docker.RemovalRefused {
			log.Printf("ERROR [containers] %s %s: %s", b.verb, sharedcomponents.Printable(b.names[r.Target]), docker.LogText(r.Err))
		}
	}
	bilan := m.footer.Batch(b.verb, b.results, b.names)
	return m, tea.Batch(bilan, fetchContainers(m.nodes.Key()))
}

// cancelBatch is what `esc` does while a batch runs: it posts the cancellation of ITS run
// (the one learnRun found), and the router's Registry.Cancel stops the batch's context. It
// returns nil when there is nothing to cancel, so `esc` keeps the meaning it had.
func (m Model) cancelBatch() tea.Cmd {
	if m.batch == nil || m.batch.runID == 0 {
		return nil
	}
	return jobs.Cancel(m.batch.runID)
}

// batchProgress is the status of a running batch, "" and false when none runs.
func (m Model) batchProgress() (sharedcomponents.Status, bool) {
	if m.batch == nil {
		return sharedcomponents.Status{}, false
	}
	n := min(len(m.batch.results)+1, len(m.batch.targets))
	return sharedcomponents.Status{
		Text:     sharedcomponents.BatchProgressLine(m.batch.verb, n, len(m.batch.targets)),
		Activity: true,
	}, true
}
