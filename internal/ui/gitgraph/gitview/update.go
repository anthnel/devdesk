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

	case StateReadMsg:
		return m.handleState(msg)

	case HeadReadMsg:
		return m.handleHead(msg)

	case WorktreesReadMsg:
		return m.handleWorktrees(msg)

	case StatusSlowMsg:
		return m.handleStatusSlow(msg)

	case CommitsReadMsg:
		return m.handleCommits(msg)

	case MoreCommitsReadMsg:
		return m.handleMoreCommits(msg)

	case StatusReadMsg:
		return m.handleStatus(msg)

	case RefsReadMsg:
		return m.handleRefs(msg)

	case StashesReadMsg:
		return m.handleStashes(msg)

	case StashMemoryReadMsg:
		return m.handleStashMemory(msg)

	case stashDropPickedMsg:
		return m.handleStashDropPicked(msg)

	case stashDropCancelledMsg:
		return m.handleStashDropCancelled(msg)

	case stashPopPickedMsg:
		return m.handleStashPopPicked(msg)

	case stashPopCancelledMsg:
		return m.handleStashPopCancelled(msg)

	case GitOpResultMsg:
		return m.handleOpResult(msg)

	case SwitchLeftReadMsg:
		return m.handleSwitchLeftRead(msg)

	case WriteBusyMsg:
		return m.handleWriteBusy(msg)

	case jobs.ChangedMsg:
		m.jobs = msg.Runs
		return m, nil

	case branchNameCheckedMsg:
		return m.handleBranchNameChecked(msg)

	case commitReadMsg:
		return m.handleCommitRead(msg)

	case commitPickedMsg:
		return m.handleCommitPicked(msg)

	case commitCancelledMsg:
		return m.handleCommitCancelled(msg)

	case pushLFSReadMsg:
		return m.handlePushLFSRead(msg)

	case switchReadMsg:
		return m.handleSwitchRead(msg)

	case trackReadMsg:
		return m.handleTrackRead(msg)

	case switchPickedMsg:
		return m.handleSwitchPicked(msg)

	case switchCancelledMsg:
		return m.handleSwitchCancelled(msg)

	case deleteReadMsg:
		return m.handleDeleteRead(msg)

	case deletePickedMsg:
		return m.handleDeletePicked(msg)

	case deleteCancelledMsg:
		return m.handleDeleteCancelled(msg)

	case pruneReadMsg:
		return m.handlePruneRead(msg)

	case prunePickedMsg:
		return m.handlePrunePicked(msg)

	case pruneCancelledMsg:
		return m.handlePruneCancelled(msg)

	case stashYesMsg:
		return m.handleStashYes(msg)

	case stashNoMsg:
		return m.handleStashNo(msg)

	case stashStatusMsg:
		return m.handleStashStatus(msg)

	case stageAllPickedMsg:
		return m.handleStageAllPicked(msg)

	case stageAllCancelledMsg:
		return m.handleStageAllCancelled(msg)

	case pushPickedMsg:
		return m.handlePushPicked(msg)

	case pushCancelledMsg:
		return m.handlePushCancelled(msg)

	case CommitFilesReadMsg:
		return m.handleCommitFiles(msg)

	case shared.TerminalFocusMsg:
		return m.handleTerminalFocus(msg)

	case shared.ScanToolsMsg:
		m.tools = msg.Report
		return m, nil

	case jobs.FrameMsg:
		m.footer.SetBlinkPhase(msg.Blink)
		return m, nil

	case tea.KeyPressMsg:
		// a key reaches the view only while it is on screen, so no viewer is open any more: a diff
		// the router did not take leaves nothing behind that would swallow the next entry
		m.resuming = false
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
	// a confirmation left open while the view was elsewhere is not the question of this entry
	m.closePush()
	m.closeStageAll()
	m.stageCursor = nil
	m.closeSwitch()
	m.closeBranchForm()
	m.closeCommit()
	m.closePrune()
	m.branchDraft, m.commitDraft = "", ""
	m.dropLFSRead()
	m.dropSwitchRead()
	m.dropTrackRead()
	if m.repo == "" {
		return m, tea.Batch(m.footer.Info("No repository selected"), m.leaveCmd())
	}
	if m.resuming {
		// back from a diff in the viewer: the tables, the level and the cursor are as they were
		// left, and a read that was still running answers to this view wherever the user was
		m.resuming = false
		return m, nil
	}
	return m, m.startRead()
}

