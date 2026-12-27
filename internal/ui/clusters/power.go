package clusters

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The gesture of OC-70 (DEVDESK-888): `K` opens a choice of what the state of the selected cluster allows.
// Picking `Stop cluster` or `Start cluster` is the confirmation (a stop is reversible and Cancel had the
// focus), and the answer of that choice is the one place that builds a confirmedPower (handlePowerPicked,
// guard G14b). `Delete cluster` never deletes: it opens the confirmation of `D`, which asks for the name again.

// The buttons of the choice. Cancel is added by the modal and always last.
const (
	buttonStopCluster   = "Stop cluster"
	buttonStartCluster  = "Start cluster"
	buttonDeleteCluster = "Delete cluster"
)

// The lines of the message, nothing in them names the cluster tool (G10). Each is on a line of its own, since
// the modal folds nothing: they are at most 70 cells, so the frame stays within 78.
const (
	msgPowerOriginUnknown = "DevDesk cannot tell who created this cluster — check it is yours."
	msgPausedNode         = "A paused node blocks stop and start — resume it from :containers."
	msgStopEffect         = "Stop keeps the cluster and its data; its workloads stop until started."
	msgStopFrees          = "It frees the CPU and memory its nodes use."
	msgStartEffect        = "Start brings its node back and waits until its API server answers."
	msgStartPods          = "Its pods can take a minute or two to be ready."
	msgStartEffectSeveral = "Start brings its nodes back and waits until its API server answers."
	msgStartPodsSeveral   = "Its nodes and pods can take a minute or two to be ready."
	msgSeveralPlanes      = "Stop and start do not handle a cluster of several control planes."
	msgOtherRoles         = "A node of this cluster has a role stop and start do not handle."
	msgTooManyNodes       = "Stop and start handle up to %d %s; this cluster has %d."
	msgBothDirections     = "Start brings the stopped nodes back; Stop stops the running ones."
)

// powerTarget is what the choice froze when it opened: the row as it was then, the text drawn from it, and the
// number of this opening. The cursor, the list and the registry may all change while the choice is open; none
// of them changes what is stopped, started or sent to the confirmation of a deletion.
type powerTarget struct {
	row        ClusterRow
	title      string
	buttons    []string        // the actions, without Cancel
	lines      []string        // the message, in order of priority: the effect or the reason, the origin, the rest
	backend    cluster.Backend // the one that answered when the choice opened: the stop or the start is asked of it
	generation uint64
}

// powerGeneration numbers the openings of the choice for the whole package, as deleteGeneration does for the
// confirmation: an answer in flight from a choice that was closed cannot be taken for the answer of one opened
// afterwards on a cluster of the same name, in this view or in one the router built again. It moves only in
// Update and is never 0.
var powerGeneration atomic.Uint64

// nextPowerGeneration returns the number of a new opening. Update only (Rule 110).
func nextPowerGeneration() uint64 { return powerGeneration.Add(1) }

// clusterPowerPickedMsg is the answer of the choice with the number of its opening, and clusterPowerCancelledMsg
// its giving up. The choice itself answers with messages that carry no number.
type clusterPowerPickedMsg struct {
	generation uint64
	label      string
}

type clusterPowerCancelledMsg struct{ generation uint64 }

// caps is what the router's last answer says the backend can do, nothing before it comes.
func (m Model) caps() cluster.Capabilities {
	if m.prereq == nil {
		return cluster.Capabilities{}
	}
	return m.prereq.Caps
}

// hasPaused reports whether the engine holds a node of the cluster paused: it does not run, and a stop or a
// start refuses it.
func hasPaused(c cluster.Cluster) bool {
	return slices.ContainsFunc(c.Nodes, func(n cluster.Node) bool { return n.Paused })
}

// canPower reports whether the backend can stop and start this cluster: it declares both operations, the
// cluster is within the number of nodes it handles (read from its capabilities) and no node is paused.
func (m Model) canPower(c cluster.Cluster) bool {
	return m.caps().CanStopStart(cluster.ShapeOfNodes(c.Nodes)) && !hasPaused(c)
}

// countNoun is noun as it follows the number n: "1 node", "3 nodes".
func countNoun(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}

// powerReason is the line that says why canPower refused this cluster.
func (m Model) powerReason(c cluster.Cluster) string {
	switch m.caps().PowerRefusalFor(cluster.ShapeOfNodes(c.Nodes)) {
	case cluster.PowerNoNode:
		return reasonNoNodes + "."
	case cluster.PowerSeveralControlPlanes:
		return msgSeveralPlanes
	case cluster.PowerOtherRoles:
		return msgOtherRoles
	case cluster.PowerTooManyNodes:
		limit := m.caps().PowerMaxNodes
		return fmt.Sprintf(msgTooManyNodes, limit, countNoun(limit, "node"), len(c.Nodes))
	case cluster.PowerFits:
		if hasPaused(c) {
			return msgPausedNode
		}
	}
	// The backend declares no stop and start: `K` is greyed before a choice can open.
	return cluster.ReasonStopNotOffered + "."
}

