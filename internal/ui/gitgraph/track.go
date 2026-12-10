package gitgraph

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
)

// The decision and the words of tracking a remote branch (GG-30, D239): `enter` on a remote branch makes the local
// branch of the same name without the remote's prefix, sets its upstream to the line's own reference and switches
// to it. Everything here is pure: no I/O, no style. The view reads the refspecs of every remote
// (gitread.ReadRemoteFetch) and ResolveTrack decides.

// Track is what a remote branch is tracked as: the remote it belongs to, the name of the local branch, the full
// remote-tracking reference (the upstream), the reference the upstream merges (`refs/heads/<Local>`) and the commit
// the line showed (the tip the local branch is made at).
type Track struct {
	Remote   string
	Local    string
	Upstream string
	Merge    string
	Tip      string
}

// TrackCandidate is one way to read a short remote branch name `a/b/c` as a remote and a branch name.
type TrackCandidate struct {
	Remote string
	Local  string
}

// TrackCandidates is the syntactic half of the decision, for Update (no I/O): every cut of the short name at one `/`
// into a non-empty remote and a non-empty local name. A remote may hold a slash, so a name has several readings; the
// refspecs, read in a Cmd, accept at most one of them (ResolveTrack), so the key is greyed only when EVERY candidate
// has a local branch of that name.
func TrackCandidates(name string) []TrackCandidate {
	var out []TrackCandidate
	for i := 1; i < len(name)-1; i++ {
		if name[i] == '/' {
			out = append(out, TrackCandidate{Remote: name[:i], Local: name[i+1:]})
		}
	}
	return out
}

// The reasons a remote branch cannot be tracked, a closed list: none is a fragment of what the repository holds.
const (
	WhyTrackNotRemote = "it is not a remote branch"
	WhyTrackSymbolic  = "it only points at another remote branch"
	WhyTrackNoCommit  = "it does not name a commit"
	WhyTrackUnread    = "the remotes could not be read in full"
	WhyTrackNoRemote  = "no remote fetches into it"
	WhyTrackSeveral   = "several remotes fetch into it"
	WhyTrackOwnName   = "its remote does not fetch it under its own name"
	WhyTrackExcludes  = "its remote excludes some branches from its fetch"
	WhyTrackLocalName = "its local name cannot be a branch name"
)

var trackWhys = []string{WhyTrackNotRemote, WhyTrackSymbolic, WhyTrackNoCommit, WhyTrackUnread, WhyTrackNoRemote, WhyTrackSeveral,
	WhyTrackOwnName, WhyTrackExcludes, WhyTrackLocalName}

// ResolveTrack redoes, from the refspecs of EVERY remote, the derivation git makes of the remote of a reference
// `refs/remotes/<X>`, and accepts only when it cannot be in doubt: it never guesses a remote, whatever the sentence
// of the line says. The line must be a remote branch that is not symbolic (`origin/HEAD`) and names a commit, the
// read of the refspecs must be whole, exactly ONE remote must have a refspec whose destination matches the line's
// full name, every matching refspec of that remote must be the standard `refs/heads/*:refs/remotes/<remote>/*` (the
// rule that already greys F and Z), that remote must have no negative refspec, and the rest of the name must be one a
// branch can have. Accepted: the Refusal is the zero value; refused: the Track is the zero value and the Refusal is
// a remote-not-trackable one (a closed reason).
func ResolveTrack(line gitread.Ref, fetch gitread.RemoteFetch) (Track, Refusal, bool) {
	no := func(why string) (Track, Refusal, bool) { return Track{}, RemoteNotTrackable(line.Name, why), false }
	switch {
	case line.Kind != gitread.RefRemote || line.Name == "" || line.Full != "refs/remotes/"+line.Name:
		return no(WhyTrackNotRemote)
	case line.Symbolic != "":
		return no(WhyTrackSymbolic)
	case line.Commit == "":
		return no(WhyTrackNoCommit)
	case !fetch.Complete || slices.ContainsFunc(fetch.Entries, func(e gitread.FetchEntry) bool { return !e.HasValue }):
		return no(WhyTrackUnread)
	}
	var remotes []string
	for _, e := range fetch.Entries {
		if refspecMatches(e.Value, line.Full) && !slices.Contains(remotes, e.Remote) {
			remotes = append(remotes, e.Remote)
		}
	}
	switch len(remotes) {
	case 0:
		return no(WhyTrackNoRemote)
	case 1:
	default:
		return no(WhyTrackSeveral)
	}
	remote := remotes[0]
	standard := "refs/heads/*:refs/remotes/" + remote + "/*"
	negative := false
	merge := "refs/heads/" + strings.TrimPrefix(line.Full, "refs/remotes/"+remote+"/")
	for _, e := range fetch.Entries {
		if e.Remote != remote {
			continue
		}
		spec := strings.TrimPrefix(e.Value, "+")
		if strings.HasPrefix(spec, "^") {
			negative = true
		} else if refspecMatches(e.Value, line.Full) && spec != standard {
			return no(WhyTrackOwnName)
		} else if dst, maps := refspecMapsSource(e.Value, merge); maps && dst != line.Full {
			// git computes %(upstream) from the FIRST refspec whose SOURCE matches branch.<b>.merge: one that maps the
			// branch elsewhere makes the upstream another reference than the line, although set-upstream-to succeeds
			return no(WhyTrackOwnName)
		}
	}
	if negative {
		return no(WhyTrackExcludes)
	}
	local, ok := strings.CutPrefix(line.Full, "refs/remotes/"+remote+"/")
	if !ok || !gitexec.CreatableBranch(local) {
		return no(WhyTrackLocalName)
	}
	return Track{Remote: remote, Local: local, Upstream: line.Full, Merge: "refs/heads/" + local, Tip: line.Commit}, Refusal{}, true
}

