package components

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/ui/theme"
)

// ConfirmModal is a confirmation dialog box
type ConfirmModal struct {
	title    string
	message  string
	focused  bool // true = Yes, false = No
	noYesKey bool // y and Y do nothing; Yes takes a move to the button and enter
	width    int
	height   int
}

// NewConfirmModal creates a new confirmation modal
func NewConfirmModal(title, message string) *ConfirmModal {
	return &ConfirmModal{
		title:   title,
		message: message,
		focused: false, // Defaults to "No" to avoid accidental deletions
	}
}

// WithoutYesShortcut turns off the y and Y shortcut on this modal. It is for a
// confirmation that opens on its own, while the user may be typing elsewhere: a
// letter of that text must not answer Yes. Yes then takes a move to the button
// (left or right) and enter; n, N and esc still answer No. The zero value keeps
// the shortcut, so every other modal is unchanged.
func (m *ConfirmModal) WithoutYesShortcut() *ConfirmModal {
	m.noYesKey = true
	return m
}

// SetMessage replaces the message, for a confirmation whose text changes while it is open (a list that scrolls). The
// focus of the buttons is kept.
func (m *ConfirmModal) SetMessage(message string) { m.message = message }

// ConfirmModalYesMsg is sent when the user confirms
type ConfirmModalYesMsg struct{}

// ConfirmModalNoMsg is sent when the user cancels
type ConfirmModalNoMsg struct{}

// Update updates the modal
func (m *ConfirmModal) Update(msg tea.Msg) (*ConfirmModal, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case tea.KeyPressMsg:
		switch msg.String() {
		case "left", "right":
			// Toggle between Yes and No (Rule 135 — Tab exclusively for tabs)
			m.focused = !m.focused
			return m, nil

		case "enter":
			// Confirm the selection
			if m.focused {
				return m, func() tea.Msg {
					return ConfirmModalYesMsg{}
				}
			} else {
				return m, func() tea.Msg {
					return ConfirmModalNoMsg{}
				}
			}

		case "y", "Y":
			// Shortcut for Yes, unless the modal opted out
			if m.noYesKey {
				return m, nil
			}
			return m, func() tea.Msg {
				return ConfirmModalYesMsg{}
			}

		case "n", "N", "esc":
			// Shortcut for No
			return m, func() tea.Msg {
				return ConfirmModalNoMsg{}
			}
		}
	}

	return m, nil
}

// View renders the modal
func (m *ConfirmModal) View() string {
	var b strings.Builder

	// Title
	b.WriteString(theme.TitleStyle.Render(m.title))
	b.WriteString("\n\n")

	// Message
	b.WriteString(m.message)
	b.WriteString("\n\n")

	// Buttons
	yes := theme.RenderButton("Yes", m.focused, "danger")
	no := theme.RenderButton("No", !m.focused, "primary")

	buttons := yes + theme.Bg("  ") + no
	b.WriteString(buttons)
	b.WriteString("\n\n")

	return lipgloss.NewStyle().
		Background(theme.ColorBackground).
		Foreground(theme.ColorText).
		Border(lipgloss.NormalBorder()).
		BorderForeground(theme.ColorError).
		BorderBackground(theme.ColorBackground).
		Padding(1, 2).
		Render(b.String())
}