// newPowerTarget freezes a row and draws the choice for it. The actions follow the state; a cluster that cannot
// be stopped keeps `Delete cluster` and says why. `Delete cluster` is offered wherever `D` is lit.
func (m Model) newPowerTarget(row ClusterRow) powerTarget {
	c := row.Cluster
	state := c.State()
	title := "Cluster '" + theme.TruncateWidth(components.Printable(c.Name), copiedNameCells) + "' — " + string(state)
	if running, total := c.RunningNodes(); state == cluster.StatePartial && total > 0 {
		title += ", " + strconv.Itoa(running) + " of " + strconv.Itoa(total) + " nodes running"
	}
	var origin string
	switch row.Origin {
	case cluster.OriginOther:
		origin = msgNotCreatedHere
	case cluster.OriginUnknown:
		origin = msgPowerOriginUnknown
	}
	// withOrigin puts the origin second, after the effect or the reason, and leaves a cluster of DevDesk's alone.
	withOrigin := func(first string, rest ...string) []string {
		lines := []string{first}
		if origin != "" {
			lines = append(lines, origin)
		}
		return append(lines, rest...)
	}
	var buttons, lines []string
	switch {
	case m.canPower(c):
		switch state {
		case cluster.StateRunning:
			buttons, lines = []string{buttonStopCluster}, withOrigin(msgStopEffect, msgStopFrees)
		case cluster.StateStopped:
			effect, pods := msgStartEffect, msgStartPods
			if len(c.Nodes) > 1 {
				effect, pods = msgStartEffectSeveral, msgStartPodsSeveral
			}
			buttons, lines = []string{buttonStartCluster}, withOrigin(effect, pods)
		default:
			buttons, lines = []string{buttonStartCluster, buttonStopCluster}, withOrigin(msgBothDirections)
		}
	default:
		lines = withOrigin(m.powerReason(c))
	}
	if m.deleteAvailabilityFor(c.Ref).Enabled() {
		buttons = append(buttons, buttonDeleteCluster)
	}
	return powerTarget{row: row, title: title, buttons: buttons, lines: lines, backend: m.backend, generation: nextPowerGeneration()}
}

// newPowerChoice builds the modal. The message keeps as many lines as the height the router gave holds, dropping
// the last first and never going below one: the effect or the reason is always there.
func (m Model) newPowerChoice(t powerTarget) *components.ChoiceModal {
	for n := len(t.lines); ; n-- {
		modal := components.NewChoiceModal(t.title, strings.Join(t.lines[:max(n, 1)], "\n"), t.buttons...)
		if n <= 1 || m.height <= 0 || lipgloss.Height(modal.View()) <= m.height {
			return modal
		}
	}
}

// openPowerChoice is `K`. It reads the availability the header reads (Rule 130) and, when the key is lit,
// freezes the row and opens the choice. It reads no file and asks nothing of the backend.
func (m Model) openPowerChoice() (tea.Model, tea.Cmd) {
	if a := m.availability().Power; !a.Enabled() {
		return m.refuse(a)
	}
	row, _ := m.table.Selected()
	target := m.newPowerTarget(row)
	m.powerTarget = &target
	m.powerChoice = m.newPowerChoice(target)
	return m, nil
}

// toPowerChoice hands a key to the choice and gives its answer the number of the opening.
func (m Model) toPowerChoice(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.powerChoice, cmd = m.powerChoice.Update(msg)
	if cmd == nil {
		return m, nil
	}
	generation := m.powerTarget.generation
	return m, func() tea.Msg {
		switch answer := cmd().(type) {
		case components.ChoiceModalPickedMsg:
			return clusterPowerPickedMsg{generation: generation, label: answer.Label}
		case components.ChoiceModalCancelledMsg:
			return clusterPowerCancelledMsg{generation: generation}
		default:
			return answer
		}
	}
}

// closePowerChoice closes the choice and forgets what it froze.
func (m Model) closePowerChoice() Model {
	m.powerChoice, m.powerTarget = nil, nil
	return m
}

// handlePowerCancelled closes the choice that was opened with the number of the answer; any other answer is
// not for the choice that is open.
func (m Model) handlePowerCancelled(msg clusterPowerCancelledMsg) (tea.Model, tea.Cmd) {
	if m.powerTarget == nil || msg.generation != m.powerTarget.generation {
		return m, nil
	}
	return m.closePowerChoice(), nil
}

