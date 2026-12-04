package cluster_test

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-61b2 (DEVDESK-878), step 1: the Warn of a host port that something already holds.
//
// A port a profile publishes can be held by DevDesk's own proxy (network.proxy_port), by a node of another
// cluster, or by any process of this machine. It is a Warn and never a refusal: the table of sockets is a
// snapshot, the list of clusters dates from the last read, and the tool fails fast and leaves nothing when
// the bind is refused (measured), so a refusal on stale data would be a false no. The create form says it
// before the action and `Create anyway` stays possible.
//
// Expected production API (internal/cluster/ports.go, profile.go, capabilities.go):
//
//	type HolderKind int                          // HolderProxy, HolderCluster, HolderMachine
//	type PortHolder struct {
//	    Kind    HolderKind
//	    Cluster string // HolderCluster only: the listed name, untrusted text, drawn through printable
//	}
//	func PortUsedByClusterWarning(port uint16, name string) string // "Port 8080 is already used by cluster 'dev'"
//	func PortInUseWarning(port uint16) string                      // "Port 8080 is already in use on this machine"
//	func PortIsProxyPortWarning(port uint16) string                // "Port 8080 is DevDesk's proxy port (network.proxy_port)"
//	type Checks struct { ...; PortHolder func(PortMapping) (PortHolder, bool) } // nil: no port is checked
//	type Capabilities struct { ...; DefaultListenAddress netip.Addr }          // 127.0.0.1 for the backend
//
// Profile.Warnings calls Checks.PortHolder once per port of the profile, in order, with the mapping AS
// WRITTEN (an unset listen address stays unset: the caller knows the default of the backend), and for each
// held port adds Warning{Field: "ports[i].host_port", Text: <sentence of the holder>} right after the
// listen-address Warn of that same port (ports[i].listen_address), so the order is port by port, then the
// mounts, then the facts of the host with no field. A holder sentence already said for this profile (the
// same port held the same way on TCP and UDP) is said once, at the first port that carries it.
// Capabilities.ProfileChecks never sets PortHolder: it is a fact of this machine, set by the caller.

var (
	pinnedNode = cluster.NodeSpec{Role: cluster.RoleControlPlane,
		Image: "docker.io/acme/node:1@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	loopbackAddr = netip.MustParseAddr("127.0.0.1")
)

// portProfile is a profile that has no warning of its own: a pinned image of the default repository and
// loopbackAddr ports.
func portProfile(ports ...cluster.PortMapping) cluster.Profile {
	return cluster.Profile{Name: "web", Nodes: []cluster.NodeSpec{pinnedNode}, Ports: ports}
}

func mapping(host uint16) cluster.PortMapping {
	return cluster.PortMapping{HostPort: host, NodePort: 80, ListenAddress: loopbackAddr}
}

func portChecks(holder func(cluster.PortMapping) (cluster.PortHolder, bool)) cluster.Checks {
	return cluster.Checks{DefaultImage: "docker.io/acme/node", PortHolder: holder}
}

// holders answers by host port.
func holders(by map[uint16]cluster.PortHolder) func(cluster.PortMapping) (cluster.PortHolder, bool) {
	return func(m cluster.PortMapping) (cluster.PortHolder, bool) {
		h, ok := by[m.HostPort]
		return h, ok
	}
}

func TestThePortSentencesAreTheAgreedOnes(t *testing.T) {
	for _, tc := range []struct {
		port                       uint16
		cluster, used, machine, px string
	}{
		{8080, "dev", "Port 8080 is already used by cluster 'dev'", "Port 8080 is already in use on this machine",
			"Port 8080 is DevDesk's proxy port (network.proxy_port)"},
		{443, "ci-2", "Port 443 is already used by cluster 'ci-2'", "Port 443 is already in use on this machine",
			"Port 443 is DevDesk's proxy port (network.proxy_port)"},
		{65535, "a", "Port 65535 is already used by cluster 'a'", "Port 65535 is already in use on this machine",
			"Port 65535 is DevDesk's proxy port (network.proxy_port)"},
	} {
		if got := cluster.PortUsedByClusterWarning(tc.port, tc.cluster); got != tc.used {
			t.Errorf("PortUsedByClusterWarning(%d, %q) = %q, want %q", tc.port, tc.cluster, got, tc.used)
		}
		if got := cluster.PortInUseWarning(tc.port); got != tc.machine {
			t.Errorf("PortInUseWarning(%d) = %q, want %q", tc.port, got, tc.machine)
		}
		if got := cluster.PortIsProxyPortWarning(tc.port); got != tc.px {
			t.Errorf("PortIsProxyPortWarning(%d) = %q, want %q", tc.port, got, tc.px)
		}
	}
}

func TestAPortHeldByAnotherClusterNamesTheCluster(t *testing.T) {
	p := portProfile(mapping(8080))
	got := p.Warnings(portChecks(holders(map[uint16]cluster.PortHolder{
		8080: {Kind: cluster.HolderCluster, Cluster: "dev"},
	})))
	want := []cluster.Warning{{Field: "ports[0].host_port", Text: "Port 8080 is already used by cluster 'dev'"}}
	if !slices.Equal(got, want) {
		t.Errorf("Warnings = %+v, want %+v", got, want)
	}
}

func TestAPortHeldOnThisMachineIsAWarnNotARefusal(t *testing.T) {
	p := portProfile(mapping(8080))
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate = %v: a held port is no refusal of the profile", err)
	}
	got := p.Warnings(portChecks(holders(map[uint16]cluster.PortHolder{8080: {Kind: cluster.HolderMachine}})))
	want := []cluster.Warning{{Field: "ports[0].host_port", Text: cluster.PortInUseWarning(8080)}}
	if !slices.Equal(got, want) {
		t.Errorf("Warnings = %+v, want %+v", got, want)
	}
	// Validate is still nil with the holder in place: the request is valid and the creation goes on.
	if err := (cluster.Request{Name: mustName(t, "dev"), Profile: p, Kubeconfig: absPath("home", "u", ".kube", "devdesk-dev.yaml")}).Validate(); err != nil {
		t.Errorf("Request.Validate = %v: a held port must not refuse a creation", err)
	}
}

