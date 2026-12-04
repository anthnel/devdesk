package containers

import (
	"log"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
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
