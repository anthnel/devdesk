package config

import (
	"errors"
	"math"
	"net/netip"
	"strconv"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-60a (DEVDESK-875): the `kubernetes:` section of a context. STUB for the red tests of
// kubernetes_test.go: the types and the yaml tags are the contract, the methods answer
// "nothing". No sentence of this file names the cluster tool (guard G10 reads it).

// KubernetesConfig is the `kubernetes:` section: which backend runs the clusters and the
// profiles `N` proposes. No default, no migration: an absent section is not written.
type KubernetesConfig struct {
	// Backend is kubernetes.backend; "" means cluster.DefaultBackend (EffectiveBackend), and
	// the empty value is never rewritten as the default.
	Backend  string           `yaml:"backend,omitempty"`
	Profiles []ClusterProfile `yaml:"profiles,omitempty"`
}

// ClusterProfile is one profile as written: neutral fields only (nodes, ports, mounts,
// API address). Text fields stay strings so that a value that does not parse is reported with
// its field instead of failing the whole load.
type ClusterProfile struct {
	Name       string         `yaml:"name"`
	Nodes      []ProfileNode  `yaml:"nodes,omitempty"`
	Ports      []ProfilePort  `yaml:"ports,omitempty"`
	Mounts     []ProfileMount `yaml:"mounts,omitempty"`
	APIAddress string         `yaml:"api_address,omitempty"`
}

// ProfileNode is a node of a profile: its role and, optionally, its image reference.
type ProfileNode struct {
	Role  string `yaml:"role"`
	Image string `yaml:"image,omitempty"`
}

// ProfilePort is a published port. ListenAddress "" means the backend's loopback default;
// Protocol "" means TCP.
type ProfilePort struct {
	HostPort      int    `yaml:"host_port"`
	NodePort      int    `yaml:"node_port"`
	ListenAddress string `yaml:"listen_address,omitempty"`
	Protocol      string `yaml:"protocol,omitempty"`
}

// ProfileMount is a host directory mounted in a node.
type ProfileMount struct {
	HostPath string `yaml:"host_path"`
	NodePath string `yaml:"node_path"`
	ReadOnly bool   `yaml:"read_only,omitempty"`
}

// EffectiveBackend is the backend in use: the written value, or cluster.DefaultBackend.
func (k KubernetesConfig) EffectiveBackend() string { return cluster.ResolveBackend(k.Backend) }

// Validate checks the whole section and reports every problem at once (errors.Join), each one
// naming its field: kubernetes.backend through cluster.ValidateBackend, then each profile
// (kubernetes.profiles[i].<field>): the name rule, a name used twice, and the neutral rules of
// cluster.Profile.ValidateAt. Loading never calls it: a section that does not validate leaves
// the context loadable, and the cluster view greys N with the reason.
func (k KubernetesConfig) Validate() error {
	var errs []error
	if err := cluster.ValidateBackend(k.Backend); err != nil {
		errs = append(errs, err)
	}
	_, profileErrs := k.profiles()
	return errors.Join(append(errs, profileErrs...)...)
}

// Neutral converts the profiles to cluster.Profile, in file order. A profile that does not
// convert or does not validate is left out and reported in the returned error (errors.Join),
// so N can still propose the others and say why one is missing.
func (k KubernetesConfig) Neutral() ([]cluster.Profile, error) {
	profiles, errs := k.profiles()
	return profiles, errors.Join(errs...)
}

// profiles converts and validates every profile, in file order: the valid ones, and one error
// per profile that is not (a name already used by an earlier valid profile included).
func (k KubernetesConfig) profiles() ([]cluster.Profile, []error) {
	var (
		out  []cluster.Profile
		errs []error
		used = map[string]bool{}
	)
	for i, written := range k.Profiles {
		prefix := "kubernetes.profiles[" + strconv.Itoa(i) + "]"
		p, err := written.neutral(prefix)
		if err == nil {
			err = p.ValidateAt(prefix)
		}
		if err == nil && used[p.Name] {
			err = &cluster.ProfileError{Field: cluster.FieldAt(prefix, "name"), Reason: cluster.ReasonProfileNameUsed}
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		used[p.Name] = true
		out = append(out, p)
	}
	return out, errs
}

// neutral converts what was written to the neutral type. It refuses a number outside the range
// of a port and an address that does not parse (a host name included: a profile takes addresses
// only), with the field of the first one; the rules on the values themselves are
// cluster.Profile.ValidateAt's.
func (c ClusterProfile) neutral(prefix string) (cluster.Profile, error) {
	refuse := func(field, reason string) error {
		return &cluster.ProfileError{Field: cluster.FieldAt(prefix, field), Reason: reason}
	}
	p := cluster.Profile{Name: c.Name}
	for _, n := range c.Nodes {
		p.Nodes = append(p.Nodes, cluster.NodeSpec{Role: cluster.Role(n.Role), Image: n.Image})
	}
	for i, port := range c.Ports {
		field := "ports[" + strconv.Itoa(i) + "]."
		if !validPort(port.HostPort) {
			return p, refuse(field+"host_port", cluster.ReasonProfilePort)
		}
		if !validPort(port.NodePort) {
			return p, refuse(field+"node_port", cluster.ReasonProfilePort)
		}
		listen, ok := parseAddress(port.ListenAddress)
		if !ok {
			return p, refuse(field+"listen_address", cluster.ReasonProfileListenAddress)
		}
		p.Ports = append(p.Ports, cluster.PortMapping{
			HostPort: uint16(port.HostPort), NodePort: uint16(port.NodePort), ListenAddress: listen, Protocol: port.Protocol,
		})
	}
	for _, m := range c.Mounts {
		p.Mounts = append(p.Mounts, cluster.Mount{HostPath: m.HostPath, NodePath: m.NodePath, ReadOnly: m.ReadOnly})
	}
	api, ok := parseAddress(c.APIAddress)
	if !ok {
		return p, refuse("api_address", cluster.ReasonProfileAPIAddress)
	}
	p.APIAddress = api
	return p, nil
}

func validPort(n int) bool { return n >= 1 && n <= math.MaxUint16 }

// parseAddress reads an IP address; "" is the zero address (the backend's default). A zone
// ("fe80::1%eth0") is refused: it is free text.
func parseAddress(s string) (netip.Addr, bool) {
	if s == "" {
		return netip.Addr{}, true
	}
	addr, err := netip.ParseAddr(s)
	return addr, err == nil && addr.Zone() == ""
}
