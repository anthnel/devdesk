package clusters

import (
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// observedCluster is the activity glyph of a row at rest (Rule 125): a running cluster shows its own
// icon, a stopped one the skipped mark, a partial one the failed mark (it is the state that asks for
// an action), and one the tool lists with no node the unknown mark: it is not "stopped".
func observedCluster(r ClusterRow) indicator.State {
	if len(r.Cluster.Nodes) == 0 {
		return indicator.Unknown
	}
	switch r.Cluster.State() {
	case cluster.StateStopped:
		return indicator.Skipped
	case cluster.StatePartial:
		return indicator.Failed
	}
	return indicator.Idle
}

// restIcon is what the activity column shows for a cluster at rest.
func restIcon(ClusterRow) string { return theme.IconKubernetes }

// restStyle colours restIcon with the container role: a node is a container.
func restStyle(ClusterRow) lipgloss.Style { return theme.IconStyle(theme.IconRoleContainer) }

// stateStyle gives the State word the colour of the glyph, so a row has one colour source.
func stateStyle(r ClusterRow) lipgloss.Style { return indicator.Style(observedCluster(r)) }

// ActivityTables returns the read-only face of the view's tables, keyed by the name the
// activity-column guard (internal/app) knows them by.
func (m Model) ActivityTables() map[string]datatable.ActivityTable {
	return map[string]datatable.ActivityTable{"clusters": &m.table, "clusters/nodes": &m.nodeTable}
}

// WantsBlink is the router's BlinkingView hook: true while the footer shows the loading dot, whichever
// footer is on screen (the form's or the list's).
func (m Model) WantsBlink() bool { return m.footerStatus().Activity }
