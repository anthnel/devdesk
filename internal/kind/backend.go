package kind

import (
	"context"
	"errors"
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
	caps.PlatformEngines = make(map[cluster.Platform][]string, len(capabilities.PlatformEngines))
	for p, engines := range capabilities.PlatformEngines {
		caps.PlatformEngines[p] = slices.Clone(engines)
	}
	caps.Operations = slices.Clone(caps.Operations)
	caps.TestedVersions = slices.Clone(caps.TestedVersions)
	caps.NodeImages = maps.Clone(caps.NodeImages)
	caps.KubernetesImages = make(map[string][]cluster.KubernetesImage, len(capabilities.KubernetesImages))
	for version, images := range capabilities.KubernetesImages {
		caps.KubernetesImages[version] = slices.Clone(images)
	}
	caps.RootlessControllers = slices.Clone(caps.RootlessControllers)
	caps.PowerRoles = slices.Clone(caps.PowerRoles)
	caps.Routings = slices.Clone(caps.Routings)
	for i := range caps.Routings {
		caps.Routings[i].Images = slices.Clone(caps.Routings[i].Images)
	}
	return caps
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
	defer releaseKubeDir(kubeconfig) // the hold prepareKubeDir keeps on ~/.kube where it keeps one
	if _, err := prepareDedicated(kubeconfig, cluster.OpDelete, name); err != nil {
		return err
	}
	if _, err := b.run(ctx, invocation{Op: cluster.OpDelete, Args: deleteArgv(name, kubeconfig)}, name); err != nil {
		return err
	}
	return withOperation(removeDedicated(kubeconfig), cluster.OpDelete, name)
}

// prepareDedicated is what Delete and Create do to the machine before they start the tool: the
// directory, then the judgement of the file, which is returned (a residue and a file with
// credentials are for the caller to treat). A file that is not safe to hand to the tool is
// ClassKubeconfigUnsafe, the tool is not started and the file is not touched.
func prepareDedicated(kubeconfig string, op cluster.Operation, name cluster.Name) (fileState, error) {
	if err := prepareKubeDir(kubeconfig); err != nil {
		return fileUnsafe, beforeTheTool(err, op, name)
	}
	state, err := inspectDedicated(kubeconfig)
	if err != nil {
		return fileUnsafe, beforeTheTool(err, op, name)
	}
	if state == fileUnsafe {
		return state, cluster.NewError(cluster.ClassKubeconfigUnsafe, op, name, "the dedicated kubeconfig is not a private regular file of the user", nil)
	}
	return state, nil
}

// beforeTheTool sets the operation on a failure of the file layer that comes BEFORE the tool ran. A
// kubeconfig that another program holds open is told per operation (ClassKubeconfigInUse): the
// sentence of a deletion says the cluster is deleted, which is true only once the tool has run. Before
// that the cluster still exists and nothing was changed, so a deletion keeps the neutral sentence,
// which means giving that failure no operation; a creation, which refuses before the tool starts and
// made nothing, keeps its own. The sentence of a deletion comes only from removeDedicated, after the
// tool.
func beforeTheTool(err error, op cluster.Operation, name cluster.Name) error {
	err = withOperation(err, op, name)
	var classified *cluster.Error
	if op == cluster.OpDelete && errors.As(err, &classified) && classified.Class == cluster.ClassKubeconfigInUse {
		classified.Op = ""
	}
	return err
}

// NodeLabelKeys are the labels that tell a container is a node of a cluster, and which one.
func (b *Backend) NodeLabelKeys() []string { return []string{labelCluster, labelRole} }

// OwnsContainer reports the cluster a container belongs to, from its labels.
func (b *Backend) OwnsContainer(labels map[string]string) (string, bool) {
	name := labels[labelCluster]
	return name, name != ""
}
