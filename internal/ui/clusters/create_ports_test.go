package clusters

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ports"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-61b2 (DEVDESK-878): a host port a profile publishes that something already holds is a Warn of the create
// form, never a refusal (the table of sockets is a snapshot and the list of clusters dates from the last read:
// a refusal would be a false no, and the tool fails fast and leaves nothing when the bind is refused). The
// holder is named in this order: DevDesk's own proxy, then a node of another cluster, then this machine.

// ── portHolderOf: who holds a port ───────────────────────────────────────────

func TestPortHolderPrefersTheProxyThenAClusterThenTheMachine(t *testing.T) {
	facts := formFacts{
		proxyPort: 18080,
		clusters: []clusterPorts{{name: "dev", ports: []cluster.HostPort{
			{Address: addr("127.0.0.1"), Port: 18080, Protocol: "tcp"},
			{Address: addr("127.0.0.1"), Port: 18081, Protocol: "tcp"},
		}}},
	}
	table := []ports.Listener{
		listener("tcp", "127.0.0.1", 18080), listener("tcp", "127.0.0.1", 18081), listener("tcp", "127.0.0.1", 18082),
	}
	mapping := func(port uint16) cluster.PortMapping { return cluster.PortMapping{HostPort: port, NodePort: 80} }

	hold := portHolderOf(addr("127.0.0.1"), facts, table, true)
	for _, tc := range []struct {
		port uint16
		want cluster.PortHolder
		ok   bool
	}{
		{18080, cluster.PortHolder{Kind: cluster.HolderProxy}, true},                   // all three hold it: the proxy says more
		{18081, cluster.PortHolder{Kind: cluster.HolderCluster, Cluster: "dev"}, true}, // a cluster and the machine
		{18082, cluster.PortHolder{Kind: cluster.HolderMachine}, true},                 // the machine alone
		{18083, cluster.PortHolder{}, false},                                           // nobody
	} {
		got, ok := hold(mapping(tc.port))
		if ok != tc.ok || got != tc.want {
			t.Errorf("port %d: holder = %+v, %v; want %+v, %v", tc.port, got, ok, tc.want, tc.ok)
		}
	}

	// A table that could not be read says nothing of the machine; the proxy and the clusters are still known.
	hold = portHolderOf(addr("127.0.0.1"), facts, table, false)
	for _, tc := range []struct {
		port uint16
		want cluster.PortHolder
		ok   bool
	}{
		{18080, cluster.PortHolder{Kind: cluster.HolderProxy}, true},
		{18081, cluster.PortHolder{Kind: cluster.HolderCluster, Cluster: "dev"}, true},
		{18082, cluster.PortHolder{}, false},
	} {
		got, ok := hold(mapping(tc.port))
		if ok != tc.ok || got != tc.want {
			t.Errorf("no table, port %d: holder = %+v, %v; want %+v, %v", tc.port, got, ok, tc.want, tc.ok)
		}
	}

	// No proxy port (unset, out of range) is never a holder.
	if got, ok := portHolderOf(addr("127.0.0.1"), formFacts{}, nil, true)(mapping(8080)); ok {
		t.Errorf("with no proxy port, no cluster and an empty table port 8080 is held by %+v", got)
	}
}

func TestTheProxyIsHeldOnTheLoopbackOnly(t *testing.T) {
	facts := formFacts{proxyPort: 18080}
	for _, tc := range []struct {
		listen string
		want   bool
	}{
		{"127.0.0.1", true}, {"0.0.0.0", true}, {"::", true}, // the proxy is on 127.0.0.1: all of these cover it
		{"192.0.2.5", false}, {"::1", false}, // another address, another family
	} {
		got, ok := portHolderOf(addr("127.0.0.1"), facts, nil, true)(cluster.PortMapping{HostPort: 18080, NodePort: 80, ListenAddress: addr(tc.listen)})
		if ok != tc.want || (ok && got.Kind != cluster.HolderProxy) {
			t.Errorf("listen %s: holder = %+v, %v; want held=%v by the proxy", tc.listen, got, ok, tc.want)
		}
	}
}

