package gitview

import (
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
)

// The Branches level: the local branches, the remote branches and the tags, in that order, each
// with the commit it points at. A tag is shown, never acted on.

// refRow is one reference with its text made drawable.
type refRow struct {
	Ref      gitread.Ref
	typeName string
	name     string
	commit   string
	upstream string
	// tracking is the cell of the last column: how far a local branch is from its upstream, what
	// a symbolic remote reference points at, or the words that say a remote branch has no local
	// branch to match it.
	tracking string
}

// currentMark is the cell of the branch that is checked out.
const currentMark = "*"

// noCommitCell is the commit of a reference that ends at no commit (a tag of a tree).
const noCommitCell = "-"

// noLocalEquivalent says a remote branch has no local branch that tracks it or is named like it.
// The row has no action until the story that tracks a remote branch is delivered.
const noLocalEquivalent = "no local equivalent"

// trackedGone is the cell of a local branch whose upstream no longer exists.
const trackedGone = "gone"

func newRefRow(r gitread.Ref, noLocal bool) refRow {
	row := refRow{
		Ref:      r,
		name:     components.Printable(r.Name),
		upstream: components.Printable(r.Upstream),
		commit:   noCommitCell,
	}
	switch r.Kind {
	case gitread.RefBranch:
		row.typeName = "branch"
		row.tracking = branchTracking(r)
	case gitread.RefRemote:
		row.typeName = "remote"
		switch {
		case r.Symbolic != "":
			row.tracking = markPoints + components.Printable(strings.TrimPrefix(r.Symbolic, "refs/remotes/"))
		case noLocal:
			row.tracking = noLocalEquivalent
		}
	default:
		row.typeName = "tag"
	}
	// an annotated tag is shown with the commit it points at, not with its own object
	if r.Commit != "" {
		row.commit = shortHash(r.Commit)
	}
	return row
}

// markPoints leads the target of a symbolic reference (origin/HEAD).
const markPoints = "→ "

// branchTracking is `⇡n ⇣m` for a branch that has an upstream, both numbers always, or `gone`
// when the upstream was deleted; empty for a branch that tracks nothing.
func branchTracking(r gitread.Ref) string {
	switch {
	case r.Upstream == "":
		return ""
	case r.Track.Gone:
		return trackedGone
	}
	return markAhead + strconv.Itoa(r.Track.Ahead) + " " + markBehind + strconv.Itoa(r.Track.Behind)
}

// lacksLocalBranch reports, for each remote branch, whether no local branch matches it: one that
// tracks it, or one named like it without the name of the remote (`main` for `origin/main`, whatever
// the remote is called, a slash included). It
// claims nothing when the list of local branches is cut, since the branch that matches may be one
// the list does not hold. A symbolic reference (`origin/HEAD`) is never one.
func lacksLocalBranch(l gitread.RefList) map[string]bool {
	if hidden, _, _ := l.Hidden(); hidden > 0 {
		return nil
	}
	local := make(map[string]bool, len(l.Branches))
	tracked := make(map[string]bool, len(l.Branches))
	for _, b := range l.Branches {
		local[b.Name] = true
		if b.Upstream != "" {
			tracked[b.Upstream] = true
		}
	}
	out := map[string]bool{}
	for _, r := range l.Remotes {
		if r.Symbolic != "" || tracked[r.Name] {
			continue
		}
		if namedLikeALocalBranch(r.Name, local) {
			continue
		}
		out[r.Full] = true
	}
	return out
}

// namedLikeALocalBranch reports whether a local branch is named like the remote branch without
// the name of its remote. The name of the remote is not known and may hold a slash (`team/fork`),
// so every suffix after a slash is tried: at worst the view says nothing about a branch.
func namedLikeALocalBranch(remote string, local map[string]bool) bool {
	for i := 0; i < len(remote); i++ {
		if remote[i] == '/' && local[remote[i+1:]] {
			return true
		}
	}
	return false
}

func refColumns() []datatable.Column[refRow] {
	return []datatable.Column[refRow]{
		{
			Title: "", Sizing: datatable.SizingFixed, MinWidth: datatable.IconColumnWidth,
			Cell: func(r refRow) string {
				if r.Ref.Current {
					return currentMark
				}
				return ""
			},
		},
		{
			Title: "Type", Sizing: datatable.SizingFixed, MinWidth: 6,
			Cell:   func(r refRow) string { return r.typeName },
			Search: func(r refRow) string { return r.typeName },
		},
		{
			Title: "Name", Sizing: datatable.SizingContent, MinWidth: 12, Flex: 2,
			Cell:   func(r refRow) string { return r.name },
			Search: func(r refRow) string { return r.name },
		},
		{
			Title: "Commit", Sizing: datatable.SizingFixed, MinWidth: shortHashCells,
			Cell:   func(r refRow) string { return r.commit },
			Search: func(r refRow) string { return r.commit },
		},
		{
			Title: "Upstream", Sizing: datatable.SizingContent, MinWidth: 12, MaxWidth: 40, Optional: true, Flex: 1,
			Cell:   func(r refRow) string { return r.upstream },
			Search: func(r refRow) string { return r.upstream },
		},
		{
			Title: "Tracking", Sizing: datatable.SizingContent, MinWidth: 9, MaxWidth: 24,
			Cell:   func(r refRow) string { return r.tracking },
			Search: func(r refRow) string { return r.tracking },
		},
	}
}

func newBranchesTable() datatable.Model[refRow] {
	return datatable.New(datatable.Config[refRow]{Columns: refColumns(), SortColumn: -1})
}

// setRefs puts the references in the table, the cursor staying on the reference it was on.
func (m *Model) setRefs(l gitread.RefList) {
	var rows []refRow
	noLocal := lacksLocalBranch(l)
	for _, group := range [][]gitread.Ref{l.Branches, l.Remotes, l.Tags} {
		for _, r := range group {
			rows = append(rows, newRefRow(r, noLocal[r.Full]))
		}
	}
	m.refs = l
	keep := ""
	if row, ok := m.branches.Selected(); ok {
		keep = row.Ref.Full
	}
	m.branches.SetItems(rows)
	m.branches.Remeasure()
	followCursor(&m.branches, keep, func(r refRow) string { return r.Ref.Full })
}

// refsNote says how many references of a kind the list does not show.
func refsNote(l gitread.RefList) string {
	b, r, t := l.Hidden()
	hidden := b + r + t
	if hidden <= 0 {
		return ""
	}
	return "and " + strconv.Itoa(hidden) + " more references not shown"
}

// currentUpstream is the upstream of the checked out branch, "" when there is none, and whether
// it is known: the references say it, and the status header when the list of references does not
// hold the branch.
func (m Model) currentUpstream() (upstream string, known bool) {
	t := m.tracking()
	return t.Upstream, t.Known
}