// listedAsDescribed returns the row of the last list in memory that is the cluster the choice described, and
// whether there is one. The name proves nothing (a cluster deleted and created again under it is another
// cluster), so everything the choice or the confirmation said about the cluster is compared: its origin, its
// state, its number of nodes, whether one is paused and the containers that are its nodes. A homonym that
// DevDesk created again with the same containers cannot be told apart by what the list holds (written limit,
// `clusters.md`).
func (m Model) listedAsDescribed(t powerTarget) (ClusterRow, bool) {
	for _, row := range m.table.Items() {
		if row.Cluster.Ref != t.row.Cluster.Ref {
			continue
		}
		same := row.Origin == t.row.Origin &&
			len(row.Cluster.Nodes) == len(t.row.Cluster.Nodes) &&
			row.Cluster.State() == t.row.Cluster.State() &&
			hasPaused(row.Cluster) == hasPaused(t.row.Cluster) &&
			sameContainers(row.Cluster, t.row.Cluster)
		return row, same
	}
	return ClusterRow{}, false
}

// sameContainers reports whether two readings of a cluster hold the same container identifiers, whatever the
// order of the nodes.
func sameContainers(a, b cluster.Cluster) bool {
	ids := func(c cluster.Cluster) []string {
		out := make([]string, len(c.Nodes))
		for i, n := range c.Nodes {
			out[i] = n.ContainerID
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(ids(a), ids(b))
}

// warnPowerChanged says, at Warn, that the cluster is not the one the choice described. The footer is set on the
// model the caller returns, which is why this has a pointer receiver.
func (m *Model) warnPowerChanged(t powerTarget) tea.Cmd {
	return m.footer.Warn("Cluster '" + components.Printable(t.row.Cluster.Name) + "' changed — open the choice again")
}

// handlePowerPicked is the answer of the choice: the one place that builds a confirmedPower outside the tests
// (guard G14b). It takes the answer only when the choice is open and the answer carries the number of this
// opening, and only for a button the choice offered. It reads the availability again on the cluster the choice
// froze: whatever stands in the way now is said at Warn and nothing starts. Then it compares the frozen row with
// the one of the same name in the last list. The target is never read again from the cursor.
func (m Model) handlePowerPicked(msg clusterPowerPickedMsg) (tea.Model, tea.Cmd) {
	if m.powerChoice == nil || m.powerTarget == nil || msg.generation != m.powerTarget.generation {
		return m, nil
	}
	target := *m.powerTarget
	m = m.closePowerChoice()
	if !slices.Contains(target.buttons, msg.label) {
		return m, nil
	}
	ref := target.row.Cluster.Ref
	op := cluster.OpStop
	switch msg.label {
	case buttonDeleteCluster:
		return m.continueToDeletion(target)
	case buttonStartCluster:
		op = cluster.OpStart
	}
	if a := m.powerAvailabilityFor(ref); !a.Enabled() {
		return m.refuse(a)
	}
	current, same := m.listedAsDescribed(target)
	// The backend asked is the one of the opening, and what it can stop is read again from the capabilities in
	// force now and the cluster as it is listed now.
	if !same || m.backend != target.backend || !m.canPower(current.Cluster) {
		return m, m.warnPowerChanged(target)
	}
	return m.startPower(confirmedPower{backend: m.backend, name: ref, op: op})
}

// continueToDeletion is `Delete cluster`: the availability of `D` on the frozen cluster, the same comparison
// with the last list, then the confirmation that asks for the name. Nothing is deleted here.
func (m Model) continueToDeletion(t powerTarget) (tea.Model, tea.Cmd) {
	if a := m.deleteAvailabilityFor(t.row.Cluster.Ref); !a.Enabled() {
		return m.refuse(a)
	}
	if _, same := m.listedAsDescribed(t); !same {
		return m, m.warnPowerChanged(t)
	}
	return m.openDeleteConfirmation(m.deleteTargetOf(t.row))
}

// resizePowerChoice builds the choice again for the new size, since the number of lines of the message depends
// on the height, and keeps the focus where the user put it.
func (m *Model) resizePowerChoice() {
	focus := m.powerChoice.Focus()
	m.powerChoice = m.newPowerChoice(*m.powerTarget)
	m.powerChoice.SetFocus(focus)
}

// powerChoiceShortcuts is the header while the choice is open: a mode (Rule 130), where enter says what it does
// with the focus where it is. On `Delete cluster` it says Continue: it opens a confirmation, it deletes nothing.
func (m Model) powerChoiceShortcuts() shortcut.Shortcuts {
	enter := shortcut.Shortcut{Key: "enter", Description: "Cancel"}
	if labels := m.powerChoice.Choices(); m.powerChoice.Focus() < len(labels) {
		enter.Description = labels[m.powerChoice.Focus()]
		if enter.Description == buttonDeleteCluster {
			enter.Description = "Continue"
		}
	}
	return shortcut.Shortcuts{enter, {Key: "esc", Description: "Cancel"}, {Key: "←→", Description: "Choose"}}
}

// renderPowerChoice places the choice in the zone the router gives the view.
func (m Model) renderPowerChoice() string {
	modal := m.powerChoice.View()
	if m.height <= 0 {
		return modal
	}
	return lipgloss.Place(m.usableWidth(), m.height, lipgloss.Center, lipgloss.Center, modal,
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)))
}