// An unset listen address is the backend's default, and the overlap of addresses is that of the launch form
// (ports.InUse): a wildcard socket holds the port for every address it covers.
func TestAnUnsetListenAddressIsTheBackendDefault(t *testing.T) {
	for _, tc := range []struct {
		name     string
		listen   string // of the profile; "" is unset
		protocol string // of the profile
		socket   ports.Listener
		held     bool
	}{
		{"loopback holds the default", "", "", listener("tcp", "127.0.0.1", 18080), true},
		{"another address does not", "", "", listener("tcp", "192.0.2.5", 18080), false},
		{"the IPv4 wildcard covers it", "", "", listener("tcp", "0.0.0.0", 18080), true},
		{"the IPv6 wildcard covers it (dual stack)", "", "", listener("tcp", "::", 18080), true},
		{"IPv6 loopback is another address", "", "", listener("tcp", "::1", 18080), false},
		{"another port", "", "", listener("tcp", "127.0.0.1", 18081), false},
		{"another protocol", "", "", listener("udp", "127.0.0.1", 18080), false},
		{"udp asked, udp held", "", "UDP", listener("udp", "127.0.0.1", 18080), true},
		{"udp asked, tcp held", "", "UDP", listener("tcp", "127.0.0.1", 18080), false},
		{"the protocol is read in any case", "", "Tcp", listener("tcp", "127.0.0.1", 18080), true},

		{"explicit wildcard against loopback", "0.0.0.0", "", listener("tcp", "127.0.0.1", 18080), true},
		{"explicit wildcard against another address", "0.0.0.0", "", listener("tcp", "192.0.2.5", 18080), true},
		{"IPv4 wildcard against IPv6 loopback", "0.0.0.0", "", listener("tcp", "::1", 18080), false},
		{"IPv6 wildcard against IPv4 loopback", "::", "", listener("tcp", "127.0.0.1", 18080), true},
		{"IPv6 wildcard against IPv6 loopback", "::", "", listener("tcp", "::1", 18080), true},
		{"IPv6 loopback against the IPv6 wildcard", "::1", "", listener("tcp", "::", 18080), true},
		{"IPv6 loopback against itself", "::1", "", listener("tcp", "::1", 18080), true},
		{"IPv6 loopback against IPv4 loopback", "::1", "", listener("tcp", "127.0.0.1", 18080), false},
		{"IPv6 loopback against the IPv4 wildcard", "::1", "", listener("tcp", "0.0.0.0", 18080), false},
		{"a mapped address reads as its IPv4 form", "::ffff:127.0.0.1", "", listener("tcp", "127.0.0.1", 18080), true},
		{"a specific address against itself", "192.0.2.5", "", listener("tcp", "192.0.2.5", 18080), true},
		{"a specific address against loopback", "192.0.2.5", "", listener("tcp", "127.0.0.1", 18080), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := cluster.PortMapping{HostPort: 18080, NodePort: 80, Protocol: tc.protocol}
			if tc.listen != "" {
				m.ListenAddress = addr(tc.listen)
			}
			got, ok := portHolderOf(addr("127.0.0.1"), formFacts{}, []ports.Listener{tc.socket}, true)(m)
			if ok != tc.held || (ok && got.Kind != cluster.HolderMachine) {
				t.Errorf("holder = %+v, %v; want held=%v by the machine", got, ok, tc.held)
			}
		})
	}

	// The default is the one the backend declares, not a constant of the view.
	m := cluster.PortMapping{HostPort: 18080, NodePort: 80}
	hold := portHolderOf(addr("::1"), formFacts{}, []ports.Listener{listener("tcp", "::1", 18080)}, true)
	if _, ok := hold(m); !ok {
		t.Error("with ::1 as the default listen address, a socket on ::1 does not hold an unset port")
	}
	hold = portHolderOf(addr("::1"), formFacts{}, []ports.Listener{listener("tcp", "127.0.0.1", 18080)}, true)
	if got, ok := hold(m); ok {
		t.Errorf("with ::1 as the default listen address, a socket on 127.0.0.1 holds the port: %+v", got)
	}
}

func TestSCTPIsNeverReportedByTheTable(t *testing.T) {
	table := []ports.Listener{listener("tcp", "127.0.0.1", 18080), listener("udp", "127.0.0.1", 18080)}
	for _, protocol := range []string{"sctp", "SCTP", "Sctp"} {
		m := cluster.PortMapping{HostPort: 18080, NodePort: 80, ListenAddress: addr("127.0.0.1"), Protocol: protocol}
		if got, ok := portHolderOf(addr("127.0.0.1"), formFacts{}, table, true)(m); ok {
			t.Errorf("a %s port is held by %+v: the table holds TCP and UDP sockets only", protocol, got)
		}
	}
}

