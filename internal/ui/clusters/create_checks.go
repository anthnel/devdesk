package clusters

import (
	"slices"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/netproxy"
	"github.com/anthnel/devdesk/internal/ports"
)

// The seams of the checks, replaced by tests: the mount and registry directory readers touch the file
// system (links, sockets), so they are never called in Update (Rule 110) but through profileChecksCmd. The proxy reader only looks at
// the environment of the process, in memory and with no I/O, so openCreateForm reads it in Update
// (readHostProxy) and hands the result to the Cmd. A test replaces both and never reads the real machine.
var (
	hostPathSensitivity = docker.HostPathSensitivity
	proxyForward        = netproxy.ContainerForward
	registryDirReader   = cluster.ReadRegistryDir
)

// checksSeq numbers the openings of the form for the whole package, so a view rebuilt by the router (a
// context switch, a saved configuration) never hands out a number a late answer of its predecessor still
// carries. It moves only in Update, through nextChecksSeq; it is atomic so a read from elsewhere stays safe.
var checksSeq atomic.Int64

// nextChecksSeq returns the number of a new opening of the form. Update only (Rule 110).
func nextChecksSeq() int { return int(checksSeq.Add(1)) }

// ProfileChecksMsg is the answer of the checks of every profile the form offers (G12). Warnings is
// [choice][variant]: the choices in the form's order, the default profile first, and for each one an entry
// per profile of variantsOf (worker count and Kubernetes value). Seq numbers the opening
// of the form it was asked for: an answer of another number is dropped. It is exported because the router
// carries it to the view like any other message. Refusals says, per choice, why Create is greyed, "" when
// it is not.
type ProfileChecksMsg struct {
	Seq      int
	Warnings [][][]cluster.Warning
	Refusals []string
	// Table is the table of sockets of this machine when TableRead, for the warnings of a routing, whose
	// ports are typed after the checks.
	Table     []ports.Listener
	TableRead bool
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

// variantsOf lists the profiles the form can show for c: per worker count from 0 to MaxFormWorkers when the
// workers are editable (else the profile's own), one per value of the Kubernetes field. They share no memory
// with the profile of c. variantIndex is the reader of this order.
func variantsOf(c profileChoice) []cluster.Profile {
	bases := []cluster.Profile{c.profile}
	if c.profile.WorkersEditable() {
		bases = bases[:0]
		for n := range cluster.MaxFormWorkers + 1 {
			bases = append(bases, c.profile.WithWorkers(n))
		}
	}
	out := make([]cluster.Profile, 0, len(bases)*len(c.images))
	for _, base := range bases {
		for _, value := range c.images {
			out = append(out, base.WithNodeImage(value.image))
		}
	}
	return out
}

// variantIndex is the place in variantsOf(c) of that worker count and value of the Kubernetes field.
func (c profileChoice) variantIndex(workers, image int) int {
	if !c.profile.WorkersEditable() {
		workers = 0
	}
	return workers*len(c.images) + image
}

// readOnce remembers the answer of the mount reader by path: the variants of a profile have the same
// mounts, and each read touches the file system. It is for one goroutine.
func readOnce(read func(string) (string, bool)) func(string) (string, bool) {
	type answer struct {
		reason    string
		sensitive bool
	}
	seen := map[string]answer{}
	return func(path string) (string, bool) {
		a, ok := seen[path]
		if !ok {
			a.reason, a.sensitive = read(path)
			seen[path] = a
		}
		return a.reason, a.sensitive
	}
}

// readDirOnce remembers the state of a registry directory by path, like readOnce.
func readDirOnce(read func(string) cluster.RegistryDirState) func(string) cluster.RegistryDirState {
	seen := map[string]cluster.RegistryDirState{}
	return func(path string) cluster.RegistryDirState {
		state, ok := seen[path]
		if !ok {
			state = read(path)
			seen[path] = state
		}
		return state
	}
}

// registryRefusal is the reason of the first registry whose directory the creation would refuse.
func registryRefusal(registries []cluster.Registry, state func(string) cluster.RegistryDirState) string {
	for _, r := range registries {
		if reason := cluster.RegistryDirRefusal(state(r.ConfigDir)); reason != "" {
			return reason
		}
	}
	return ""
}

// profileChecksCmd checks every variant of every choice in ONE Cmd: Profile.Warnings reads the file system through the
// mount reader, which Update must not do. It reads copies, never the model. host is what the caller read
// from the environment in Update; the Cmd never reads the proxy seam and no value of a proxy is passed here.
// The facts of the form (formFacts) are copied in Update too and cloned here; the one thing the Cmd reads
// of this machine besides the mounts and the registry directories (each path once) is the table of sockets, once for every profile and
// only when one of them publishes a port or a routing is offered (readSocketTable, OC-61b2).
func profileChecksCmd(seq int, variants [][]cluster.Profile, caps cluster.Capabilities, facts formFacts) tea.Cmd {
	own := make([][]cluster.Profile, len(variants))
	for i, choice := range variants {
		own[i] = make([]cluster.Profile, len(choice))
		for j, p := range choice {
			own[i][j] = p.Clone()
		}
	}
	facts = facts.clone()
	read, readDir := hostPathSensitivity, registryDirReader
	return func() tea.Msg {
		checks := caps.ProfileChecks(readOnce(read))
		checks.RegistryDir = readDirOnce(readDir)
		checks.ProxyCredentials = facts.proxy.credentials
		checks.ProxyLoopback = facts.proxy.loopback
		checks.Running, checks.Pending, checks.MemTotal = facts.running, facts.pending, facts.memTotal
		checks.RunningNodes = facts.runningNodes
		table, tableRead := readSocketTable(slices.Concat(own...), len(caps.Routings) > 0)
		checks.PortHolder = portHolderOf(caps.DefaultListenAddress, facts, table, tableRead)
		out := make([][][]cluster.Warning, len(own))
		refusals := make([]string, len(own))
		for i, choice := range own {
			// The variants of a choice share its registries.
			refusals[i] = registryRefusal(choice[0].Registries, checks.RegistryDir)
			out[i] = make([][]cluster.Warning, len(choice))
			for j, p := range choice {
				out[i][j] = p.Warnings(checks)
			}
		}
		return ProfileChecksMsg{Seq: seq, Warnings: out, Refusals: refusals, Table: table, TableRead: tableRead}
	}
}
