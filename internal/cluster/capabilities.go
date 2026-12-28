package cluster

import (
	"net/netip"
	"slices"

	"github.com/anthnel/devdesk/internal/wslenv"
)

// Platform is a platform a backend may run on.
type Platform string

const (
	PlatformLinux   Platform = "linux"
	PlatformWSL2    Platform = "wsl2"
	PlatformWSL1    Platform = "wsl1"
	PlatformDarwin  Platform = "darwin"
	PlatformWindows Platform = "windows"
	PlatformOther   Platform = "other"
)

// CurrentPlatform maps runtime.GOOS and the WSL generation.
func CurrentPlatform(goos string, wsl wslenv.Kind) Platform {
	switch goos {
	case "linux":
		switch wsl {
		case wslenv.KindWSL2:
			return PlatformWSL2
		case wslenv.KindWSL1:
			return PlatformWSL1
		}
		return PlatformLinux
	case "darwin":
		return PlatformDarwin
	case "windows":
		return PlatformWindows
	}
	return PlatformOther
}

// Operation is something a backend does.
type Operation string

const (
	OpDetect Operation = "detect"
	OpList   Operation = "list"
	OpCreate Operation = "create"
	OpDelete Operation = "delete"
	OpStop   Operation = "stop"
	OpStart  Operation = "start"
)

// Capabilities says what a backend supports.
type Capabilities struct {
	Platforms []Platform
	// PlatformEngines limits the engines a platform may use: a platform that has an entry runs the
	// backend with those engines only (the names of internal/engine, "docker", "podman"), and a platform
	// with none runs every engine. It is the backend's declaration: internal/cluster judges a machine
	// against it without deciding which engine belongs where (OC-87h).
	PlatformEngines map[Platform][]string
	Operations      []Operation
	TestedVersions  []string
	// DefaultImage is the repository of the node image the tool uses when a profile gives none,
	// without tag or digest ("docker.io/acme/node"): data, read by the profile Warn (OC-60a).
	DefaultImage string
	// DefaultImagePinned is true when the tool pins that default image by digest itself.
	DefaultImagePinned bool
	// NodeImages is the node image of each tested version of the tool (key: a Tool.Version), as a
	// full reference pinned by digest ("repo:tag@sha256:<64 hex>"): data the default profile uses
	// (OC-60b). A version that has no entry gets no image.
	NodeImages map[string]string
	// KubernetesImages are the Kubernetes versions offered for each tested version of the tool (key: a
	// Tool.Version), newest first; the first image is NodeImages[key] (OC-97).
	KubernetesImages map[string][]KubernetesImage
	// DefaultListenAddress is where the tool publishes a port a profile gives no address for: data,
	// read by the create form to judge such a port on the very address the tool will bind (OC-61b2).
	// The zero value is "not declared": the reader then assumes the loopback.
	DefaultListenAddress netip.Addr
	// RootlessCgroup is the cgroup version the tool needs when the engine runs without root: 2, or 0 for no
	// requirement. RootlessControllers are the controllers it needs there, in the order a sentence names them.
	// Both are the backend's declaration, so internal/cluster judges a machine without naming the tool
	// (OC-61b1).
	RootlessCgroup      int
	RootlessControllers []string
	// PowerMaxNodes is the largest number of nodes a cluster may have for the backend to stop and start it
	// (OC-70): the restart of a cluster is measured on one node only. Zero is no limit; a backend that
	// does not declare OpStop and OpStart ignores it.
	PowerMaxNodes int
	// PowerMaxControlPlanes is the largest number of control-plane nodes stop and start handle; zero is no limit.
	PowerMaxControlPlanes int
	// PowerRoles are the roles stop and start handle; nil is any.
	PowerRoles []Role
	// Routings is what the backend offers, in the order of the field (DEVDESK-1076).
	Routings []RoutingSpec
}

// RunsOn reports whether the backend runs on p.
func (c Capabilities) RunsOn(p Platform) bool { return slices.Contains(c.Platforms, p) }

// EngineAllowedOn reports whether the backend runs with the named engine on p. An engine that is not
// known ("") is never refused: not knowing is not knowing it is a no.
func (c Capabilities) EngineAllowedOn(p Platform, engine string) bool {
	allowed, limited := c.PlatformEngines[p]
	return !limited || engine == "" || slices.Contains(allowed, engine)
}

// Supports reports whether the backend does op.
func (c Capabilities) Supports(op Operation) bool { return slices.Contains(c.Operations, op) }

// CanStopStart reports whether the backend stops and starts a cluster of this shape (PowerRefusalFor).
func (c Capabilities) CanStopStart(s PowerShape) bool { return c.PowerRefusalFor(s) == PowerFits }
