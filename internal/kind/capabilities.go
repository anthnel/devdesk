package kind

import (
	"net/netip"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/clusterrouting"
	"github.com/anthnel/devdesk/internal/engine"
)

// capabilities is what this backend does and nothing more: it detects, lists, creates, deletes,
// stops and starts, and each story that delivers an operation adds it here, so that a view greys what is
// not offered.
// TestedVersions are KIND_N_VERSION and KIND_N1_VERSION of tools/engine-vms/versions.env
// (a test holds them equal). The default node image is the tool's: that it pins it by digest
// is not measured, so it is not claimed (a Warn too many, never one too few).
// kubernetesImages holds KIND_N_NODE to KIND_N_NODE_4 and the KIND_N1 ones of the same file, byte
// for byte, which a test compares: a bump of the tool edits both together (OC-60b, OC-97).
var capabilities = cluster.Capabilities{
	Platforms:          []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2, cluster.PlatformWindows},
	PlatformEngines:    platformEngines,
	Operations:         []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete, cluster.OpStop, cluster.OpStart},
	TestedVersions:     []string{"0.33.0", "0.32.0"},
	DefaultImage:       "docker.io/kindest/node",
	DefaultImagePinned: false,
	NodeImages:         nodeImages,
	KubernetesImages:   kubernetesImages,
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
	// The restart is measured on one control plane and three workers, on Docker rootful and rootless Podman,
	// the nodes taking another address when they start
	// (docs/measurements/2026-12-26-cluster-power-workers.md, OC-95). A larger cluster is neither stopped nor
	// started.
	PowerMaxNodes: 4,
	// Stop and start are for one control plane and its workers, judged on the roles and not only on the count:
	// several control planes come with a load balancer and depend on each other's address (OC-95).
	PowerMaxControlPlanes: 1,
	PowerRoles:            []cluster.Role{cluster.RoleControlPlane, cluster.RoleWorker},
	// What a creation can install to route traffic in (DEVDESK-1076): the manifests are embedded in
	// internal/clusterrouting. The added time is the one measured (docs/measurements/2026-12-28-cluster-gateway-api.md).
	Routings: []cluster.RoutingSpec{
		routingSpec(cluster.RoutingGatewayAPI, clusterrouting.GatewayAPIVersion+" ("+clusterrouting.GatewayAPIChannel+")"),
		routingSpec(cluster.RoutingIngress, "IngressClass "+clusterrouting.IngressClassName+" (default)"),
	},
}

// routingSpec is a routing mode and the API it serves: the controller is the same one in every mode.
func routingSpec(mode cluster.RoutingMode, api string) cluster.RoutingSpec {
	return cluster.RoutingSpec{
		Mode:       mode,
		API:        api,
		Controller: clusterrouting.ControllerName + " " + clusterrouting.ControllerVersion,
		Images:     []string{clusterrouting.ControllerImage},
		AddedTime:  "about 10 s to 1 min more, image pull included (measured on a test VM)",
	}
}

// platformEngines limits the engines of a platform (OC-87h). Windows runs the backend with Docker only: the
// engine there is Docker Desktop in Linux containers mode, and Podman is not supported on Windows in this
// version (a decision, not a measurement). Backend.Capabilities hands out a copy.
var platformEngines = map[cluster.Platform][]string{
	cluster.PlatformWindows: {engine.Docker},
}

// rootlessControllers is in the order a sentence names the missing ones: CPU, memory, process count.
var rootlessControllers = []string{"cpu", "memory", "pids"}

// kubernetesImages maps a tested version of the tool to the node images published for it, newest
// first, each pinned by digest (OC-97). Backend.Capabilities hands out a deep copy.
var kubernetesImages = map[string][]cluster.KubernetesImage{
	"0.33.0": {
		{Version: "1.37.0", Image: "kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5"},
		{Version: "1.36.4", Image: "kindest/node:v1.36.4@sha256:099e049362a1526b2db71494e1947aae99bd16290d7c895f2b7ea312e3cbfaed"},
		{Version: "1.35.8", Image: "kindest/node:v1.35.8@sha256:07b2536e30b803ed61d1677a79df6115f798ce64c80f9e22f6ed45afd09323c0"},
		{Version: "1.34.11", Image: "kindest/node:v1.34.11@sha256:44e222ee2132dab25ff87301682f89eb82c7880ea3a1bf543bfe9708fd08d67d"},
	},
	"0.32.0": {
		{Version: "1.36.1", Image: "kindest/node:v1.36.1@sha256:3489c7674813ba5d8b1a9977baea8a6e553784dab7b84759d1014dbd78f7ebd5"},
		{Version: "1.35.5", Image: "kindest/node:v1.35.5@sha256:ce977ae6d65918d0b58a5f8b5e940429c2ce42fa3a5619ec2bbc60b949c0ac95"},
		{Version: "1.34.8", Image: "kindest/node:v1.34.8@sha256:02722c2dedddcfc00febf5d27fbeb9b7b2c14294c82109ff4a85d89ac9ba3256"},
		{Version: "1.33.12", Image: "kindest/node:v1.33.12@sha256:3f5c8443c620245e4d355cfe09e96a91ead32ceaa569d3f1ca9edf0cb2fe2ff4"},
	},
}

// nodeImages maps a tested version of the tool to the node image that the default profile uses
// (cluster.DefaultProfile): the newest of kubernetesImages. Backend.Capabilities hands out a copy.
var nodeImages = defaultImagesOf(kubernetesImages)

func defaultImagesOf(table map[string][]cluster.KubernetesImage) map[string]string {
	images := make(map[string]string, len(table))
	for version, list := range table {
		images[version] = list[0].Image
	}
	return images
}
