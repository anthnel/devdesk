package gitview

import (
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The confirmation of `D` at the Stash level (GG-36a, DEVDESK-934): it shows what is about to be lost, Cancel focused. The
// entry is frozen when it opens, and found again by its SHA right before git runs (stash_drop.go).

// stashDropLabel is the button that drops.
const stashDropLabel = "Drop"

// stashDateLayout is the absolute date of the entry in the confirmation, in UTC.
const stashDateLayout = "2006-01-02 15:04 UTC"

// stashDropGeneration numbers the confirmations of the whole process (see deleteGeneration).
var stashDropGeneration atomic.Int64

// stashTarget is what a drop is for, frozen when the key is pressed.
type stashTarget struct {
	gen                                    int
	sha, message, branch, worktree, common string
	at                                     time.Time
}

// stashDropConfirm is the open confirmation.
type stashDropConfirm struct {
	target stashTarget
	modal  *components.ChoiceModal
}

// stashDropPickedMsg and stashDropCancelledMsg are the answers of the confirmation, with the number of its opening.
type stashDropPickedMsg struct {
	gen   int
	label string
}

type stashDropCancelledMsg struct{ gen int }

func (stashDropPickedMsg) gitviewAnswer()    {}
func (stashDropCancelledMsg) gitviewAnswer() {}

// handleDropStash is D at the Stash level: it opens the confirmation for the entry under the cursor. It reads nothing
// (Rule 110) and starts nothing.
func (m Model) handleDropStash(a shortcut.Availability) (tea.Model, tea.Cmd) {
	if m.numberedReadRunning() {
		return m, nil
	}
	if !a.Enabled() {
		return m.refuse(a)
	}
	t, r, ok := m.stashTargetUnderCursor(int(stashDropGeneration.Add(1)))
	if !ok {
		return m, r.Post(&m.footer)
	}
	m.stashDrop = &stashDropConfirm{target: t, modal: newStashDropModal(t, m.width, m.height)}
	return m, nil
}

// stashTargetUnderCursor freezes the entry under the cursor, or says why a confirmation cannot open on it now.
func (m Model) stashTargetUnderCursor(gen int) (stashTarget, gitgraph.Refusal, bool) {
	row, ok := m.stashes.Selected()
	if _, based := m.basis(); !ok || !based || m.reading() || m.repoFail != nil {
		return stashTarget{}, reasonStateUnread, false
	}
	if r, held := m.heldElsewhere(); held {
		return stashTarget{}, r, false
	}
	record := m.stashRecord(row.Entry.Commit)
	return stashTarget{
		gen: gen, sha: row.Entry.Commit, message: row.message, at: row.Entry.Time,
		branch: record.Branch, worktree: record.Worktree, common: m.facts.State.CommonDir,
	}, gitgraph.Refusal{}, true
}

// stashEntryLines names an entry in a confirmation. Every text of the repository or of the record is made drawable and cut
// to the window; the full SHA is never cut.
func stashEntryLines(t stashTarget, cells int) []string {
	return []string{
		cut("Message: "+t.message, cells),
		cut("Date: "+t.at.UTC().Format(stashDateLayout)+" ("+theme.TimeAgo(t.at)+")", cells),
		cut("Branch: "+stashBranchName(t.branch), cells),
		cut("Worktree: "+components.Printable(t.worktree), cells),
		"SHA: " + t.sha,
	}
}

// stashBranchName is a branch as a confirmation says it: the empty name is a detached HEAD.
func stashBranchName(branch string) string {
	if branch == "" {
		return "detached HEAD"
	}
	return components.Printable(branch)
}

// newStashDropModal is the confirmation for a window.
func newStashDropModal(t stashTarget, width, height int) *components.ChoiceModal {
	cells := min(deleteModalCells, max(width-10, 20))
	lines := append(stashEntryLines(t, cells), "", "This entry cannot be restored by normal means.")
	title := "Drop stash entry " + abbrev7(t.sha) + "?"
	modal := components.NewChoiceModal(title, strings.Join(lines, "\n"), stashDropLabel)
	if height > 0 && lipgloss.Height(modal.View()) > height {
		modal.Compact()
	}
	return modal
}

// refitStashDrop lays the confirmation out again for a new size, keeping the focus.
func (m *Model) refitStashDrop() {
	if m.stashDrop == nil {
		return
	}
	focus := m.stashDrop.modal.Focus()
	m.stashDrop.modal = newStashDropModal(m.stashDrop.target, m.width, m.height)
	m.stashDrop.modal.SetFocus(focus)
}

// updateStashDropModal hands a key to the confirmation and tags its answer with the number of its opening.
func (m Model) updateStashDropModal(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.stashDrop.modal, cmd = m.stashDrop.modal.Update(msg)
	gen := m.stashDrop.target.gen
	if cmd == nil {
		return m, nil
	}
	return m, func() tea.Msg {
		switch answer := cmd().(type) {
		case components.ChoiceModalPickedMsg:
			return stashDropPickedMsg{gen: gen, label: answer.Label}
		case components.ChoiceModalCancelledMsg:
			return stashDropCancelledMsg{gen: gen}
		default:
			return answer
		}
	}
}

// handleStashDropCancelled closes the confirmation of that opening and does nothing else.
func (m Model) handleStashDropCancelled(msg stashDropCancelledMsg) (tea.Model, tea.Cmd) {
	if m.stashDrop == nil || m.stashDrop.target.gen != msg.gen {
		return m, nil
	}
	m.stashDrop = nil
	return m, nil
}

// handleStashDropPicked is the Drop button.
func (m Model) handleStashDropPicked(msg stashDropPickedMsg) (tea.Model, tea.Cmd) {
	if m.stashDrop == nil || m.stashDrop.target.gen != msg.gen {
		return m, nil
	}
	t := m.stashDrop.target
	m.stashDrop = nil
	if msg.label != stashDropLabel {
		return m, nil
	}
	return m.startWrite(m.dropWrite(t))
}

// renderStashDrop is the confirmation, centered in the viewport.
func (m Model) renderStashDrop() string {
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.stashDrop.modal.View(),
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)))
}
