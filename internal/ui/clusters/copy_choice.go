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
// picked: the buttons only decide which line the clipboard gets. On native Windows a first choice, of the
// shell, comes before it when DevDesk cannot tell from its parent which shell the line is for.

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

// copyStep is where the user is in `Y`: choosing the line, or, on Windows when the parent of DevDesk is no
// shell it knows, choosing the shell first.
type copyStep int

const (
	stepLine  copyStep = iota // the choice between the two lines
	stepShell                 // PowerShell or cmd, before the choice of the line
)

// The buttons of the choice of a shell, in this order; PowerShell has the focus.
const (
	labelPowerShell = "PowerShell"
	labelCmd        = "cmd"
)

// copyTarget is the cluster the choice was opened on, frozen: the path is computed from it when a button is
// picked, so a list that is read again under the choice cannot change what is copied. The shell is frozen
// with it: read when the choice opened, or picked in the step that asks.
type copyTarget struct {
	ref   cluster.Name
	name  string
	shell shellKind
	step  copyStep
}

// newCopyChoice builds the choice for a target: the choice of a shell when that is the step, else the choice
// of the line. Each sentence is on a line of its own, since the modal folds nothing. Where the height the
// router gave does not hold the long form, the short form of two lines is used.
func (m Model) newCopyChoice(t copyTarget) *components.ChoiceModal {
	title := "Use cluster '" + theme.TruncateWidth(components.Printable(t.name), copiedNameCells) + "' with kubectl"
	if t.step == stepShell {
		return components.NewChoiceModal(title,
			"DevDesk cannot tell which shell you use.\nWhich one will you paste the line in?",
			labelPowerShell, labelCmd).Safe()
	}
	first, short := "Paste the line in your terminal to apply it there; no file changes.", "Paste the line in your terminal; no file changes."
	if t.shell == shellPowerShell || t.shell == shellCmd {
		first = "Copies a " + t.shell.where() + " line; paste it in your terminal. No file changes."
		short = t.shell.where() + " line; paste it in your terminal. No file changes."
	}
	long := components.NewChoiceModal(title,
		first+"\n"+
			labelAdd+": adds this cluster to your current list.\n"+
			labelOnly+": replaces your list with this cluster.",
		labelAdd, labelOnly).Safe()
	if m.height <= 0 || lipgloss.Height(long.View()) <= m.height {
		return long
	}
	return components.NewChoiceModal(title,
		short+"\n"+
			labelAdd+" keeps your list; "+labelOnly+" replaces it.",
		labelAdd, labelOnly).Safe()
}

// openCopyChoice is `Y`: it reads the same availability the header does (Rule 130) and freezes the row.
func (m Model) openCopyChoice() (tea.Model, tea.Cmd) {
	if a := m.availability().Copy; !a.Enabled() {
		return m.refuse(a)
	}
	row, _ := m.table.Selected()
	target := copyTarget{ref: row.Cluster.Ref, name: row.Cluster.Name, shell: exportShell()}
	if target.shell == shellUnknown {
		target.step = stepShell
	}
	m.copyTarget = &target
	m.copyChoice = m.newCopyChoice(target)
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

// handleCopyPicked answers a button. In the step that asks for a shell it records the shell and opens the
// choice of the line, copying nothing; in the other it copies the line of the button picked. An answer that
// arrives with no choice open, such as one meant for another view's modal, is ignored.
func (m Model) handleCopyPicked(msg components.ChoiceModalPickedMsg) (tea.Model, tea.Cmd) {
	if m.copyChoice == nil || m.copyTarget == nil {
		return m, nil
	}
	if m.copyTarget.step == stepShell {
		return m.handleShellPicked(msg), nil
	}
	target := *m.copyTarget
	m = m.closeCopyChoice()
	variant := exportAdd
	if msg.Index == int(exportOnly) {
		variant = exportOnly
	}
	return m.copyExport(target, variant)
}

// handleShellPicked moves from the choice of a shell to the choice of the line for it. Nothing is copied and
// the target keeps its cluster: only the shell and the step change.
func (m Model) handleShellPicked(msg components.ChoiceModalPickedMsg) Model {
	target := *m.copyTarget
	target.shell, target.step = shellPowerShell, stepLine
	if msg.Index == 1 {
		target.shell = shellCmd
	}
	m.copyTarget = &target
	m.copyChoice = m.newCopyChoice(target)
	return m
}

// handleCopyCancelled closes the choice and says nothing.
func (m Model) handleCopyCancelled() (tea.Model, tea.Cmd) {
	return m.closeCopyChoice(), nil
}

// resizeCopyChoice builds the choice again for the new height, since the form of the message depends on it,
// and keeps the focus where the user put it.
func (m *Model) resizeCopyChoice() {
	focus := m.copyChoice.Focus()
	m.copyChoice = m.newCopyChoice(*m.copyTarget)
	m.copyChoice.SetFocus(focus)
}

// copyChoiceShortcuts is the header while the choice is open: a mode (Rule 130), where enter says what it
// does with the focus where it is.
func (m Model) copyChoiceShortcuts() shortcut.Shortcuts {
	enter := shortcut.Shortcut{Key: "enter", Description: "Copy"}
	if m.copyTarget != nil && m.copyTarget.step == stepShell {
		enter.Description = "Continue"
	}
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