// startRead begins a generation of reads: the previous one is cancelled, the number moves, and
// the first read goes out. It starts no git: the reads of git all start from its answer, at once
// (startOpeningReads), so none waits for another that it does not need.
func (m *Model) startRead() tea.Cmd {
	m.cancelReads()
	m.gen = nextGen()
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.pending = partFacts
	m.repoFail = nil
	m.lfs = lfsKnowledge{}
	m.commitKnown = nil
	m.dropCommitRead()
	m.dropLFSRead()
	m.dropSwitchRead()
	m.dropTrackRead()
	m.dropDeleteRead()
	m.dropPruneRead()
	m.kept = ""
	m.paging.reset()
	m.endSlowStatus()
	return tea.Batch(readFactsCmd(m.gen, m.repo, m.reads), m.leftReadCmd())
}

// current says whether an answer belongs to the generation on screen.
func (m Model) current(gen int) bool { return gen != 0 && gen == m.gen }

// handleFacts takes the answer of the first read. A folder that is gone and a failure end the
// generation with the reason as the state of the view; a folder that is there starts the reads of
// git, all of them that need nothing the others will say.
func (m Model) handleFacts(msg FactsReadMsg) (tea.Model, tea.Cmd) {
	if !m.current(msg.gen) {
		return m, nil
	}
	m.pending &^= partFacts
	switch {
	case msg.Err != nil && errors.Is(msg.Err, context.Canceled):
		return m, nil
	case msg.Facts.Gone:
		m.setFolderFacts(msg.Facts)
		return m.failRepository(gitgraph.ReasonFolderGone)
	case msg.Err != nil:
		log.Printf("ERROR [ui/gitgraph] read repository: %s", gitgraph.Drawable(logText(msg.Err)))
		m.setFolderFacts(msg.Facts)
		return m.failRepository(failureOf(msg.Err, msg.Facts.Foreign))
	}
	m.facts.Gone, m.facts.Foreign, m.facts.GOOS, m.facts.WSL = false, msg.Facts.Foreign, msg.Facts.GOOS, msg.Facts.WSL
	m.haveFacts = true
	return m, m.startOpeningReads()
}

// setFolderFacts keeps what the stat said and forgets what an older generation read of git: a
// repository that cannot be read shows nothing of an older reading.
func (m *Model) setFolderFacts(f repoFacts) {
	m.facts, m.haveFacts, m.haveState, m.haveHead = f, true, false, false
}

// failRepository empties every level and keeps the reason: nothing of an older reading is shown
// for a repository that cannot be read now. The first reason of a generation stays: the reads
// that fail after it fail for the same cause.
func (m Model) failRepository(r gitgraph.Refusal) (tea.Model, tea.Cmd) {
	if m.repoFail != nil && r.Code != gitgraph.ReasonFolderGone.Code {
		return m, nil
	}
	m.repoFail = &r
	m.levelFail = [4]*gitgraph.Refusal{}
	m.clearTables()
	m.endSlowStatus()
	return m, nil
}

// failGeneration is failRepository for a failure of the state or of HEAD, the two reads that say
// whether the repository can be read at all: the reads of the generation still queued or running
// have nothing left to say, so they are cancelled and give their slots back at once, and what they
// answer is dropped (a cancellation says nothing). A failure of another read fails its level only
// and cancels nothing. Cancelling changes no field of the model.
func (m Model) failGeneration(r gitgraph.Refusal) (tea.Model, tea.Cmd) {
	m.cancelReads()
	return m.failRepository(r)
}

func (m *Model) clearTables() {
	m.page, m.statusInfo, m.refs, m.refsRead, m.stashTruncated = pageInfo{}, statusInfo{}, gitread.RefList{}, false, false
	m.stashOwned, m.stashOwnedRead, m.stashOwnedErr = nil, false, nil
	m.paging.reset()
	m.graph.SetItems(nil)
	m.changes.SetItems(nil)
	m.branches.SetItems(nil)
	m.stashes.SetItems(nil)
	m.closeFiles()
}

// startOpeningReads starts, at the same time, every read that needs nothing another read will
// say: the kind of the repository, HEAD, and the commits, the references and the stashes of the
// levels. The status and the list of the work trees start from the answer about the kind of
// repository (handleState): a bare repository has no status, and git is never asked for one.
// The reads share the bound of internal/gitread, so no more than gitread.MaxInFlight git
// processes run at once; each answers on its own and fills what it is for as it arrives.
func (m *Model) startOpeningReads() tea.Cmd {
	m.pending |= partState | partHead | partCommits | partRefs | partStashes
	return tea.Batch(
		readStateCmd(m.ctx, m.gen, m.repo, m.reads),
		readHeadCmd(m.ctx, m.gen, m.repo, m.reads),
		readCommitsCmd(m.ctx, m.gen, m.repo, m.reads),
		readRefsCmd(m.ctx, m.gen, m.repo, m.reads),
		readStashesCmd(m.ctx, m.gen, m.repo, m.reads),
	)
}