func TestAPortOfAnotherClusterIsMatchedByProtocolAndAddress(t *testing.T) {
	node := func(address, protocol string) formFacts {
		return formFacts{clusters: []clusterPorts{{name: "dev", ports: []cluster.HostPort{{Address: addr(address), Port: 18080, Protocol: protocol}}}}}
	}
	for _, tc := range []struct {
		name     string
		node     formFacts
		listen   string
		protocol string
		held     bool
	}{
		{"same everything", node("127.0.0.1", "tcp"), "", "", true},
		{"the profile protocol is read in any case", node("127.0.0.1", "udp"), "", "UDP", true},
		{"another protocol", node("127.0.0.1", "udp"), "", "", false},
		{"a node on the wildcard", node("0.0.0.0", "tcp"), "", "", true},
		{"a node on the IPv6 wildcard", node("::", "tcp"), "", "", true},
		{"a node on another address", node("192.0.2.5", "tcp"), "", "", false},
		{"a node on the IPv6 loopback, an IPv4 port", node("::1", "tcp"), "", "", false},
		{"a node on the IPv6 loopback, an IPv6 port", node("::1", "tcp"), "::1", "", true},
		{"a node on the IPv4 loopback, an IPv6 port", node("127.0.0.1", "tcp"), "::1", "", false},
		{"a wildcard port against a node on loopback", node("127.0.0.1", "tcp"), "0.0.0.0", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := cluster.PortMapping{HostPort: 18080, NodePort: 80, Protocol: tc.protocol}
			if tc.listen != "" {
				m.ListenAddress = addr(tc.listen)
			}
			got, ok := portHolderOf(addr("127.0.0.1"), tc.node, nil, true)(m)
			if ok != tc.held || (ok && got != (cluster.PortHolder{Kind: cluster.HolderCluster, Cluster: "dev"})) {
				t.Errorf("holder = %+v, %v; want held=%v by cluster 'dev'", got, ok, tc.held)
			}
		})
	}
}

// ── The Cmd: when the table is read, and what a failure says ─────────────────

func TestTheSocketTableIsReadOnlyWhenAProfilePublishesAPort(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cfg       *config.Config
		wantReads int32
	}{
		{"the default profile alone publishes nothing", config.Default(), 0},
		{"a profile with no port", configWith(pinnedProfile("plain")), 0},
		{"one profile with a port", configWith(portsProfile("web", published(18080))), 1},
		{"a profile with a port among others", configWith(pinnedProfile("plain"), portsProfile("web", published(18080))), 1},
		{"two profiles with ports: ONE read for all of them", configWith(portsProfile("a", published(18080)), portsProfile("b", published(18081))), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := useTable(t)
			local := usePortsLocal(t, true)
			portChecksOf(t, tc.cfg)
			if got := reads.Load(); got != tc.wantReads {
				t.Errorf("the socket table was read %d times, want %d", got, tc.wantReads)
			}
			if got := local.Load(); got != tc.wantReads {
				t.Errorf("the engine was asked whether it is local %d times, want %d: nothing is asked when no port is published", got, tc.wantReads)
			}
		})
	}
}

// Rule 110: the model copies facts, the Cmd reads the machine.
func TestTheSocketTableIsReadInTheCmdNotInUpdate(t *testing.T) {
	reads := useTable(t)
	local := usePortsLocal(t, true)
	m, _ := ready(t, configWith(portsProfile("web", published(18080))))

	m, cmd := formOpened(t, m)
	if reads.Load() != 0 || local.Load() != 0 {
		t.Fatalf("N read the machine in Update: table %d times, engine %d times", reads.Load(), local.Load())
	}
	checksOf(t, cmd)
	if reads.Load() != 1 || local.Load() != 1 {
		t.Errorf("the Cmd of N read the table %d times and asked the engine %d times, want once each", reads.Load(), local.Load())
	}

	// Nothing else in the form reads it: moving about, cycling the profile, going back to the list.
	m = pressEach(t, m, "right", "left", "down", "up", "down", "down")
	m = feed(t, m, testutil.Resize(100, 60))
	if reads.Load() != 1 || local.Load() != 1 {
		t.Errorf("a key read the machine: table %d times, engine %d times", reads.Load(), local.Load())
	}
	_ = m
}

