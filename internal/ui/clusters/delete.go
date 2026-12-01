package clusters

import (
	"strconv"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The gesture of OC-65b (DEVDESK-883): `D` opens a centered confirmation that names the cluster, says what
// is destroyed and asks for the name to be typed again; the answer of that confirmation is the one place
// that starts a deletion (handleDeleteConfirmed, guard G12b). The plan is
// .claude/plans/2026-12-01-oc-65-delete-cluster-plan.md, 8.0.3 to 8.0.5.

// The sentences of the confirmation (8.0.4). The name is in the title only; every other line says "the
// cluster" or "its". Nothing here names the cluster tool (G10).
const (
	deleteFieldLabel = "Cluster name"
	deleteAction     = "Delete"
	// msgDeleteActionNote is the state line while the action button has the focus; msgDeleteCancelNote while
	// Cancel has it.
	msgDeleteActionNote = "Press enter to delete the cluster — this cannot be undone"
	msgDeleteCancelNote = "Nothing will be deleted"

	// msgStopNotAvailable is criterion 1, word for word.
	msgStopNotAvailable = "Stopping a cluster is not available yet: deleting it is the only way to free its resources."
	msgNotCreatedHere   = "This cluster was not created by DevDesk — check that it is yours."
	// msgOriginUnknown is said when the list could not read who created the cluster (the dash of the Origin
	// column): the confirmation must not read like the one of a cluster DevDesk made.
	msgOriginUnknown    = "DevDesk could not tell who created this cluster — check that it is yours."
	msgConfigUntouched  = "~/.kube/config is not changed."
	msgConfigKeepsEntry = "~/.kube/config is not changed: any entry of this cluster in it stays."
)

// deleteTarget is what the confirmation froze when it opened: the cluster, as it was then. The row under the
// cursor, the list and the registry may all change while the modal is open; none of them changes what it
// deletes.
type deleteTarget struct {
	ref        cluster.Name
	origin     cluster.Origin
	nodes      int
	kubeconfig string // display only, folded; "" when the home cannot be read
	generation uint64 // the number of this opening; the Yes of the modal repeats it
}

// deleteGeneration numbers the openings of the confirmation for the whole package, so a Yes in flight from a
// confirmation that was closed (cancelled, or closed by the view) cannot be taken for the answer of one opened
// afterwards on a cluster of the same name, in this view or in one the router built again. It moves only in
// Update, through nextDeleteGeneration, and is never 0, which a modal nobody numbered answers with.
var deleteGeneration atomic.Uint64

// nextDeleteGeneration returns the number of a new opening. Update only (Rule 110).
func nextDeleteGeneration() uint64 { return deleteGeneration.Add(1) }

// usableWidth is the width the router's viewport leaves a view: the frame less its two columns of border.
func (m Model) usableWidth() int { return max(m.width-frameBorders, 1) }

// openDeleteModal is `D`. It reads the one availability the header reads and, when the key is lit, freezes
// the target and opens the confirmation. It reads no file and asks nothing of the backend: the path it shows
// is computed from the environment, for display only (R8), and runDeletionCmd computes its own again.
func (m Model) openDeleteModal() (tea.Model, tea.Cmd) {
	if a := m.availability().Delete; !a.Enabled() {
		return m.refuse(a)
	}
	row, _ := m.table.Selected()
	target := deleteTarget{
		ref:        row.Cluster.Ref,
		origin:     row.Origin,
		nodes:      len(row.Cluster.Nodes),
		kubeconfig: displayedKubeconfig(row.Cluster.Ref),
		generation: nextDeleteGeneration(),
	}
	m.deleteModal = components.NewTypedConfirmModal(deleteConfirm(target))
	m.deleteModal.SetGeneration(target.generation)
	m.deleteModal.SetSize(m.usableWidth(), m.height)
	m.deleteTarget = &target
	return m, nil
}

// displayedKubeconfig is the dedicated path of a cluster as the confirmation shows it, folded under ~ against
// the home it was built from (the seam userHomeDir, not the environment's), or "" when the home cannot be
// read: the modal then says "its kubeconfig" with no path.
func displayedKubeconfig(ref cluster.Name) string {
	home, err := userHomeDir()
	if err != nil {
		return ""
	}
	path, err := cluster.KubeconfigPath(home, ref)
	if err != nil {
		return ""
	}
	return theme.FoldHomeAt(home, path)
}

// deleteConfirm is what the confirmation says for a target: pure, so the text is a function of what was
// frozen. The title is the one carrier of the name and the field compares what is typed with the same
// string. The paragraphs are, in order: what is destroyed, who made it (only for a cluster DevDesk did not
// create, or whose origin could not be read), that stopping is not offered, and what happens to the kubeconfigs.
func deleteConfirm(t deleteTarget) components.TypedConfirm {
	name := t.ref.String()
	body := []components.TypedParagraph{{Text: destroyedLine(t.nodes)}}
	switch t.origin {
	case cluster.OriginOther:
		body = append(body, components.TypedParagraph{Text: msgNotCreatedHere})
	case cluster.OriginUnknown:
		body = append(body, components.TypedParagraph{Text: msgOriginUnknown})
	}
	body = append(body, components.TypedParagraph{Text: msgStopNotAvailable}, kubeconfigParagraph(t))
	return components.TypedConfirm{
		Title:      "Delete cluster '" + components.Printable(name) + "'?",
		Body:       body,
		FieldLabel: deleteFieldLabel,
		Expected:   name,
		Action:     deleteAction,
		ActionNote: msgDeleteActionNote,
		CancelNote: msgDeleteCancelNote,
	}
}

// destroyedLine says what a deletion destroys, by the number of nodes the cluster has.
func destroyedLine(nodes int) string {
	switch nodes {
	case 0:
		return "The workloads it runs and their data are destroyed."
	case 1:
		return "Its node, the workloads it runs and their data are destroyed."
	}
	return "Its " + strconv.Itoa(nodes) + " nodes, the workloads they run and their data are destroyed."
}

// kubeconfigParagraph says what becomes of the kubeconfigs. For a cluster of DevDesk, or one whose origin
// could not be read, the dedicated file goes with it and ~/.kube/config is not changed; a cluster DevDesk
// did not create may have entries in ~/.kube/config that the deletion leaves, which is said in full.
// DevDesk never reads ~/.kube/config, so it cannot say more than that.
func kubeconfigParagraph(t deleteTarget) components.TypedParagraph {
	switch {
	case t.origin == cluster.OriginOther:
		return components.TypedParagraph{Text: msgConfigKeepsEntry}
	case t.kubeconfig == "":
		return components.TypedParagraph{Text: "Its kubeconfig, if any, is deleted too. " + msgConfigUntouched}
	case t.origin == cluster.OriginDevDesk:
		return components.TypedParagraph{
			Text:  t.kubeconfig + " is deleted too. " + msgConfigUntouched,
			Short: "Its kubeconfig is deleted too. " + msgConfigUntouched,
		}
	}
	return components.TypedParagraph{
		Text:  t.kubeconfig + ", if any, is deleted too. " + msgConfigUntouched,
		Short: "Its kubeconfig, if any, is deleted too. " + msgConfigUntouched,
	}
}

// toDeleteModal hands a key, a paste or the blink of the cursor to the open confirmation: while it is open
// it has the whole keyboard.
func (m Model) toDeleteModal(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.deleteModal, cmd = m.deleteModal.Update(msg)
	return m, cmd
}

// handleDeleteConfirmed is the answer of the confirmation: the one place that builds a confirmedDeletion
// outside the tests (guard G12b). It takes the answer only when the confirmation is open, the Yes carries the
// number of this opening and what was typed is the frozen name, byte for byte; a Yes that arrives with no
// confirmation, from another opening or for another name, does nothing. It then reads the availability again
// on the frozen target (R7): whatever stands in the way now is said at Warn and nothing starts. That is judged
// first: prerequisites that block empty the rows, and the reason must be theirs, not "changed". Then it
// compares the frozen target with the row of the same name in the last list (stillListedAs) and refuses a
// cluster that is no longer the one described. The target is never read again from the list or the cursor.
func (m Model) handleDeleteConfirmed(msg components.TypedConfirmModalYesMsg) (tea.Model, tea.Cmd) {
	if m.deleteModal == nil || m.deleteTarget == nil {
		return m, nil
	}
	target := *m.deleteTarget
	ref := target.ref
	if msg.Generation != target.generation || msg.Typed == "" || msg.Typed != ref.String() {
		return m, nil
	}
	m.deleteModal, m.deleteTarget = nil, nil
	if a := m.deleteAvailabilityFor(ref); !a.Enabled() {
		return m.refuse(a)
	}
	if !m.stillListedAs(target) {
		return m, m.footer.Warn("Cluster '" + components.Printable(ref.String()) + "' changed — open the deletion again")
	}
	return m.startDeletion(confirmedDeletion{backend: m.backend, name: ref})
}

// stillListedAs reports whether the last list in memory holds a cluster of the target's name with the origin
// and the number of nodes the confirmation described. The name typed is the only thing the user confirms, and
// a cluster of the same name is not necessarily the same cluster (one deleted and created again, or another
// created under the name by someone else), so a row that is gone, or that is not what was read about, is not
// deleted under that confirmation. A homonym with the same origin and the same number of nodes cannot be told
// apart by what the list holds: a written limit.
func (m Model) stillListedAs(t deleteTarget) bool {
	for _, row := range m.table.Items() {
		if row.Cluster.Ref == t.ref {
			return row.Origin == t.origin && len(row.Cluster.Nodes) == t.nodes
		}
	}
	return false
}

// handleDeleteCancelled closes the confirmation and does nothing else.
func (m Model) handleDeleteCancelled() (tea.Model, tea.Cmd) {
	m.deleteModal, m.deleteTarget = nil, nil
	return m, nil
}

// deleteModalShortcuts is the header while the confirmation is open: the same three keys at every stop, the
// description of enter following the focus (Rule 130). `←→ Choose` is lit only where the modal's own table of
// transitions says the keys move the focus (Chooses). ↑↓ is not listed (Rule 138).
func (m Model) deleteModalShortcuts() shortcut.Shortcuts {
	enter := shortcut.Shortcut{Key: "enter", Description: "Continue", Disabled: !m.deleteModal.Matches()}
	switch m.deleteModal.Focus() {
	case components.TypedFocusAction:
		enter = shortcut.Shortcut{Key: "enter", Description: deleteAction}
	case components.TypedFocusCancel:
		enter = shortcut.Shortcut{Key: "enter", Description: "Cancel"}
	}
	return []shortcut.Shortcut{
		enter,
		{Key: "esc", Description: "Cancel"},
		{Key: "←→", Description: "Choose", Disabled: !m.deleteModal.Chooses()},
	}
}

// renderDeleteModal places the confirmation in the zone the router gives the view.
func (m Model) renderDeleteModal() string {
	modal := m.deleteModal.View()
	if m.height <= 0 {
		return modal
	}
	return lipgloss.Place(m.usableWidth(), m.height, lipgloss.Center, lipgloss.Center, modal,
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)))
}
