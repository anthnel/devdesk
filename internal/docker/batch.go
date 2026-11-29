package docker

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// OC-52 (DEVDESK-867): ONE function applies a lifecycle verb to a list of container IDs
// frozen at preview time (OC-22), goes on after a failure, honours a cancelled context and
// returns the typed report the footer reads (components.BatchSummary). It is the brick
// OC-53, OC-54 and OC-55 reuse; no key calls it in OC-52.
//
// The argv are bare: `stop <id>`, `start <id>`, `restart <id>`, `pause <id>`,
// `unpause <id>`, and for a delete `stop <id>` then `rm <id>`, never an option and never
// `compose`. Every call carries the batch's context, so a cancelled batch leaves no CLI
// process behind, and asks for combined output, so the engine's reason is kept.

// BatchVerb is the verb a batch applies to a frozen list of containers.
type BatchVerb string

const (
	BatchStop    BatchVerb = "stop"
	BatchStart   BatchVerb = "start"
	BatchRestart BatchVerb = "restart"
	BatchPause   BatchVerb = "pause"
	BatchUnpause BatchVerb = "unpause" // `Resume` for the user
	BatchDelete  BatchVerb = "delete"  // `stop <id>` then `rm <id>`, never forced
)

// RemovalNotProcessed: the batch ended (cancelled, engine unavailable) before this
// target's turn, or while its call was cut: no argv was sent for it, or its outcome is
// not known. Err says why (context.Canceled, or the *UnavailableError). For a lifecycle
// verb, RemovalRemoved reads "done".
const RemovalNotProcessed RemovalStatus = "not processed"

// ErrInvalidBatchVerb is wrapped by the result of a target whose verb is not one of the six.
var ErrInvalidBatchVerb = errors.New("invalid batch verb")

// batchSteps is the closed list of argv a batch can build, one entry per verb: the words
// before the identifier, in order. A verb that is not here builds nothing.
var batchSteps = map[BatchVerb][]string{
	BatchStop:    {"stop"},
	BatchStart:   {"start"},
	BatchRestart: {"restart"},
	BatchPause:   {"pause"},
	BatchUnpause: {"unpause"},
	BatchDelete:  {"stop", "rm"},
}

// batchRemoveStep is the step of a delete whose refusal is read like a removal's: only
// there is "container state improper" or "is running" the container running again.
const batchRemoveStep = "rm"

// IsBatchVerb reports whether verb is one of the six a batch can apply.
func IsBatchVerb(verb BatchVerb) bool {
	_, ok := batchSteps[verb]
	return ok
}

// ApplyToContainer applies verb to one container, with the batch's context. It BLOCKS for
// the engine's grace delay on `stop` and `restart`: a caller runs it in a tea.Cmd.
//
// A malformed ID or a verb that is not one of the six is RemovalRefused/ReasonOther and
// builds nothing. A cancelled context is RemovalNotProcessed with an Err that wraps
// context.Canceled, whether it was cancelled before the call (no argv) or while the CLI
// ran (its outcome is unknown). An engine that cannot be asked is RemovalRefused/ReasonOther
// with an *UnavailableError in Err.
//
// A delete is a pair: once its `stop` has answered, its `rm` runs whatever the context says,
// under a context that cannot be cancelled (it is a quick call), so a cancellation never
// leaves a container stopped and reported "not processed". Only a `stop` cut by the
// cancellation is "not processed", and then no `rm` follows.
func ApplyToContainer(ctx context.Context, verb BatchVerb, id string) RemovalResult {
	steps, ok := batchSteps[verb]
	if !ok {
		return refusedTarget(id, fmt.Errorf("%w: %q", ErrInvalidBatchVerb, string(verb)))
	}
	if err := ctx.Err(); err != nil {
		return notProcessed(id, err)
	}
	if err := requireContainerID(string(verb), id); err != nil {
		return refusedTarget(id, err)
	}
	for i, step := range steps {
		err := applyStep(ctx, i, step, id)
		if err == nil {
			continue
		}
		if ctxErr := ctx.Err(); ctxErr != nil && i == 0 {
			return notProcessed(id, ctxErr)
		}
		return classifyStep(id, step, err)
	}
	return RemovalResult{Target: id, Status: RemovalRemoved}
}

// batchRmDeadline bounds the `rm` of a delete, which runs once the `stop` has answered whether
// or not the batch was cancelled (a variable so a test can lower it). Without it a daemon that
// stopped answering would block the target for good, out of reach of `esc` and `K`, and leave
// the CLI process behind if DevDesk quits. An `rm` that overruns is a refusal (ReasonOther).
var batchRmDeadline = 30 * time.Second

// applyStep runs argv number i of a target. The first is bound to the batch's context; the
// ones after it (the `rm` of a delete) are not cancellable by it, only by their own deadline.
func applyStep(ctx context.Context, i int, step, id string) error {
	if i == 0 {
		return mutateContext(ctx, cmdLabel(step), step, id)
	}
	rmCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), batchRmDeadline)
	defer cancel()
	return mutateContext(rmCtx, cmdLabel(step), step, id)
}

// ApplyToContainers applies verb to each id, in order, one result per distinct id: a
// repeated ID (exact match) is applied once, at its first position. A refusal does not stop
// it; a cancelled context and an engine that cannot be asked do: the targets behind are
// RemovalNotProcessed and no argv is built for them.
func ApplyToContainers(ctx context.Context, verb BatchVerb, ids []string) RemovalReport {
	report := make(RemovalReport, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	var halt error
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if halt != nil {
			report = append(report, notProcessed(id, halt))
			continue
		}
		result := ApplyToContainer(ctx, verb, id)
		report = append(report, result)
		if result.Status == RemovalRefused && Unavailable(result.Err) {
			halt = result.Err
		}
	}
	return report
}

// Unavailable reports whether err holds an *UnavailableError: the engine could not be
// asked, so asking again would only repeat the answer.
func Unavailable(err error) bool {
	var unavailable *UnavailableError
	return errors.As(err, &unavailable)
}

func refusedTarget(id string, err error) RemovalResult {
	return RemovalResult{Target: id, Status: RemovalRefused, Reason: ReasonOther, Err: err}
}

func notProcessed(id string, why error) RemovalResult {
	return RemovalResult{Target: id, Status: RemovalNotProcessed, Err: fmt.Errorf("not processed: %w", why)}
}

// classifyStep reads the failure of one argv of a target. The engine's own words decide
// (ClassifyRemoval), with two differences from a removal: an engine that cannot be asked is
// typed (OC-24), and only the `rm` step may be ReasonRunning. "container state improper"
// ends every Podman refusal of a lifecycle verb (a `stop` of a paused container, an
// `unpause` of a running one), so for those the reason is ReasonOther, never "running".
func classifyStep(id, step string, err error) RemovalResult {
	if ClassifyUnavailable(err) != UnavailabilityUnknown {
		return refusedTarget(id, readFailure(cmdLabel(step), err))
	}
	status, reason := ClassifyRemoval(err)
	if status == RemovalRefused && step != batchRemoveStep {
		reason = ReasonOther
	}
	return RemovalResult{Target: id, Status: status, Reason: reason, Err: err}
}