func TestAFailedOrSlowSocketTableWarnsNothing(t *testing.T) {
	cfg := configWith(portsProfile("ci", published(18080), published(18081)))
	rows := []ClusterRow{holding("dev", 18081)}
	wantCluster := cluster.PortUsedByClusterWarning(18081, "dev")

	t.Run("an error", func(t *testing.T) {
		useListeners(t, func(context.Context) ([]ports.Listener, error) {
			// A partial answer with the error: the table is not trusted at all.
			return []ports.Listener{listener("tcp", "127.0.0.1", 18080)}, context.DeadlineExceeded
		})
		got := holderWarnings(portChecksOf(t, cfg, rows...).Warnings[1][0])
		if want := []string{wantCluster}; !slices.Equal(got, want) {
			t.Errorf("warnings = %q, want only the one of the cluster %q: nothing of the machine when the table failed", got, want)
		}
	})

	t.Run("the read is bounded by portsReadTimeout", func(t *testing.T) {
		var deadline time.Duration
		var hasDeadline bool
		useListeners(t, func(ctx context.Context) ([]ports.Listener, error) {
			if d, ok := ctx.Deadline(); ok {
				hasDeadline, deadline = true, time.Until(d)
			}
			return nil, context.DeadlineExceeded // a table that never answered: the caller gave up
		})
		portChecksOf(t, cfg, rows...)
		if !hasDeadline {
			t.Fatal("the context of the read has no deadline: a table that never answers would hold the form on 'Checking the profile...'")
		}
		if deadline <= 0 || deadline > portsReadTimeout {
			t.Errorf("the deadline is %v away, want within (0, %v]", deadline, portsReadTimeout)
		}
		if portsReadTimeout > 5*time.Second {
			t.Errorf("portsReadTimeout = %v, want at most 5 s (the bound of the launch check)", portsReadTimeout)
		}
	})
}

func TestARemoteEngineSkipsTheSocketTableButNotTheClusters(t *testing.T) {
	cfg := configWith(portsProfile("ci", published(18080), published(18081)))
	cfg.Network.ProxyPort = 18082
	cfg.Kubernetes.Profiles[0].Ports = append(cfg.Kubernetes.Profiles[0].Ports, published(18082))
	reads := useTable(t, listener("tcp", "127.0.0.1", 18080), listener("tcp", "127.0.0.1", 18081))
	usePortsLocal(t, false)

	got := holderWarnings(portChecksOf(t, cfg, holding("dev", 18081)).Warnings[1][0])
	want := []string{cluster.PortUsedByClusterWarning(18081, "dev"), cluster.PortIsProxyPortWarning(18082)}
	if !slices.Equal(got, want) {
		t.Errorf("warnings = %q, want %q: the table of this machine says nothing of the ports a remote engine binds", got, want)
	}
	if reads.Load() != 0 {
		t.Errorf("the socket table was read %d times for a remote engine", reads.Load())
	}
}

func TestThePortsOfOtherClustersComeFromTheListInMemory(t *testing.T) {
	useTable(t)
	m, fake := ready(t, configWith(portsProfile("ci", published(18080))), holding("dev", 18080))
	before := fake.ListCalls()

	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)
	m = feed(t, m, msg)
	_ = m
	if got := fake.ListCalls(); got != before {
		t.Errorf("opening the form read the list %d more times: the clusters are the ones in memory", got-before)
	}
	if got, want := holderWarnings(msg.Warnings[1][0]), []string{cluster.PortUsedByClusterWarning(18080, "dev")}; !slices.Equal(got, want) {
		t.Errorf("warnings = %q, want %q", got, want)
	}
}

// ── What the form says ───────────────────────────────────────────────────────

func TestEveryHolderIsNamedInPortOrderAndTheClusterBeatsTheMachine(t *testing.T) {
	cfg := configWith(portsProfile("ci", published(18080), published(18081), published(18082), published(18083)))
	cfg.Network.ProxyPort = 18080
	useTable(t, // the machine sees every one of them, as it does for the ports the engine's own proxy binds
		listener("tcp", "127.0.0.1", 18080), listener("tcp", "127.0.0.1", 18081), listener("tcp", "127.0.0.1", 18082))

	msg := portChecksOf(t, cfg, holding("dev", 18081))
	if got := holderWarnings(msg.Warnings[0][0]); len(got) != 0 {
		t.Errorf("the default profile publishes nothing and warns %q", got)
	}
	want := []cluster.Warning{
		{Field: "ports[0].host_port", Text: cluster.PortIsProxyPortWarning(18080)},
		{Field: "ports[1].host_port", Text: cluster.PortUsedByClusterWarning(18081, "dev")},
		{Field: "ports[2].host_port", Text: cluster.PortInUseWarning(18082)},
	}
	if got := msg.Warnings[1][0]; !slices.Equal(got, want) {
		t.Errorf("warnings = %+v, want %+v (a free port, 18083, says nothing)", got, want)
	}
}

