package clusters

import (
	"context"
	"log"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ports"
)

// The host ports a profile publishes are judged against what already holds them (OC-61b2). It is a Warn
// and never a refusal: the table of sockets is a snapshot, the list of clusters dates from its last
// read, and the tool fails fast and leaves nothing when a bind is refused, so a refusal on stale data
// would be a false no. What the form knows is copied in Update (formFacts); what only the machine knows,
// the table of sockets, is read in the Cmd of the checks (Rule 110).

// The seams of the socket table, replaced by tests (SwapPortsSeamsForTest for another package): the real
// reader walks /proc and the real locality check reads ~/.docker/config.json, so neither is called in
// Update.
var (
	listenersRead    = ports.Listeners
	enginePortsLocal = docker.EnginePortsAreLocal
)

// portsReadTimeout bounds the read of the socket table: a form that waits on it shows "Checking the
// profile..." the whole time. The bound of the launch check.
const portsReadTimeout = 5 * time.Second

// clusterPorts are the host ports the nodes of one listed cluster publish, as the last list read them.
// A node the engine shows with no published port (a stopped one) adds none: only what was read is known.
type clusterPorts struct {
	name  string
	ports []cluster.HostPort
}

// formFacts is what the checks of the form need to know of this machine and of the list in memory,
// copied in Update and handed to the Cmd as a value.
type formFacts struct {
	proxy hostProxy
	// proxyPort is network.proxy_port of the context, 0 when it is unset or outside 1..65535: DevDesk's
	// proxy serves on it, on the loopback.
	proxyPort uint16
	// clusters are the clusters listed, in the order of the list.
	clusters []clusterPorts
	// running is the number of listed clusters whose state is running; pending the creations of other
	// names queued or under way that are not listed as running yet; memTotal the memory the engine
	// reported when the prerequisites were read (0: unknown). OC-61b3.
	running, pending int
	memTotal         int64
	// runningNodes is the number of nodes of the clusters counted in running.
	runningNodes int
}

// clone returns facts that share no memory with f: the model may change its copy while the Cmd runs.
func (f formFacts) clone() formFacts {
	out := f
	out.clusters = make([]clusterPorts, len(f.clusters))
	for i, c := range f.clusters {
		out.clusters[i] = clusterPorts{name: c.name, ports: slices.Clone(c.ports)}
	}
	return out
}

// formFacts copies, in Update, what the checks need. It reads no file and asks no engine: the clusters
// are the ones in memory, the proxy is the snapshot of the environment.
func (m Model) formFacts() formFacts {
	f := formFacts{proxy: readHostProxy(proxyForward()), proxyPort: m.proxyPort}
	if m.prereq != nil {
		f.memTotal = m.prereq.Host.MemTotal
	}
	running := map[string]bool{}
	for _, row := range m.table.Items() {
		if row.Cluster.State() == cluster.StateRunning {
			f.running++
			f.runningNodes += len(row.Cluster.Nodes)
			running[row.Cluster.Name] = true
		}
		var published []cluster.HostPort
		for _, n := range row.Cluster.Nodes {
			published = append(published, n.HostPorts...)
		}
		f.clusters = append(f.clusters, clusterPorts{name: row.Cluster.Name, ports: published})
	}
	f.pending = m.pendingCreations(running)
	return f
}

// pendingCreations counts the creations queued or under way, by name and whatever the context (the
// cluster lives on the engine): the ones this view started and the ones the registry shows, a name
// once. A name already listed as running is counted as running, not twice. A deletion is no creation.
func (m Model) pendingCreations(running map[string]bool) int {
	names := map[string]bool{}
	for name, on := range m.inFlight {
		if on {
			names[name] = true
		}
	}
	for _, o := range m.pendingOperations() {
		if o.kind == jobs.KindProvision {
			names[strings.TrimPrefix(o.item.Target, clusterPrefix)] = true
		}
	}
	for name := range running {
		delete(names, name)
	}
	return len(names)
}

// publishesAPort reports whether a profile has a host port to judge.
func publishesAPort(profiles []cluster.Profile) bool {
	return slices.ContainsFunc(profiles, func(p cluster.Profile) bool { return len(p.Ports) > 0 })
}

