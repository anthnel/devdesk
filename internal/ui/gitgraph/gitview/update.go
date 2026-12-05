package gitview

import (
	"context"
	"errors"
	"log"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// Init starts nothing itself: it cannot change the model, so it returns the signal that makes
// Update start the reads. The router calls it on every entry into the view, so each entry reads
// the repository again; nothing reads it while the view stays open.
func (m Model) Init() tea.Cmd {
	return func() tea.Msg { return enteredMsg{} }
}

// Update handles messages. It reads nothing: a read is a Cmd it returns.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
		return m, nil

	case enteredMsg:
		return m.handleEntered()

	case FactsReadMsg:
		return m.handleFacts(msg)

	case CommitsReadMsg:
		return m.handleCommits(msg)

	case StatusReadMsg:
		return m.handleStatus(msg)

	case RefsReadMsg:
		return m.handleRefs(msg)

	case StashesReadMsg:
		return m.handleStashes(msg)

	case shared.TerminalFocusMsg:
		return m.handleTerminalFocus(msg)

	case shared.ScanToolsMsg:
		m.tools = msg.Report
		return m, nil

	case jobs.FrameMsg:
		m.footer.SetBlinkPhase(msg.Blink)
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKeyMsg(msg)

	case tea.PasteMsg:
		return m.handlePaste(msg)
	}
	m.footer.Handle(msg)
	return m, nil
}

// handleEntered starts the reads of the repository, or, for a view built with no repository,
// says so and goes back to the workspaces list.
func (m Model) handleEntered() (tea.Model, tea.Cmd) {
	if m.repo == "" {
		return m, tea.Batch(m.footer.Info("No repository selected"), m.leaveCmd())
	}
	return m, m.startRead()
}

// startRead begins a generation of reads: the previous one is cancelled, the number moves, and
// the first read goes out. The others start from its answer, which says what kind of repository
// it is.
func (m *Model) startRead() tea.Cmd {
	m.Cancel()
	m.gen = nextGen()
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.pending = partFacts
	return readFactsCmd(m.ctx, m.gen, m.repo, m.reads)
}

// current says whether an answer belongs to the generation on screen.
func (m Model) current(gen int) bool { return gen != 0 && gen == m.gen }

// handleFacts takes the answer of the first read. A folder that is gone and a failure end the
// generation with the reason as the state of the view; a repository starts the other reads.
func (m Model) handleFacts(msg FactsReadMsg) (tea.Model, tea.Cmd) {
	if !m.current(msg.gen) {
		return m, nil
	}
	m.pending &^= partFacts
	switch {
	case msg.Err != nil && errors.Is(msg.Err, context.Canceled):
		return m, nil
	case msg.Facts.Gone:
		m.facts, m.haveFacts = msg.Facts, true
		return m.failRepository(gitgraph.ReasonFolderGone)
	case msg.Err != nil:
		log.Printf("ERROR [ui/gitgraph] read repository: %s", gitgraph.Drawable(logText(msg.Err)))
		m.facts, m.haveFacts = msg.Facts, true
		return m.failRepository(failureOf(msg.Err, msg.Facts.Foreign))
	}
	m.facts, m.haveFacts, m.repoFail = msg.Facts, true, nil
	return m, m.startLevelReads()
}

// failRepository empties every level and keeps the reason: nothing of an older reading is shown
// for a repository that cannot be read now.
func (m Model) failRepository(r gitgraph.Refusal) (tea.Model, tea.Cmd) {
	m.repoFail = &r
	m.levelFail = [4]*gitgraph.Refusal{}
	m.clearTables()
	return m, nil
}

func (m *Model) clearTables() {
	m.page, m.statusInfo, m.refs, m.refsRead, m.stashTruncated = pageInfo{}, statusInfo{}, gitread.RefList{}, false, false
	m.graph.SetItems(nil)
	m.changes.SetItems(nil)
	m.branches.SetItems(nil)
	m.stashes.SetItems(nil)
}

// startLevelReads starts the reads of the four levels: the status only when there is a work
// tree to read it from.
func (m *Model) startLevelReads() tea.Cmd {
	cmds := []tea.Cmd{
		readCommitsCmd(m.ctx, m.gen, m.repo, m.reads),
		readRefsCmd(m.ctx, m.gen, m.repo, m.reads),
		readStashesCmd(m.ctx, m.gen, m.repo, m.reads),
	}
	m.pending |= partCommits | partRefs | partStashes
	if m.facts.State.Bare {
		m.changes.SetItems(nil)
		m.statusInfo = statusInfo{}
		m.levelFail[levelIndex(keymap.GitChanges)] = nil
	} else {
		cmds = append(cmds, readStatusCmd(m.ctx, m.gen, m.repo, m.reads))
		m.pending |= partStatus
	}
	return tea.Batch(cmds...)
}

// answered settles a read of the current generation and reports whether the answer is to be
// used: a cancellation says nothing and is not used.
func (m *Model) answered(p part, l keymap.GitLevel, op string, err error) bool {
	m.pending &^= p
	switch {
	case err == nil:
		m.levelFail[levelIndex(l)] = nil
		return true
	case errors.Is(err, context.Canceled):
		return false
	}
	log.Printf("ERROR [ui/gitgraph] read %s: %s", op, gitgraph.Drawable(logText(err)))
	r := unreadable(err)
	m.levelFail[levelIndex(l)] = &r
	return false
}