func TestTheSameHolderOfTheSamePortIsSaidOnceOnScreen(t *testing.T) {
	cfg := configWith(portsProfile("ci", publishedOn(18080, "", "tcp"), publishedOn(18080, "", "udp")))
	useTable(t, listener("tcp", "127.0.0.1", 18080), listener("udp", "127.0.0.1", 18080))
	m := portsOpened(t, cfg, 120, 80)
	m = pressEach(t, m, "right")

	if n := strings.Count(flat(m), cluster.PortInUseWarning(18080)); n != 1 {
		t.Errorf("the sentence is on screen %d times, want once:\n%s", n, bodyText(m))
	}
	wantLine(t, m, "Warnings (1)")
	m = atButton(t, m)
	if got, want := m.footerStatus().Text, "Create anyway — 1 warning above"; got != want {
		t.Errorf("footer on the button = %q, want %q: the count is of what is said", got, want)
	}
}

func TestAPortConflictKeepsCreateAnyway(t *testing.T) {
	cfg := configWith(portsProfile("ci", published(18080)))
	useTable(t, listener("tcp", "127.0.0.1", 18080))
	m := portsOpened(t, cfg, 120, 80)

	// The default profile has no port: plain Create. The profile with the held port: Create anyway.
	if strings.Contains(buttonLine(m), "anyway") {
		t.Errorf("the default profile publishes nothing and offers %q", buttonLine(m))
	}
	m = pressEach(t, m, "right")
	if !strings.Contains(buttonLine(m), "Create anyway") {
		t.Errorf("button = %q, want Create anyway: there is a port to accept", buttonLine(m))
	}
	m = atButton(t, m)
	if got, want := m.footerStatus().Text, "Create anyway — 1 warning above"; got != want {
		t.Errorf("footer on the button = %q, want %q", got, want)
	}
	if _, _, started := submitted(t, m); !started {
		t.Errorf("Create anyway started nothing (footer %q): a held port must not refuse", m.footerStatus().Text)
	}
}

// The facts of the host come first, then the ports in the order of the profile, a port's listen-address warning
// before its holder's: the order of Profile.Warnings, put in place by the partition on the field.
func TestThePortWarningsComeAfterTheFactsOfTheHostInPortOrder(t *testing.T) {
	cfg := configWith(portsProfile("ci", publishedOn(18080, "0.0.0.0", ""), published(18081)))
	useTable(t, listener("tcp", "0.0.0.0", 18080), listener("tcp", "127.0.0.1", 18081))
	m, _ := ready(t, cfg)
	m = feed(t, m, testutil.Resize(140, 80))
	useProxy(t, proxyOf(map[string]string{"HTTPS_PROXY": "http://user:s3cret@127.0.0.1:3128"}))
	m = openedChecked(t, m)
	m = pressEach(t, m, "right")

	wantOrder := []string{
		cluster.WarnProxyCredentials,
		loopbackMark,
		"Port 18080 is published on 0.0.0.0",
		cluster.PortInUseWarning(18080),
		cluster.PortInUseWarning(18081),
	}
	text := flat(m)
	last := -1
	for _, s := range wantOrder {
		i := strings.Index(text, s)
		if i < 0 {
			t.Fatalf("%q is not on screen:\n%s", s, bodyText(m))
		}
		if i < last {
			t.Errorf("%q comes before an earlier warning of the order %q:\n%s", s, wantOrder, bodyText(m))
		}
		last = i
	}
	wantLine(t, m, "Warnings (5)")
	m = atButton(t, m)
	if got, want := m.footerStatus().Text, "Create anyway — 5 warnings above"; got != want {
		t.Errorf("footer on the button = %q, want %q", got, want)
	}
}

