package clusters

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/logredact"
)

// What the creation and the deletion of a cluster share (OC-65a, DEVDESK-883): waiting for the cluster lane
// without keeping it when the wait ended first, and turning a panic of the backend into a failed outcome.

// acquireLane waits for the lane until ctx ends. A wait that ends first takes nothing. A grant that raced the
// end of ctx (cancelled from :jobs just as the lane was granted) is given back and reported as the
// cancellation, with no release function: the caller has nothing to run twice.
func acquireLane(ctx context.Context, lane *cluster.Lane) (release func(), err error) {
	release, err = lane.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// operationCause is the cause logged for a backend call that panicked, by operation.
var operationCause = map[cluster.Operation]string{
	cluster.OpCreate: "the creation stopped unexpectedly",
	cluster.OpDelete: "the deletion stopped unexpectedly",
	cluster.OpStop:   "stopping the cluster ended unexpectedly",
	cluster.OpStart:  "starting the cluster ended unexpectedly",
}

// recoverOperation turns a panic of a backend call into the failed outcome built by failed, so the lane
// (released by the caller's own defer) and the item of the registry are never left behind by a bug. The
// panic value and the stack go to the log, redacted; the screen gets the fixed sentence of the class. It
// must be deferred directly: recover only works in the function a defer names.
func recoverOperation(op cluster.Operation, name cluster.Name, msg *tea.Msg, failed func(error) tea.Msg) {
	r := recover()
	if r == nil {
		return
	}
	*msg = failed(panicFailure(op, name, r))
}

// panicFailure logs a recovered panic of a backend call, redacted with its stack, and returns the
// failure that stands for it: the fixed sentence of ClassUnknown, never the panic value.
func panicFailure(op cluster.Operation, name cluster.Name, recovered any) error {
	log.Printf("ERROR [ui/clusters] %s %s: panic: %s\n%s", op, name, logredact.Line(fmt.Sprint(recovered)), debug.Stack())
	return cluster.NewError(cluster.ClassUnknown, op, name, operationCause[op], nil)
}
