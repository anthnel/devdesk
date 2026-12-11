package gitview

import (
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// "Stage all" (GG-31): `space` on `All changes (n)` asks, naming the number of files, and then stages exactly the paths it
// listed, in one `add -- <path>...` and never forcing an ignored file. The confirmation is frozen when it opens (a list
// that changes meanwhile cannot change what is staged) and numbered by a counter of the package, like the ones of the
// other writes; the pick reads the availability again, compares the target with what the view displays and starts the
// write, whose check right before the command holds the repository the user was shown.

// stageAllTarget is what the confirmation names, frozen when it opens.
type stageAllTarget struct {
	gen                int
	paths              []string
	folders, deletions int
}

// sameAs says the target is the one the view displays now: the same paths, in the same order.
func (t stageAllTarget) sameAs(o stageAllTarget) bool {
	return slices.Equal(t.paths, o.paths) && t.folders == o.folders && t.deletions == o.deletions
}

// stageAllConfirm is the open confirmation.
type stageAllConfirm struct {
	target stageAllTarget
	modal  *components.ChoiceModal
}

// stageAllGeneration numbers the confirmations of the whole process. It is moved only in Update, and it is the package's
// and not the model's, for the reason pushGeneration is: the router builds the view again on a context switch.
var stageAllGeneration atomic.Int64

// stageAllPickedMsg and stageAllCancelledMsg are the answers of the confirmation, with the number of its opening: one that
// does not carry the number of the open confirmation does nothing.
type stageAllPickedMsg struct {
	gen   int
	label string
}

type stageAllCancelledMsg struct{ gen int }

func (stageAllPickedMsg) gitviewAnswer()    {}
func (stageAllCancelledMsg) gitviewAnswer() {}

// stageAllLabel is the button that stages; Cancel has the focus and no letter answers.
const stageAllLabel = "Stage"

// targetNow is what a "stage all" would stage from what the view displays, or the refusal that stops it.
func (m Model) stageAllTargetNow() (stageAllTarget, gitgraph.Refusal, bool) {
	plan, r, refused := gitgraph.PlanStageAll(m.stageRows(), m.stageFacts())
	if refused {
		return stageAllTarget{}, r, true
	}
	return stageAllTarget{paths: plan.Paths, folders: plan.Folders, deletions: plan.Deletions}, gitgraph.Refusal{}, false
}

// openStageAll opens the confirmation for what the view displays. It reads nothing (Rule 110).
func (m Model) openStageAll() (tea.Model, tea.Cmd) {
	if r, held := m.heldElsewhere(); held {
		return m, r.Post(&m.footer)
	}
	target, r, refused := m.stageAllTargetNow()
	if refused {
		return m, r.Post(&m.footer)
	}
	target.gen = int(stageAllGeneration.Add(1))
	m.stageAll = &stageAllConfirm{target: target, modal: newStageAllModal(target)}
	return m, nil
}

// newStageAllModal is the confirmation: how many files, how many of them are folders or deletions, then Stage and Cancel,
// Cancel having the focus.
func newStageAllModal(t stageAllTarget) *components.ChoiceModal {
	title := "Stage " + components.Plural(len(t.paths), "file", "files") + "?"
	var lines []string
	switch {
	case t.folders == 1:
		lines = append(lines, "1 of them is a folder: everything in it that is not ignored is staged")
	case t.folders > 1:
		lines = append(lines, strconv.Itoa(t.folders)+" of them are folders: everything in them that is not ignored is staged")
	}
	switch {
	case t.deletions == 1:
		lines = append(lines, "1 of them is a deletion")
	case t.deletions > 1:
		lines = append(lines, strconv.Itoa(t.deletions)+" of them are deletions")
	}
	lines = append(lines, "Ignored files are never forced in.")
	return components.NewChoiceModal(title, strings.Join(lines, "\n"), stageAllLabel)
}

// closeStageAll drops the confirmation, whichever way it ended.
func (m *Model) closeStageAll() { m.stageAll = nil }

// updateStageAllModal hands a key to the confirmation and tags its answer with the number of its opening.
func (m Model) updateStageAllModal(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.stageAll.modal, cmd = m.stageAll.modal.Update(msg)
	gen := m.stageAll.target.gen
	if cmd == nil {
		return m, nil
	}
	return m, func() tea.Msg {
		switch answer := cmd().(type) {
		case components.ChoiceModalPickedMsg:
			return stageAllPickedMsg{gen: gen, label: answer.Label}
		case components.ChoiceModalCancelledMsg:
			return stageAllCancelledMsg{gen: gen}
		default:
			return answer
		}
	}
}

// handleStageAllCancelled closes the confirmation of that opening and does nothing else.
func (m Model) handleStageAllCancelled(msg stageAllCancelledMsg) (tea.Model, tea.Cmd) {
	if m.stageAll == nil || m.stageAll.target.gen != msg.gen {
		return m, nil
	}
	m.closeStageAll()
	return m, nil
}

// handleStageAllPicked is the Stage button. The answer is the one of the open confirmation or it does nothing; what a
// stage of all would stage is worked out again, and compared with what the user was shown, before the write starts.
func (m Model) handleStageAllPicked(msg stageAllPickedMsg) (tea.Model, tea.Cmd) {
	if m.stageAll == nil || m.stageAll.target.gen != msg.gen {
		return m, nil
	}
	target := m.stageAll.target
	m.closeStageAll()
	if msg.label != stageAllLabel {
		return m, nil
	}
	now, r, refused := m.stageAllTargetNow()
	if refused {
		return m, r.Post(&m.footer)
	}
	if !target.sameAs(now) {
		return m, tea.Batch(gitgraph.ReasonRepositoryChanged.Post(&m.footer), m.startReread(RereadEverything))
	}
	m.stageCursor = &stageCursor{kind: cursorFirstStaged}
	return m.startStageWrite(m.stageAllWrite(target))
}

// stageAllWrite is the Write of the lot, from copies of what the confirmation named (Rule 110).
func (m Model) stageAllWrite(t stageAllTarget) Write {
	out := &stageOutcome{}
	count := len(t.paths)
	return Write{
		Op:       keymap.ActStageAll,
		Touched:  RereadStatus,
		Running:  "Staging " + components.Plural(count, "file", "files") + "...",
		Converts: t.paths,
		Precheck: stageAllPrecheck,
		Run:      stageRunner(keymap.ActStageAll, gitgraph.UnstageRestore, t.paths, out),
		Say: func() string {
			if out.embedded != "" {
				return gitgraph.StagedEmbeddedSentence(out.embedded + "/")
			}
			return gitgraph.StagedAllSentence(count)
		},
		Warned: func() bool { return out.embedded != "" },
	}
}

// stageAllPrecheck is the check startWrite makes before it numbers the operation: nothing to stage, or a status that is
// not whole, is refused with the registry's sentence, from what the view displays.
func stageAllPrecheck(m Model) (gitgraph.Refusal, bool) {
	_, r, refused := m.stageAllTargetNow()
	return r, refused
}

// renderStageAll is the confirmation, centered in the viewport.
func (m Model) renderStageAll() string {
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.stageAll.modal.View(),
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)))
}