func TestThePortWarningWrapsAt80Columns(t *testing.T) {
	const longName = "averylongnameforanotherclusterxyz"
	cfg := configWith(portsProfile("ci", published(18080), published(18081), published(18082)))
	cfg.Network.ProxyPort = 18080
	useTable(t, listener("tcp", "127.0.0.1", 18082))
	m := portsOpened(t, cfg, 80, 100, holding(longName, 18081))
	m = pressEach(t, m, "right")

	for _, want := range []string{
		cluster.PortIsProxyPortWarning(18080),
		cluster.PortUsedByClusterWarning(18081, longName),
		cluster.PortInUseWarning(18082),
	} {
		if !strings.Contains(flat(m), want) {
			t.Errorf("%q is not whole on screen at 80 columns:\n%s", want, bodyText(m))
		}
	}
	for i, line := range strings.Split(ansi.Strip(m.Render()), "\n") {
		if w := ansi.StringWidth(line); w > 78 {
			t.Errorf("row %d is %d cells wide, over the 78 the frame leaves: %q", i, w, strings.TrimRight(line, " "))
		}
	}
	// A warning wraps under its own text, never under its icon.
	for _, l := range bodyOf(m) {
		if strings.Contains(l, "is already used by cluster") && !strings.HasPrefix(l, "  ") {
			t.Errorf("the line of a warning starts at column 0: %q", l)
		}
	}
}

func TestTheProxyPortComesFromTheContext(t *testing.T) {
	for _, tc := range []struct {
		name      string
		proxyPort int
		want      []string // texts for ports 9000 and 8080 of one profile
	}{
		{"9000 by the context", 9000, []string{cluster.PortIsProxyPortWarning(9000)}},
		{"8080 by default", 8080, []string{cluster.PortIsProxyPortWarning(8080)}},
		{"unset", 0, nil},
		{"out of range", 70000, nil},
		{"negative", -1, nil},
		{"above 65535 is not wrapped onto a port of the profile", 65536 + 9000, nil},
		{"below zero is not wrapped onto a port of the profile", -65536 + 8080, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := configWith(portsProfile("ci", published(9000), published(8080)))
			cfg.Network.ProxyPort = tc.proxyPort
			useTable(t)
			got := holderWarnings(portChecksOf(t, cfg).Warnings[1][0])
			if !slices.Equal(got, tc.want) {
				t.Errorf("warnings = %q, want %q", got, tc.want)
			}
		})
	}
	// The default profile has no port: the proxy port alone warns nothing there.
	useTable(t)
	if got := holderWarnings(portChecksOf(t, config.Default()).Warnings[0][0]); len(got) != 0 {
		t.Errorf("the default profile warns %q", got)
	}
}

func TestTheChecksCoverEveryProfileWhenThePortsAreRead(t *testing.T) {
	cfg := configWith(portsProfile("a", published(18080)), pinnedProfile("b"), portsProfile("c", published(18081)))
	useTable(t, listener("tcp", "127.0.0.1", 18080), listener("tcp", "127.0.0.1", 18081))
	msg := portChecksOf(t, cfg)
	if len(msg.Warnings) != 4 {
		t.Fatalf("Warnings has %d entries, want one per choice (default, a, b, c)", len(msg.Warnings))
	}
	want := [][]string{nil, {cluster.PortInUseWarning(18080)}, nil, {cluster.PortInUseWarning(18081)}}
	for i, variants := range msg.Warnings {
		ws := variants[0]
		if got := holderWarnings(ws); !slices.Equal(got, want[i]) {
			t.Errorf("Warnings[%d] = %q, want %q", i, got, want[i])
		}
	}
}