// handleState takes the kind of the repository and starts what depends on it: the status unless
// the repository is bare, and the list of the work trees for a linked one.
func (m Model) handleState(msg StateReadMsg) (tea.Model, tea.Cmd) {
	if !m.current(msg.gen) {
		return m, nil
	}
	m.pending &^= partState
	switch {
	case msg.Err != nil && errors.Is(msg.Err, context.Canceled):
		return m, nil
	case msg.Err != nil:
		log.Printf("ERROR [ui/gitgraph] read repository: %s", gitgraph.Drawable(logText(msg.Err)))
		return m.failGeneration(failureOf(msg.Err, msg.Foreign))
	case m.repoFail != nil:
		return m, nil
	}
	m.facts.State, m.haveState, m.facts.Main = msg.State, true, ""
	cmds := []tea.Cmd{readStashOwnedCmd(m.gen, msg.State.CommonDir, m.reads)}
	if msg.State.Bare {
		m.changes.SetItems(nil)
		m.statusInfo = statusInfo{}
		m.levelFail[levelIndex(keymap.GitChanges)] = nil
	} else {
		cmds = append(cmds, m.startStatus())
	}
	if msg.State.Linked {
		m.pending |= partWorktrees
		cmds = append(cmds, readWorktreesCmd(m.ctx, m.gen, m.repo, m.reads))
	}
	return m, tea.Batch(cmds...)
}

// startStatus starts the read of the status, and the wait that says so when it takes long.
func (m *Model) startStatus() tea.Cmd {
	m.pending |= partStatus
	m.endSlowStatus()
	slow, stop := context.WithCancel(m.ctx)
	m.stopSlow = stop
	return tea.Batch(
		readStatusCmd(m.ctx, m.gen, m.repo, m.reads),
		slowStatusCmd(slow, m.gen, statusSlowAfter),
	)
}

// endSlowStatus ends the wait for a slow status and forgets that it was said.
func (m *Model) endSlowStatus() {
	if m.stopSlow != nil {
		m.stopSlow()
		m.stopSlow = nil
	}
	m.statusSlow = false
}

// handleStatusSlow records that the status has taken longer than statusSlowAfter. The footer says
// it for as long as the read is under way; nothing says it again for an answer that arrives.
func (m Model) handleStatusSlow(msg StatusSlowMsg) (tea.Model, tea.Cmd) {
	if m.current(msg.gen) && m.pending&partStatus != 0 {
		m.statusSlow = true
	}
	return m, nil
}

// handleHead takes where HEAD is.
func (m Model) handleHead(msg HeadReadMsg) (tea.Model, tea.Cmd) {
	if !m.current(msg.gen) {
		return m, nil
	}
	m.pending &^= partHead
	switch {
	case msg.Err != nil && errors.Is(msg.Err, context.Canceled):
		return m, nil
	case msg.Err != nil:
		log.Printf("ERROR [ui/gitgraph] read repository: %s", gitgraph.Drawable(logText(msg.Err)))
		return m.failGeneration(failureOf(msg.Err, msg.Foreign))
	case m.repoFail != nil:
		return m, nil
	}
	m.facts.Head, m.haveHead = msg.Head, true
	m.relabelCommits()
	return m, nil
}

// handleWorktrees names the main work tree of a linked one.
func (m Model) handleWorktrees(msg WorktreesReadMsg) (tea.Model, tea.Cmd) {
	if !m.current(msg.gen) {
		return m, nil
	}
	m.pending &^= partWorktrees
	if m.repoFail == nil {
		m.facts.Main = msg.Main
	}
	return m, nil
}

// answered settles a read of the current generation and reports whether the answer is to be
// used: a cancellation says nothing and is not used.
func (m *Model) answered(p part, l keymap.GitLevel, op string, err error) bool {
	m.pending &^= p
	switch {
	case m.repoFail != nil:
		// the repository cannot be read: what a level read before or after says is of no use
		return false
	case err == nil:
		m.levelFail[levelIndex(l)] = nil
		return true
	case errors.Is(err, context.Canceled):
		return false
	}
	log.Printf("ERROR [ui/gitgraph] read %s: %s", op, gitgraph.Drawable(logText(err)))
	r := unreadable(err)
	if p == 0 {
		// no part: the read of a page after the first, which leaves the rows loaded as they are
		r = unreadableMore(err)
	}
	m.levelFail[levelIndex(l)] = &r
	return false
}

