package cluster

import (
	"net/netip"
	"slices"
	"time"
)

// State is derived, never stored.
type State string

const (
	StateRunning State = "running"
	StateStopped State = "stopped"
	StatePartial State = "partial"
)

// DeriveState is the only computation of a cluster's state.
func DeriveState(nodes []Node) State {
	running := 0
	for _, n := range nodes {
		if n.Running {
			running++
		}
	}
	switch {
	case len(nodes) > 0 && running == len(nodes):
		return StateRunning
	case len(nodes) > 0 && running == 0:
		return StateStopped
	}
	return StatePartial
}

// Role is the role of a node.
type Role string

const (
	RoleControlPlane Role = "control-plane"
	RoleWorker       Role = "worker"
	RoleLoadBalancer Role = "load-balancer"
	RoleOther        Role = ""
)

// HostPort is a port a node publishes on this machine.
type HostPort struct {
	Address  netip.Addr
	Port     uint16
	Protocol string
}

// Node is one container of a cluster, as the engine reports it.
type Node struct {
	// Name is the name of the container as the engine printed it: untrusted text, never DevDesk's
	// own. A view draws it through components.Printable (control and bidirectional characters, length).
	Name        string
	ContainerID string
	Role        Role
	Running     bool
	// Paused is true when the engine holds the node paused (State.Status "paused"). A paused node is not
	// Running. Declared for the stop and start of a cluster (OC-70): the engines refuse to start a
	// paused container (Docker) or to stop one (Podman), so a view greys the action and says why.
	Paused    bool
	HostPorts []HostPort
}

// Cluster is what a backend lists.
type Cluster struct {
	// Name is the name as the tool or the engine reported it: untrusted text, never DevDesk's own
	// (Ref is the validated one, when there is one). A view draws it through components.Printable
	// (control and bidirectional characters, length).
	Name  string
	Ref   Name
	Nodes []Node
}

// State is DeriveState of the nodes.
func (c Cluster) State() State { return DeriveState(c.Nodes) }

// RunningNodes counts the nodes that run and all the nodes.
func (c Cluster) RunningNodes() (running, total int) {
	for _, n := range c.Nodes {
		if n.Running {
			running++
		}
	}
	return running, len(c.Nodes)
}

// NodeSpec is the neutral description of a node of a profile.
type NodeSpec struct {
	Role  Role
	Image string
}

// PortMapping is a published port of a profile.
type PortMapping struct {
	HostPort      uint16
	NodePort      uint16
	ListenAddress netip.Addr
	Protocol      string
}

// Mount is a host directory mounted in a node.
type Mount struct {
	HostPath string
	NodePath string
	ReadOnly bool
}

// Profile is the neutral description of a cluster to create.
type Profile struct {
	Name       string
	Nodes      []NodeSpec
	Ports      []PortMapping
	Mounts     []Mount
	Registries []Registry
	APIAddress netip.Addr
}

// Clone returns a copy that shares no slice with p: what a Cmd or a recorder keeps while the
// model it came from goes on (Rule 110). The element types hold values only.
func (p Profile) Clone() Profile {
	p.Nodes = slices.Clone(p.Nodes)
	p.Ports = slices.Clone(p.Ports)
	p.Mounts = slices.Clone(p.Mounts)
	p.Registries = slices.Clone(p.Registries)
	return p
}

// DefaultAPIAddress is where the API server listens unless a profile says otherwise.
var DefaultAPIAddress = netip.MustParseAddr("127.0.0.1")

// DefaultWait is the readiness wait handed to the tool.
const DefaultWait = 5 * time.Minute

// Request is one creation.
type Request struct {
	Name       Name
	Profile    Profile
	Kubeconfig string
	Wait       time.Duration
	Routing    Routing // the zero value installs nothing
}

// Validate is checked by every backend before it starts anything.
func (r Request) Validate() error {
	if _, err := ParseNewName(r.Name.String()); err != nil {
		return err
	}
	if err := CheckKubeconfig(r.Name, r.Kubeconfig); err != nil {
		return err
	}
	if err := r.Profile.ValidateContent(); err != nil {
		return err
	}
	return validateRouting(r.Routing, r.Profile)
}

// Tool is the binary a backend drives. Both fields are data.
type Tool struct {
	Path    string
	Version string
}

// Tested reports whether the version is one of the tested ones.
func (t Tool) Tested(c Capabilities) bool {
	return t.Version != "" && slices.Contains(c.TestedVersions, t.Version)
}
