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
// the environment of the process, in memory and with no I/O, so openCreateForm calls it in Update for one
// boolean and hands that to the Cmd. A test replaces both and never reads the real machine.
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

// profileChecksCmd checks every profile in ONE Cmd: Profile.Warnings reads the file system through the
// mount reader, which Update must not do. It reads copies, never the model. proxyCredentials is the fact
// the caller read from the environment; the value of a proxy is never passed here.
func profileChecksCmd(seq int, profiles []cluster.Profile, caps cluster.Capabilities, proxyCredentials bool) tea.Cmd {
	own := make([]cluster.Profile, len(profiles))
	for i, p := range profiles {
		own[i] = p.Clone()
	}
	read := hostPathSensitivity
	return func() tea.Msg {
		checks := caps.ProfileChecks(read)
		checks.ProxyCredentials = proxyCredentials
		out := make([][]cluster.Warning, len(own))
		for i, p := range own {
			out[i] = p.Warnings(checks)
		}
		return ProfileChecksMsg{Seq: seq, Warnings: out}
	}
}