func (m Model) handleCommits(msg CommitsReadMsg) (tea.Model, tea.Cmd) {
	if !m.current(msg.gen) || !m.answered(partCommits, keymap.GitGraph, "commits", msg.Err) {
		return m, nil
	}
	m.setCommits(msg.Page)
	if m.paging.reloaded {
		m.paging.reloaded = false
		return m, m.footer.Info(noteHistoryChanged)
	}
	return m, nil
}

// handleMoreCommits takes a page after the first. An answer that is not the current request of the
// current generation is dropped, whatever it holds. A reference that moved since the last page
// (ErrStaleCursor) reads the whole history again from the start, as ctrl+r does, with the lanes
// empty; any other failure keeps the rows and says so, and the next move onto the last row asks
// again.
func (m Model) handleMoreCommits(msg MoreCommitsReadMsg) (tea.Model, tea.Cmd) {
	if !m.current(msg.gen) || !m.paging.reading || msg.seq != m.paging.seq || msg.From != m.paging.next {
		return m, nil
	}
	m.paging.reading = false
	if errors.Is(msg.Err, gitread.ErrStaleCursor) {
		cmd := m.startRead()
		m.paging.reloaded = true
		return m, cmd
	}
	if m.answered(0, keymap.GitGraph, "commits", msg.Err) {
		m.appendCommits(msg.Page)
	}
	return m, nil
}

func (m Model) handleStatus(msg StatusReadMsg) (tea.Model, tea.Cmd) {
	if !m.current(msg.gen) {
		return m, nil
	}
	m.endSlowStatus()
	if m.answered(partStatus, keymap.GitChanges, "status", msg.Err) {
		m.setStatus(msg.Status)
	} else {
		m.stageCursor = nil
	}
	return m, nil
}

