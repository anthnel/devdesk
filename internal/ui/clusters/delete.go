package clusters

import (
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// TODO(OC-65b, B3): compile stubs. The gesture is specified by delete_modal_test.go, delete_flow_test.go and
// the plan .claude/plans/2026-12-01-oc-65-delete-cluster-plan.md (8.0.3 to 8.0.5, B3).

// deleteTarget is what the confirmation froze when it opened: the cluster, as it was then.
type deleteTarget struct {
	ref        cluster.Name
	origin     cluster.Origin
	nodes      int
	kubeconfig string // display only, folded; "" when the home cannot be read
}

// handleDeleteConfirmed is the answer of the confirmation: the one place that builds a confirmedDeletion
// outside the tests (guard G12b).
func (m Model) handleDeleteConfirmed(msg components.TypedConfirmModalYesMsg) (tea.Model, tea.Cmd) {
	_ = msg
	return m, nil
}
