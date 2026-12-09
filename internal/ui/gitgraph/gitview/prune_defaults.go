package gitview

import (
	"sort"
	"strings"

	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// What the default branches of the remotes are (GG-29b, decision Q4): derived in Update from the references the view
// already holds, so it costs no process and reads no configuration. A remote that says where its HEAD points is a
// `<remote>/HEAD` symbolic reference of the remote-tracking namespace; a remote name may hold slashes, so the remote is
// everything before the last one.

// remoteHeadSuffix ends the name of the HEAD of a remote ("origin/HEAD").
const remoteHeadSuffix = "/HEAD"

// remoteHeads returns the HEAD of every remote the references of the view hold, each target copied as it is (the
// selection refuses a target outside its own remote), and whether that list is the whole picture: it is not when
// remote branches were not kept or not counted (a HEAD may be among them) or when a `<remote>/HEAD` is not a symbolic
// reference (it names no default). A remote with no HEAD says nothing, and that is not a cut list.
func (m Model) remoteHeads() ([]gitgraph.RemoteHead, bool) {
	_, hidden, _ := m.refs.Hidden()
	complete := m.refs.TotalExact && hidden == 0
	var heads []gitgraph.RemoteHead
	for _, r := range m.refs.Remotes {
		remote, isHead := strings.CutSuffix(r.Name, remoteHeadSuffix)
		if !isHead || remote == "" {
			continue
		}
		if r.Symbolic == "" {
			complete = false
			continue
		}
		heads = append(heads, gitgraph.RemoteHead{Remote: remote, Target: r.Symbolic})
	}
	return heads, complete
}

// pruneDefaults are the default branches the selection protects: their names, and the full references the HEADs of
// the remotes point at (a branch that tracks one is a default whatever it is called). ok is false when they cannot be
// told.
func (m Model) pruneDefaults() (names, upstreams []string, ok bool) {
	heads, complete := m.remoteHeads()
	names, ok = gitgraph.DefaultBranches(heads, complete)
	if !ok {
		return nil, nil, false
	}
	for _, h := range heads {
		upstreams = append(upstreams, h.Target)
	}
	return names, upstreams, true
}

// remotesWithoutHead names the remotes the references of the view show branches of and no HEAD for: what the default
// branch of such a remote is cannot be read, so the conventional names are kept too (gitgraph.PruneFacts). The remote of
// a reference is the longest remote name that is known (a HEAD's, or the remote of a local branch's upstream) that starts
// its name, else its first segment: a remote with a slash in its name and no HEAD may be named by its first segment
// alone, which only the wording of the confirmation sees. A remote with no branch in memory is not seen. Sorted.
func (m Model) remotesWithoutHead() []string {
	heads, _ := m.remoteHeads()
	have := map[string]bool{}
	var known []string
	for _, h := range heads {
		have[h.Remote] = true
		known = append(known, h.Remote)
	}
	for _, b := range m.refs.Branches {
		if b.UpstreamRemote != "" && b.UpstreamRemote != "." {
			known = append(known, b.UpstreamRemote)
		}
	}
	missing := map[string]bool{}
	for _, r := range m.refs.Remotes {
		if strings.HasSuffix(r.Name, remoteHeadSuffix) {
			continue
		}
		remote := ""
		for _, k := range known {
			if strings.HasPrefix(r.Name, k+"/") && len(k) > len(remote) {
				remote = k
			}
		}
		if remote == "" {
			remote, _, _ = strings.Cut(r.Name, "/")
		}
		if remote != "" && !have[remote] {
			missing[remote] = true
		}
	}
	out := make([]string, 0, len(missing))
	for r := range missing {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}