func (m Model) handleRefs(msg RefsReadMsg) (tea.Model, tea.Cmd) {
	if m.current(msg.gen) && m.answered(partRefs, keymap.GitBranches, "references", msg.Err) {
		m.refsRead = true
		m.setRefs(msg.Refs)
		m.relabelCommits()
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
	if m.push != nil || m.stageAll != nil || m.switchConfirm != nil || m.deleteConfirm != nil || m.pruneConfirm != nil || m.stashConfirm != nil || m.stashDrop != nil || m.stashPop != nil {
		return m, nil
	}
	if m.commitAsk != nil {
		return m, nil
	}
	if m.branchForm != nil {
		return m.handleBranchPaste(msg)
	}
	if m.commitForm != nil {
		return m.handleCommitPaste(msg)
	}
	if m.InEditMode() {
		return m, m.tableUpdate(msg)
	}
	return m, nil
}

// handleKeyMsg routes a key. The filter comes first (Rule 136): while it has the keyboard every
// key is text. The keys that act are esc, tab, shift+tab, / and ctrl+r, enter on a commit or a
// file (the diff, in the viewer), and the keys of the table that move the cursor; every other key
// of the key table is greyed, and pressing it says why (Rule 130) from the availability the
// header reads.
func (m Model) handleKeyMsg(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.push != nil {
		return m.updatePushModal(msg)
	}
	if m.stageAll != nil {
		return m.updateStageAllModal(msg)
	}
	if m.stashConfirm != nil {
		return m.updateStashModal(msg)
	}
	if m.stashDrop != nil {
		return m.updateStashDropModal(msg)
	}
	if m.stashPop != nil {
		return m.updateStashPopModal(msg)
	}
	if m.switchConfirm != nil {
		return m.updateSwitchModal(msg)
	}
	if m.deleteConfirm != nil {
		return m.updateDeleteModal(msg)
	}
	if m.pruneConfirm != nil {
		return m.updatePruneModal(msg)
	}
	if m.branchForm != nil {
		return m.updateBranchForm(msg)
	}
	if m.commitAsk != nil {
		return m.updateCommitModal(msg)
	}
	if m.commitForm != nil {
		return m.updateCommitForm(msg)
	}
	if m.InEditMode() {
		return m, m.tableUpdate(msg)
	}
	a := m.availability()
	switch msg.String() {
	case "esc":
		return m.handleEsc()
	case "tab":
		m.closeFiles()
		m.level = m.shift(1)
	case "shift+tab":
		m.closeFiles()
		m.level = m.shift(-1)
	case "/":
		return m, m.filterBar().ActivateSearch()
	case "ctrl+r":
		return m.handleRefresh()
	case "up", "down", "pgup", "pgdown", "home", "end":
		return m.handleMove(msg)
	case "enter":
		return m.handleEnter(a.Enter)
	case keymap.New:
		if m.level == keymap.GitGraph || m.level == keymap.GitBranches {
			return m.handleNewBranch(a.New)
		}
		if m.level == keymap.GitChanges {
			return m.handleNewCommit()
		}
		return m.handleNewStash(a.New)
	case keymap.Delete:
		if m.opensDelete() {
			return m.handleDeleteBranch(a.Delete)
		}
		if m.level == keymap.GitStash {
			return m.handleDropStash(a.Delete)
		}
		return m.refuse(a.Delete)
	case keymap.Space:
		if m.level == keymap.GitChanges {
			return m.handleSpace()
		}
		return m.refuse(a.Space)
	case keymap.Fetch:
		return m.handleFetch(a.Fetch)
	case keymap.Publish:
		return m.handlePublish(a.Publish)
	case keymap.Prune:
		return m.handlePrune(a.Prune)
	case keymap.Pager:
		return m.handleHookOutput(a.HookOutput)
	}
	return m, nil
}

// handleEsc goes back one step: from the files of a commit to the commits, from a level to the
// workspaces list. Cancelling the read of the files is part of closing them.
func (m Model) handleEsc() (tea.Model, tea.Cmd) {
	// one order: the open confirmation (it holds the keyboard and answers esc itself), else the write that runs, else the
	// files of a commit, else back to the workspaces list
	if m.op.running() {
		cmd := m.cancelOperation()
		return m, cmd
	}
	if m.lfsRead != nil {
		m.dropLFSRead()
		return m, nil
	}
	if m.commitPre != nil {
		m.dropCommitRead()
		return m, nil
	}
	if m.switchPre != nil {
		m.dropSwitchRead()
		return m, nil
	}
	if m.trackPre != nil {
		m.dropTrackRead()
		return m, nil
	}
	if m.deletePre != nil {
		m.dropDeleteRead()
		return m, nil
	}
	if m.prunePre != nil {
		m.dropPruneRead()
		return m, nil
	}
	if m.files != nil {
		m.closeFiles()
		return m, nil
	}
	return m, m.leaveCmd()
}

// handleEnter is the key that opens something: the files of a commit at the Graph level, the diff of a
// file or of a commit at the files of a commit and at the Changes level.
func (m Model) handleEnter(a shortcut.Availability) (tea.Model, tea.Cmd) {
	switch {
	case !a.Enabled():
		return m.refuse(a)
	case m.level == keymap.GitStash:
		return m.handlePopStash(a)
	case m.opensFiles():
		return m.openFiles()
	case m.opensDiff():
		return m.openDiff()
	case m.opensSwitch():
		return m.handleSwitch()
	case m.opensTrack():
		return m.handleTrack()
	}
	return m.refuse(a)
}

// handleMove moves the cursor of the level on screen. On the Graph level, reaching the last row of a
// history that goes on reads the next page, and pressing down on the last row of one that does not
// says so.
func (m Model) handleMove(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.level != keymap.GitGraph || m.files != nil {
		return m, m.tableUpdate(msg)
	}
	wasLast := m.onLastCommit()
	cmd := m.tableUpdate(msg)
	key := msg.String()
	m.paging.hitEnd = wasLast && (key == "down" || key == "pgdown") && !m.page.More && !m.page.Capped &&
		m.pending&m.levelParts() == 0
	load := m.loadMore()
	return m, tea.Batch(cmd, load)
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
	if m.reading() || m.op.running() {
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
	m.CancelAll()
	repo := m.repo
	return func() tea.Msg { return LeaveMsg{Repo: repo} }
}

// tableUpdate hands a message to the table of the level on screen.
func (m *Model) tableUpdate(msg tea.Msg) tea.Cmd {
	if m.onFiles() {
		return m.files.table.Update(msg)
	}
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
	m.fitBranchForm()
	m.fitCommitForm()
	m.refitPruneModal()
	m.refitStashConfirm()
	m.refitStashDrop()
	m.refitStashPop()
	h := max(height-1, 1)
	if cells := graphBudget(width); cells != m.graphCells {
		m.graphCells = cells
		m.redrawLanes()
	}
	m.graph.Resize(width, h)
	m.changes.Resize(width, h)
	m.branches.Resize(width, h)
	m.stashes.Resize(width, h)
	if m.files != nil {
		m.files.table.Resize(width, h)
	}
}

// logText is the text of an error for the log, with git's own words when it has them.
func logText(err error) string {
	var re interface{ LogText() string }
	if errors.As(err, &re) {
		return re.LogText()
	}
	return err.Error()
}
