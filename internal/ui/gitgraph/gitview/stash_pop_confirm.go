package gitview

import (
	"strings"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// `enter` at the Stash level (GG-36b, DEVDESK-937, D248): when it is greyed, and the confirmation it opens, Cancel focused.
// The entry is frozen when it opens, with the branch and the work tree it would be applied on; what Apply runs is in
// stash_pop.go.

// stashPopLabel is the button that applies.
const stashPopLabel = "Apply"

// stashPopGeneration numbers the confirmations of the whole process (see deleteGeneration).
var stashPopGeneration atomic.Int64

// stashPopConfirm is the open confirmation.
type stashPopConfirm struct {
	target stashTarget
	// branch and worktree are where the entry would be applied, branch empty on a detached HEAD.
	branch, worktree string
	modal            *components.ChoiceModal
}

// stashPopPickedMsg and stashPopCancelledMsg are the answers of the confirmation, with the number of its opening.
type stashPopPickedMsg struct {
	gen   int
	label string
}

type stashPopCancelledMsg struct{ gen int }

func (stashPopPickedMsg) gitviewAnswer()    {}
func (stashPopCancelledMsg) gitviewAnswer() {}

// popRefusal is why enter does nothing at the Stash level, and false when it acts. It is the ONE reading of the header, the
// key and the check of startWrite (Rule 130). A status that was not read is no reason: not knowing is not a no.
func (m Model) popRefusal(s selection) (gitgraph.Refusal, bool) {
	if a, ok := m.writesRefusal(); ok {
		return gitgraph.Refusal{Level: components.LevelWarning, Text: a.Reason}, true
	}
	switch {
	case m.bare():
		return gitgraph.ReasonBareRepository, true
	case !s.has:
		return reasonNothingSelected, true
	}
	if r, unread := m.stashRecordRefusal(); unread {
		return r, true
	}
	if a, foreign := m.cell("enter", s); foreign {
		return gitgraph.Refusal{Level: components.LevelWarning, Text: a.Reason}, true
	}
	switch {
	case m.unborn():
		return gitgraph.ReasonNoCommit, true
	case m.haveState && m.facts.State.Operation != gitlock.OpNone:
		return gitgraph.OperationInProgress(m.facts.State.Operation), true
	case m.statusInfo.Read && m.dirty():
		return gitgraph.ReasonStashLocalChanges, true
	}
	return gitgraph.Refusal{}, false
}

// popAvailability is enter at the Stash level.
func (m Model) popAvailability(s selection) shortcut.Availability {
	if r, refused := m.popRefusal(s); refused {
		return r.Availability()
	}
	return shortcut.Availability{}
}

// handlePopStash opens the confirmation for the entry under the cursor. It reads nothing (Rule 110) and starts nothing.
func (m Model) handlePopStash(a shortcut.Availability) (tea.Model, tea.Cmd) {
	if m.numberedReadRunning() {
		return m, nil
	}
	if !a.Enabled() {
		return m.refuse(a)
	}
	t, r, ok := m.stashTargetUnderCursor(int(stashPopGeneration.Add(1)))
	if !ok {
		return m, r.Post(&m.footer)
	}
	c := &stashPopConfirm{target: t, branch: m.facts.Head.Branch, worktree: m.repo}
	c.modal = newStashPopModal(c, m.width, m.height)
	m.stashPop = c
	return m, nil
}

// newStashPopModal is the confirmation for a window. It says where the entry will be applied when that is not where it
// was made.
func newStashPopModal(c *stashPopConfirm, width, height int) *components.ChoiceModal {
	t := c.target
	cells := min(deleteModalCells, max(width-10, 20))
	lines := append(stashEntryLines(t, cells), "")
	if t.worktree != c.worktree {
		lines = append(lines, cut("Made in another worktree: it will be applied in "+components.Printable(c.worktree), cells))
	}
	if t.branch != c.branch {
		lines = append(lines, cut("Made on "+stashBranchName(t.branch)+": it will be applied on "+stashBranchName(c.branch), cells))
	}
	lines = append(lines,
		"Staged changes come back unstaged; new files stay staged.",
		"The entry is dropped only if it applies without conflict.")
	title := "Apply and drop stash entry " + abbrev7(t.sha) + "?"
	modal := components.NewChoiceModal(title, strings.Join(lines, "\n"), stashPopLabel)
	if height > 0 && lipgloss.Height(modal.View()) > height {
		modal.Compact()
	}
	return modal
}

// refitStashPop lays the confirmation out again for a new size, keeping the focus.
func (m *Model) refitStashPop() {
	if m.stashPop == nil {
		return
	}
	c := *m.stashPop
	focus := c.modal.Focus()
	c.modal = newStashPopModal(&c, m.width, m.height)
	c.modal.SetFocus(focus)
	m.stashPop = &c
}

// updateStashPopModal hands a key to the confirmation and tags its answer with the number of its opening.
func (m Model) updateStashPopModal(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.stashPop.modal, cmd = m.stashPop.modal.Update(msg)
	gen := m.stashPop.target.gen
	if cmd == nil {
		return m, nil
	}
	return m, func() tea.Msg {
		switch answer := cmd().(type) {
		case components.ChoiceModalPickedMsg:
			return stashPopPickedMsg{gen: gen, label: answer.Label}
		case components.ChoiceModalCancelledMsg:
			return stashPopCancelledMsg{gen: gen}
		default:
			return answer
		}
	}
}

// handleStashPopCancelled closes the confirmation of that opening and does nothing else.
func (m Model) handleStashPopCancelled(msg stashPopCancelledMsg) (tea.Model, tea.Cmd) {
	if m.stashPop == nil || m.stashPop.target.gen != msg.gen {
		return m, nil
	}
	m.stashPop = nil
	return m, nil
}

// handleStashPopPicked is the Apply button.
func (m Model) handleStashPopPicked(msg stashPopPickedMsg) (tea.Model, tea.Cmd) {
	if m.stashPop == nil || m.stashPop.target.gen != msg.gen {
		return m, nil
	}
	t := m.stashPop.target
	m.stashPop = nil
	if msg.label != stashPopLabel {
		return m, nil
	}
	return m.startWrite(m.popWrite(t))
}

// renderStashPop is the confirmation, centered in the viewport.
func (m Model) renderStashPop() string {
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.stashPop.modal.View(),
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)))
}