func TestTheProxyPortIsNamed(t *testing.T) {
	p := portProfile(mapping(9000))
	got := p.Warnings(portChecks(holders(map[uint16]cluster.PortHolder{9000: {Kind: cluster.HolderProxy}})))
	want := []cluster.Warning{{Field: "ports[0].host_port", Text: "Port 9000 is DevDesk's proxy port (network.proxy_port)"}}
	if !slices.Equal(got, want) {
		t.Errorf("Warnings = %+v, want %+v", got, want)
	}
}

func TestNoPortHolderChecksNoPort(t *testing.T) {
	p := portProfile(mapping(8080), mapping(8081))
	if got := p.Warnings(portChecks(nil)); len(got) != 0 {
		t.Errorf("Warnings with no PortHolder = %+v, want none", got)
	}
	if got := p.Warnings(cluster.Checks{}); len(got) != 0 {
		t.Errorf("Warnings with the zero Checks = %+v, want none", got)
	}
	// The backend's own checks never decide a port: it is a fact of this machine, set by the caller.
	checks := cluster.Capabilities{DefaultImage: "docker.io/acme/node", DefaultListenAddress: loopbackAddr}.ProfileChecks(nil)
	if checks.PortHolder != nil {
		t.Error("Capabilities.ProfileChecks set PortHolder: the machine is read by the caller, in a Cmd, never by the backend's declaration")
	}
}

func TestAPortThatNothingHoldsSaysNothing(t *testing.T) {
	p := portProfile(mapping(8080), mapping(8081))
	got := p.Warnings(portChecks(func(m cluster.PortMapping) (cluster.PortHolder, bool) {
		// A holder with a kind but ok == false is "nobody": the kind alone says nothing.
		return cluster.PortHolder{Kind: cluster.HolderMachine}, false
	}))
	if len(got) != 0 {
		t.Errorf("Warnings = %+v, want none: ok is false", got)
	}
	// A holder with no kind, or one this code does not know, is no sentence either: nothing is invented.
	for _, h := range []cluster.PortHolder{{}, {Kind: cluster.HolderKind(99), Cluster: "dev"}} {
		got := p.Warnings(portChecks(func(cluster.PortMapping) (cluster.PortHolder, bool) { return h, true }))
		if len(got) != 0 {
			t.Errorf("a holder %+v said %+v, want nothing", h, got)
		}
	}
}

// The holder is asked once per port, in order, with the mapping as written.
func TestThePortHolderIsAskedOncePerPortWithTheMappingAsWritten(t *testing.T) {
	udp := cluster.PortMapping{HostPort: 5353, NodePort: 53, Protocol: "udp"} // no listen address
	tcp := cluster.PortMapping{HostPort: 8080, NodePort: 80, ListenAddress: netip.MustParseAddr("::ffff:127.0.0.1"), Protocol: "TCP"}
	var seen []cluster.PortMapping
	p := portProfile(udp, tcp)
	p.Warnings(portChecks(func(m cluster.PortMapping) (cluster.PortHolder, bool) {
		seen = append(seen, m)
		return cluster.PortHolder{}, false
	}))
	if want := []cluster.PortMapping{udp, tcp}; !slices.Equal(seen, want) {
		t.Errorf("PortHolder saw %+v, want %+v: once per port, in order, with the listen address and the protocol as written", seen, want)
	}
	if seen[0].ListenAddress.IsValid() {
		t.Errorf("the unset listen address reached the holder as %v: the caller knows the default of the backend", seen[0].ListenAddress)
	}
}

