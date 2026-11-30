package kind

import (
	"context"
	"errors"

	"github.com/anthnel/devdesk/internal/cluster"
)

// endedError is the one answer to a context that ended, shared by the four methods and given
// before anything is validated, journaled or started (the contract of internal/cluster): nil
// for a live context, the bare context.Canceled for a cancel (the caller's own decision, not a
// failure of the tool), and a *cluster.Error of ClassTimeout that wraps
// context.DeadlineExceeded for a deadline. The backend never compensates.
func endedError(ctx context.Context, op cluster.Operation, name cluster.Name) error {
	err := ctx.Err()
	if errors.Is(err, context.DeadlineExceeded) {
		return cluster.NewError(cluster.ClassTimeout, op, name, "", err)
	}
	return err
}
