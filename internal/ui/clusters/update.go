package clusters

import (
	"context"
	"errors"
	"log"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// Init asks the router for the prerequisites. The router calls it on every entry into the view, so
// each entry reads the list again; nothing reads it while the view stays open (no polling). An answer
// that lands while another view is on screen is lost on purpose: nothing reads for a view nobody
// sees, and the next entry reads. Init cannot change the model (it is a value receiver whose result the
// router drops), so the entry is also a message to the view: viewEnteredMsg closes a confirmation of a
// deletion the user left open when the palette took them elsewhere, whose frozen cluster may be long out of
// date.
func (m Model) Init() tea.Cmd { return tea.Batch(requestPrerequisites(false), viewEntered) }

// viewEnteredMsg is the view's own signal that it was entered (again): Init returns it as a Cmd and the
// router hands it to the view on screen.
type viewEnteredMsg struct{}

// viewEntered is the Cmd that delivers viewEnteredMsg.
func viewEntered() tea.Msg { return viewEnteredMsg{} }

// handleViewEntered closes the confirmation of a deletion and the choices of `Y` and `K`: a view entered afresh
// starts from its list.
func (m Model) handleViewEntered() (tea.Model, tea.Cmd) {
	m = m.closeCopyChoice()
	m = m.closePowerChoice()
	return m.handleDeleteCancelled()
}

// Update handles messages.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
		return m, nil

	case viewEnteredMsg:
		return m.handleViewEntered()

	case ProfileChecksMsg:
		return m.handleChecks(msg)

	case shared.ClusterPrerequisitesMsg:
		return m.handlePrerequisites(msg)

	case ClustersListedMsg:
		return m.handleListed(msg)

	case jobs.ChangedMsg:
		return m.handleJobsChanged(msg)

	case ClusterCreatedMsg:
		return m.handleCreated(msg)

	case ClusterDeletedMsg:
		return m.handleDeleted(msg)

	case ClusterPowerDoneMsg:
		return m.handlePowerDone(msg)

	case clusterPowerPickedMsg:
		return m.handlePowerPicked(msg)

	case clusterPowerCancelledMsg:
		return m.handlePowerCancelled(msg)

	case clustersRelistMsg:
		return m.handleRelist(msg)

	case components.TypedConfirmModalYesMsg:
		return m.handleDeleteConfirmed(msg)

	case components.TypedConfirmModalNoMsg:
		return m.handleDeleteCancelled()

	case KubeconfigExportCopiedMsg:
		return m.handleExportCopied(msg)

	case components.ChoiceModalPickedMsg:
		return m.handleCopyPicked(msg)

	case components.ChoiceModalCancelledMsg:
		return m.handleCopyCancelled()

	case jobs.FrameMsg:
		return m.handleFrameMsg(msg)

	case tea.KeyPressMsg:
		return m.handleKeyMsg(msg)

	case tea.PasteMsg:
		return m.handlePaste(msg)
	}

	m.footer.Handle(msg)
	if m.deleteModal != nil { // the blink of the cursor of the field of the confirmation
		return m.toDeleteModal(msg)
	}
	if m.form != nil { // the blink of the cursor of the Name input
		var cmd tea.Cmd
		m.form.name, cmd = m.form.name.Update(msg)
		return m, cmd
	}
	return m, nil
}

// handlePrerequisites takes the router's answer and, when nothing blocks, starts one read with the
// backend that was judged. A verdict that blocks empties the table, makes any read in flight stale and
// ends the state of the engine: what blocks is said first, as the derived line of the footer.
func (m Model) handlePrerequisites(msg shared.ClusterPrerequisitesMsg) (tea.Model, tea.Cmd) {
	if msg.State == nil {
		return m, nil
	}
	p := msg.State.Prerequisites
	m.backend, m.prereq = msg.State.Backend, &p
	if p.Blocks() {
		m.listSeq++
		m.listing, m.settled = false, true
		m.awaitingReturn = nil // nothing can be read any more: nobody waits for a return
		m.engineDown.Clear()
		m.clearRows()
		return m, nil
	}
	read := m.startList()
	fresh := msg.State != m.noticed
	m.noticed = msg.State
	if n := p.Notice(); fresh && n.Level == cluster.NoticeInfo {
		return m, tea.Batch(m.footer.Info(n.Text), read)
	}
	return m, read
}