// refspecMatches reports whether the destination of a fetch refspec matches a reference: a negative refspec and one
// with no destination match nothing, a destination with a `*` matches by prefix and suffix (the star may be empty)
// and one without by equality. A destination with several stars is no refspec git accepts: it is said to match, so
// the decision refuses rather than guesses.
func refspecMatches(value, full string) bool {
	spec := strings.TrimPrefix(value, "+")
	if strings.HasPrefix(spec, "^") {
		return false
	}
	_, dst, ok := strings.Cut(spec, ":")
	if !ok || dst == "" {
		return false
	}
	if strings.Count(dst, "*") > 1 {
		return true
	}
	if before, after, star := strings.Cut(dst, "*"); star {
		return len(full) >= len(before)+len(after) && strings.HasPrefix(full, before) && strings.HasSuffix(full, after)
	}
	return dst == full
}

// refspecMapsSource reports whether the SOURCE of a fetch refspec matches a reference (the one a branch's
// `branch.<b>.merge` names) and, when it does, where the refspec maps it. A negative refspec and one with no
// destination map nothing. A source with a `*` matches by prefix and suffix and its star fills the destination's; a
// source or a destination with several stars is no refspec git accepts: it is said to match, with a destination no
// reference has, so the decision refuses rather than guesses.
func refspecMapsSource(value, ref string) (dst string, maps bool) {
	spec := strings.TrimPrefix(value, "+")
	if strings.HasPrefix(spec, "^") {
		return "", false
	}
	src, to, ok := strings.Cut(spec, ":")
	if !ok || to == "" {
		return "", false
	}
	if strings.Count(src, "*") > 1 || strings.Count(to, "*") > 1 {
		return "?", true
	}
	before, after, star := strings.Cut(src, "*")
	if !star {
		return to, src == ref
	}
	if len(ref) < len(before)+len(after) || !strings.HasPrefix(ref, before) || !strings.HasSuffix(ref, after) {
		return "", false
	}
	captured := ref[len(before) : len(ref)-len(after)]
	return strings.Replace(to, "*", captured, 1), true
}

// LocalBranchExists is the refusal of tracking a remote branch whose local name is taken: nothing is moved or
// replaced, and no switch to the existing branch is made implicitly.
func LocalBranchExists(name string) Refusal {
	e, _ := Lookup(CodeLocalBranchExists)
	return e.refusal(shownName(name, strings.Replace(e.Format, "%s", "", 1)))
}

// RemoteNotTrackable is the refusal of a remote branch the view cannot be sure of the remote of, for one of the
// closed reasons above. The name is the short name of the line; the reason is kept whole and the name gives way.
func RemoteNotTrackable(name, why string) Refusal {
	if !slices.Contains(trackWhys, why) {
		panic("gitgraph: " + why + " is not a reason a remote branch cannot be tracked")
	}
	e, _ := Lookup(CodeRemoteNotTrackable)
	return e.refusal(shownName(name, strings.Replace(e.Format, "%s", "", 2)+why), why)
}

// parseNotTrackable finds the name and the reason in "<name> cannot be tracked: <reason>": the reason is the closed
// phrase at the end, so a name that holds ": " is still read whole.
func parseNotTrackable(text string) ([]string, bool) {
	for _, why := range trackWhys {
		if rest, ok := strings.CutSuffix(text, " cannot be tracked: "+why); ok && rest != "" {
			return []string{rest, why}, true
		}
	}
	return nil, false
}

// CreatedNotTracked is the failure of a tracking that made the branch and could not set its upstream: the branch
// exists, has no upstream and was not switched to. The two names share the cells the footer leaves them, the one
// of the new branch first, and the fact and its end are whole.
func CreatedNotTracked(name, upstream string) Refusal {
	e, _ := Lookup(CodeCreatedNotTracked)
	a, b := shareCells(subject(name), subject(upstream), ansi.StringWidth(strings.Replace(e.Format, "%s", "", 2)))
	return e.refusal(a, b)
}

// BranchTrackedAndSwitched is the success sentence of a tracking: `Created feat tracking origin/feat and switched to
// it`. The two names share the cells the line leaves them.
func BranchTrackedAndSwitched(name, upstream string) string {
	const format = "Created %s tracking %s and switched to it"
	a, b := shareCells(subject(name), subject(upstream), ansi.StringWidth(strings.Replace(format, "%s", "", 2)))
	return "Created " + a + " tracking " + b + " and switched to it"
}
