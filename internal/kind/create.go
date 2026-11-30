package kind

import (
	"context"
	"errors"
	"strings"

	"github.com/anthnel/devdesk/internal/cluster"
)

// Create makes a cluster and writes its dedicated kubeconfig. In this order, and nothing else:
//
//  1. a context that ended is answered first;
//  2. the request is validated and 3. its name is judged against the limit of its profile, so
//     the reason of the input comes back as it is and nothing is classified;
//  4. the kubeconfig must be the dedicated path of THIS user's home;
//  5. the engine is the one in use and 6. the tool is on PATH;
//  7. the clusters are read (the engine, then `get clusters`) and 8. a name that is listed, by
//     the tool or by the labels of the engine, is ClassNameTaken: the tool is not started and
//     the file is not touched, ~/.kube not even created. The name is read BEFORE the file is
//     judged: a cluster of that name that is alive has a kubeconfig of mode 0600 that can look
//     like a residue, and removing it would lose its credentials;
//  9. ~/.kube is prepared (created 0700, its parents judged) and 10. the dedicated file judged:
//     absent, nothing; the residue the tool keeps after a deletion (at most residueMaxBytes), removed
//     so the tool writes a new file; larger, a kubeconfig that may hold credentials, never removed
//     (ClassNameTaken); anything else ClassKubeconfigUnsafe;
//  11. the native configuration is built and 12. handed to the tool on its standard input, with
//     the name, the dedicated path and the wait on the command line;
//  13. an exit code other than 0 is classified (classifyCreate) and nothing is touched afterwards;
//  14. an exit 0, with or without the warning of an expired wait, makes the file private through
//     its descriptor (secureCreated). A wait that expired is ClassTimeout AFTER that, and the
//     cluster is left: the caller refreshes the list and the user deletes it from there. The
//     failure to secure the file wins over the timeout.
//
// A creation that ends with its context is never compensated: the caller gets the bare
// context.Canceled or a ClassTimeout wrapping DeadlineExceeded, the tool is killed by the
// context, and the nodes it started are the caller's to see in the list. progress is never
// called: stderr is read at the end, the streamed reading is OC-76a.
func (b *Backend) Create(ctx context.Context, req cluster.Request, _ func(cluster.Step)) error {
	const op = cluster.OpCreate
	name := req.Name
	if err := endedError(ctx, op, name); err != nil {
		return err
	}
	if err := req.Validate(); err != nil {
		return err
	}
	if err := cluster.CheckNameLimit(b, name, req.Profile); err != nil {
		return err
	}
	if err := checkDedicatedPath(name, req.Kubeconfig); err != nil {
		return err
	}
	if err := b.preflight(op, name); err != nil {
		return err
	}
	if _, err := findTool(op); err != nil {
		return withOperation(err, op, name)
	}
	clusters, err := b.readClusters(ctx, op)
	if err != nil {
		return withOperation(err, op, name)
	}
	for _, c := range clusters {
		if c.Name == name.String() {
			return cluster.NewError(cluster.ClassNameTaken, op, name, "a cluster of this name is listed", nil)
		}
	}
	config, err := nativeConfig(req)
	if err != nil {
		var refused *cluster.ProfileError
		if errors.As(err, &refused) {
			return err
		}
		return cluster.NewError(cluster.ClassUnknown, op, name, "the configuration of the cluster could not be built", err)
	}
	if err := clearDedicated(req.Kubeconfig, name); err != nil {
		return err
	}
	out, err := b.start(ctx, invocation{Op: op, Args: createArgv(name, req.Kubeconfig, waitArg(req.Wait)), Stdin: config}, name)
	if err != nil {
		return err
	}
	failure, failed := classifyCreate(req, capabilities.DefaultImage, out)
	if failed && out.ExitCode != 0 {
		classified := cluster.NewError(failure.Class, op, name, failure.Cause, nil)
		classified.NodesMayRemain = failure.NodesMayRemain
		return classified
	}
	secured := withOperation(secureCreated(req.Kubeconfig), op, name)
	switch {
	case secured != nil && failed:
		return withTimeout(secured, op, name)
	case secured != nil:
		return secured
	case failed:
		return cluster.NewError(failure.Class, op, name, failure.Cause, nil)
	}
	return nil
}

// clearDedicated prepares ~/.kube and judges the dedicated file for a creation (steps 9 and 10
// of Create): the residue of an earlier deletion is removed, a file that may hold credentials
// means the name is taken (a cluster of that name lives on the other engine, or was deleted
// outside DevDesk), and the file is never read.
func clearDedicated(kubeconfig string, name cluster.Name) error {
	state, err := prepareDedicated(kubeconfig, cluster.OpCreate, name)
	if err != nil {
		return err
	}
	switch state {
	case fileResidue:
		return withOperation(removeDedicated(kubeconfig), cluster.OpCreate, name)
	case fileCredentials:
		return cluster.NewError(cluster.ClassNameTaken, cluster.OpCreate, name,
			"a dedicated kubeconfig with credentials exists while no cluster of this name is listed", nil)
	}
	return nil
}

// withTimeout is the failure to secure the kubeconfig of a cluster whose wait also expired: the
// class and the sentence of the file failure (the one the user must act on), the log says both.
func withTimeout(secured error, op cluster.Operation, name cluster.Name) error {
	var classified *cluster.Error
	if !errors.As(secured, &classified) {
		return secured
	}
	cause := strings.TrimPrefix(strings.TrimPrefix(classified.LogText(), classified.Error()), ": ")
	return cluster.NewError(classified.Class, op, name, "the wait for the cluster timed out; "+cause, errors.Unwrap(classified))
}
