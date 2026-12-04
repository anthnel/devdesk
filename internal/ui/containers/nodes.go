package containers

import (
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// OC-86 (DEVDESK-973): the view recognizes the containers that are nodes of a local cluster. The
// cluster backend names one label key, the router builds a cluster.NodeRecognizer from it (with no
// I/O) and hands it over through WithClusterNodes; the list asks the engine for that label as one more
// field of the `ps` it already runs, and a container is a node only when the recognizer says so of
// the value it carries. Never by its name, its image or its network.

// nodeClusterCells bounds the name of the cluster in the footer line: a label is the container's own
// text.
const nodeClusterCells = 20

// WithClusterNodes returns the view with the recognizer of the cluster backend. The zero recognizer,
// which New gives, recognizes nothing and asks the engine for no label. The key goes into a `ps`
// template, so the view does not trust its caller: a key engine.ValidLabelKey refuses gives the zero
// recognizer, and no list fails on it.
func (m Model) WithClusterNodes(r cluster.NodeRecognizer) Model {
	if key := r.Key(); key != "" && !engine.ValidLabelKey(key) {
		r = cluster.NodeRecognizer{}
	}
	m.nodes = r
	return m
}

// clusterOf returns the cluster a container is a node of, from the value of the node label its list
// carried. A container whose labels were not read has none, and so is no node.
func (m Model) clusterOf(c docker.Container) (string, bool) {
	return m.nodes.ClusterOf(c.NodeLabel)
}

// nodeLine is the footer line of the selected container when it is a node: derived from the list in
// memory on every frame, with no message and no timer (Rule 128).
func (m Model) nodeLine() string {
	c := m.getSelectedContainer()
	if c == nil {
		return ""
	}
	name, ok := m.clusterOf(*c)
	if !ok {
		return ""
	}
	shown := displayCells(name, nodeClusterCells)
	if shown == "" {
		return ""
	}
	return "Node of cluster '" + shown + "'"
}

// noteLabelsRead logs, once per change, that the engine refused the label fields so the list was read
// without them: the view then recognizes no node, which is not the same as there being none. It
// returns the new value of labelsLost.
func (m Model) noteLabelsRead(read bool) bool {
	lost := m.nodes.Key() != "" && !read
	if lost && !m.labelsLost {
		log.Printf("ERROR [containers] list: labels unread, cluster nodes and Compose projects cannot be recognized")
	}
	return lost
}

// The sentences of the protection of a node (Rule 129: English US). None names the cluster tool
// (guard G10): a node is recognized by a label, and the cluster is deleted where clusters live.
const (
	// nodeRefusalTail ends the refusal of `D` on a node, after the name of its cluster: where to go
	// is the part the footer must never cut.
	nodeRefusalTail = " — delete the cluster from :clusters"
	// msgNodesOnly is the refusal of `D` on a selection or a project made only of nodes.
	msgNodesOnly = "Those containers are cluster nodes — delete their clusters from :clusters"
	// msgLabelsUnread is added to the confirmations of `D`, `P` and the lots while the labels are
	// unread: the view cannot tell a node from another container.
	msgLabelsUnread = "Cluster nodes cannot be recognized right now — check the list before you confirm."
	// skipClusterNode is the reason after `N skipped (...)` for a node, before `busy`.
	skipClusterNode = "cluster node"
	// clustersNamedMax is how many clusters a lot's sentence names before `and N more`.
	clustersNamedMax = 3
)

// isNode reports whether the recognizer says c is a node of a local cluster.
func (m Model) isNode(c docker.Container) bool {
	_, ok := m.clusterOf(c)
	return ok
}

// allNodes reports whether cs is not empty and holds nodes only.
func (m Model) allNodes(cs []docker.Container) bool {
	return len(cs) > 0 && !slices.ContainsFunc(cs, func(c docker.Container) bool { return !m.isNode(c) })
}

// nodeRefusal is `D`'s availability for one row: a node is deleted with its cluster, from
// :clusters, and the sentence says which cluster. Read by the header and by the handler.
func (m Model) nodeRefusal(c docker.Container) shortcut.Availability {
	name, ok := m.clusterOf(c)
	if !ok {
		return shortcut.Availability{}
	}
	shown := displayCells(name, nodeClusterCells)
	if shown == "" {
		return shortcut.Unavailable("Cluster node" + nodeRefusalTail) // nothing printable to quote, as nodeLine
	}
	return shortcut.Unavailable("Node of cluster '" + shown + "'" + nodeRefusalTail)
}

// unreadNote is the sentence the confirmations carry while the labels are unread, "" otherwise.
func (m Model) unreadNote() string {
	if m.labelsUnknown() {
		return ansi.Wrap(msgLabelsUnread, modalTextWidth, " ")
	}
	return ""
}

// labelsUnknown reports a recognizer that asked for the label and was not answered: the view then
// recognizes no node, which is not the same as there being none.
func (m Model) labelsUnknown() bool { return m.nodes.Key() != "" && m.labelsLost }

// withUnreadNote appends the unread-labels sentence to the text of a confirmation, as a paragraph.
func (m Model) withUnreadNote(text string) string {
	return paragraph(text, m.unreadNote())
}

// paragraph joins text and extra with a blank line; extra empty leaves text as it is.
func paragraph(text, extra string) string {
	if extra == "" {
		return text
	}
	return text + "\n\n" + extra
}

// nodeSentence is what the modal of `K` on one container says when it is a node: the container and
// its cluster, "" otherwise.
func (m Model) nodeSentence(c docker.Container) string {
	name, ok := m.clusterOf(c)
	if !ok {
		return ""
	}
	return ansi.Wrap(fmt.Sprintf("'%s' is a node of cluster '%s'.",
		displayCells(c.Name, nameDisplayCells), displayCells(name, nodeClusterCells)), modalTextWidth, " ")
}

// nodesNote is what the confirmation of `K` on several containers says about the nodes among them:
// how many, and of which clusters (the first three in order of appearance, then `and N more`). ""
// when none is a node.
func (m Model) nodesNote(cs []docker.Container) string {
	var clusters []string
	nodes := 0
	for _, c := range cs {
		name, ok := m.clusterOf(c)
		if !ok {
			continue
		}
		nodes++
		if shown := displayCells(name, nodeClusterCells); !slices.Contains(clusters, shown) {
			clusters = append(clusters, shown)
		}
	}
	if nodes == 0 {
		return ""
	}
	named := make([]string, 0, clustersNamedMax)
	for _, c := range clusters[:min(len(clusters), clustersNamedMax)] {
		named = append(named, "'"+c+"'")
	}
	list := strings.Join(named, ", ")
	if more := len(clusters) - len(named); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	if nodes == 1 {
		return ansi.Wrap("1 of them is a node of cluster "+list+".", modalTextWidth, " ")
	}
	word := "cluster"
	if len(clusters) > 1 {
		word = "clusters"
	}
	return ansi.Wrap(fmt.Sprintf("%d of them are nodes of %s %s.", nodes, word, list), modalTextWidth, " ")
}

// splitPruneTargets takes the nodes out of the stopped containers `P` froze and counts them: they
// are removed with their cluster, never by a prune.
func (m Model) splitPruneTargets(stopped []docker.Container) (targets []docker.Container, kept int) {
	for _, c := range stopped {
		if m.isNode(c) {
			kept++
			continue
		}
		targets = append(targets, c)
	}
	return targets, kept
}

// nodesKeptLine is `1 cluster node kept`, `2 cluster nodes kept`.
func nodesKeptLine(n int) string {
	if n == 1 {
		return "1 cluster node kept"
	}
	return fmt.Sprintf("%d cluster nodes kept", n)
}

// nothingToPruneText is what `P` says when no stopped container is left to remove.
func nothingToPruneText(kept int) string {
	if kept == 0 {
		return sharedcomponents.NothingToPrune
	}
	return sharedcomponents.NothingToPrune + " — " + nodesKeptLine(kept)
}
