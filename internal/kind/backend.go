package kind

import (
	"context"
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

// Delete validates its arguments and refuses them, like Create. Only the dedicated kubeconfig
// of the cluster is accepted, the zero name never.
func (b *Backend) Delete(ctx context.Context, name cluster.Name, kubeconfig string) error {
	if err := endedError(ctx, cluster.OpDelete, name); err != nil {
		return err
	}
	if err := cluster.CheckKubeconfig(name, kubeconfig); err != nil {
		return err
	}
	return notOffered(cluster.OpDelete, name)
}

// notOffered is the refusal of an operation this backend does not declare.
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
