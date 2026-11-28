package ports

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"

	gnet "github.com/shirou/gopsutil/v4/net"
)

// OC-26 (DEVDESK-824), PR 2, step 4: what a launch asks the machine before it asks
// the engine to publish a port. Listeners reads the sockets that hold a local port
// (no process name, no identity, no DNS: the expensive half of List), and InUse
// says whether a binding the launch asks for is one of them.
//
// What the code is expected to offer (listeners.go, today a stub):
//
//	type Listener struct { Protocol string; Addr netip.Addr; Port uint16 } // "tcp"/"udp", unmapped, no zone
//	type Binding  struct { Protocol string; Addr netip.Addr; Port uint16 }
//	func Listeners(ctx context.Context) ([]Listener, error)
//	func InUse(ls []Listener, b Binding) bool
//	var connections = gnet.ConnectionsWithContext // the seam; a test binary that reaches the real one panics
//
// Never the real table: a test answers from `connections`, so no result depends on
// the ports of the machine that runs it. No test here calls t.Parallel (the seam is
// a package variable).

// useConnections replaces the socket table for one test. It returns the kinds the
// code asked for, in order, and the context it was given.
func useConnections(t *testing.T, conns []gnet.ConnectionStat, err error) *[]string {
	t.Helper()
	previous := connections
	t.Cleanup(func() { connections = previous })
	var kinds []string
	connections = func(_ context.Context, kind string) ([]gnet.ConnectionStat, error) {
		kinds = append(kinds, kind)
		return conns, err
	}
	return &kinds
}

func listener(protocol, addr string, port uint16) Listener {
	return Listener{Protocol: protocol, Addr: netip.MustParseAddr(addr), Port: port}
}

func binding(protocol, addr string, port uint16) Binding {
	return Binding{Protocol: protocol, Addr: netip.MustParseAddr(addr), Port: port}
}

// conn builds a row of the table the way gopsutil reports it: family 2 or 10, type 1
// (stream) or 2 (datagram).
func conn(family, sockType uint32, status, ip string, port uint32) gnet.ConnectionStat {
	return gnet.ConnectionStat{Family: family, Type: sockType, Status: status, Laddr: gnet.Addr{IP: ip, Port: port}}
}

// ── InUse ────────────────────────────────────────────────────────────────────

// The overlap rule: same protocol, same port, and the same address, or either
// address unspecified, or a listener on [::] (a dual-stack server, the default of
// Linux, holds the IPv4 port too: H2 of the plan).
func TestInUse(t *testing.T) {
	tests := []struct {
		name      string
		listeners []Listener
		want      Binding
		inUse     bool
	}{
		{"the same loopback address", []Listener{listener("tcp", "127.0.0.1", 8080)}, binding("tcp", "127.0.0.1", 8080), true},
		{"a listener on every IPv4 address", []Listener{listener("tcp", "0.0.0.0", 8080)}, binding("tcp", "127.0.0.1", 8080), true},
		{"a listener on [::] holds the IPv4 port too", []Listener{listener("tcp", "::", 8080)}, binding("tcp", "127.0.0.1", 8080), true},
		{"a listener on another address of the machine", []Listener{listener("tcp", "192.168.1.5", 8080)}, binding("tcp", "127.0.0.1", 8080), false},
		{"every address asked, another address listening", []Listener{listener("tcp", "192.168.1.5", 8080)}, binding("tcp", "0.0.0.0", 8080), true},
		{"the IPv6 loopback is not the IPv4 one", []Listener{listener("tcp", "127.0.0.1", 8080)}, binding("tcp", "::1", 8080), false},
		{"the IPv6 loopback asked, the IPv6 loopback listening", []Listener{listener("tcp", "::1", 8080)}, binding("tcp", "::1", 8080), true},
		{"[::] asked, an IPv4 address listening", []Listener{listener("tcp", "127.0.0.1", 8080)}, binding("tcp", "::", 8080), true},
		{"tcp asked, udp listening", []Listener{listener("udp", "127.0.0.1", 8080)}, binding("tcp", "127.0.0.1", 8080), false},
		{"udp asked, udp listening", []Listener{listener("udp", "0.0.0.0", 8080)}, binding("udp", "127.0.0.1", 8080), true},
		{"udp asked, tcp listening", []Listener{listener("tcp", "0.0.0.0", 8080)}, binding("udp", "127.0.0.1", 8080), false},
		{"another port", []Listener{listener("tcp", "0.0.0.0", 8081)}, binding("tcp", "127.0.0.1", 8080), false},
		{"a mapped IPv4 address is the IPv4 address", []Listener{{Protocol: "tcp", Addr: netip.MustParseAddr("::ffff:127.0.0.1"), Port: 8080}}, binding("tcp", "127.0.0.1", 8080), true},
		{"the one listener that matches among others", []Listener{
			listener("tcp", "0.0.0.0", 22), listener("udp", "0.0.0.0", 8080), listener("tcp", "192.168.1.5", 8080), listener("tcp", "127.0.0.1", 8080),
		}, binding("tcp", "127.0.0.1", 8080), true},
		{"nothing listening", nil, binding("tcp", "127.0.0.1", 8080), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := InUse(tt.listeners, tt.want); got != tt.inUse {
				t.Errorf("InUse(%v, %v) = %v, want %v", tt.listeners, tt.want, got, tt.inUse)
			}
		})
	}
}

