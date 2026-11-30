package clusters

import (
	"context"
	"errors"
	"log"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// Init asks the router for the prerequisites. The router calls it on every entry into the view, so
// each entry reads the list again; nothing reads it while the view stays open (no polling). An answer
// that lands while another view is on screen is lost on purpose: nothing reads for a view nobody
// sees, and the next entry reads.
func (m Model) Init() tea.Cmd { return requestPrerequisites(false) }

// Update handles messages.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
		return m, nil

	case shared.ClusterPrerequisitesMsg:
		return m.handlePrerequisites(msg)

	case ClustersListedMsg:
		return m.handleListed(msg)

	case jobs.FrameMsg:
		return m.handleFrameMsg(msg)

	case tea.KeyPressMsg:
		return m.handleKeyMsg(msg)

	case tea.PasteMsg:
		return m.handlePaste(msg)
	}

	m.footer.Handle(msg)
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
		m.engineDown.Clear()
		m.table.SetItems(nil)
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
		m.setRows(msg.Rows)
		return m, nil
	case errors.Is(msg.Err, context.Canceled):
		return m, nil
	}
	log.Printf("ERROR [ui/clusters] list: %s", cluster.LogText(msg.Err))
	if m.engineDown.Observe(msg.Err) {
		m.table.SetItems(nil)
		return m, nil
	}
	return m, m.footer.Error(cluster.UserMessage(msg.Err))
}

// setRows replaces the rows and keeps the cursor on the cluster it was on. A read the user asked for is
// a moment to measure the columns again.
func (m *Model) setRows(rows []ClusterRow) {
	name := ""
	if row, ok := m.table.Selected(); ok {
		name = row.Cluster.Name
	}
	m.table.SetItems(rows)
	m.table.Remeasure()
	if name == "" {
		return
	}
	for i, row := range m.table.Visible() {
		if row.Cluster.Name == name {
			m.table.SetCursor(i)
			return
		}
	}
}

// handleFrameMsg takes the animation's frame: the blink phase of the table and of the footer dot,
// read at render. No row is rebuilt and the router owns the chain, so no Cmd comes back.
func (m Model) handleFrameMsg(msg jobs.FrameMsg) (tea.Model, tea.Cmd) {
	m.table.SetBlinkPhase(msg.Blink)
	m.footer.SetBlinkPhase(msg.Blink)
	return m, nil
}

// handlePaste hands pasted text to the filter while it has the keyboard; with no field focused a paste
// is dropped, never read as keys (Rule 111).
func (m Model) handlePaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	if m.InEditMode() {
		return m, m.table.Update(msg)
	}
	return m, nil
}

// handleKeyMsg routes a key. The filter comes first (Rule 136): while it has the keyboard, every key
// is text. `N`, `D` and `Y` are greyed for now and say why (Rule 130); OC-63a, OC-65 and OC-66 give
// each its action.
func (m Model) handleKeyMsg(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.InEditMode() {
		return m, m.table.Update(msg)
	}
	a := m.availability()
	switch msg.String() {
	case keymap.New:
		return m.refuse(a.Create)
	case keymap.Delete:
		return m.refuse(a.Delete)
	case keymap.Copy:
		return m.refuse(a.Copy)
	case "ctrl+r":
		return m.handleRefresh()
	case ".":
		m.table.CycleSort()
		return m, nil
	case "/":
		return m, m.table.FilterBar().ActivateSearch()
	}
	return m, m.table.Update(msg)
}

// handleRefresh detects the tool again and reads the list again, unless a read is already in flight:
// a second ctrl+r would only start a second process of the tool, so it says so and does nothing.
func (m Model) handleRefresh() (tea.Model, tea.Cmd) {
	if m.listing {
		return m, m.footer.Info(msgReading)
	}
	return m, requestPrerequisites(true)
}

// InEditMode tells the router the filter has the keyboard (app.FormView).
func (m Model) InEditMode() bool { return m.table.InEditMode() }

// resize lays the table out. The footer's lines are asked of the router by GetFooterHeight, so they
// are not taken off the table here.
func (m *Model) resize(width, height int) {
	m.width, m.height = width, height
	m.table.Resize(width, max(height-1, 1))
}
