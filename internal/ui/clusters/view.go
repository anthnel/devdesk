package clusters

import (
	"fmt"
	"github.com/charmbracelet/x/ansi"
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

// GetTitle names the view, and the cluster when its nodes are open. The name is untrusted and is cut to
// maxNameCells, so a long one never widens the title line of the frame (Rule 116).
func (m Model) GetTitle() string {
	if m.form != nil {
		return formTitle()
	}
	title := theme.IconKubernetes + " Clusters"
	if m.level == levelNodes {
		title += " " + theme.IconChevronRight + " " + theme.TruncateWidth(components.Printable(m.openName), maxNameCells)
	}
	return title
}

// GetIcon returns the view icon. The title carries it, as everywhere else.
func (m Model) GetIcon() string { return "" }

// GetHeaderInfo says how many clusters are on screen and which tool serves them.
//
// Both entries are always there, the tool's with a dimmed dash until the router has found one: a
// header that moves is unreadable. The count is that of the rows on screen, filter included, and
// "running" counts the clusters whose every node runs. The tool entry holds the version alone, which is
// data: it is drawn as untrusted text.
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
		if words := m.prereq.ToolVersionWordings(); len(words) > 0 {
			tool.Value, tool.Style = m.fitHeader(words), theme.HeaderValueStyle
		}
	}
	return []shortcut.HeaderInfo{
		{Key: "Clusters", Value: fmt.Sprintf("%d (%d running)", len(visible), running), Style: theme.HeaderValueStyle},
		tool,
	}
}

// fitHeader is the first wording that fits the room the header leaves a value, an ellipsis when none
// does: a value cut by the header would read as another one. A view that was not sized has no limit.
func (m Model) fitHeader(words []string) string {
	room := shortcut.HeaderValueWidth(m.width, []string{"Clusters", cluster.ToolHeaderKey})
	for _, word := range words {
		if word = components.Printable(word); m.width <= 0 || ansi.StringWidth(word) <= room {
			return word
		}
	}
	return "…"
}

// GetShortcuts returns the header's shortcut column (Rules 130, 137, 138). The list is the same in
// every state and at both levels; only the greying changes.
func (m Model) GetShortcuts() shortcut.Shortcuts {
	if m.deleteModal != nil {
		return m.deleteModalShortcuts()
	}
	if m.copyChoice != nil {
		return m.copyChoiceShortcuts()
	}
	if m.powerChoice != nil {
		return m.powerChoiceShortcuts()
	}
	if m.form != nil {
		return m.formShortcuts()
	}
	a := m.availability()
	return []shortcut.Shortcut{
		{Key: keymap.New, Description: "Create", Disabled: !a.Create.Enabled()},
		{Key: keymap.Delete, Description: "Delete", Disabled: !a.Delete.Enabled()},
		{Key: keymap.Kill, Description: "Stop or start", Disabled: !a.Power.Enabled()},
		{Key: keymap.Copy, Description: "Copy export", Disabled: !a.Copy.Enabled()},
		{Key: "→", Description: "Open nodes", Disabled: !a.Open.Enabled()},
		{Key: "esc", Description: "Go back", Disabled: !a.Close.Enabled()},
		{Key: ".", Description: "Sort", Disabled: !a.Sort.Enabled()},
		{Key: "/", Description: "Filter"},
		{Key: "ctrl+r", Description: "Refresh"},
		{Key: "?", Description: "Help"},
	}
}

// GetFooterHeight budgets the footer (Rules 124, 136): the blank line, the message line, the filter bar
// of the level when it is visible, and the breadcrumb inside a cluster (Rule 123).
func (m Model) GetFooterHeight() int {
	if m.form != nil || m.deleteModal != nil || m.copyChoice != nil || m.powerChoice != nil {
		return 2 // the blank line and the message: the form is the whole viewport, the modal sits over the table
	}
	height := 2 + m.filterBar().ExtraHeight()
	if m.level == levelNodes {
		height++
	}
	return height
}

