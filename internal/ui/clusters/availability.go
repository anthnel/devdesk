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
	reasonCopyNotYet   = "Copying the KUBECONFIG export is not available yet"
)

// msgReading is what ctrl+r says while a read is in flight (Info: nothing failed, nothing was refused).
const msgReading = "Already reading the clusters"

// availability is what the state of the view and the selected row permit, computed once and read by
// both halves of the view: one field per key, an empty reason meaning available, so the greying and the
// refusal cannot disagree.
type availability struct {
	Create, Delete, Copy shortcut.Availability
}

func (m Model) availability() availability {
	return availability{
		Create: m.createAvailability(),
		Delete: m.rowAvailability(reasonDeleteNotYet),
		Copy:   m.rowAvailability(reasonCopyNotYet),
	}
}

// createAvailability is the one computation of `N`: the reason the prerequisites, or the engine, give;
// and, when nothing stands in the way, that creating is not offered yet (OC-63a replaces that line
// with the opening of the creation form). The sentence of the engine is the view's own EngineDown.
func (m Model) createAvailability() shortcut.Availability {
	if a := cluster.CreateAvailability(m.prereq, m.engineDown.Text()); !a.Enabled() {
		return shortcut.Unavailable(a.Reason)
	}
	return shortcut.Unavailable(cluster.ReasonCreateNotOffered)
}

// rowAvailability is the greying of a key that acts on the selected cluster: a row first, then the
// reason the action is not there yet (OC-65 and OC-66 replace it).
func (m Model) rowAvailability(notYet string) shortcut.Availability {
	if _, ok := m.table.Selected(); !ok {
		return shortcut.Unavailable(reasonNoCluster)
	}
	return shortcut.Unavailable(notYet)
}

// refuse says why a key does nothing, at level Warn, and starts nothing: a refusal is never silent.
func (m Model) refuse(a shortcut.Availability) (tea.Model, tea.Cmd) {
	return m, m.footer.Warn(a.Reason)
}