// profileChecksCmd takes the facts as a value: a seam or a model changed afterwards changes nothing, and a
// Cmd given no fact reads no machine of its own accord for a profile with no port.
func TestProfileChecksCmdReadsTheTableOnlyThroughItsSeam(t *testing.T) {
	caps := formCaps()
	profile := cluster.Profile{
		Nodes: []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: pinnedRef}},
		Ports: []cluster.PortMapping{{HostPort: 18080, NodePort: 80}},
	}
	useSensitivity(t, nothingIsSensitive)
	reads := useTable(t, listener("tcp", "127.0.0.1", 18080))

	msg := profileChecksCmd(3, [][]cluster.Profile{{profile}}, caps, formFacts{})().(ProfileChecksMsg)
	if msg.Seq != 3 || len(msg.Warnings) != 1 {
		t.Fatalf("answer = %+v, want Seq 3 and one entry", msg)
	}
	if got, want := holderWarnings(msg.Warnings[0][0]), []string{cluster.PortInUseWarning(18080)}; !slices.Equal(got, want) {
		t.Errorf("warnings = %q, want %q", got, want)
	}
	if reads.Load() != 1 {
		t.Errorf("the table was read %d times, want once", reads.Load())
	}

	// The Cmd works on copies: a profile changed after it was built is not the one it checks.
	cmd := profileChecksCmd(4, [][]cluster.Profile{{profile}}, caps, formFacts{})
	profile.Ports[0].HostPort = 18099
	got := cmd().(ProfileChecksMsg)
	if want := []string{cluster.PortInUseWarning(18080)}; !slices.Equal(holderWarnings(got.Warnings[0][0]), want) {
		t.Errorf("warnings = %q, want %q: the Cmd read the profile of the model, not its copy", holderWarnings(got.Warnings[0][0]), want)
	}
}

func TestTheExportedPortsSwapReplacesAndRestoresTheSeams(t *testing.T) {
	read := func(context.Context) ([]ports.Listener, error) {
		return []ports.Listener{listener("tcp", "127.0.0.1", 1)}, nil
	}
	previousRead, previousLocal := SwapPortsSeamsForTest(read, func() bool { return false })
	t.Cleanup(func() { SwapPortsSeamsForTest(previousRead, previousLocal) })
	if previousRead == nil || previousLocal == nil {
		t.Fatal("the swap returned no previous seam to restore")
	}
	if enginePortsLocal() {
		t.Error("enginePortsLocal still answers true after the swap")
	}
	if got, err := listenersRead(context.Background()); err != nil || len(got) != 1 {
		t.Errorf("listenersRead after the swap = %v, %v, want the replacement", got, err)
	}
	_, l := SwapPortsSeamsForTest(previousRead, previousLocal)
	if l == nil || l() { // the replacement just taken out answers false
		t.Error("the swap did not hand back the replacement it took out")
	}
}

// The default address is the backend's, read from its capabilities by the Cmd: a backend whose ports listen on
// ::1 by default sees an unset port held by a socket on ::1, not by one on 127.0.0.1.
func TestTheCmdJudgesAnUnsetPortOnTheDefaultAddressOfTheBackend(t *testing.T) {
	caps := formCaps()
	caps.DefaultListenAddress = addr("::1")
	profile := cluster.Profile{
		Nodes: []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: pinnedRef}},
		Ports: []cluster.PortMapping{{HostPort: 18080, NodePort: 80}},
	}
	useSensitivity(t, nothingIsSensitive)
	for _, tc := range []struct {
		socket string
		held   bool
	}{{"::1", true}, {"127.0.0.1", false}} {
		useTable(t, listener("tcp", tc.socket, 18080))
		msg := profileChecksCmd(1, [][]cluster.Profile{{profile}}, caps, formFacts{})().(ProfileChecksMsg)
		if got := len(holderWarnings(msg.Warnings[0][0])) == 1; got != tc.held {
			t.Errorf("a socket on %s: held = %v, want %v (default address ::1)", tc.socket, got, tc.held)
		}
	}
}

// The facts are copied: the clusters the model keeps may change while the Cmd is out.
func TestProfileChecksCmdCopiesTheClusterFacts(t *testing.T) {
	caps := formCaps()
	profile := cluster.Profile{
		Nodes: []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: pinnedRef}},
		Ports: []cluster.PortMapping{{HostPort: 18080, NodePort: 80}},
	}
	useSensitivity(t, nothingIsSensitive)
	useTable(t)
	facts := formFacts{clusters: []clusterPorts{{name: "dev", ports: []cluster.HostPort{{Address: addr("127.0.0.1"), Port: 18080, Protocol: "tcp"}}}}}
	cmd := profileChecksCmd(1, [][]cluster.Profile{{profile}}, caps, facts)

	facts.clusters[0].name = "other"
	facts.clusters[0].ports[0].Port = 1
	msg := cmd().(ProfileChecksMsg)
	if got, want := holderWarnings(msg.Warnings[0][0]), []string{cluster.PortUsedByClusterWarning(18080, "dev")}; !slices.Equal(got, want) {
		t.Errorf("warnings = %q, want %q: the Cmd must work on a copy of the facts it was given", got, want)
	}
}
