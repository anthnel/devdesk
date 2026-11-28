package ports

import (
	"context"
	"fmt"
	"net/netip"
	"testing"

	gnet "github.com/shirou/gopsutil/v4/net"
)

// OC-26 (DEVDESK-824): what a launch asks the machine before it asks the engine to
// publish a port. Listeners returns the sockets that hold a local port and none of
// what the Ports tab adds on top: no process name, no identity, no reverse DNS.
// It is not cheap: gopsutil reads the table the same way as for the Ports tab (on
// Linux it also walks /proc/<pid>/fd to attribute sockets to processes, which this
// reader discards), so the launch check bounds it with a deadline.
// gopsutil's ConnectionsWithoutUidsWithContext is not used: v4.26.7 implements it on
// Linux only, it returns ErrNotImplemented on macOS and Windows.

// Listener is a socket that holds a local port: a TCP socket in LISTEN, or any
// bound UDP socket.
type Listener struct {
	Protocol string     // "tcp" or "udp"
	Addr     netip.Addr // unmapped (::ffff:a.b.c.d reads as a.b.c.d), zone dropped
	Port     uint16
}

// Binding is a host address and port a launch asks the engine to bind.
type Binding struct {
	Protocol string
	Addr     netip.Addr
	Port     uint16
}

// connections is the seam to the socket table. A test replaces it; the default
// panics in a test binary, so no result depends on the ports of the machine that
// runs it (DEVDESK-824), as the real engine (DEVDESK-799), the keyring (DEVDESK-610)
// and a real signal (DEVDESK-708) are refused.
var connections = readSocketTable

// readSocketTable is the production reader of the table.
func readSocketTable(ctx context.Context, kind string) ([]gnet.ConnectionStat, error) {
	if testing.Testing() {
		panic("ports: a test reached the real socket table without replacing the `connections` seam; " +
			"replace it, or the result depends on the machine that runs the test " +
			"(DEVDESK-824, docs/architecture/network.md)")
	}
	return gnet.ConnectionsWithContext(ctx, kind)
}

// Listeners reads the machine's listening sockets, in the order of the table: a TCP
// socket in LISTEN and any UDP socket with a local port (an ESTABLISHED or TIME_WAIT
// TCP socket does not stop a bind). A row it cannot use (no port, an address it
// cannot read, neither TCP nor UDP) is dropped, not an error; a table that cannot be
// read is an error and no listener.
func Listeners(ctx context.Context) ([]Listener, error) {
	conns, err := connections(ctx, "inet")
	if err != nil {
		return nil, fmt.Errorf("reading the socket table: %w", err)
	}
	var listeners []Listener
	for _, c := range conns {
		if l, ok := listenerOf(c); ok {
			listeners = append(listeners, l)
		}
	}
	return listeners, nil
}

// listenerOf keeps a row that holds a local port.
func listenerOf(c gnet.ConnectionStat) (Listener, bool) {
	protocol := protocolOf(c.Type)
	switch {
	case protocol == "":
		return Listener{}, false
	case protocol == "tcp" && c.Status != "LISTEN":
		return Listener{}, false
	}
	if c.Laddr.Port == 0 || c.Laddr.Port > 65535 {
		return Listener{}, false
	}
	addr, err := netip.ParseAddr(c.Laddr.IP)
	if err != nil {
		return Listener{}, false
	}
	return Listener{Protocol: protocol, Addr: addr.Unmap().WithZone(""), Port: uint16(c.Laddr.Port)}, true
}

// InUse reports whether a listener already holds b: the same protocol and port, and
// the same address, or an unspecified one that covers the other (0.0.0.0 covers the
// IPv4 addresses, [::] every address: a dual-stack server, the default of Linux,
// holds the IPv4 port too).
func InUse(ls []Listener, b Binding) bool {
	want := b.Addr.Unmap().WithZone("")
	for _, l := range ls {
		if l.Protocol == b.Protocol && l.Port == b.Port && addrsOverlap(l.Addr.Unmap().WithZone(""), want) {
			return true
		}
	}
	return false
}

// addrsOverlap reports whether two addresses can hold the same port at once.
func addrsOverlap(a, b netip.Addr) bool {
	if a == b {
		return true
	}
	for _, pair := range [2][2]netip.Addr{{a, b}, {b, a}} {
		if wild := pair[0]; wild.IsUnspecified() && (wild.Is6() || pair[1].Is4()) {
			return true
		}
	}
	return false
}
