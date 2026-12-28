package kind

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/anthnel/devdesk/internal/cluster"
)

// The native configuration of a creation is handed to the tool on its standard input
// (`--config -`, probe of OC-58 section 7): nothing is written to a file. It is built from typed
// structures and serialised by yaml.v3, never by concatenation or a text template, so a value of
// the request is a scalar and cannot become a key, a node or a second document.

// configAPIVersion is the schema of the configuration the tool reads (documentation of the tool).
const configAPIVersion = "kind.x-k8s.io/v1alpha4"

type nativeCluster struct {
	Kind       string           `yaml:"kind"`
	APIVersion string           `yaml:"apiVersion"`
	Networking nativeNetworking `yaml:"networking"`
	Nodes      []nativeNode     `yaml:"nodes"`
}

type nativeNetworking struct {
	APIServerAddress string `yaml:"apiServerAddress"`
}

type nativeNode struct {
	Role              string        `yaml:"role"`
	Image             string        `yaml:"image,omitempty"`
	ExtraPortMappings []nativePort  `yaml:"extraPortMappings,omitempty"`
	ExtraMounts       []nativeMount `yaml:"extraMounts,omitempty"`
}

type nativePort struct {
	ContainerPort uint16 `yaml:"containerPort"`
	HostPort      uint16 `yaml:"hostPort"`
	ListenAddress string `yaml:"listenAddress"`
	Protocol      string `yaml:"protocol"`
}

type nativeMount struct {
	HostPath      string `yaml:"hostPath"`
	ContainerPath string `yaml:"containerPath"`
	ReadOnly      bool   `yaml:"readOnly,omitempty"`
}

// nativeConfig is the configuration of req. The nodes are those of the profile in order (a
// profile with none is one control plane with the image of the tool). The published ports (those
// of the profile, then those of the routing) and
// the mounts go on the first control plane only: a host port can be published once. Each registry is
// mounted read-only on every node, after those; a mount of the profile on the same node path is
// refused (OC-90). The API
// port is never written (it is random, measurement section 4). Addresses are written in their
// canonical form (an IPv4 address held in an IPv6 one is the IPv4 address). A profile that lists
// nodes and no control plane cannot come out of Profile.Validate (the missing control plane is
// refused there): it is refused here too, as a second wall, and nothing is generated for it.
func nativeConfig(req cluster.Request) ([]byte, error) {
	api := req.Profile.APIAddress
	if !api.IsValid() {
		api = cluster.DefaultAPIAddress
	}
	doc := nativeCluster{
		Kind:       "Cluster",
		APIVersion: configAPIVersion,
		Networking: nativeNetworking{APIServerAddress: api.Unmap().String()},
	}
	for _, n := range req.Profile.Nodes {
		doc.Nodes = append(doc.Nodes, nativeNode{Role: string(n.Role), Image: n.Image})
	}
	if len(doc.Nodes) == 0 {
		doc.Nodes = []nativeNode{{Role: string(cluster.RoleControlPlane)}}
	}
	first := slices.IndexFunc(doc.Nodes, func(n nativeNode) bool { return n.Role == string(cluster.RoleControlPlane) })
	if first < 0 {
		return nil, &cluster.ProfileError{Field: "nodes", Reason: cluster.ReasonProfileNoControlPlane}
	}
	// The ports of the routing come after those of the profile; none without one (DEVDESK-1076).
	for _, p := range slices.Concat(req.Profile.Ports, cluster.RoutingPorts(req.Routing)) {
		// A declaration that went missing falls back on the loopback, never on "invalid IP" or on the
		// tool's own default: listening on the loopback is a security property.
		listen := "127.0.0.1"
		if def := capabilities.DefaultListenAddress; def.IsValid() {
			listen = def.Unmap().String()
		}
		if p.ListenAddress.IsValid() {
			listen = p.ListenAddress.Unmap().String()
		}
		protocol := strings.ToUpper(p.Protocol)
		if protocol == "" {
			protocol = "TCP"
		}
		doc.Nodes[first].ExtraPortMappings = append(doc.Nodes[first].ExtraPortMappings,
			nativePort{ContainerPort: p.NodePort, HostPort: p.HostPort, ListenAddress: listen, Protocol: protocol})
	}
	for _, m := range req.Profile.Mounts {
		doc.Nodes[first].ExtraMounts = append(doc.Nodes[first].ExtraMounts,
			nativeMount{HostPath: m.HostPath, ContainerPath: m.NodePath, ReadOnly: m.ReadOnly})
	}
	for i, r := range req.Profile.Registries {
		nodePath := registryNodePath(r.Host)
		if slices.ContainsFunc(req.Profile.Mounts, func(m cluster.Mount) bool { return path.Clean(m.NodePath) == nodePath }) {
			return nil, &cluster.ProfileError{Field: "registries[" + strconv.Itoa(i) + "].host", Reason: cluster.ReasonRegistryNodePathTaken}
		}
		for n := range doc.Nodes {
			doc.Nodes[n].ExtraMounts = append(doc.Nodes[n].ExtraMounts,
				nativeMount{HostPath: r.ConfigDir, ContainerPath: nodePath, ReadOnly: true})
		}
	}
	return yaml.Marshal(doc)
}
