package clusters

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
)

// What the creation and the deletion of a cluster share (OC-65a, DEVDESK-883): waiting for the cluster lane
// without keeping it when the wait ended first, and turning a panic of the backend into a failed outcome.
//
// Compile stubs of the test-first step: the shared implementations follow.

// acquireLane waits for the lane until ctx ends. A grant that races the end of ctx is given back.
func acquireLane(ctx context.Context, lane *cluster.Lane) (release func(), err error) {
	return lane.Acquire(ctx)
}

// recoverOperation turns a panic of a backend call into the failed outcome built by failed. It must be
// deferred directly.
func recoverOperation(op cluster.Operation, name cluster.Name, msg *tea.Msg, failed func(error) tea.Msg) {
}
