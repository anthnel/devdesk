package clusters

import (
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// The reasons a key is refused, as named constants: the header reads them to grey the key, the handler
// reads them to refuse, and the tests read them to check the two agree (Rule 130). The sentences of
// `N` come from the cluster package and the engine layer.
const (
	reasonNoCluster = "No cluster selected"
	// reasonUnsafeName is what a deletion of a cluster whose name does not pass the rule says.
	reasonUnsafeName   = "DevDesk cannot delete a cluster with this name"
	reasonNoKubeconfig = "DevDesk has no kubeconfig for this cluster"
	// The two operations that hold a name: `D` is refused for a cluster that is still being created and for
	// one that is already being deleted, whatever the context (the cluster lives on the engine).
	reasonBeingCreated = "This cluster is still being created — wait for the creation to end"
	// reasonBeingCancelled is the creation that was asked to stop: the tool is being killed and what it made
	// deleted, so a deletion now would race the one that runs (OC-64).
	reasonBeingCancelled  = "This cluster's creation is being cancelled — wait for it to end"
	reasonBeingDeleted    = "This cluster is already being deleted"
	reasonBeingStopped    = "This cluster is being stopped — wait for it to end"
	reasonBeingStarted    = "This cluster is being started — wait for it to end"
	reasonPowerUnsafeName = "DevDesk cannot act on a cluster with this name"

	// reasonDetecting is what `N` says before the router has answered: creating needs the backend
	// and the capabilities of that answer, so until it comes there is nothing to create with. It
	// lasts at most the detection (10 s).
	reasonDetecting = "The cluster tool is still being detected"

	// The drill (OC-62b): → needs a cluster that has nodes, esc and ← need to be inside one, and D and Y
	// act on a cluster, so inside one they say to go back first.
	reasonNoNodes       = "This cluster has no node"
	reasonInsideCluster = "Already inside a cluster"
	reasonTopLevel      = "Already at the top level"
	reasonGoBack        = "Go back to the list of clusters first"
)

// msgReading is what ctrl+r says while a read is in flight (Info: nothing failed, nothing was refused).
const msgReading = "Already reading the clusters"

// availability is what the state of the view and the selected row permit, computed once and read by
// both halves of the view: one field per key, an empty reason meaning available, so the greying and the
// refusal cannot disagree. The keys are the same at both levels and only the greying changes (Rule 130).
type availability struct {
	Create, Delete, Copy, Power shortcut.Availability
	// Open and Close are the drill: → opens the nodes of the selected cluster, esc goes back.
	Open, Close shortcut.Availability
	// Sort is always available: both tables sort. It is a field so the header and the handler read it
	// the same way as the others.
	Sort shortcut.Availability
}

func (m Model) availability() availability {
	return availability{
		Create: m.createAvailability(),
		Delete: m.deleteAvailability(),
		Copy:   m.copyAvailability(),
		Power:  m.powerAvailability(),
		Open:   m.openAvailability(),
		Close:  m.closeAvailability(),
	}
}

// openAvailability is the one computation of →: inside a cluster there is nothing under a node, then a
// row is needed, and a cluster the tool lists with no node has none to show.
func (m Model) openAvailability() shortcut.Availability {
	if m.level == levelNodes {
		return shortcut.Unavailable(reasonInsideCluster)
	}
	row, ok := m.table.Selected()
	switch {
	case !ok:
		return shortcut.Unavailable(reasonNoCluster)
	case len(row.Cluster.Nodes) == 0:
		return shortcut.Unavailable(reasonNoNodes)
	}
	return shortcut.Availability{}
}

// closeAvailability is the one computation of esc. At the top level there is nowhere to go, and the
// key says nothing when pressed: it is greyed, which says it before.
func (m Model) closeAvailability() shortcut.Availability {
	if m.level == levelClusters {
		return shortcut.Unavailable(reasonTopLevel)
	}
	return shortcut.Availability{}
}

// createAvailability is the one computation of `N`, read by the header, by the key and by the Create
// button of the form: the reason the prerequisites, or the engine, give (a backend that declares no
// creation says so there); then, while the router has not answered with a backend, that the tool is still
// being detected. Nothing else stands in the way: a tool that did not answer and a version that was not
// tested do not block (OC-61a). The sentence of the engine is the view's own EngineDown.
func (m Model) createAvailability() shortcut.Availability {
	if a := cluster.CreateAvailability(m.prereq, m.engineDown.Text()); !a.Enabled() {
		return shortcut.Unavailable(a.Reason)
	}
	if m.prereq == nil || m.backend == nil {
		return shortcut.Unavailable(reasonDetecting)
	}
	return shortcut.Availability{}
}

// copyAvailability is the one computation of `Y`, read by the header and by the handler: not inside a
// cluster, then a row, then a dedicated kubeconfig. The last reads the Origin the list found; it does no
// file I/O of its own. An origin that could not be read (a dash) is not a no, so `Y` acts there.
func (m Model) copyAvailability() shortcut.Availability {
	if m.level == levelNodes {
		return shortcut.Unavailable(reasonGoBack)
	}
	row, ok := m.table.Selected()
	switch {
	case !ok:
		return shortcut.Unavailable(reasonNoCluster)
	case row.Origin == cluster.OriginOther:
		return shortcut.Unavailable(reasonNoKubeconfig)
	}
	return shortcut.Availability{}
}

// refuse says why a key does nothing, at level Warn, and starts nothing: a refusal is never silent.
func (m Model) refuse(a shortcut.Availability) (tea.Model, tea.Cmd) {
	return m, m.footer.Warn(a.Reason)
}

// deleteAvailability is the one computation of `D`, read by the header, by the key and, through
// deleteAvailabilityFor on the frozen target, by the confirmation (Rule 130). The order is the order of the
// reasons: inside a cluster, a row, a name the rule refuses, then what the name allows.
func (m Model) deleteAvailability() shortcut.Availability {
	if m.level == levelNodes {
		return shortcut.Unavailable(reasonGoBack)
	}
	row, ok := m.table.Selected()
	if !ok {
		return shortcut.Unavailable(reasonNoCluster)
	}
	return m.deleteAvailabilityFor(row.Cluster.Ref)
}

// deleteAvailabilityFor is what `D` says for the cluster ref: a name that does not pass the rule, what
// blocks the prerequisites or the engine, a backend that declares no deletion, no answer of the router yet,
// a creation of the same name that was asked to stop, a creation of it, then its deletion (every context: the
// cluster lives on the engine). Another cluster being created or deleted does not grey it, the lane makes its
// deletion wait. The confirmation reads it again on the target it froze, so a cursor that moved cannot change
// the answer.
func (m Model) deleteAvailabilityFor(ref cluster.Name) shortcut.Availability {
	name := ref.String()
	if ref.IsZero() {
		return shortcut.Unavailable(reasonUnsafeName)
	}
	if a := cluster.DeleteAvailability(m.prereq, m.engineDown.Text()); !a.Enabled() {
		return shortcut.Unavailable(a.Reason)
	}
	return m.nameHeld(name)
}

// nameHeld is the part of `D` and `K` that rests on the cluster tool and on what already holds the name: the
// router has not answered with a backend, a creation of the name that was asked to stop, a creation of it, its
// deletion, its stop, its start. Another cluster's operation holds nothing here: the lane makes this one wait.
func (m Model) nameHeld(name string) shortcut.Availability {
	switch {
	case m.prereq == nil || m.backend == nil:
		return shortcut.Unavailable(reasonDetecting)
	case m.beingCancelled(name):
		return shortcut.Unavailable(reasonBeingCancelled)
	case m.inFlight[name] || m.beingCreated(name):
		return shortcut.Unavailable(reasonBeingCreated)
	case m.deleting[name] || m.beingDeleted(name):
		return shortcut.Unavailable(reasonBeingDeleted)
	case m.poweringOp(name) == cluster.OpStop:
		return shortcut.Unavailable(reasonBeingStopped)
	case m.poweringOp(name) == cluster.OpStart:
		return shortcut.Unavailable(reasonBeingStarted)
	}
	return shortcut.Availability{}
}

// powerAvailability is the one computation of `K`, read by the header and by the key (Rule 130): not inside a
// cluster, then a row, then what the name and the machine allow. A cluster that cannot be stopped (several
// nodes, a paused node) does not grey it: the choice opens with `Delete cluster` and says why.
func (m Model) powerAvailability() shortcut.Availability {
	if m.level == levelNodes {
		return shortcut.Unavailable(reasonGoBack)
	}
	row, ok := m.table.Selected()
	if !ok {
		return shortcut.Unavailable(reasonNoCluster)
	}
	return m.powerAvailabilityFor(row.Cluster.Ref)
}

// powerAvailabilityFor is what `K` says for the cluster ref: a name that does not pass the rule, what blocks
// the prerequisites or the engine, a backend that declares no stop and start, no answer of the router yet, then
// the operation that holds the name, in the order of `D` (every context: the cluster lives on the engine). The
// pick of the choice reads it again on the cluster the choice froze.
func (m Model) powerAvailabilityFor(ref cluster.Name) shortcut.Availability {
	name := ref.String()
	if ref.IsZero() {
		return shortcut.Unavailable(reasonPowerUnsafeName)
	}
	if a := cluster.PowerAvailability(m.prereq, m.engineDown.Text()); !a.Enabled() {
		return shortcut.Unavailable(a.Reason)
	}
	return m.nameHeld(name)
}
