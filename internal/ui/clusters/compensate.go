package clusters

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

const (
	// compensationSettle is how long the compensation waits after its first delete before it reads the
	// list again (OC-64b). On Docker the node of a creation killed early can appear up to 3.8 s after the
	// delete, made by the engine client the dead tool left behind, which lives up to 5.2 s
	// (docs/measurements/2026-12-03-cluster-cancel.md, section 4).
	compensationSettle = 10 * time.Second
	// compensationAttempts is the number of deletes: one orphan client exits once, so a second delete
	// after the settle finds what the first one could not.
	compensationAttempts = 2
)

// waitSettle waits for d or for ctx, whichever ends first, and returns ctx.Err() in the second case.
func waitSettle(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// settleWait is the seam of the wait: a test replaces it, so that none really waits (DEVDESK-958).
var settleWait = waitSettle

// SwapSettleWaitForTest replaces the wait and returns the previous one. It panics outside a test binary,
// like cluster.SwapOpenersForTest; internal/app's tests call it, they cannot reach the unexported seam.
func SwapSettleWaitForTest(f func(ctx context.Context, d time.Duration) error) func(ctx context.Context, d time.Duration) error {
	if !testing.Testing() {
		panic("clusters: SwapSettleWaitForTest is reserved for tests")
	}
	previous := settleWait
	settleWait = f
	return previous
}

// compensateCreation removes what a creation the user cancelled had made (OC-64) and checks that it is
// gone (OC-64b): ONE Backend.Delete of the cluster, on the dedicated kubeconfig the creation was given, in
// the deletion's own context (deleteContext), so a second cancel from `:jobs` cannot cut it. It is the one
// call of Backend.Delete outside the deletion chain, and the only one with no confirmation behind it: the
// user's `K` on the creation is the request, and what is removed is what that creation made (guard G12a).
//
// A delete that exits 0 does not prove the cluster is gone: on Docker the node of a creation killed early
// can appear after it. So, after the first delete, the compensation waits compensationSettle, reads the
// list, and when the name is still listed deletes again (compensationAttempts in all) and reads again. A
// name still listed after the last attempt, or a wait or a read that fails, is an error whose log text says
// why; it is never a clean bill. A delete that fails is returned as it is, with nothing verified.
//
// runCreationCmd calls it in the goroutine that ran Create, before it gives the lane back, and only when
// the backend said the tool had started (cluster.Interrupted) or when Create succeeded after the
// cancellation: a creation cut before the tool began made nothing, and a delete then could remove the
// kubeconfig of a cluster of that name that lives on the other engine. A deadline is never compensated: a
// slow cluster is not a broken one.
//
// kubeconfig is the path runCreationCmd computed for Create, never one read from a list. A panic of the
// backend is the failure of the compensation, not of the process: the lane is still released by the
// caller.
func compensateCreation(c confirmedCreation, kubeconfig string) (err error) {
	verifying := false
	defer func() {
		if recovered := recover(); recovered != nil {
			// panicFailure logs the panic and its stack; a panic of the verification is a verification
			// that could not be done, not a failed delete.
			if verifying {
				err = unverified(c.name, panicFailure(cluster.OpDelete, c.name, recovered))
			} else {
				err = panicFailure(cluster.OpDelete, c.name, recovered)
			}
		}
	}()
	ctx, cancel := deleteContext()
	defer cancel()
	for attempt := 1; ; attempt++ {
		if err := c.backend.Delete(ctx, c.name, kubeconfig); err != nil {
			return err
		}
		verifying = true
		if attempt == 1 {
			if err := settleWait(ctx, compensationSettle); err != nil {
				return unverified(c.name, err)
			}
		}
		listed, err := c.backend.List(ctx)
		if err != nil {
			return unverified(c.name, err)
		}
		if !slices.ContainsFunc(listed, func(l cluster.Cluster) bool { return l.Name == c.name.String() }) {
			return nil
		}
		if attempt == compensationAttempts {
			return cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, c.name, "nodes appeared after the compensation", nil)
		}
		verifying = false
	}
}

// unverified is the failure of a verification that could not be done: the redacted reason stays in the log.
func unverified(name cluster.Name, err error) error {
	return cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, name, "could not verify the compensation: "+cluster.LogText(err), err)
}