// RenderFooter renders the lines below the viewport (Rule 124): the breadcrumb under the table, the
// filter bar, the blank line and the message.
func (m Model) RenderFooter(width int) string {
	if m.form != nil {
		return theme.EmptyLineBg(width) + "\n" + m.footer.View(width, m.formStatus())
	}
	if m.deleteModal != nil || m.copyChoice != nil || m.powerChoice != nil { // no breadcrumb and no filter bar under a confirmation: the footer is two lines
		return theme.EmptyLineBg(width) + "\n" + m.footer.View(width, m.status())
	}
	var parts []string
	if m.level == levelNodes {
		parts = append(parts, m.renderBreadcrumb(width))
	}
	if bar := m.filterBar(); bar.IsVisible() {
		parts = append(parts, bar.View())
	}
	parts = append(parts, theme.EmptyLineBg(width), m.footer.View(width, m.status()))
	return strings.Join(parts, "\n")
}

// renderBreadcrumb is the trail under the table inside a cluster: Clusters, then the cluster. It is not
// navigable and the name is untrusted text.
func (m Model) renderBreadcrumb(width int) string {
	return theme.RenderTrail([]theme.TabItem{{Label: "Clusters"}, {Label: components.Printable(m.openName)}}, width)
}

// status is the derived line of the footer, with no timer (Rule 128). In this order: the load of an
// empty table, the engine that cannot be asked, a notice at level Error, the failure of an operation that
// was not read yet, a cluster that came back after a stop, what is being created or deleted, the selected row in words, a notice at level Info. A ctrl+r on a table with nothing in it answers with the
// dot first, then with the state that comes back.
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
	if line, ok := m.failureLine(); ok {
		return line
	}
	if line, ok := m.cameBackLine(); ok {
		return line
	}
	if line, ok := m.operationLine(); ok {
		return line
	}
	if detail, ok := m.selectedDetail(); ok {
		return components.Status{Detail: detail}
	}
	if notice.Level == cluster.NoticeInfo {
		return components.Status{Text: notice.Text}
	}
	return components.Status{}
}

// selectedDetail is what the footer says of the selected row of the level on screen, and whether there
// is a row. A cluster answers for its creation or its remembered failure first (components.DescribeRow),
// then for itself; a node says its own state, with the mark so a stopped one reads without its row in
// sight.
func (m Model) selectedDetail() (components.RowDetail, bool) {
	if m.level == levelNodes {
		row, ok := m.nodeTable.Selected()
		return components.RowDetail{Glyph: indicator.Glyph(observedNode(row), true), Lead: m.nodeLine()}, ok
	}
	row, ok := m.table.Selected()
	if !ok {
		return components.RowDetail{}, false
	}
	return components.DescribeRow(m.rowQuery(row)).Detail, true
}

// clusterLine is what the footer says of a cluster at rest: its name and how many of its nodes run. The
// name is untrusted text and is cut, so a long one leaves room for the rest.
func (m Model) clusterLine(row ClusterRow) string {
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

// rowLine is what the footer says of the selected row of the level on screen at rest: of a cluster, its
// name and how many of its nodes run; of a node, its name, its role and whether it runs.
func (m Model) rowLine() string {
	if m.level == levelNodes {
		return m.nodeLine()
	}
	row, ok := m.table.Selected()
	if !ok {
		return ""
	}
	return m.clusterLine(row)
}

// View is the Bubble Tea v2 face of Render: the content only.
func (m Model) View() tea.View { return tea.NewView(m.Render()) }

// Render renders the table of the level, always (Rule 139), or the confirmation of a deletion or the choice of `Y` in its place: loading, a verdict that blocks, an engine
// that is down and a filter with no match are the footer's and the header's to say, never the body's.
func (m Model) Render() string {
	if m.deleteModal != nil {
		return m.renderDeleteModal()
	}
	if m.copyChoice != nil {
		return m.renderCopyChoice()
	}
	if m.powerChoice != nil {
		return m.renderPowerChoice()
	}
	if m.form != nil {
		return m.form.view()
	}
	if m.level == levelNodes {
		return m.nodeTable.View()
	}
	return m.table.View()
}
