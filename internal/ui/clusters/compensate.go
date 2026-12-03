package clusters

import (
	"github.com/anthnel/devdesk/internal/cluster"
)

// compensateCreation removes what a creation the user cancelled had made (OC-64): ONE Backend.Delete of
// the cluster, on the dedicated kubeconfig the creation was given, in the deletion's own context
// (deleteContext), so a second cancel from `:jobs` cannot cut it. It is the one call of Backend.Delete
// outside the deletion chain, and the only one with no confirmation behind it: the user's `K` on the
// creation is the request, and what is removed is what that creation made (guard G12a).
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
	defer func() {
		if recovered := recover(); recovered != nil {
			err = panicFailure(cluster.OpDelete, c.name, recovered)
		}
	}()
	ctx, cancel := deleteContext()
	defer cancel()
	return c.backend.Delete(ctx, c.name, kubeconfig)
}