// handleListed takes the answer of a read. An answer that is not the current read's is dropped. A
// cancellation says nothing. An engine that could not be asked at all empties the table and becomes the
// state of the view; any other failure keeps the rows and says its sentence, with the cause in the log.
func (m Model) handleListed(msg ClustersListedMsg) (tea.Model, tea.Cmd) {
	if msg.Seq != m.listSeq {
		return m, nil
	}
	m.listing, m.settled = false, true
	switch {
	case msg.Err == nil:
		m.engineDown.Clear()
		m.noteReturns(msg)
		m.forgetGoneLeftovers(msg)
		m.setRows(msg.Rows)
		m.dedicated = msg.Dedicated
		m.refreshForm()
		return m, m.syncNodes()
	case errors.Is(msg.Err, context.Canceled):
		return m, nil
	}
	log.Printf("ERROR [ui/clusters] list: %s", cluster.LogText(msg.Err))
	if m.engineDown.Observe(msg.Err) {
		m.clearRows()
		return m, nil
	}
	return m, m.footer.Error(cluster.UserMessage(msg.Err))
}

// setRows replaces the rows, with the activity the registry copy gives them, and keeps the cursor on
// the cluster it was on, or puts it on the one that was just created. A read the user asked for is a
// moment to measure the columns again.
func (m *Model) setRows(rows []ClusterRow) {
	name := ""
	if row, ok := m.table.Selected(); ok {
		name = row.Cluster.Name
	}
	withActivity := make([]ClusterRow, len(rows))
	for i, row := range rows {
		withActivity[i] = m.withActivity(row)
	}
	m.table.SetItems(withActivity)
	m.table.Remeasure()
	if m.selectAfterList != "" {
		name, m.selectAfterList = m.selectAfterList, ""
	}
	followCursor(&m.table, name, func(r ClusterRow) string { return r.Cluster.Name })
}

// clearRows empties the list, and with it the nodes of the cluster that was open: nodes of a list that
// is gone are not shown.
func (m *Model) clearRows() {
	m.table.SetItems(nil)
	m.leaveNodes()
}

// handleFrameMsg takes the animation's frame: the blink phase of the table and of the footer dot,
// read at render. No row is rebuilt and the router owns the chain, so no Cmd comes back.
func (m Model) handleFrameMsg(msg jobs.FrameMsg) (tea.Model, tea.Cmd) {
	m.table.SetBlinkPhase(msg.Blink)
	m.nodeTable.SetBlinkPhase(msg.Blink)
	m.footer.SetBlinkPhase(msg.Blink)
	return m, nil
}

// handlePaste hands pasted text to the confirmation of a deletion, the creation form or the filter while
// one has the keyboard; with no field focused a paste
// is dropped, never read as keys (Rule 111).
func (m Model) handlePaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	if m.deleteModal != nil {
		return m.toDeleteModal(msg)
	}
	if m.copyChoice != nil || m.powerChoice != nil { // a choice has no field: a paste goes nowhere
		return m, nil
	}
	if m.form != nil {
		return m.handleFormPaste(msg)
	}
	if m.InEditMode() {
		return m.forwardToTable(msg)
	}
	return m, nil
}