// ── Listeners ────────────────────────────────────────────────────────────────

func TestListenersKeepsTheSocketsThatHoldAPortAndNothingElse(t *testing.T) {
	tests := []struct {
		name string
		row  gnet.ConnectionStat
		want []Listener // nil: the row is dropped
	}{
		{"a tcp socket in LISTEN", conn(2, 1, "LISTEN", "0.0.0.0", 80), []Listener{listener("tcp", "0.0.0.0", 80)}},
		{"an IPv6 tcp socket in LISTEN", conn(10, 1, "LISTEN", "::", 80), []Listener{listener("tcp", "::", 80)}},
		{"an IPv6 loopback", conn(10, 1, "LISTEN", "::1", 631), []Listener{listener("tcp", "::1", 631)}},
		{"an established connection holds no port", conn(2, 1, "ESTABLISHED", "10.0.0.5", 80), nil},
		{"TIME_WAIT does not stop a bind", conn(2, 1, "TIME_WAIT", "10.0.0.5", 80), nil},
		{"CLOSE_WAIT does not stop a bind", conn(2, 1, "CLOSE_WAIT", "10.0.0.5", 80), nil},
		{"an unconnected udp socket (NONE on Linux)", conn(2, 2, "NONE", "0.0.0.0", 53), []Listener{listener("udp", "0.0.0.0", 53)}},
		{"an unconnected udp socket (no state on Windows)", conn(2, 2, "", "0.0.0.0", 53), []Listener{listener("udp", "0.0.0.0", 53)}},
		{"a tcp socket with no state is not listening", conn(2, 1, "", "0.0.0.0", 80), nil},
		{"a local port of zero", conn(2, 1, "LISTEN", "0.0.0.0", 0), nil},
		{"a udp socket with a local port of zero", conn(2, 2, "NONE", "0.0.0.0", 0), nil},
		{"a port beyond 65535", conn(2, 1, "LISTEN", "0.0.0.0", 70000), nil},
		{"an address that cannot be read", conn(2, 1, "LISTEN", "not-an-address", 80), nil},
		{"a socket that is neither tcp nor udp", conn(2, 3, "LISTEN", "0.0.0.0", 80), nil},
		{"a mapped IPv4 address reads as IPv4", conn(10, 1, "LISTEN", "::ffff:127.0.0.1", 8080), []Listener{listener("tcp", "127.0.0.1", 8080)}},
		{"a zone is dropped", conn(10, 1, "LISTEN", "fe80::1%eth0", 8080), []Listener{listener("tcp", "fe80::1", 8080)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kinds := useConnections(t, []gnet.ConnectionStat{tt.row}, nil)

			got, err := Listeners(context.Background())
			if err != nil {
				t.Fatalf("Listeners() error = %v, want none: a row it cannot use is dropped, not an error", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Listeners() = %v, want %v", got, tt.want)
			}
			if !slices.Equal(*kinds, []string{"inet"}) {
				t.Errorf("the table was asked for %q, want one read of \"inet\" (tcp and udp, both families)", *kinds)
			}
		})
	}
}

// One bad row does not hide the good ones around it, and the order is the table's.
func TestListenersKeepsTheOrderOfTheTableAndSkipsOnlyTheBadRows(t *testing.T) {
	useConnections(t, []gnet.ConnectionStat{
		conn(2, 1, "LISTEN", "0.0.0.0", 22),
		conn(2, 1, "ESTABLISHED", "10.0.0.5", 22),
		conn(2, 1, "LISTEN", "nonsense", 99),
		conn(10, 2, "NONE", "::", 5353),
		conn(2, 1, "LISTEN", "127.0.0.1", 8080),
	}, nil)

	got, err := Listeners(context.Background())
	if err != nil {
		t.Fatalf("Listeners() error = %v", err)
	}
	want := []Listener{listener("tcp", "0.0.0.0", 22), listener("udp", "::", 5353), listener("tcp", "127.0.0.1", 8080)}
	if !slices.Equal(got, want) {
		t.Errorf("Listeners() = %v, want %v", got, want)
	}
}

var errTable = errors.New("the table is unreadable")

// A table that cannot be read is an error and no listener: a launch lets the engine
// decide, it never reads "could not tell" as "free" or as "taken".
func TestListenersReturnsTheErrorOfAnUnreadableTable(t *testing.T) {
	useConnections(t, []gnet.ConnectionStat{conn(2, 1, "LISTEN", "0.0.0.0", 80)}, errTable)

	got, err := Listeners(context.Background())
	if !errors.Is(err, errTable) {
		t.Fatalf("Listeners() error = %v, want it to wrap %v", err, errTable)
	}
	if got != nil {
		t.Errorf("Listeners() = %v with an error, want no listener", got)
	}
}

type ctxKey struct{}

// The deadline of the caller bounds the read: the context reaches the table.
func TestListenersPassesItsContextToTheTable(t *testing.T) {
	previous := connections
	t.Cleanup(func() { connections = previous })
	var seen any
	connections = func(ctx context.Context, _ string) ([]gnet.ConnectionStat, error) {
		seen = ctx.Value(ctxKey{})
		return nil, nil
	}

	if _, err := Listeners(context.WithValue(context.Background(), ctxKey{}, "marker")); err != nil {
		t.Fatalf("Listeners() error = %v", err)
	}
	if seen != "marker" {
		t.Errorf("the table got a context holding %v, want the caller's", seen)
	}
}

// ── What Listeners must not cost ─────────────────────────────────────────────

// No process name, no identity, no reverse DNS: that is what makes List slow and
// what a launch does not need. Counted on the process seam, and held by the source.
func TestListenersAsksNoProcessNameNorIdentity(t *testing.T) {
	fake := useFakeOS(t, 100, 99, "linux")
	useConnections(t, []gnet.ConnectionStat{{
		Family: 2, Type: 1, Status: "LISTEN", Pid: 4242, Laddr: gnet.Addr{IP: "0.0.0.0", Port: 80},
	}}, nil)

	if _, err := Listeners(context.Background()); err != nil {
		t.Fatalf("Listeners() error = %v", err)
	}
	if len(fake.idCalls) != 0 || len(fake.probeCalls) != 0 || len(fake.kills) != 0 {
		t.Errorf("Listeners read identities %v, probed %v or killed %v, want none of it", fake.idCalls, fake.probeCalls, fake.kills)
	}
}

func TestListenersSourceTouchesNoProcessResolutionOrSignal(t *testing.T) {
	banned := map[string]string{
		"processNames":     "a process enumeration is the cost of List, not of a launch check",
		"attachIdentities": "an identity is for Kill, not for a launch check",
		"resolveAddrs":     "reverse DNS is for the table, not for a launch check",
		"toSocket":         "a Socket row carries a process; Listeners returns Listener",
		"procOS":           "nothing here reads or signals a process",
		"List":             "Listeners is not List with a filter",
	}
	f, err := parser.ParseFile(token.NewFileSet(), "listeners.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parsing listeners.go: %v", err)
	}
	for _, imp := range f.Imports {
		if path, _ := strconv.Unquote(imp.Path.Value); strings.Contains(path, "gopsutil/v4/process") {
			t.Errorf("listeners.go imports %q: no process is read here", path)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if why, bad := banned[id.Name]; bad {
				t.Errorf("listeners.go uses %s — %s", id.Name, why)
			}
		}
		return true
	})
}

// ── The seam is guarded ──────────────────────────────────────────────────────

// A test must never depend on the ports of the machine that runs it. A test binary
// that reaches the real socket table without replacing the seam panics, naming
// DEVDESK-824, as the real engine (DEVDESK-799), the keyring (DEVDESK-610) and a
// real signal (DEVDESK-708) do. This test replaces nothing on purpose.
func TestListenersRefuseTheRealTableInATestBinary(t *testing.T) {
	defer func() {
		got := recover()
		if got == nil {
			t.Fatal("Listeners read the real socket table in a test binary without panicking: no result may depend on the machine")
		}
		if !strings.Contains(fmt.Sprint(got), "DEVDESK-824") {
			t.Errorf("the panic = %q, want it to name DEVDESK-824", fmt.Sprint(got))
		}
	}()
	_, _ = Listeners(context.Background())
}
