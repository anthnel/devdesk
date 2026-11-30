package clusters

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// maxNameCells cuts a cluster name in the footer line, so a long one leaves room for the count.
const maxNameCells = 40

// GetTitle names the view.
func (m Model) GetTitle() string { return theme.IconKubernetes + " Clusters" }

// GetIcon returns the view icon. The title carries it, as everywhere else.
func (m Model) GetIcon() string { return "" }

// GetHeaderInfo says how many clusters are on screen and which tool serves them.
//
// Both entries are always there, the tool's with a dimmed dash until the router has found one: a
// header that moves is unreadable. The count is that of the rows on screen, filter included, and
// "running" counts the clusters whose every node runs. The tool line holds a path, which is data: it
// is drawn as untrusted text, with the home directory folded.
func (m Model) GetHeaderInfo(_ string) []shortcut.HeaderInfo {
	visible := m.table.Visible()
	running := 0
	for _, row := range visible {
		if row.Cluster.State() == cluster.StateRunning {
			running++
		}
	}
	tool := shortcut.HeaderInfo{Key: cluster.ToolHeaderKey, Value: placeholder, Style: theme.DimStyle}
	if m.prereq != nil {
		if line := m.prereq.ToolLine(); line != "" {
			tool.Value, tool.Style = components.Printable(theme.FoldHome(line)), theme.HeaderValueStyle
		}
	}
	return []shortcut.HeaderInfo{
		{Key: "Clusters", Value: fmt.Sprintf("%d (%d running)", len(visible), running), Style: theme.HeaderValueStyle},
		tool,
	}
}

// GetShortcuts returns the header's shortcut column (Rules 130, 137, 138). The list is the same in
// every state; only the greying changes.
func (m Model) GetShortcuts() shortcut.Shortcuts {
	a := m.availability()
	return []shortcut.Shortcut{
		{Key: keymap.New, Description: "Create", Disabled: !a.Create.Enabled()},
		{Key: keymap.Delete, Description: "Delete", Disabled: !a.Delete.Enabled()},
		{Key: keymap.Copy, Description: "Copy export", Disabled: !a.Copy.Enabled()},
		{Key: ".", Description: "Sort"},
		{Key: "/", Description: "Filter"},
		{Key: "ctrl+r", Description: "Refresh"},
		{Key: "?", Description: "Help"},
	}
}

// GetFooterHeight budgets the footer (Rules 124, 136): the blank line, the message line, and the
// filter bar when it is visible.
func (m Model) GetFooterHeight() int { return 2 + m.table.FilterBar().ExtraHeight() }

// RenderFooter renders the lines below the viewport (Rule 124).
func (m Model) RenderFooter(width int) string {
	var parts []string
	if bar := m.table.FilterBar(); bar.IsVisible() {
		parts = append(parts, bar.View())
	}
	parts = append(parts, theme.EmptyLineBg(width), m.footer.View(width, m.status()))
	return strings.Join(parts, "\n")
}

// status is the derived line of the footer, with no timer (Rule 128). In this order: the load of an
// empty table, the engine that cannot be asked, a notice at level Error (what blocks, a tool that did
// not answer), the selected cluster in words, a notice at level Info. A ctrl+r on a table with nothing in
// it answers with the dot first, then with the state that comes back.
func (m Model) status() components.Status {
	if len(m.table.Items()) == 0 && (m.listing || !m.settled) {
		return components.Status{Text: "Loading clusters...", Activity: true}
	}
	if m.engineDown.Active() {
		return m.engineDown.Status()
	}
	var notice cluster.Notice
	if m.prereq != nil {
		notice = m.prereq.Notice()
	}
	if notice.Level == cluster.NoticeError {
		return components.Status{Text: notice.Text, Level: components.LevelError}
	}
	if row, ok := m.table.Selected(); ok {
		return components.Status{Detail: components.RowDetail{Glyph: indicator.Glyph(observedCluster(row), true), Lead: m.rowLine()}}
	}
	if notice.Level == cluster.NoticeInfo {
		return components.Status{Text: notice.Text}
	}
	return components.Status{}
}

// rowLine is what the footer says of the selected cluster: its name and how many of its nodes run.
// The name is untrusted text and is cut, so a long one leaves room for the count.
func (m Model) rowLine() string {
	row, ok := m.table.Selected()
	if !ok {
		return ""
	}
	name := theme.TruncateWidth(nameOf(row), maxNameCells)
	running, total := row.Cluster.RunningNodes()
	switch total {
	case 0:
		return name + " — no node found"
	case 1:
		return name + " — " + strconv.Itoa(running) + " of 1 node running"
	}
	return name + " — " + strconv.Itoa(running) + " of " + strconv.Itoa(total) + " nodes running"
}

// View is the Bubble Tea v2 face of Render: the content only.
func (m Model) View() tea.View { return tea.NewView(m.Render()) }

// Render renders the table, always (Rule 139): loading, a verdict that blocks, an engine that is down
// and a filter with no match are the footer's and the header's to say, never the body's.
func (m Model) Render() string { return m.table.View() }