// handleKeyMsg routes a key. The confirmation of a deletion comes first, then the creation form, then the
// filter (Rule 136): while one of them has the keyboard, every key is text. Any other key is a key of the
// user, so it reads the failure of an operation (R18) and the return of a cluster when status() showed it.
// `N` opens the creation form, or says why it cannot (Rule 130); `D` opens the confirmation of a deletion, or
// says why it cannot; `K` opens the choice of what the state of the cluster allows; `Y` opens the choice of the line to copy. → and ← (or esc) go down into the nodes of a
// cluster and back.
func (m Model) handleKeyMsg(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.deleteModal != nil {
		return m.toDeleteModal(msg)
	}
	if m.copyChoice != nil {
		return m.toCopyChoice(msg)
	}
	if m.powerChoice != nil {
		return m.toPowerChoice(msg)
	}
	if m.form != nil {
		return m.handleFormKey(msg)
	}
	// One reading of the screen, before anything changes: each line is read only if it was the one shown.
	shown := m.status().Text
	m.acknowledgeShownFailure(shown)
	m.acknowledgeShownReturn(shown)
	if m.InEditMode() {
		return m.forwardToTable(msg)
	}
	a := m.availability()
	switch msg.String() {
	case keymap.New:
		if !a.Create.Enabled() {
			return m.refuse(a.Create)
		}
		return m.openCreateForm()
	case keymap.Delete:
		return m.openDeleteModal()
	case keymap.Copy:
		return m.openCopyChoice()
	case keymap.Kill:
		return m.openPowerChoice()
	case "right":
		return m.openNodes()
	case "left", "esc":
		return m.closeNodes()
	case "ctrl+r":
		return m.handleRefresh()
	case ".":
		return m.cycleSort()
	case "/":
		cmd := m.filterBar().ActivateSearch() // the bar lives in m: activate it before m is returned
		return m, cmd
	}
	return m.forwardToTable(msg)
}

// forwardToTable hands a message to the table of the level on screen.
func (m Model) forwardToTable(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.level == levelNodes {
		return m, m.nodeTable.Update(msg)
	}
	return m, m.table.Update(msg)
}

// cycleSort moves the table of the level on to its next sortable column. It reads the same availability
// the header does (Rule 130).
func (m Model) cycleSort() (tea.Model, tea.Cmd) {
	if sort := m.availability().Sort; !sort.Enabled() {
		return m.refuse(sort)
	}
	if m.level == levelNodes {
		m.nodeTable.CycleSort()
	} else {
		m.table.CycleSort()
	}
	return m, nil
}

// handleRefresh detects the tool again and reads the list again, unless a read is already in flight:
// a second ctrl+r would only start a second process of the tool, so it says so and does nothing.
func (m Model) handleRefresh() (tea.Model, tea.Cmd) {
	if m.listing {
		return m, m.footer.Info(msgReading)
	}
	return m, requestPrerequisites(true)
}

// filterBar is the filter bar of the level on screen: each level has its own (Rule 136). It points into
// the model, so it has a pointer receiver: a copy of the model would hand out a bar nobody keeps.
func (m *Model) filterBar() *components.FilterBar {
	if m.level == levelNodes {
		return m.nodeTable.FilterBar()
	}
	return m.table.FilterBar()
}

// InEditMode tells the router the confirmation of a deletion, the choice of `Y` or `K`, the creation form or the
// filter has the keyboard (app.FormView): a letter is text there, and ? and q are not keys of the router.
func (m Model) InEditMode() bool {
	return m.deleteModal != nil || m.copyChoice != nil || m.powerChoice != nil || m.form != nil || m.filterBar().InEditMode()
}

// resize lays both tables out, the nodes' too while they are closed, so opening a cluster never shows
// a table sized for another window. The footer's lines are asked of the router by GetFooterHeight, so
// they are not taken off the tables here.
func (m *Model) resize(width, height int) {
	m.width, m.height = width, height
	m.table.Resize(width, max(height-1, 1))
	m.nodeTable.Resize(width, max(height-1, 1))
	if m.deleteModal != nil {
		m.deleteModal.SetSize(m.usableWidth(), height)
	}
	if m.copyChoice != nil && m.copyTarget != nil {
		m.resizeCopyChoice()
	}
	if m.powerChoice != nil && m.powerTarget != nil {
		m.resizePowerChoice()
	}
	if m.form != nil {
		m.form.resize(width, height)
	}
}
