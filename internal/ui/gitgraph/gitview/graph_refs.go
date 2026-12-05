package gitview

import (
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// The references of the Graph level: the branches, the remote branches and the tags that end at a
// commit, and HEAD. They come from gitread.ReadRefs (never from `%D` of the log), joined to the
// commits by hash in the view, so a commit read before its references shows none until they
// answer (relabelCommits).

// maxRefsCells caps the cell of the references: a commit with many names shows the first ones
// that fit and `+N` for the rest. The filter still sees every name.
const maxRefsCells = 32

// refsStyle is the weight of the cell: the column keeps the colours of the table, so a theme
// needs nothing new (Rule 122: the cell is plain text, the style is applied after it is cut).
var refsStyle = lipgloss.NewStyle().Bold(true)

// decorator knows what ends at each commit and where HEAD is.
type decorator struct {
	byCommit map[string][]gitread.Ref
	// headCommit is the commit HEAD resolves to, "" when unknown or unborn.
	headCommit string
	// headBranch is the branch HEAD is on, "" when it is detached or unknown.
	headBranch string
	detached   bool
}

// decorator reads HEAD from its own read when it has answered, and from the reference list
// (the branch that is checked out) until then.
func (m Model) decorator() decorator {
	d := decorator{byCommit: m.refs.ByCommit()}
	switch {
	case m.haveHead:
		d.headCommit, d.headBranch, d.detached = m.facts.Head.Commit, m.facts.Head.Branch, m.facts.Head.Detached
	default:
		for _, r := range m.refs.Branches {
			if r.Current {
				d.headCommit, d.headBranch = r.Commit, r.Name
				break
			}
		}
	}
	return d
}

// names are the labels of the references that end at a commit, drawable and in the order HEAD,
// local branches, remote branches, tags. A tag says so (`tag: v1`), as git does, since a name with
// a slash is a branch as often as a remote one. A symbolic reference (`origin/HEAD`) is an alias
// of a name that is listed itself and is left out.
func (d decorator) names(hash string) []string {
	var out []string
	atHead := hash != "" && hash == d.headCommit
	switch {
	case atHead && d.detached:
		out = append(out, "HEAD")
	case atHead && d.headBranch != "":
		out = append(out, "HEAD -> "+components.Printable(d.headBranch))
	}
	for _, r := range d.byCommit[hash] {
		if r.Symbolic != "" {
			continue
		}
		name := components.Printable(r.Name)
		switch {
		case r.Kind == gitread.RefTag:
			name = "tag: " + name
		case r.Kind == gitread.RefBranch && atHead && !d.detached && r.Name == d.headBranch:
			continue // said by `HEAD -> name`
		}
		out = append(out, name)
	}
	return out
}

// refsLabel joins the names with commas in at most budget cells. When they do not all fit, the
// last ones are replaced by ` +N`, N being how many are left out; the first name is always
// there, cut with an ellipsis if it alone is too wide. Widths are the table's (x/ansi, by grapheme), so a
// name in a wide script is counted as the terminal draws it.
func refsLabel(names []string, budget int) string {
	if len(names) == 0 {
		return ""
	}
	for k := len(names); k >= 1; k-- {
		s := strings.Join(names[:k], ", ") + moreSuffix(len(names)-k)
		if ansi.StringWidth(s) <= budget {
			return s
		}
	}
	suffix := moreSuffix(len(names) - 1)
	return cutCells(names[0], budget-ansi.StringWidth(suffix)) + suffix
}

func moreSuffix(n int) string {
	if n <= 0 {
		return ""
	}
	return " +" + strconv.Itoa(n)
}
