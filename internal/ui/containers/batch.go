package containers

import (
	"context"
	"errors"
	"log"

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

// BatchTarget is one container of a frozen list: its ID and the name shown.
type BatchTarget struct{ ID, Name string }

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

// runningBatch is the state of the batch the view is running. Only Update writes it (Rule 110).
type runningBatch struct {
	id      uint64
	verb    docker.BatchVerb
	targets []BatchTarget
	results docker.RemovalReport // one per target already answered, in order
	ctx     context.Context
	cancel  context.CancelFunc
	// halt is why the targets behind a refusal are not asked: the engine said it cannot be
	// asked, and asking again would only repeat the answer.
	halt error
}

// names maps each target's ID to the name shown.
func (b *runningBatch) names() map[string]string {
	names := make(map[string]string, len(b.targets))
	for _, t := range b.targets {
		names[t.ID] = t.Name
	}
	return names
}

// stepCmd is the Cmd of the target at index: the engine is asked here, never in Update. A
// batch whose engine went away answers without asking.
func (b *runningBatch) stepCmd(index int) tea.Cmd {
	ctx, verb, id, halt, batch := b.ctx, b.verb, b.targets[index].ID, b.halt, b.id
	return func() tea.Msg {
		if halt != nil {
			return ContainerBatchStepMsg{Batch: batch, Index: index,
				Result: docker.RemovalResult{Target: id, Status: docker.RemovalNotProcessed, Err: halt}}
		}
		return ContainerBatchStepMsg{Batch: batch, Index: index, Result: docker.ApplyToContainer(ctx, verb, id)}
	}
}

// handleBatchRequest answers BatchActionRequestMsg: it asks the router for one run and asks
// the engine nothing. One batch at a time: the status line and `esc` address one run.
func (m Model) handleBatchRequest(msg BatchActionRequestMsg) (tea.Model, tea.Cmd) {
	if m.batch != nil {
		return m, m.footer.Warn(batchBusyMessage)
	}
	var targets []BatchTarget
	var ids []string
	seen := map[string]bool{}
	for _, t := range msg.Targets {
		if !seen[t.ID] {
			seen[t.ID] = true
			targets = append(targets, t)
			ids = append(ids, t.ID)
		}
	}
	if len(targets) == 0 {
		return m, nil
	}
	m.batchSeq++
	ctx, cancel := context.WithCancel(context.Background())
	b := &runningBatch{id: m.batchSeq, verb: msg.Verb, targets: targets, ctx: ctx, cancel: cancel}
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
// step of another batch, or after the end, or out of order, is dropped.
func (m Model) handleBatchStep(msg ContainerBatchStepMsg) (tea.Model, tea.Cmd) {
	b := m.batch
	if b == nil || msg.Batch != b.id || msg.Index != len(b.results) {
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

// finishBatch writes the bilan in the footer and refreshes the list.
func (m Model) finishBatch() (tea.Model, tea.Cmd) {
	b := m.batch
	m.batch = nil
	b.cancel() // releases the context; a no-op when the run was cancelled
	for _, r := range b.results {
		if r.Status == docker.RemovalRefused {
			log.Printf("ERROR [containers] %s %s: %s", b.verb, sharedcomponents.Printable(b.names()[r.Target]), docker.LogText(r.Err))
		}
	}
	bilan := m.footer.Batch(b.verb, b.results, b.names())
	return m, tea.Batch(bilan, fetchContainers())
}

// cancelBatch is what `esc` does while a batch runs: it posts the cancellation of the run
// the registry holds for it, and the router's Registry.Cancel stops the batch's context. It
// returns nil when there is nothing to cancel, so `esc` keeps the meaning it had.
func (m Model) cancelBatch() tea.Cmd {
	if m.batch == nil {
		return nil
	}
	for _, run := range jobs.Unfinished(m.jobs) {
		if run.Kind == jobs.KindLifecycle && run.Origin == command.ViewContainers {
			return jobs.Cancel(run.ID)
		}
	}
	return nil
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
