package kind

import (
	"net/netip"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-61b2 (DEVDESK-878), step 1: where a published port listens when the profile says nothing is a
// declaration of the backend (Capabilities.DefaultListenAddress, data), so the create form can judge a
// port the profile leaves unset on the very address the tool will bind. One source: the native
// configuration writes the declared value, not a second constant of its own.

func TestTheDefaultListenAddressIsTheOneTheNativeConfigWrites(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		caps := open(t, shape).Capabilities()
		if want := netip.MustParseAddr("127.0.0.1"); caps.DefaultListenAddress != want {
			t.Errorf("DefaultListenAddress = %v, want %v: without an address rootless Podman publishes on 0.0.0.0 (measurement section 4), so the backend writes loopback and says so", caps.DefaultListenAddress, want)
		}

		d, _ := configOf(t, cluster.Profile{Ports: []cluster.PortMapping{{HostPort: 8080, NodePort: 80}}})
		nodes := nodesOf(t, d)
		ports := listAt(t, nodes[0], "extraPortMappings")
		if len(ports) != 1 {
			t.Fatalf("extraPortMappings = %v, want one", ports)
		}
		if got := ports[0]["listenAddress"]; got != caps.DefaultListenAddress.String() {
			t.Errorf("a port with no address is written on %v, but the backend declares %v as its default", got, caps.DefaultListenAddress)
		}
	})
}

func TestTheDefaultListenAddressDoesNotDependOnTheEngineNorOnTheCall(t *testing.T) {
	var seen []netip.Addr
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		b := open(t, shape)
		seen = append(seen, b.Capabilities().DefaultListenAddress, b.Capabilities().DefaultListenAddress)
	})
	for _, a := range seen {
		if !a.IsValid() || !a.IsLoopback() || a != seen[0] {
			t.Errorf("DefaultListenAddress = %v among %v, want one valid loopback address every time", a, seen)
		}
	}
}

// Listening on the loopback by default is a security property (without an address rootless Podman
// publishes on 0.0.0.0): a declaration that went missing must not turn into "invalid IP" or into the
// tool's own default, it falls back on the loopback.
func TestAMissingDefaultListenAddressFallsBackOnTheLoopback(t *testing.T) {
	previous := capabilities
	t.Cleanup(func() { capabilities = previous })
	capabilities.DefaultListenAddress = netip.Addr{}

	d, _ := configOf(t, cluster.Profile{Ports: []cluster.PortMapping{{HostPort: 8080, NodePort: 80}}})
	ports := listAt(t, nodesOf(t, d)[0], "extraPortMappings")
	if len(ports) != 1 || ports[0]["listenAddress"] != "127.0.0.1" {
		t.Errorf("extraPortMappings = %v, want one port on 127.0.0.1", ports)
	}
}
