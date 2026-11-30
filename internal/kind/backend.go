package kind

import (
	"context"
	"maps"
	"slices"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// Backend is the cluster backend of the tool found on PATH. It holds the engine it was
// opened for and nothing else: every call reads the machine itself, from a Cmd.
type Backend struct{ env cluster.Env }

var _ cluster.Backend = (*Backend)(nil)

// Open is the cluster.Opener the binary links (main.go calls cluster.Provide with it). It does
// no I/O, because it is called from Update: it judges the two strings of cluster.Env and
// nothing else. The engine must be docker or podman (cluster.ErrInvalidEngine), and a
// configured engine the tool cannot be told about is refused with a reason
// (cluster.ErrEngineNotSupported). What needs the machine is checked before every call.
func Open(env cluster.Env) (cluster.Backend, error) {
	if env.Engine != engine.Docker && env.Engine != engine.Podman {
		return nil, cluster.ErrInvalidEngine
	}
	if err := checkConfigured(env); err != nil {
		return nil, err
	}
	return &Backend{env: env}, nil
}

// Capabilities declares what the backend does; it is the same whatever the engine.
func (b *Backend) Capabilities() cluster.Capabilities {
	caps := capabilities
	caps.Platforms = slices.Clone(caps.Platforms)
	caps.Operations = slices.Clone(caps.Operations)
	caps.TestedVersions = slices.Clone(caps.TestedVersions)
	caps.NodeImages = maps.Clone(caps.NodeImages)
	return caps
}

// Create validates the request and refuses it: the operation is not offered yet and
// Capabilities does not declare it. Nothing is started and nothing is written.
func (b *Backend) Create(ctx context.Context, req cluster.Request, _ func(cluster.Step)) error {
	if err := endedError(ctx, cluster.OpCreate, req.Name); err != nil {
		return err
	}
	if err := req.Validate(); err != nil {
		return err
	}
	return notOffered(cluster.OpCreate, req.Name)
}

// Delete removes a cluster and its dedicated kubeconfig. In this order: a context that ended is
// answered first; the input is validated (the zero name, a kubeconfig that is not the dedicated
// one of the cluster), and ~/.kube is not even created for input that is refused; the engine is
// checked; ~/.kube is prepared (created 0700, or an existing directory of the user accepted) and
// the dedicated file judged, so the tool is never handed a link or a file that is not private;
// the tool runs; the file it keeps behind is removed. A cluster the tool does not know is a
// success (it exits 0), and so is a second delete. After a failure, a cancel or a deadline the
// file is not touched: the tool may not have run to its end. The path must be the one recomputed
// from the home of the user. An error from the last step (a link that appeared while the tool
// ran) comes AFTER the cluster is deleted: the caller reads the list again, and a second Delete
// refuses upstream while the link is there, until the user removes it.
func (b *Backend) Delete(ctx context.Context, name cluster.Name, kubeconfig string) error {
	if err := endedError(ctx, cluster.OpDelete, name); err != nil {
		return err
	}
	if err := cluster.CheckKubeconfig(name, kubeconfig); err != nil {
		return err
	}
	if err := checkDedicatedPath(name, kubeconfig); err != nil {
		return err
	}
	if err := b.preflight(cluster.OpDelete, name); err != nil {
		return err
	}
	if err := prepareDedicated(kubeconfig, name); err != nil {
		return err
	}
	if _, err := b.run(ctx, invocation{Op: cluster.OpDelete, Args: deleteArgv(name, kubeconfig)}, name); err != nil {
		return err
	}
	return withOperation(removeDedicated(kubeconfig), cluster.OpDelete, name)
}

// prepareDedicated is what Delete does to the machine before it starts the tool: the directory,
// then the judgement of the file. Both refusals are ClassKubeconfigUnsafe, the tool is not
// started, and the file is not touched.
func prepareDedicated(kubeconfig string, name cluster.Name) error {
	if err := prepareKubeDir(kubeconfig); err != nil {
		return withOperation(err, cluster.OpDelete, name)
	}
	state, err := inspectDedicated(kubeconfig)
	if err != nil {
		return withOperation(err, cluster.OpDelete, name)
	}
	if state == fileUnsafe {
		return cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpDelete, name, "the dedicated kubeconfig is not a private regular file of the user", nil)
	}
	return nil
}

// notOffered is the refusal of an operation this backend does not declare (Create, until 59b3).
func notOffered(op cluster.Operation, name cluster.Name) error {
	return cluster.NewError(cluster.ClassUnknown, op, name, "not supported yet", nil)
}

// NodeLabelKeys are the labels that tell a container is a node of a cluster, and which one.
func (b *Backend) NodeLabelKeys() []string { return []string{labelCluster, labelRole} }

// OwnsContainer reports the cluster a container belongs to, from its labels.
func (b *Backend) OwnsContainer(labels map[string]string) (string, bool) {
	name := labels[labelCluster]
	return name, name != ""
}