// readSocketTable reads the table of this machine's sockets once, for every profile, and only when one
// of them publishes a port, or a routing that publishes two can be chosen (routed), and the engine binds on
// this machine. ok is false when nothing was read: the
// table says nothing then, and the proxy and the clusters are still judged. A read that fails or times
// out, even one that ignores its context, is logged with fixed words (never the error, which may hold a
// path) and the machine warns nothing.
func readSocketTable(profiles []cluster.Profile, routed bool) (table []ports.Listener, ok bool) {
	if !routed && !publishesAPort(profiles) || !enginePortsLocal() {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), portsReadTimeout)
	defer cancel()
	type answer struct {
		table []ports.Listener
		err   error
	}
	read := listenersRead
	done := make(chan answer, 1)
	go func() {
		t, err := read(ctx)
		done <- answer{t, err}
	}()
	select {
	case a := <-done:
		if a.err != nil {
			log.Printf("ERROR [ui/clusters] checks: socket table: %s", errnoText(a.err))
			return nil, false
		}
		return a.table, true
	case <-ctx.Done():
		log.Printf("ERROR [ui/clusters] checks: socket table: not read in %v", portsReadTimeout)
		return nil, false
	}
}

// loopbackV4 is where DevDesk's proxy listens (Loopback only, network.proxy_port).
var loopbackV4 = netip.AddrFrom4([4]byte{127, 0, 0, 1})

// portHolderOf answers, for a port of a profile, who holds it. The address judged is the one of the port,
// else the backend's default listen address (listen), else the loopback when the backend declared none.
// The protocol is the port's in lower case, TCP when unset. Holders are tried in this order, the one
// that says the most first: DevDesk's proxy (TCP on the loopback), then the nodes of the clusters listed
// (the first cluster of the list wins when two hold the port), then, when the table was read, the
// machine. The overlap of addresses is ports.InUse's, the rule of the launch form: a wildcard socket
// holds the port for every address it covers. A UDP or SCTP port is never the proxy's, and SCTP is not
// in the table either.
func portHolderOf(listen netip.Addr, facts formFacts, table []ports.Listener, tableRead bool) func(cluster.PortMapping) (cluster.PortHolder, bool) {
	if !listen.IsValid() {
		listen = loopbackV4
	}
	return func(m cluster.PortMapping) (cluster.PortHolder, bool) {
		address := m.ListenAddress
		if !address.IsValid() {
			address = listen
		}
		protocol := strings.ToLower(m.Protocol)
		if protocol == "" {
			protocol = "tcp"
		}
		want := ports.Binding{Protocol: protocol, Addr: address, Port: m.HostPort}
		if facts.proxyPort != 0 &&
			ports.InUse([]ports.Listener{{Protocol: "tcp", Addr: loopbackV4, Port: facts.proxyPort}}, want) {
			return cluster.PortHolder{Kind: cluster.HolderProxy}, true
		}
		for _, c := range facts.clusters {
			held := make([]ports.Listener, 0, len(c.ports))
			for _, hp := range c.ports {
				held = append(held, ports.Listener{Protocol: strings.ToLower(hp.Protocol), Addr: hp.Address, Port: hp.Port})
			}
			if ports.InUse(held, want) {
				return cluster.PortHolder{Kind: cluster.HolderCluster, Cluster: c.name}, true
			}
		}
		if tableRead && ports.InUse(table, want) {
			return cluster.PortHolder{Kind: cluster.HolderMachine}, true
		}
		return cluster.PortHolder{}, false
	}
}

// SwapPortsSeamsForTest replaces the seams of the socket table and returns the previous ones. It panics
// outside a test binary, like SwapSettleWaitForTest: it exists for the router's tests, which cannot reach
// the unexported seams.
func SwapPortsSeamsForTest(read func(context.Context) ([]ports.Listener, error), local func() bool) (previousRead func(context.Context) ([]ports.Listener, error), previousLocal func() bool) {
	if !testing.Testing() {
		panic("clusters: SwapPortsSeamsForTest is reserved for tests")
	}
	previousRead, previousLocal = listenersRead, enginePortsLocal
	listenersRead, enginePortsLocal = read, local
	return previousRead, previousLocal
}