func (m Model) handleCommits(msg CommitsReadMsg) (tea.Model, tea.Cmd) {
	if m.current(msg.gen) && m.answered(partCommits, keymap.GitGraph, "commits", msg.Err) {
		m.setCommits(msg.Page)
	}
	return m, nil
}

func (m Model) handleStatus(msg StatusReadMsg) (tea.Model, tea.Cmd) {
	if m.current(msg.gen) && m.answered(partStatus, keymap.GitChanges, "status", msg.Err) {
		m.setStatus(msg.Status)
	}
	return m, nil
}

func (m Model) handleRefs(msg RefsReadMsg) (tea.Model, tea.Cmd) {
	if m.current(msg.gen) && m.answered(partRefs, keymap.GitBranches, "references", msg.Err) {
		m.refsRead = true
		m.setRefs(msg.Refs)
	}
	return m, nil
}

func (m Model) handleStashes(msg StashesReadMsg) (tea.Model, tea.Cmd) {
	if m.current(msg.gen) && m.answered(partStashes, keymap.GitStash, "stashes", msg.Err) {
		m.setStashes(msg.List)
	}
	return m, nil
}

// handlePaste hands pasted text to the filter while it has the keyboard; with no field focused
// a paste is dropped, never read as keys (Rule 111).
func (m Model) handlePaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	if m.InEditMode() {
		return m, m.tableUpdate(msg)
	}
	return m, nil
}

// handleKeyMsg routes a key. The filter comes first (Rule 136): while it has the keyboard every
// key is text. The keys that act are esc, tab, shift+tab, / and ctrl+r, and the keys of the
// table that move the cursor; every other key of the key table is greyed, and pressing it says
// why (Rule 130) from the availability the header reads.
func (m Model) handleKeyMsg(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.InEditMode() {
		return m, m.tableUpdate(msg)
	}
	a := m.availability()
	switch msg.String() {
	case "esc":
		return m, m.leaveCmd()
	case "tab":
		m.level = m.shift(1)
	case "shift+tab":
		m.level = m.shift(-1)
	case "/":
		return m, m.filterBar().ActivateSearch()
	case "ctrl+r":
		return m.handleRefresh()
	case "up", "down", "pgup", "pgdown", "home", "end":
		return m, m.tableUpdate(msg)
	case "enter":
		return m.refuse(a.Enter)
	case keymap.New:
		return m.refuse(a.New)
	case keymap.Delete:
		return m.refuse(a.Delete)
	case keymap.Space:
		return m.refuse(a.Space)
	case keymap.Fetch:
		return m.refuse(a.Fetch)
	case keymap.Publish:
		return m.refuse(a.Publish)
	}
	return m, nil
}

// handleTerminalFocus reads the repository again when the terminal gets the focus back after a
// blur: another program may have changed it meanwhile. A read under way is replaced rather than
// refused (the router sends this message with no footer to carry a refusal, and the answer of the
// older generation would be as old as the blur). The entry of the view, a blur and a focus with
// no blur before it read nothing, and nothing reads the repository on a timer.
func (m Model) handleTerminalFocus(msg shared.TerminalFocusMsg) (tea.Model, tea.Cmd) {
	if !msg.Resume || !msg.Focused || m.repo == "" {
		return m, nil
	}
	cmd := m.startRead()
	return m, cmd
}

// handleRefresh reads the repository again, unless a read is under way: a second one would only
// start the same processes twice.
func (m Model) handleRefresh() (tea.Model, tea.Cmd) {
	if m.reading() {
		return m, gitgraph.ReasonOperationRunning.Post(&m.footer)
	}
	return m, m.startRead()
}

// refuse says why a key that is greyed does nothing, at the level of the reason (Rule 130).
func (m Model) refuse(a shortcut.Availability) (tea.Model, tea.Cmd) {
	if a.Enabled() {
		// no key acts yet: a lit one would be a key that does nothing, which is never silent
		return m, reasonNotYet.Post(&m.footer)
	}
	return m, m.footer.Warn(a.Reason)
}

// leaveCmd asks the router to go back to the workspaces list. The reads under way end with it.
func (m Model) leaveCmd() tea.Cmd {
	m.Cancel()
	repo := m.repo
	return func() tea.Msg { return LeaveMsg{Repo: repo} }
}

// tableUpdate hands a message to the table of the level on screen.
func (m *Model) tableUpdate(msg tea.Msg) tea.Cmd {
	switch m.level {
	case keymap.GitChanges:
		return m.changes.Update(msg)
	case keymap.GitBranches:
		return m.branches.Update(msg)
	case keymap.GitStash:
		return m.stashes.Update(msg)
	}
	return m.graph.Update(msg)
}

// resize lays every table out, the ones that are not on screen too, so changing level never
// shows a table sized for another window. The footer's lines are asked of the router by
// GetFooterHeight, so they are not taken off the tables here.
func (m *Model) resize(width, height int) {
	m.width, m.height = width, height
	h := max(height-1, 1)
	m.graph.Resize(width, h)
	m.changes.Resize(width, h)
	m.branches.Resize(width, h)
	m.stashes.Resize(width, h)
}

// logText is the text of an error for the log, with git's own words when it has them.
func logText(err error) string {
	var re interface{ LogText() string }
	if errors.As(err, &re) {
		return re.LogText()
	}
	return err.Error()
}
