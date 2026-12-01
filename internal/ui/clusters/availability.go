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
	reasonNoCluster    = "No cluster selected"
	reasonDeleteNotYet = "Deleting a cluster is not available yet"
	// reasonUnsafeName is what a deletion of a cluster whose name does not pass the rule says.
	reasonUnsafeName   = "DevDesk cannot delete a cluster with this name"
	reasonNoKubeconfig = "DevDesk has no kubeconfig for this cluster"
	// The two operations that hold a name: `D` is refused for a cluster that is still being created and for
	// one that is already being deleted, whatever the context (the cluster lives on the engine).
	reasonBeingCreated = "This cluster is still being created — wait for the creation to end"
	reasonBeingDeleted = "This cluster is already being deleted"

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
	Create, Delete, Copy shortcut.Availability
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

// rowAvailability is the greying of a key that acts on the selected cluster: not inside one, then a row,
// then the reason the action is not there yet (OC-65 replaces it for `D`).
func (m Model) rowAvailability(notYet string) shortcut.Availability {
	if m.level == levelNodes {
		return shortcut.Unavailable(reasonGoBack)
	}
	if _, ok := m.table.Selected(); !ok {
		return shortcut.Unavailable(reasonNoCluster)
	}
	return shortcut.Unavailable(notYet)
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

// TODO(OC-65b, B2): compile stubs. They keep the behavior of 65a (`D` greyed with a row) until the real
// computation replaces them; the tests of delete_availability_test.go are red against them.

// deleteAvailability is the one computation of `D`, read by the header, by the key and, on the frozen
// target, by the confirmation.
func (m Model) deleteAvailability() shortcut.Availability {
	return m.rowAvailability(reasonDeleteNotYet)
}

// deleteAvailabilityFor is what `D` would say for the cluster ref, read again when the confirmation arrives.
func (m Model) deleteAvailabilityFor(ref cluster.Name) shortcut.Availability {
	_ = ref
	return shortcut.Unavailable(reasonDeleteNotYet)
}
