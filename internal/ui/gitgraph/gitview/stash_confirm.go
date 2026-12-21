package gitview

import (
	"context"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The confirmation of `N` at the Stash level (GG-35, DEVDESK-924): it names how many files a stash takes and how many of
// them are untracked, says the ignored ones are not included and lists the files, at most stashMaxFiles lines at a time,
// scrolling with the arrows and the page keys. The list is frozen when it opens (a file that appears meanwhile cannot be
// taken without having been shown). Yes reads the status again, in one Cmd, and starts the write only when it is the list
// that was shown; the answers are numbered like the ones of the other confirmations, so one that does not come from the
// open confirmation does nothing.

// What the confirmation shows: at most stashMaxFiles lines of files, each in a text stashModalCells wide at most (so that
// it fits 80 columns with its border and padding), after a marker column of stashMarkerCells.
const (
	stashMaxFiles    = 20
	stashModalCells  = 68
	stashMarkerCells = 3
)

// noteCheckingStash is what the footer says while Yes waits for the status.
const noteCheckingStash = "Checking the repository..."

// stashEntry is one file a stash takes: the Changes level lists it once per area, the stash takes it once.
type stashEntry struct {
	key  string // the path as git says it, what two lists are compared by
	path string // the path made drawable
	// the areas the file is in; an untracked file is in no other
	staged, unstaged, untracked bool
}

// marker says in at most three cells where the file is: + staged, ~ changed and not staged, ? untracked.
func (e stashEntry) marker() string {
	var b strings.Builder
	if e.staged {
		b.WriteString("+")
	}
	if e.unstaged {
		b.WriteString("~")
	}
	if e.untracked {
		b.WriteString("?")
	}
	return b.String()
}

// stashEntriesOf are the distinct files the rows of the Changes level hold that a stash takes, in the order of the level:
// a conflict is not one (git refuses it) and the row `All changes` is not a file.
func stashEntriesOf(rows []changeRow) []stashEntry {
	var out []stashEntry
	at := map[string]int{}
	for _, r := range rows {
		if r.all || (r.Area != areaStaged && r.Area != areaUnstaged && r.Area != areaUntracked) {
			continue
		}
		i, seen := at[r.File.Path]
		if !seen {
			i = len(out)
			at[r.File.Path] = i
			out = append(out, stashEntry{key: r.File.Path, path: r.path})
		}
		switch r.Area {
		case areaStaged:
			out[i].staged = true
		case areaUnstaged:
			out[i].unstaged = true
		case areaUntracked:
			out[i].untracked = true
		}
	}
	return out
}

// sameStashList says two lists name the same files in the same areas, whatever the order git printed them in.
func sameStashList(a, b []stashEntry) bool {
	byKey := func(x, y stashEntry) int { return strings.Compare(x.key, y.key) }
	a, b = slices.Clone(a), slices.Clone(b)
	slices.SortFunc(a, byKey)
	slices.SortFunc(b, byKey)
	return slices.Equal(a, b)
}

// statusIsPartial says the status leaves files out of its list: a part of the tree was not read.
func statusIsPartial(st gitread.Status) bool {
	return st.Hidden() > 0 || st.Truncated || DigestOf(st).Skipped > 0
}

// stashConfirm is the open confirmation of N at the Stash level, nil when none is open.
type stashConfirm struct {
	gen     int
	entries []stashEntry
	// partial says the status the list comes from left files out: Yes refuses a status that differs in that too.
	partial bool
	modal   *components.ConfirmModal
	// scroll is the first file shown, visible how many are, width the cells a line may take
	scroll, visible, width int
	// checking says Yes was answered and the status is being read: the confirmation holds the keyboard until it answers.
	checking bool
}

// stashConfirmGeneration numbers the confirmations of the whole process. It is moved only in Update, and it is the
// package's and not the model's, for the reason stageAllGeneration is: the router builds the view again on a context switch.
var stashConfirmGeneration atomic.Int64

// stashYesMsg and stashNoMsg are the answers of the confirmation and stashStatusMsg the answer of the read Yes waits for,
// each with the number of the confirmation: one that is not the open one's does nothing.
type stashYesMsg struct{ gen int }

type stashNoMsg struct{ gen int }

type stashStatusMsg struct {
	gen     int // the confirmation
	viewGen int // the generation of reads the view was in when Yes was answered
	repo    string
	status  gitread.Status
	err     error
}

func (stashYesMsg) gitviewAnswer()    {}
func (stashNoMsg) gitviewAnswer()     {}
func (stashStatusMsg) gitviewAnswer() {}

// title is the question: how many files and how many of them are untracked, by distinct paths.
func (c *stashConfirm) title() string {
	untracked := 0
	for _, e := range c.entries {
		if e.untracked {
			untracked++
		}
	}
	return "Stash " + components.Plural(len(c.entries), "file", "files") + ", including " + strconv.Itoa(untracked) + " untracked?"
}

// message is the sentence about the ignored files and the files from the first one shown, then how many are not shown.
func (c *stashConfirm) message() string {
	lines := []string{"Ignored files are not included.", ""}
	first := min(c.scroll, len(c.entries)-c.visible)
	for _, e := range c.entries[first : first+c.visible] {
		path := cut(e.path, max(c.width-stashMarkerCells, 1))
		lines = append(lines, e.marker()+strings.Repeat(" ", stashMarkerCells-lipgloss.Width(e.marker()))+path)
	}
	if more := len(c.entries) - c.visible; more > 0 {
		lines = append(lines, "+"+strconv.Itoa(more)+" more")
	}
	return strings.Join(lines, "\n")
}

// fit lays the list out for a window: the most files that fit it, up to stashMaxFiles, so that the title and the buttons are
// always on screen. It keeps the focus of the buttons.
func (c *stashConfirm) fit(width, height int) {
	c.width = min(stashModalCells, max(width-10, 20))
	for c.visible = min(len(c.entries), stashMaxFiles); ; c.visible-- {
		c.scroll = max(min(c.scroll, len(c.entries)-c.visible), 0)
		c.modal.SetMessage(c.message())
		if c.visible <= 1 || height <= 0 || lipgloss.Height(c.modal.View()) <= height {
			return
		}
	}
}

// scrollBy moves the list by n files, never past either end.
func (c *stashConfirm) scrollBy(n int) {
	c.scroll = max(min(c.scroll+n, len(c.entries)-c.visible), 0)
	c.modal.SetMessage(c.message())
}

// handleNewStash is N at the Stash level: it opens the confirmation for what the Changes level displays. It reads nothing
// (Rule 110) and starts nothing.
func (m Model) handleNewStash(a shortcut.Availability) (tea.Model, tea.Cmd) {
	if !a.Enabled() {
		return m.refuse(a)
	}
	if m.numberedReadRunning() {
		return m, nil
	}
	if r, held := m.heldElsewhere(); held {
		return m, r.Post(&m.footer)
	}
	if m.reading() || m.repoFail != nil || !m.haveHead || !m.haveState || !m.statusInfo.Read {
		return m, reasonStateUnread.Post(&m.footer)
	}
	entries := stashEntriesOf(m.changes.Items())
	if len(entries) == 0 {
		return m, gitgraph.ReasonNothingToStash.Post(&m.footer)
	}
	c := &stashConfirm{gen: int(stashConfirmGeneration.Add(1)), entries: entries, partial: m.statusUnchecked()}
	c.modal = components.NewConfirmModal(c.title(), "")
	c.fit(m.width, m.height)
	m.stashConfirm = c
	return m, nil
}

// refitStashConfirm lays the confirmation out again for a new size.
func (m *Model) refitStashConfirm() {
	if m.stashConfirm != nil {
		m.stashConfirm.fit(m.width, m.height)
	}
}

// updateStashModal hands a key to the confirmation. The arrows and the page keys scroll its list and nothing else (the table
// under it never sees them); the buttons answer with the number of the confirmation. While the status is being read the
// keyboard is held and only esc, which closes it, acts.
func (m Model) updateStashModal(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	c := m.stashConfirm
	if c.checking {
		if msg.String() == "esc" {
			m.stashConfirm = nil
		}
		return m, nil
	}
	switch msg.String() {
	case "up":
		c.scrollBy(-1)
		return m, nil
	case "down":
		c.scrollBy(1)
		return m, nil
	case "pgup":
		c.scrollBy(-c.visible)
		return m, nil
	case "pgdown":
		c.scrollBy(c.visible)
		return m, nil
	}
	var cmd tea.Cmd
	c.modal, cmd = c.modal.Update(msg)
	if cmd == nil {
		return m, nil
	}
	gen := c.gen
	return m, func() tea.Msg {
		switch answer := cmd().(type) {
		case components.ConfirmModalYesMsg:
			return stashYesMsg{gen: gen}
		case components.ConfirmModalNoMsg:
			return stashNoMsg{gen: gen}
		default:
			return answer
		}
	}
}

// handleStashNo closes the confirmation of that opening and does nothing else.
func (m Model) handleStashNo(msg stashNoMsg) (tea.Model, tea.Cmd) {
	if m.stashConfirm == nil || m.stashConfirm.gen != msg.gen {
		return m, nil
	}
	m.stashConfirm = nil
	return m, nil
}

// handleStashYes is Yes: another operation on the repository is said at once; otherwise the status is read again, in one
// Cmd, and the answer decides.
func (m Model) handleStashYes(msg stashYesMsg) (tea.Model, tea.Cmd) {
	c := m.stashConfirm
	if c == nil || c.gen != msg.gen || c.checking {
		return m, nil
	}
	if r, held := m.heldElsewhere(); held {
		m.stashConfirm = nil
		return m, r.Post(&m.footer)
	}
	c.checking = true
	return m, readStashStatusCmd(m.ctx, c.gen, m.gen, m.repo, m.reads)
}

// readStashStatusCmd is the Cmd of Yes: the status, read once, copies in and one message out (Rule 110).
func readStashStatusCmd(ctx context.Context, gen, viewGen int, repo string, r reader) tea.Cmd {
	return func() tea.Msg {
		msg := stashStatusMsg{gen: gen, viewGen: viewGen, repo: repo}
		if r.status == nil {
			msg.err = errNoReader
			return msg
		}
		msg.status, msg.err = r.status(ctx, repo, gitread.StatusRequest{})
		return msg
	}
}

// handleStashStatus judges the status Yes asked for, in this order: a tree with nothing to stash is said first, a list that is
// not the one that was shown starts nothing and reads the repository again, and only the list that was shown starts the
// write. The display takes the status that was read when it is the generation on screen.
func (m Model) handleStashStatus(msg stashStatusMsg) (tea.Model, tea.Cmd) {
	c := m.stashConfirm
	if c == nil || !c.checking || c.gen != msg.gen || msg.repo != m.repo {
		return m, nil
	}
	m.stashConfirm = nil
	if msg.err != nil {
		log.Printf("ERROR [ui/gitgraph] stash: the status could not be read: %s", gitgraph.Drawable(logText(msg.err)))
		return m, gitgraph.ReasonCheckFailed.Post(&m.footer)
	}
	if m.current(msg.viewGen) {
		m.setStatus(msg.status)
	}
	now := stashEntriesOf(changeRows(msg.status.Files))
	switch {
	case len(now) == 0:
		return m, gitgraph.ReasonNothingToStash.Post(&m.footer)
	case !sameStashList(c.entries, now) || c.partial != statusIsPartial(msg.status):
		return m, tea.Batch(gitgraph.ReasonRepositoryChanged.Post(&m.footer), m.startReread(RereadEverything))
	}
	return m.startWrite(m.stashWrite())
}

// renderStashConfirm is the confirmation, centered in the viewport.
func (m Model) renderStashConfirm() string {
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.stashConfirm.modal.View(),
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)))
}
