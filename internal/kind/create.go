package kind

import (
	"context"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/cluster"
)

// Create makes a cluster and writes its dedicated kubeconfig. In this order, and nothing else:
//
//  1. checkCreatable: a context that ended is answered first; a routing mode the capabilities do
//     not list is refused (*cluster.RoutingError); the request is validated and its
//     name is judged against the limit of its profile, so the reason of the input comes back as it
//     is and nothing is classified; a registry directory that is missing or is not a directory is
//     refused (checkRegistryDirs); the kubeconfig must be the dedicated path of THIS user's home;
//     the engine is the one in use and the tool is on PATH; the clusters are read (the engine,
//     then `get clusters`) and a name that is listed, by the tool or by the labels of the engine,
//     is ClassNameTaken: the tool is not started and the file is not touched, ~/.kube not even
//     created. The name is read BEFORE the file is judged: a cluster of that name that is alive
//     has a kubeconfig of mode 0600 that can look like a residue, and removing it would lose its
//     credentials;
//  2. the native configuration is built (nativeConfig), before anything on disk changes, so a
//     refused profile removes nothing;
//  3. ~/.kube is prepared (created 0700, its parents judged) and the dedicated file judged:
//     absent, nothing; the residue the tool keeps after a deletion (at most residueMaxBytes),
//     removed so the tool writes a new file; larger, a kubeconfig that may hold credentials, never
//     removed (ClassKubeconfigLeft); anything else ClassKubeconfigUnsafe;
//  4. the tool is started with the configuration on its standard input, the name, the dedicated
//     path and the wait on the command line;
//  5. an exit code other than 0 is classified (classifyCreate) and nothing is touched afterwards;
//  6. an exit 0 makes the file private through its descriptor (secureCreated). A wait that expired
//     (the warning line, or a `✗ Waiting` step line) is ClassTimeout AFTER that, and the cluster is
//     left: the caller refreshes the list and the user deletes it from there. The failure to
//     secure the file wins over the timeout;
//  7. with a routing, and only after a file made private and a wait that did not expire, it is
//     installed inside the node (installRouting). A failure there is ClassRoutingFailed and the
//     cluster is left; a cancellation there is a *cluster.InterruptedError, as for the tool.
//
// A creation that ends with its context is never compensated here, the backend only says what
// the context cut. A cancellation that came after the tool was launched is a
// *cluster.InterruptedError (it is also context.Canceled): the tool was killed by the context, or
// ended 0 as the context ended, and the nodes it started may exist; the caller decides what to do.
// A tool that exited by itself with a failure is classified as such even when the context ended just
// after: that failure is its own (a name taken by someone else included), never an interruption.
// A cancellation that came before the tool was launched is the bare context.Canceled and made
// nothing. A deadline is a ClassTimeout wrapping DeadlineExceeded. progress is never called: stderr
// is read at the end, the streamed reading is OC-76a.
func (b *Backend) Create(ctx context.Context, req cluster.Request, _ func(cluster.Step)) error {
	const op = cluster.OpCreate
	name := req.Name
	if err := b.checkCreatable(ctx, req); err != nil {
		return err
	}
	config, err := nativeConfig(req)
	if err != nil {
		var refused *cluster.ProfileError
		if errors.As(err, &refused) {
			return err
		}
		return cluster.NewError(cluster.ClassUnknown, op, name, "the configuration of the cluster could not be built", err)
	}
	defer releaseKubeDir(req.Kubeconfig) // the hold prepareKubeDir keeps on ~/.kube where it keeps one
	if err := clearDedicated(req.Kubeconfig, name); err != nil {
		return err
	}
	out, err := b.start(ctx, invocation{Op: op, Args: createArgv(name, req.Kubeconfig, waitArg(req.Wait)), Stdin: config}, name)
	if err != nil {
		if errors.Is(err, context.Canceled) && out.Started {
			return cluster.NewInterrupted(op, name)
		}
		return err
	}
	asked := req // a host port the routing asks for can be the one already taken
	asked.Profile.Ports = slices.Concat(req.Profile.Ports, cluster.RoutingPorts(req.Routing))
	failure, failed := classifyCreate(asked, capabilities.DefaultImage, out)
	if failed && out.ExitCode != 0 {
		classified := cluster.NewError(failure.Class, op, name, failure.Cause, nil)
		classified.NodesMayRemain = failure.NodesMayRemain
		return classified
	}
	secured := withOperation(secureCreated(req.Kubeconfig), op, name)
	routed := req.Routing.Mode != cluster.RoutingNone
	if routed && (secured != nil || failed) {
		log.Printf("INFO [kind] create %s: %s install skipped, the creation did not end well", name, req.Routing.Mode.Label())
	}
	if secured != nil && failed {
		secured = withTimeout(secured, op, name)
	}
	var unsecured *cluster.Error
	if routed && errors.As(secured, &unsecured) {
		unsecured.RoutingSkipped = true
	}
	switch {
	case secured != nil:
		return secured
	case failed:
		classified := cluster.NewError(failure.Class, op, name, failure.Cause, nil)
		// The tool exited 0: its wait expired and the cluster stands, only not ready.
		classified.ClusterLeft = failure.Class == cluster.ClassTimeout
		return classified
	case routed:
		return installRouting(ctx, name, req.Routing)
	}
	return nil
}

