package gitview

import (
	"strconv"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The branch part of the header: where HEAD is, which branch it tracks and how far it is from
// it. Everything here is derived from what the reads already returned, on every render, with no
// read of its own and no timer.

// The marks of the position against the upstream are the ones of the Git Status column of ws
// (`⇡1`, `⇣2`): one vocabulary for the same fact in the two places.
const (
	markAhead  = "⇡"
	markBehind = "⇣"
)

// tracking is where the current branch stands against its upstream.
type tracking struct {
	// Known says the branch was read: until then, and for a detached or an unborn HEAD, the
	// header says nothing.
	Known bool
	// Upstream is the name of the branch tracked, as git has it; "" when there is none.
	Upstream string
	// Remote is the remote the upstream lives on as the configuration spells it ("." for a local
	// branch), and RemoteKnown says the references told: the header of the status names the upstream
	// and not its remote, so a branch known only from the status has none.
	Remote      string
	RemoteKnown bool
	// Gone says the upstream is configured and no longer exists.
	Gone bool
	// What a push of the branch needs, known only from the references: the whole name of the upstream
	// (refs/remotes/origin/main), the reference it names on the remote (refs/heads/main), the remote a
	// plain push would use, and the subject of the tip. The status header gives none of them.
	UpstreamFull, UpstreamRef, PushRemote, Subject string
	// HasCounts says Ahead and Behind are known.
	HasCounts     bool
	Ahead, Behind int
}

// tracking reads the upstream and the counts of the current branch from the references, whose
// `%(upstream:track)` is where the story takes them (never `%(ahead-behind:)`, which needs git
// 2.41). A list capped at MaxRefs may not hold the current branch, and a list left over from
// before HEAD moved names another one: the header of the status, which names HEAD's branch with
// its counts, is the second source then.
func (m Model) tracking() tracking {
	if !m.haveHead || m.repoFail != nil || m.facts.Head.Detached || m.facts.Head.Unborn {
		return tracking{}
	}
	if m.refsRead {
		for _, r := range m.refs.Branches {
			// the list may be older than HEAD (a branch switched while the terminal was away and
			// a read of the references that failed): it speaks for HEAD only when it names it
			if r.Current && r.Name == m.facts.Head.Branch {
				return tracking{
					Known: true, Upstream: r.Upstream, Gone: r.Track.Gone, Remote: r.UpstreamRemote, RemoteKnown: true,
					UpstreamFull: r.UpstreamFull, UpstreamRef: r.UpstreamRef, PushRemote: r.PushRemote, Subject: r.Subject,
					HasCounts: r.Upstream != "" && !r.Track.Gone, Ahead: r.Track.Ahead, Behind: r.Track.Behind,
				}
			}
		}
	}
	if b := m.statusInfo.Branch; b.Head != "" && b.Head == m.facts.Head.Branch {
		// git prints the counts of a branch whose upstream exists: an upstream named with no
		// counts is one that is gone, as `%(upstream:track)` says `[gone]`
		return tracking{
			Known: true, Upstream: b.Upstream, Gone: b.Upstream != "" && !b.HasCounts,
			HasCounts: b.Upstream != "" && b.HasCounts, Ahead: b.Ahead, Behind: b.Behind,
		}
	}
	return tracking{}
}

// upstreamLabel is the Upstream line of the header: a dash while it is not known, `none` for a
// branch that tracks nothing, and the upstream's name, made drawable, with `(gone)` when it was
// deleted.
func (t tracking) upstreamLabel() string {
	switch {
	case !t.Known:
		return "-"
	case t.Upstream == "":
		return "none"
	case t.Gone:
		return components.Printable(t.Upstream) + " (gone)"
	}
	return components.Printable(t.Upstream)
}

// countsLabel is the Tracking line of the header: `⇡2 ⇣1`, both numbers always (a branch level
// with its upstream reads `⇡0 ⇣0`), a dash when there is nothing to count against.
func (t tracking) countsLabel() string {
	if !t.Known || !t.HasCounts {
		return "-"
	}
	return markAhead + strconv.Itoa(t.Ahead) + " " + markBehind + strconv.Itoa(t.Behind)
}

// detachedSentence is what the view says of a detached HEAD, in the header and in the footer.
func (m Model) detachedSentence() string {
	return "HEAD detached at " + shortHash(m.facts.Head.Commit)
}

// branchInfo is the Branch line of the header. A detached HEAD says its sentence, at Warn, and no
// branch is named; the header's column is a quarter of the terminal, so the sentence gives way to
// a shorter wording when it does not fit, and the footer keeps the whole of it.
func (m Model) branchInfo(keys []string) shortcut.HeaderInfo {
	if m.haveHead && m.repoFail == nil && m.facts.Head.Detached {
		short := shortHash(m.facts.Head.Commit)
		return shortcut.HeaderInfo{
			Key:   "Branch",
			Value: m.fit(keys, m.detachedSentence(), "detached at "+short, "detached "+short, "(detached)"),
			Style: theme.HeaderWarnValueStyle(),
		}
	}
	return shortcut.HeaderInfo{Key: "Branch", Value: m.branchLabel(), Style: theme.HeaderValueStyle}
}

// fit is the first wording that fits the room the header leaves a value, the last when none does.
// A view that was not sized has no limit.
func (m Model) fit(keys []string, words ...string) string {
	if m.width <= 0 {
		return words[0]
	}
	room := shortcut.HeaderValueWidth(m.width, keys)
	for _, w := range words {
		if ansi.StringWidth(w) <= room {
			return w
		}
	}
	return words[len(words)-1]
}