func TestAPortWarningFollowsItsListenAddressWarning(t *testing.T) {
	open := netip.MustParseAddr("0.0.0.0")
	p := portProfile(
		cluster.PortMapping{HostPort: 8080, NodePort: 80, ListenAddress: open},
		cluster.PortMapping{HostPort: 8081, NodePort: 81, ListenAddress: open},
		mapping(8082),
	)
	p.Mounts = []cluster.Mount{{HostPath: "/etc", NodePath: "/etc"}}
	checks := portChecks(holders(map[uint16]cluster.PortHolder{
		8080: {Kind: cluster.HolderMachine},
		8081: {Kind: cluster.HolderCluster, Cluster: "dev"},
		8082: {Kind: cluster.HolderProxy},
	}))
	checks.SensitiveMount = func(string) (string, bool) { return "Mounts the machine's configuration", true }
	checks.ProxyCredentials = true
	checks.ProxyLoopback = cluster.LoopbackProxy{Variable: "HTTPS_PROXY", Display: "http://127.0.0.1:3128"}

	var fields []string
	for _, w := range p.Warnings(checks) {
		fields = append(fields, w.Field)
	}
	want := []string{
		"ports[0].listen_address", "ports[0].host_port",
		"ports[1].listen_address", "ports[1].host_port",
		"ports[2].host_port",
		"mounts[0].host_path",
		"", "", // the facts of the host come last, with no field
	}
	if !slices.Equal(fields, want) {
		t.Errorf("the warnings come in the order %q, want %q (port by port: its listen address, then its holder)", fields, want)
	}
}

// The same port held the same way on two protocols is one sentence, not two identical lines.
func TestTheSameHolderSentenceIsSaidOnce(t *testing.T) {
	tcp := cluster.PortMapping{HostPort: 8080, NodePort: 80, ListenAddress: loopbackAddr, Protocol: "tcp"}
	udp := cluster.PortMapping{HostPort: 8080, NodePort: 80, ListenAddress: loopbackAddr, Protocol: "udp"}
	machine := portChecks(func(cluster.PortMapping) (cluster.PortHolder, bool) {
		return cluster.PortHolder{Kind: cluster.HolderMachine}, true
	})

	got := portProfile(tcp, udp).Warnings(machine)
	want := []cluster.Warning{{Field: "ports[0].host_port", Text: cluster.PortInUseWarning(8080)}}
	if !slices.Equal(got, want) {
		t.Errorf("Warnings = %+v, want the sentence once, at the first port", got)
	}

	// Different holders say different things: both stay.
	mixed := portChecks(func(m cluster.PortMapping) (cluster.PortHolder, bool) {
		if m.Protocol == "tcp" {
			return cluster.PortHolder{Kind: cluster.HolderCluster, Cluster: "dev"}, true
		}
		return cluster.PortHolder{Kind: cluster.HolderMachine}, true
	})
	got = portProfile(tcp, udp).Warnings(mixed)
	want = []cluster.Warning{
		{Field: "ports[0].host_port", Text: cluster.PortUsedByClusterWarning(8080, "dev")},
		{Field: "ports[1].host_port", Text: cluster.PortInUseWarning(8080)},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Warnings = %+v, want %+v", got, want)
	}

	// Two different ports are two sentences even when the holder is the same.
	got = portProfile(mapping(8080), mapping(8081)).Warnings(machine)
	want = []cluster.Warning{
		{Field: "ports[0].host_port", Text: cluster.PortInUseWarning(8080)},
		{Field: "ports[1].host_port", Text: cluster.PortInUseWarning(8081)},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Warnings = %+v, want %+v", got, want)
	}
}

func TestAClusterNameInAPortWarningIsPrintable(t *testing.T) {
	const hostile = "\x1b[31mde\nv\u202e\x00"
	const want = "Port 8080 is already used by cluster '[31mdev'"
	if got := cluster.PortUsedByClusterWarning(8080, hostile); got != want {
		t.Errorf("PortUsedByClusterWarning = %q, want %q", got, want)
	}
	got := portProfile(mapping(8080)).Warnings(portChecks(holders(map[uint16]cluster.PortHolder{
		8080: {Kind: cluster.HolderCluster, Cluster: hostile},
	})))
	if len(got) != 1 || got[0].Text != want {
		t.Fatalf("Warnings = %+v, want one Warning with the clean sentence", got)
	}
	for _, r := range got[0].Text {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			t.Errorf("the Warning holds U+%04X", r)
		}
	}
}

func TestNoPortSentenceNamesTheTool(t *testing.T) {
	for _, text := range []string{
		cluster.PortUsedByClusterWarning(8080, "dev"), cluster.PortUsedByClusterWarning(1, "a-b"),
		cluster.PortInUseWarning(8080), cluster.PortInUseWarning(65535),
		cluster.PortIsProxyPortWarning(8080), cluster.PortIsProxyPortWarning(1024),
	} {
		if toolWord.MatchString(text) {
			t.Errorf("%q names the tool (guard G10)", text)
		}
		if strings.TrimSpace(text) != text || strings.ContainsAny(text, "\n\r\t") {
			t.Errorf("%q is not one clean line", text)
		}
	}
}
