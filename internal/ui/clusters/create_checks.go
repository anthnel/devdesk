package clusters

import (
	"sync/atomic"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/netproxy"
)

// The seams of the checks, replaced by tests: the mount reader touches the file system (links, sockets),
// so it is never called in Update (Rule 110) but through profileChecksCmd. The proxy reader only looks at
// the environment of the process, in memory and with no I/O, so openCreateForm reads it in Update
// (readHostProxy) and hands the result to the Cmd. A test replaces both and never reads the real machine.
var (
	hostPathSensitivity = docker.HostPathSensitivity
	proxyForward        = netproxy.ContainerForward
)

// checksSeq numbers the openings of the form for the whole package, so a view rebuilt by the router (a
// context switch, a saved configuration) never hands out a number a late answer of its predecessor still
// carries. It moves only in Update, through nextChecksSeq; it is atomic so a read from elsewhere stays safe.
var checksSeq atomic.Int64

// nextChecksSeq returns the number of a new opening of the form. Update only (Rule 110).
func nextChecksSeq() int { return int(checksSeq.Add(1)) }

// ProfileChecksMsg is the answer of the checks of every profile the form offers (G12). Warnings has one
// entry per choice of the form, in the form's order, the default profile first. Seq numbers the opening
// of the form it was asked for: an answer of another number is dropped. It is exported because the router
// carries it to the view like any other message.
type ProfileChecksMsg struct {
	Seq      int
	Warnings [][]cluster.Warning
}

// hostProxy is what the checks need to know of the proxy of the host: a boolean and the name and the
// display form of a proxy on the loopback. No value of a proxy is kept, and NO_PROXY is never read.
type hostProxy struct {
	credentials bool
	loopback    cluster.LoopbackProxy
}

// readHostProxy reads the facts of a proxy. Pure: it looks at the snapshot in memory, so Update may call it.
func readHostProxy(f netproxy.Forward) hostProxy {
	h := hostProxy{credentials: f.HasCredentials()}
	if variable, display, ok := f.Loopback(); ok {
		h.loopback = cluster.LoopbackProxy{Variable: variable, Display: display}
	}
	return h
}

// profileChecksCmd checks every profile in ONE Cmd: Profile.Warnings reads the file system through the
// mount reader, which Update must not do. It reads copies, never the model. host is what the caller read
// from the environment in Update; the Cmd never reads the proxy seam and no value of a proxy is passed here.
// The facts of the form (formFacts) are copied in Update too and cloned here; the one thing the Cmd reads
// of this machine besides the mounts is the table of sockets, once for every profile and only when one of
// them publishes a port (readSocketTable, OC-61b2).
func profileChecksCmd(seq int, profiles []cluster.Profile, caps cluster.Capabilities, facts formFacts) tea.Cmd {
	own := make([]cluster.Profile, len(profiles))
	for i, p := range profiles {
		own[i] = p.Clone()
	}
	facts = facts.clone()
	read := hostPathSensitivity
	return func() tea.Msg {
		checks := caps.ProfileChecks(read)
		checks.ProxyCredentials = facts.proxy.credentials
		checks.ProxyLoopback = facts.proxy.loopback
		checks.Running, checks.Pending, checks.MemTotal = facts.running, facts.pending, facts.memTotal
		table, tableRead := readSocketTable(own)
		checks.PortHolder = portHolderOf(caps.DefaultListenAddress, facts, table, tableRead)
		out := make([][]cluster.Warning, len(own))
		for i, p := range own {
			out[i] = p.Warnings(checks)
		}
		return ProfileChecksMsg{Seq: seq, Warnings: out}
	}
}