// checkCreatable is what a creation settles before it changes anything on the machine (step 1 of
// Create): the input, the engine, the tool, and a name that is free. Nothing is written, and the
// tool is started only for `get clusters`.
func (b *Backend) checkCreatable(ctx context.Context, req cluster.Request) error {
	const op = cluster.OpCreate
	name := req.Name
	if err := endedError(ctx, op, name); err != nil {
		return err
	}
	if mode := req.Routing.Mode; mode != cluster.RoutingNone {
		if _, offered := capabilities.RoutingSpecFor(mode); !offered {
			return &cluster.RoutingError{Field: "routing", Reason: cluster.RoutingNotOfferedReason(mode)}
		}
	}
	if err := req.Validate(); err != nil {
		return err
	}
	if err := cluster.CheckNameLimit(b, name, req.Profile); err != nil {
		return err
	}
	if err := checkRegistryDirs(req.Profile); err != nil {
		return err
	}
	if !privateCreationDelivered() {
		// Fail closed before anything is started or written: the file the tool would write cannot be
		// made private on this platform yet, so a creation would leave a real cluster behind an error.
		return cluster.NewError(cluster.ClassUnknown, op, name, "creating a cluster is not delivered on this platform: the created kubeconfig cannot be made private yet", nil)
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
	return nil
}

// checkRegistryDirs refuses a registry directory the engine would not mount as written: rootful
// Docker creates a missing one on the host, owned by root, and rootless Podman fails late (OC-90).
// A link, or a path that cannot be judged, goes on: the form warns.
func checkRegistryDirs(p cluster.Profile) error {
	for i, r := range p.Registries {
		if reason := cluster.RegistryDirRefusal(cluster.ReadRegistryDir(r.ConfigDir)); reason != "" {
			return &cluster.ProfileError{Field: "registries[" + strconv.Itoa(i) + "].config_dir", Reason: reason}
		}
	}
	return nil
}

// clearDedicated prepares ~/.kube and judges the dedicated file for a creation (steps 9 and 10
// of Create): the residue of an earlier deletion is removed, a file that may hold credentials
// means the name is held (ClassKubeconfigLeft: a cluster of that name lives on the other engine, or was deleted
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
		return cluster.NewError(cluster.ClassKubeconfigLeft, cluster.OpCreate, name,
			"a dedicated kubeconfig with credentials exists while no cluster of this name is listed", nil)
	}
	return nil
}

// withTimeout is the failure to secure the kubeconfig of a cluster whose wait also expired: the
// class and the sentence of the file failure (the one the user must act on), the log says both. The
// note comes first, so a cut of the cause never loses it; a failure with no cause adds no separator.
func withTimeout(secured error, op cluster.Operation, name cluster.Name) error {
	var classified *cluster.Error
	if !errors.As(secured, &classified) {
		return secured
	}
	note := "the wait for the cluster timed out"
	if cause := strings.TrimSpace(classified.Cause()); cause != "" {
		note += "; " + cause
	}
	return cluster.NewError(classified.Class, op, name, note, errors.Unwrap(classified))
}
