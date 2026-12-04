package kind

import (
	"net/netip"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// capabilities is what this backend does and nothing more: it detects, lists, creates, deletes,
// stops and starts, and each story that delivers an operation adds it here, so that a view greys what is
// not offered.
// TestedVersions are KIND_N_VERSION and KIND_N1_VERSION of tools/engine-vms/versions.env
// (a test holds them equal). The default node image is the tool's: that it pins it by digest
// is not measured, so it is not claimed (a Warn too many, never one too few).
// nodeImages holds KIND_N_NODE and KIND_N1_NODE of the same file, byte for byte, which a test
// compares: a bump of the tool edits both together (OC-60b).
var capabilities = cluster.Capabilities{
	Platforms:          []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2, cluster.PlatformWindows},
	PlatformEngines:    platformEngines,
	Operations:         []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete, cluster.OpStop, cluster.OpStart},
	TestedVersions:     []string{"0.33.0", "0.32.0"},
	DefaultImage:       "docker.io/kindest/node",
	DefaultImagePinned: false,
	NodeImages:         nodeImages,
	// Where a published port listens when the profile says nothing. It is always written: without it
	// rootless Podman publishes on 0.0.0.0 (measurement section 4) and the tool documents 0.0.0.0 as its
	// default. The native configuration writes this very value (nativeConfig), the create form reads it
	// (OC-61b2): one source.
	DefaultListenAddress: netip.MustParseAddr("127.0.0.1"),
	// What the tool needs when the engine runs without root (OC-61b1): cgroup v2 and these three controllers
	// delegated to the user. Read in the tool's own source, not yet replayed on the tested versions: a
	// declaration that internal/cluster judges a machine against. Backend.Capabilities hands out a copy of
	// the list.
	RootlessCgroup:      2,
	RootlessControllers: rootlessControllers,
	// The restart of a cluster is measured on a cluster of ONE node (OC-58 section 2): the nodes take an
	// address again when they start, and a control plane with peers depends on theirs. A cluster of more
	// nodes is neither stopped nor started until it is measured (OC-70).
	PowerMaxNodes: 1,
}

// platformEngines limits the engines of a platform (OC-87h). Windows runs the backend with Docker only: the
// engine there is Docker Desktop in Linux containers mode, and Podman is not supported on Windows in this
// version (a decision, not a measurement). Backend.Capabilities hands out a copy.
var platformEngines = map[cluster.Platform][]string{
	cluster.PlatformWindows: {engine.Docker},
}

// rootlessControllers is in the order a sentence names the missing ones: CPU, memory, process count.
var rootlessControllers = []string{"cpu", "memory", "pids"}

// nodeImages maps a tested version of the tool to the node image pinned by digest that the
// default profile uses (cluster.DefaultProfile). Backend.Capabilities hands out a copy.
var nodeImages = map[string]string{
	"0.33.0": "kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5",
	"0.32.0": "kindest/node:v1.36.1@sha256:3489c7674813ba5d8b1a9977baea8a6e553784dab7b84759d1014dbd78f7ebd5",
}
