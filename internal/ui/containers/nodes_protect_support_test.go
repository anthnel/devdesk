package containers

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
)

// OC-86 (DEVDESK-973): a node of a local cluster is protected in :containers. Helpers shared by the
// nodes_*_test.go files that fix the protection (D, the selection, a Compose project, P, K, the
// unread labels, the help); the reading of the label is in nodes_read_test.go.
//
// What the protection is, written from the story and its decisions:
//
//   - `D` is greyed on a container the recognizer says is a node, by ONE availability the header
//     and the handler both read (Rule 130); pressing it says why at level Warn and asks the engine
//     nothing. A selection made only of nodes greys it too.
//   - A selection or a Compose project that holds nodes is deleted without them, and the
//     confirmation counts them as `skipped (cluster node)` (the node reason comes before `busy`).
//   - `P` leaves the stopped nodes alone and says how many it kept.
//   - `K` stays available on a node (every action of its state): the first modal and the
//     second confirmation of Kill name the cluster, and so do the confirmations of a lot that
//     holds nodes.
//   - When the engine refused the label field (`LabelsRead == false`) the view cannot tell a node
//     from another container: the confirmations of D, P and the lots say so.
//
// A false node (a container whose image carries the label) gets the same protection: an accepted
// risk. The sentences below are PROPOSED unless the story fixes them; each is one constant so an
// answer changes one line.
const (
	// wantNodeTail ends the refusal of `D` on a node; the name of the cluster comes before it.
	wantNodeTail = " — delete the cluster from :clusters"
	// wantNodesOnlyReason is the refusal of `D` on a selection made only of nodes, and of the
	// deletion of a project whose members are all nodes.
	wantNodesOnlyReason = "Those containers are cluster nodes — delete their clusters from :clusters"
	// wantLabelsUnreadNote is added to the confirmations of D, P and the lots when the labels were
	// not read.
	wantLabelsUnreadNote = "Cluster nodes cannot be recognized right now — check the list before you confirm."
)

// wantNodeRefusal is the Warn of `D` on a node of the named cluster.
func wantNodeRefusal(cluster string) string {
	return "Node of cluster '" + cluster + "'" + wantNodeTail
}

// wantNodeSentence is the sentence a modal of `K` adds for one container.
func wantNodeSentence(name, cluster string) string {
	return "'" + name + "' is a node of cluster '" + cluster + "'."
}

// protCtr is a container with a Compose project ("" for none) and the value of the node label.
func protCtr(short, name, state, project, label string) docker.Container {
	c := scopeCtr(short, name, state, project)
	c.NodeLabel = label
	return c
}

// protRows are the containers of the protection tests, in the order of the table (which is the
// alphabetical order of their names): three nodes of `dev` (bravo and india run, charlie is
// stopped), two nodes of `test` (delta is paused, juliet runs) and four containers that are not
// nodes. No name is a substring of another or of a word a modal draws.
func protRows() []docker.Container {
	return []docker.Container{
		protCtr("a1a1a1a1a1a1", "alpha", "running", "", ""),
		protCtr("b2b2b2b2b2b2", "bravo", "running", "", "dev"),
		protCtr("c3c3c3c3c3c3", "charlie", "exited", "", "dev"),
		protCtr("d4d4d4d4d4d4", "delta", "paused", "", "test"),
		protCtr("e5e5e5e5e5e5", "echo", "created", "", ""),
		protCtr("f6f6f6f6f6f6", "foxtrot", "exited", "", ""),
		protCtr("a7a7a7a7a7a7", "golf", "running", "", ""),
		protCtr("b8b8b8b8b8b8", "india", "running", "", "dev"),
		protCtr("c9c9c9c9c9c9", "juliet", "running", "", "test"),
	}
}

// protNamed returns the rows of protRows called names, in table order.
func protNamed(names ...string) []docker.Container {
	var out []docker.Container
	for _, r := range protRows() {
		for _, n := range names {
			if r.Name == n {
				out = append(out, r)
			}
		}
	}
	return out
}

// protModel is the view with the recognizer of the fake backend, holding rows (protRows by
// default), every state filter on, the labels read.
func protModel(t *testing.T, rows ...docker.Container) Model {
	t.Helper()
	if len(rows) == 0 {
		rows = protRows()
	}
	return nodeModel(t, rows...)
}

// prose is text as running text: the border of a modal dropped, the lines joined by a space, the
// runs of blanks folded, so a sentence a modal wrapped over several lines reads as one.
func prose(text string) string {
	var parts []string
	for _, line := range strings.Split(ansi.Strip(text), "\n") {
		parts = append(parts, strings.Trim(line, "│┌┐└┘╭╮╰╯─ "))
	}
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}

// openProse is the open modal, whatever its type, as running text.
func openProse(t *testing.T, m Model) string {
	t.Helper()
	return prose(openModalText(t, m))
}

// wantClean fails when text holds an escape sequence, a bidi mark or a line feed: what an
// engine text must never carry to the screen.
func wantClean(t *testing.T, where, text string) {
	t.Helper()
	if strings.ContainsAny(text, "\x1b\u202e\u202d\u2066\u2067\n") || ansi.Strip(text) != text {
		t.Errorf("%s = %q holds an escape sequence, a bidi mark or a line feed", where, text)
	}
}

// lookalike is a container that has the name and the image of a node and not its label: it is not a
// node, so nothing that protects nodes may touch it.
func lookalike(short, state string) docker.Container {
	c := protCtr(short, "dev-control-plane", state, "", "")
	c.Image = "kindest/node:v1.31.0"
	return c
}
