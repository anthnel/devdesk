package clusters

import (
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// clustersLegend extends the activity legend with the states of a cluster. They live here and not in
// indicator/legend.go because this package is in guard G10's perimeter.
var clustersLegend = []indicator.LegendEntry{
	{State: indicator.Skipped, Label: "stopped (no node running)"},
	{State: indicator.Failed, Label: "partial (some nodes are not running)"},
	{State: indicator.Unknown, Label: "no node found"},
}

// nodesLegend is the legend at the nodes level: a node runs, or it is stopped.
var nodesLegend = []indicator.LegendEntry{
	{State: indicator.Skipped, Label: "stopped"},
}

// GetHelpContent returns the help for `?` (Rule 114). It cites only keys the view acts on.
func (m Model) GetHelpContent() help.Content {
	legend := clustersLegend
	if m.level == levelNodes {
		legend = nodesLegend
	}
	return help.Content{
		Title: "Clusters",
		Description: "The local Kubernetes clusters the cluster tool knows on the container engine in use, whether DevDesk created them or not, with the state of their nodes. " +
			":k8s is an alias of this view. It is not an analysis of Kubernetes manifests: that is in :sec. " +
			"This view lists only; creating and deleting a cluster are not available yet.",
		KeyBindings: []help.KeyBinding{
			{Key: keymap.New, Description: "Create a cluster. Not available yet: the key is greyed and the footer says why"},
			{Key: keymap.Delete, Description: "Delete the selected cluster. Not available yet: greyed with a row, and with no row it says no cluster is selected"},
			{Key: keymap.Copy, Description: "Copy the export line of the selected cluster's kubeconfig. Not available yet, with the same greying as delete"},
			{Key: "→", Description: "Open the nodes of the selected cluster. Greyed when no cluster is selected or the cluster has no node; the nodes come from the list already read, nothing is read again"},
			{Key: "esc", Description: "Go back from the nodes to the list of clusters, the cursor on that cluster. Greyed at the list"},
			{Key: ".", Description: "Cycle the sort column. Each press toggles asc/desc, then moves to the next column"},
			{Key: "/", Description: "Filter by name, origin or state; inside a cluster, by name, role or state"},
			{Key: "ctrl+r", Description: "Detect the cluster tool again and read the list"},
			{Key: "↑/↓", Description: "Move the selection"},
			{Key: keymap.CommandMode, Description: "Open command mode"},
			{Key: "?", Description: "Show this help"},
		},
		Sections: []help.Section{
			{
				Title: "Columns",
				Body: "Activity (first, untitled): the cluster's state as a glyph — see the legend below.\n" +
					"Name: the name of the cluster, as the tool and the container labels report it.\n" +
					"Origin: DevDesk when a kubeconfig that DevDesk writes (devdesk-<name>.yaml in ~/.kube) stands there, other when there is none, a dash when it could not be looked at. " +
					"It is a display and not a proof: anyone can create a file of that name, so nothing is decided from it.\n" +
					"Nodes: the nodes that run over the nodes the cluster has.\n" +
					"State: running (every node runs), stopped (none does) or partial (some do). A cluster the tool lists with no node is partial, with its own glyph.",
			},
			{
				Title: "Nodes",
				Body: "Press → on a cluster to list its nodes, the containers that run it. The list is the one already read, so opening a cluster reads nothing; ctrl+r reads it again.\n" +
					"Name: the container's name.\n" +
					"Role: control-plane (runs the cluster's API), worker (runs workloads), load-balancer (stands in front of several control planes), or a dash for a node with no role known to DevDesk.\n" +
					"State: running or stopped.\n" +
					"Ports: the ports the node publishes on this machine, address, port and protocol; a dash when it publishes none. Dropped first when the terminal is narrow.\n" +
					"ID: the first 12 characters of the container's identifier. Dropped first when the terminal is narrow.\n" +
					"The order of the nodes follows the sort column, Name by default. If a read finds that the cluster is gone, the view goes back to the list and says so.",
			},
			indicator.Legend(legend...),
			{
				Title: "Where the list comes from",
				Body: "The cluster tool and the labels of the containers on the engine named by app.container_engine, nothing else. " +
					"The list is read when the view opens and on ctrl+r, which also detects the cluster tool again — useful after installing it. " +
					"It is never read on a timer or automatically: a cluster stopped from another view shows as running until the next read.",
			},
			{
				Title: "Cluster tool",
				Body: "The header shows the path and the version of the cluster tool found on this machine, a dash when there is none. " +
					"A version that is not among the tested ones is said once per detection; nothing is refused for it.",
			},
		},
	}
}
