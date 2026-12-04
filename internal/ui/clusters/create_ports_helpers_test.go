package clusters

import (
	"context"
	"net/netip"
	"sync/atomic"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ports"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-61b2 (DEVDESK-878): the create form says, with a Warn, that a host port a profile publishes is already
// held. What the production code must provide for this package to compile (create_ports.go,
// create_checks.go, create_form.go, model.go):
//
//	// The seams of the socket table, replaced by tests; the real ones read this machine.
//	var listenersRead = ports.Listeners                   // func(context.Context) ([]ports.Listener, error)
//	var enginePortsLocal = docker.EnginePortsAreLocal     // func() bool: reads ~/.docker/config.json, so Cmd only
//	var portsReadTimeout = 5 * time.Second                // the bound of one read (const or var: a test only reads it)
//
//	type clusterPorts struct { name string; ports []cluster.HostPort } // copied in Update from m.table.Items()
//	type formFacts struct {
//	    proxy     hostProxy       // OC-63b: what readHostProxy(proxyForward()) gave, read in Update
//	    proxyPort uint16          // network.proxy_port of the context; 0 when unset or out of 1..65535
//	    clusters  []clusterPorts  // every listed cluster, with the host ports of its nodes
//	}
//	func profileChecksCmd(seq int, profiles []cluster.Profile, caps cluster.Capabilities, facts formFacts) tea.Cmd
//	func portHolderOf(listen netip.Addr, facts formFacts, table []ports.Listener, tableRead bool) func(cluster.PortMapping) (cluster.PortHolder, bool)
//
// profileChecksCmd reads the table of sockets ONLY when at least one profile publishes a host port AND
// enginePortsLocal() says the engine is on this machine, in ONE read for all the profiles, under
// portsReadTimeout, and sets Checks.PortHolder = portHolderOf(caps.DefaultListenAddress, ...). A read that fails
// or times out is logged (fixed words and the errno, never a path) and leaves tableRead false: no machine Warn,
// the proxy and the clusters still warn. The model never reads the table: openCreateForm only copies facts.
// New(cfg) keeps cfg.Network.ProxyPort.

//	// For the router's tests (internal/app), which cannot reach the unexported seams; panics outside a test
//	// binary, like SwapSettleWaitForTest, and returns the previous values:
//	func SwapPortsSeamsForTest(read func(context.Context) ([]ports.Listener, error), local func() bool) (
//	    func(context.Context) ([]ports.Listener, error), func() bool)

// init neutralises the two seams for the whole package, as TestMain does for the others: no test reads the
// socket table or the docker configuration of the machine that runs it. A test that wants a table replaces
// them with useListeners and usePortsLocal. (An init and not TestMain: the package has one already.)
func init() {
	listenersRead = func(context.Context) ([]ports.Listener, error) { return nil, nil }
	enginePortsLocal = func() bool { return true }
}

// useListeners replaces the reader of the socket table and counts its calls.
func useListeners(t *testing.T, read func(context.Context) ([]ports.Listener, error)) *atomic.Int32 {
	t.Helper()
	previous := listenersRead
	var calls atomic.Int32
	listenersRead = func(ctx context.Context) ([]ports.Listener, error) {
		calls.Add(1)
		return read(ctx)
	}
	t.Cleanup(func() { listenersRead = previous })
	return &calls
}

// useTable is useListeners with a table that answers.
func useTable(t *testing.T, table ...ports.Listener) *atomic.Int32 {
	t.Helper()
	return useListeners(t, func(context.Context) ([]ports.Listener, error) { return table, nil })
}

// usePortsLocal says whether the engine is on this machine and counts the questions.
func usePortsLocal(t *testing.T, local bool) *atomic.Int32 {
	t.Helper()
	previous := enginePortsLocal
	var calls atomic.Int32
	enginePortsLocal = func() bool { calls.Add(1); return local }
	t.Cleanup(func() { enginePortsLocal = previous })
	return &calls
}

func addr(s string) netip.Addr { return netip.MustParseAddr(s) }

// listener is a socket of the table.
func listener(protocol, address string, port uint16) ports.Listener {
	return ports.Listener{Protocol: protocol, Addr: addr(address), Port: port}
}

// published is a port of a profile of the user: no listen address, TCP.
func published(host int) config.ProfilePort {
	return config.ProfilePort{HostPort: config.PortNumber(host), NodePort: 80}
}

// publishedOn is a port with a listen address and a protocol ("" for the defaults).
func publishedOn(host int, listen, protocol string) config.ProfilePort {
	return config.ProfilePort{HostPort: config.PortNumber(host), NodePort: 80, ListenAddress: listen, Protocol: protocol}
}

// portsProfile is a profile of the user that has no warning of its own but its ports.
func portsProfile(name string, ps ...config.ProfilePort) config.ClusterProfile {
	p := pinnedProfile(name)
	p.Ports = ps
	return p
}

// holding is a listed cluster whose control plane publishes the given ports on 127.0.0.1 over TCP.
func holding(name string, hostPorts ...uint16) ClusterRow {
	c := clusterOf(name, 1, 0)
	for _, p := range hostPorts {
		c.Nodes[0].HostPorts = append(c.Nodes[0].HostPorts, cluster.HostPort{Address: addr("127.0.0.1"), Port: p, Protocol: "tcp"})
	}
	return rowOf(c, cluster.OriginDevDesk)
}

// portChecksOf opens the form of cfg on a model that lists rows and returns the answer of the checks.
func portChecksOf(t *testing.T, cfg *config.Config, rows ...ClusterRow) ProfileChecksMsg {
	t.Helper()
	m, _ := ready(t, cfg, rows...)
	_, cmd := formOpened(t, m)
	return checksOf(t, cmd)
}

// holderWarnings are the texts of the warnings of the host ports of one profile, in order.
func holderWarnings(ws []cluster.Warning) []string {
	var out []string
	for _, w := range ws {
		if len(w.Field) > len(".host_port") && w.Field[len(w.Field)-len(".host_port"):] == ".host_port" {
			out = append(out, w.Text)
		}
	}
	return out
}

// portsOpened opens the form of cfg at width x height on a model that lists rows, the answer of the checks
// delivered.
func portsOpened(t *testing.T, cfg *config.Config, width, height int, rows ...ClusterRow) Model {
	t.Helper()
	m, _ := ready(t, cfg, rows...)
	m = feed(t, m, testutil.Resize(width, height))
	return openedChecked(t, m)
}
