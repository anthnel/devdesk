package clusters

import (
	"net/netip"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// idCells is how many characters of a container identifier the ID column shows, the short form every
// container tool uses.
const idCells = 12

// nodeRow is one node of the opened cluster. It is read from the rows of the clusters table, never from
// a read of its own.
type nodeRow struct{ Node cluster.Node }

// newNodeTable builds the nodes table: the activity column, then Name, Role, State, and the two columns
// that give way first, Ports and ID. It opens sorted by Name, like the clusters.
func newNodeTable() datatable.Model[nodeRow] {
	return datatable.New(datatable.Config[nodeRow]{
		Columns:    nodeColumns(),
		SortColumn: columnName,
	})
}

func nodeColumns() []datatable.Column[nodeRow] {
	return []datatable.Column[nodeRow]{
		datatable.IndicatorColumn(observedNode, restNodeIcon, restNodeStyle),
		{
			Title: "Name", Sizing: datatable.SizingContent, MinWidth: 12, MaxWidth: 48, Flex: 2,
			Cell:   nodeName,
			Less:   func(a, b nodeRow) bool { return strings.ToLower(nodeName(a)) < strings.ToLower(nodeName(b)) },
			Search: nodeName,
		},
		{
			Title: "Role", Sizing: datatable.SizingFixed, MinWidth: 13,
			Cell:   roleCell,
			Style:  func(r nodeRow) lipgloss.Style { return dimIf(roleCell(r) == placeholder) },
			Less:   func(a, b nodeRow) bool { return roleCell(a) < roleCell(b) },
			Search: roleText,
		},
		{
			Title: "State", Sizing: datatable.SizingFixed, MinWidth: 8,
			Cell:   nodeState,
			Style:  func(r nodeRow) lipgloss.Style { return indicator.Style(observedNode(r)) },
			Less:   func(a, b nodeRow) bool { return nodeState(a) < nodeState(b) },
			Search: nodeState,
		},
		{
			Title: "Ports", Sizing: datatable.SizingContent, MinWidth: 12, MaxWidth: 60, Optional: true,
			Cell:  portsCell,
			Style: func(r nodeRow) lipgloss.Style { return dimIf(portsCell(r) == placeholder) },
		},
		{
			Title: "ID", Sizing: datatable.SizingFixed, MinWidth: idCells, Optional: true,
			Cell:  idCell,
			Style: func(r nodeRow) lipgloss.Style { return dimIf(idCell(r) == placeholder) },
		},
	}
}

// observedNode is the activity glyph of a node row: a running node is at rest, a stopped one shows the
// skipped mark. A read is the view's own load and is never a node's activity.
func observedNode(r nodeRow) indicator.State {
	if r.Node.Running {
		return indicator.Idle
	}
	return indicator.Skipped
}

// restNodeIcon is what the activity column shows for a node at rest: a node is a container.
func restNodeIcon(nodeRow) string { return theme.IconContainer }

func restNodeStyle(nodeRow) lipgloss.Style { return theme.IconStyle(theme.IconRoleContainer) }

// nodeName is the name a node row is drawn, searched and sorted by: untrusted text made printable.
func nodeName(r nodeRow) string { return components.Printable(r.Node.Name) }

// roleText is the role as the cluster tool reports it, made printable; "" for a node with no role the
// view knows.
func roleText(r nodeRow) string { return components.Printable(string(r.Node.Role)) }

func roleCell(r nodeRow) string {
	if role := roleText(r); role != "" {
		return role
	}
	return placeholder
}

func nodeState(r nodeRow) string {
	if r.Node.Running {
		return "running"
	}
	return "stopped"
}

// portsCell lists the ports a node publishes on this machine, `127.0.0.1:41234/tcp, [::1]:80/tcp`. An
// address that is not valid is left out, never guessed: `80/tcp`.
func portsCell(r nodeRow) string {
	parts := make([]string, 0, len(r.Node.HostPorts))
	for _, hp := range r.Node.HostPorts {
		text := strconv.Itoa(int(hp.Port))
		if hp.Address.IsValid() {
			text = netip.AddrPortFrom(hp.Address, hp.Port).String()
		}
		if hp.Protocol != "" {
			text += "/" + hp.Protocol
		}
		parts = append(parts, text)
	}
	if len(parts) == 0 {
		return placeholder
	}
	return components.Printable(strings.Join(parts, ", "))
}

// idCell is the short form of the container identifier.
func idCell(r nodeRow) string {
	id := ansi.Truncate(components.Printable(r.Node.ContainerID), idCells, "")
	if id == "" {
		return placeholder
	}
	return id
}

// nodeLine is what the footer says of the selected node: its name, its role and whether it runs.
func (m Model) nodeLine() string {
	row, ok := m.nodeTable.Selected()
	if !ok {
		return ""
	}
	name := theme.TruncateWidth(nodeName(row), maxNameCells)
	if role := roleText(row); role != "" {
		return name + " — " + role + ", " + nodeState(row)
	}
	return name + " — " + nodeState(row)
}

// openNodes opens the nodes of the selected cluster. They come from the list already read: nothing is
// asked of the router or the tool, and a read in flight goes on.
func (m Model) openNodes() (tea.Model, tea.Cmd) {
	if open := m.availability().Open; !open.Enabled() {
		return m.refuse(open)
	}
	row, _ := m.table.Selected()
	m.level, m.openName = levelNodes, row.Cluster.Name
	m.nodeTable = newNodeTable()
	m.nodeTable.SetBlinkPhase(m.table.BlinkPhase())
	m.resize(m.width, m.height)
	m.fillNodes(row.Cluster)
	return m, nil
}

// closeNodes goes back to the clusters, the cursor on the cluster that was open. At the top level there
// is nowhere to go and nothing worth saying: the key is greyed, which says it before it is pressed.
func (m Model) closeNodes() (tea.Model, tea.Cmd) {
	if !m.availability().Close.Enabled() {
		return m, nil
	}
	m.leaveNodes()
	return m, nil
}

// leaveNodes returns to the clusters level without a word and forgets the nodes.
func (m *Model) leaveNodes() {
	m.level, m.openName = levelClusters, ""
	m.nodeTable.SetItems(nil)
}

// fillNodes puts the nodes of c in the nodes table, the cursor staying on the node it was on.
func (m *Model) fillNodes(c cluster.Cluster) {
	rows := make([]nodeRow, len(c.Nodes))
	for i, n := range c.Nodes {
		rows[i] = nodeRow{Node: n}
	}
	name := ""
	if row, ok := m.nodeTable.Selected(); ok {
		name = row.Node.Name
	}
	m.nodeTable.SetItems(rows)
	m.nodeTable.Remeasure()
	followCursor(&m.nodeTable, name, func(r nodeRow) string { return r.Node.Name })
}

// syncNodes follows a new list while a cluster is open: its nodes are read again from the new rows, and
// a cluster the list no longer holds takes the view back to the clusters with a word.
func (m *Model) syncNodes() tea.Cmd {
	if m.level != levelNodes {
		return nil
	}
	for _, row := range m.table.Items() {
		if row.Cluster.Name == m.openName {
			m.fillNodes(row.Cluster)
			return nil
		}
	}
	name := theme.TruncateWidth(components.Printable(m.openName), maxNameCells)
	m.leaveNodes()
	return m.footer.Info("Cluster '" + name + "' is no longer listed")
}

// followCursor puts the cursor of t back on the row named name (by key), when it is still shown.
func followCursor[T any](t *datatable.Model[T], name string, key func(T) string) {
	if name == "" {
		return
	}
	for i, row := range t.Visible() {
		if key(row) == name {
			t.SetCursor(i)
			return
		}
	}
}
