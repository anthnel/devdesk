package clusters

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// `Y` opens a choice between two lines for the user's shell. Nothing is written, opened or read, whatever is
// picked: the buttons only decide which line the clipboard gets.

// exportVariant is what the copied line does to the KUBECONFIG list of the shell it is pasted into.
type exportVariant int

const (
	exportAdd  exportVariant = iota // addLine: the cluster is added after the list in force
	exportOnly                      // exportLine: the list becomes this cluster alone
)

// The buttons of the choice, in the order of exportVariant.
const (
	labelAdd  = "Add to KUBECONFIG"
	labelOnly = "Use this cluster only"
)

// copyTarget is the cluster the choice was opened on, frozen: the path is computed from it when a button is
// picked, so a list that is read again under the choice cannot change what is copied.
type copyTarget struct {
	ref  cluster.Name
	name string
}

// newCopyChoice builds the choice for a cluster. Each sentence is on a line of its own, since the modal folds
// nothing. Where the height the router gave does not hold the long form, the short form of two lines is used.
func (m Model) newCopyChoice(name string) *components.ChoiceModal {
	title := "Use cluster '" + theme.TruncateWidth(components.Printable(name), copiedNameCells) + "' with kubectl"
	long := components.NewChoiceModal(title,
		"Paste the line in your terminal to apply it there; no file changes.\n"+
			labelAdd+": adds this cluster to your current list.\n"+
			labelOnly+": replaces your list with this cluster.",
		labelAdd, labelOnly).Safe()
	if m.height <= 0 || lipgloss.Height(long.View()) <= m.height {
		return long
	}
	return components.NewChoiceModal(title,
		"Paste the line in your terminal; no file changes.\n"+
			labelAdd+" keeps your list; "+labelOnly+" replaces it.",
		labelAdd, labelOnly).Safe()
}

// openCopyChoice is `Y`: it reads the same availability the header does (Rule 130) and freezes the row.
func (m Model) openCopyChoice() (tea.Model, tea.Cmd) {
	if a := m.availability().Copy; !a.Enabled() {
		return m.refuse(a)
	}
	row, _ := m.table.Selected()
	m.copyTarget = &copyTarget{ref: row.Cluster.Ref, name: row.Cluster.Name}
	m.copyChoice = m.newCopyChoice(row.Cluster.Name)
	return m, nil
}

// toCopyChoice hands a key to the choice, which answers with a picked or a cancelled message.
func (m Model) toCopyChoice(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.copyChoice, cmd = m.copyChoice.Update(msg)
	return m, cmd
}

// closeCopyChoice closes the choice without copying anything.
func (m Model) closeCopyChoice() Model {
	m.copyChoice, m.copyTarget = nil, nil
	return m
}

// handleCopyPicked copies the line of the button picked. An answer that arrives with no choice open, such as
// one meant for another view's modal, is ignored.
func (m Model) handleCopyPicked(msg components.ChoiceModalPickedMsg) (tea.Model, tea.Cmd) {
	if m.copyChoice == nil || m.copyTarget == nil {
		return m, nil
	}
	target := *m.copyTarget
	m = m.closeCopyChoice()
	variant := exportAdd
	if msg.Index == int(exportOnly) {
		variant = exportOnly
	}
	return m.copyExport(target, variant)
}

// handleCopyCancelled closes the choice and says nothing.
func (m Model) handleCopyCancelled() (tea.Model, tea.Cmd) {
	return m.closeCopyChoice(), nil
}

// resizeCopyChoice builds the choice again for the new height, since the form of the message depends on it,
// and keeps the focus where the user put it.
func (m *Model) resizeCopyChoice() {
	focus := m.copyChoice.Focus()
	m.copyChoice = m.newCopyChoice(m.copyTarget.name)
	m.copyChoice.SetFocus(focus)
}

// copyChoiceShortcuts is the header while the choice is open: a mode (Rule 130), where enter says what it
// does with the focus where it is.
func (m Model) copyChoiceShortcuts() shortcut.Shortcuts {
	enter := shortcut.Shortcut{Key: "enter", Description: "Copy"}
	if m.copyChoice.Focus() >= len(m.copyChoice.Choices()) {
		enter.Description = "Cancel"
	}
	return shortcut.Shortcuts{
		enter,
		{Key: "esc", Description: "Cancel"},
		{Key: "←→", Description: "Choose"},
	}
}

// renderCopyChoice places the choice in the zone the router gives the view.
func (m Model) renderCopyChoice() string {
	modal := m.copyChoice.View()
	if m.height <= 0 {
		return modal
	}
	return lipgloss.Place(m.usableWidth(), m.height, lipgloss.Center, lipgloss.Center, modal,
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)))
}
