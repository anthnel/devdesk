package containers

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-57 (DEVDESK-872): `g` groups the list by Compose project. It is a display toggle, a
// sort and a footer line, nothing more: no group header row, no engine call, and the
// column sort the table holds is left alone, so a second `g` gives it back exactly.

// maxProjectCols bounds the project name in the footer line, so the counts after it stay
// readable when a label carries a long value.
const maxProjectCols = 40

// toggleGrouping turns the grouping on or off. The container under the cursor stays the
// selected one, wherever the new order puts it. An empty table records the toggle: the
// next list arrives grouped.
func (m Model) toggleGrouping() (tea.Model, tea.Cmd) {
	m.grouped = !m.grouped
	m.applyGrouping()
	return m, nil
}

// endGrouping leaves the grouping, for the keys that ask for another order (`.`).
func (m *Model) endGrouping() {
	if !m.grouped {
		return
	}
	m.grouped = false
	m.applyGrouping()
}

// applyGrouping gives the table the order m.grouped says, and puts the cursor back on the
// container that was selected, resolved by ID against the order now on screen.
func (m *Model) applyGrouping() {
	var id string
	if c := m.getSelectedContainer(); c != nil {
		id = c.ID
	}
	if m.grouped {
		m.containerTable.SetOrder(groupByProject)
	} else {
		m.containerTable.SetOrder(nil)
	}
	if id == "" {
		return
	}
	if at := slices.IndexFunc(m.containerTable.Visible(), func(c docker.Container) bool { return c.ID == id }); at >= 0 {
		m.containerTable.SetCursor(at)
	}
}

// groupKey is what a container is ordered by, computed once per container and per sort.
type groupKey struct {
	none    bool   // no project: last
	project string // lower-cased, through Printable like the column
	exact   string // the value itself, so two spellings of a project never interleave
	name    string // lower-cased
}

// groupByProject orders containers by project, then by name, both case-insensitively, the
// ones with no project last. It is stable: a tie keeps the order of the list. The keys are
// built once (Printable walks the whole label) and the comparison reads them.
func groupByProject(items []docker.Container) []docker.Container {
	keys := make([]groupKey, len(items))
	for i, c := range items {
		keys[i] = groupKey{
			none:    c.Project == "",
			project: strings.ToLower(sharedcomponents.Printable(c.Project)),
			exact:   c.Project,
			name:    strings.ToLower(c.Name),
		}
	}
	// Indices are sorted, not containers: a Container is a large struct and a sort swaps it often.
	idx := make([]int, len(items))
	for i := range idx {
		idx[i] = i
	}
	slices.SortStableFunc(idx, func(i, j int) int {
		a, b := keys[i], keys[j]
		if a.none != b.none {
			if a.none {
				return 1
			}
			return -1
		}
		return cmpStrings(a.project, b.project, a.exact, b.exact, a.name, b.name)
	})
	out := make([]docker.Container, len(items))
	for at, i := range idx {
		out[at] = items[i]
	}
	return out
}

// cmpStrings compares pairs of strings in order: the first pair that differs decides.
func cmpStrings(pairs ...string) int {
	for i := 0; i+1 < len(pairs); i += 2 {
		if c := strings.Compare(pairs[i], pairs[i+1]); c != 0 {
			return c
		}
	}
	return 0
}

// projectLine is the derived footer text while the list is grouped and the selected
// container belongs to a project: `shop — 3 of 4 running`. The total is the project's
// containers in the list in memory, whatever the filters hide, and a container runs when
// its State is "running". Empty otherwise. It is a state, not a message (Rule 128).
func (m Model) projectLine() string {
	c := m.getSelectedContainer()
	if !m.grouped || c == nil || c.Project == "" {
		return ""
	}
	name := sharedcomponents.Printable(c.Project)
	if name == "" {
		return ""
	}
	running, total := 0, 0
	for _, other := range m.containerTable.Items() {
		if other.Project != c.Project {
			continue
		}
		total++
		if other.State == "running" {
			running++
		}
	}
	return fmt.Sprintf("%s — %d of %d running", theme.TruncateWidth(name, maxProjectCols), running, total)
}
