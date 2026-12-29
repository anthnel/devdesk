package viewer

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/anthnel/devdesk/internal/clipboard"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/pager"
	"github.com/anthnel/devdesk/internal/secretenv"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/teaexec"

	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/viewer"
)

// writeClipboard is the clipboard write, a variable so a test can take it.
var writeClipboard = clipboard.WriteAll

// Init loads the source, if there is one.
func (m Model) Init() tea.Cmd {
	if m.source == nil {
		return nil
	}
	return loadCmd(m.source)
}

// loadCmd fetches a source's content. Every read the viewer does goes through
// here, on a command's goroutine — Update does no I/O (Rule 110).
func loadCmd(source viewer.Source) tea.Cmd {
	return func() tea.Msg {
		var (
			data  []byte
			notes []string
			err   error
		)
		if annotated, ok := source.(viewer.Annotated); ok {
			data, notes, err = annotated.LoadAnnotated()
		} else {
			data, err = source.Load()
		}
		return DocumentLoadedMsg{
			Name:    source.Name(),
			Kind:    source.Kind(),
			Content: data,
			Notes:   notes,
			Err:     err,
		}
	}
}

// followTickMsg asks for the next read of a followed source. It carries the
// generation it was started for, so a loop the user has stopped cannot
// resurrect itself — see stopFollowing.
type followTickMsg struct{ gen int }

func followTickCmd(every time.Duration, gen int) tea.Cmd {
	// A non-positive interval would make tea.Tick fire without pausing and spin
	// one docker exec per frame. Refused here rather than trusted, the way the
	// ports tab refuses a hand-edited 0.
	if every <= 0 {
		every = defaultFollowInterval
	}
	return tea.Tick(every, func(time.Time) tea.Msg { return followTickMsg{gen: gen} })
}

// defaultFollowInterval is the floor a source with no sensible answer falls to.
const defaultFollowInterval = 2 * time.Second

// InEditMode keeps command mode out while a field has the keyboard: the search
// box, or the go-to-line prompt.
func (m Model) InEditMode() bool { return m.bar.InEditMode() || m.gotoActive }

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKeyMsg(msg)

	case tea.PasteMsg:
		return m.handlePaste(msg)

	case DocumentLoadedMsg:
		return m.handleDocumentLoaded(msg)

	case PagerExitMsg:
		return m.handlePagerExit(msg)

	case followTickMsg:
		return m.handleFollowTick(msg)

	case ContentCopiedMsg:
		return m.handleContentCopied(msg)

	case IDEOpenedMsg:
		return m.handleIDEOpened(msg)

	case jobs.FrameMsg:
		m.footer.SetBlinkPhase(msg.Blink)
		return m, nil
	}

	m.footer.Handle(msg)
	return m, nil
}

// resize lays out whichever half is on screen. Both are sized, not just the
// active one: a `f` between two window sizes would otherwise show a pane laid
// out for the previous width.
func (m *Model) resize(width, height int) {
	m.width = width
	m.height = height

	m.tree.Resize(width, height)

	// A diff changes layout when the width crosses a threshold: the reader keeps the line they were on.
	wasSplit, anchor := m.split(), m.topDocLine()
	m.textViewport.SetWidth(width)
	m.textViewport.SetHeight(max(height, 1))
	m.bar.Resize(width)
	m.rebuildText() // the wrap and the padding both depend on the width
	if m.split() != wasSplit {
		m.restoreTop(anchor)
	}
}

func (m Model) handleDocumentLoaded(msg DocumentLoadedMsg) (tea.Model, tea.Cmd) {
	m.loading = false
	m.settlePending(msg.Err)
	if _, stoppable := m.source.(viewer.Cancellable); stoppable && errors.Is(msg.Err, context.Canceled) {
		// The read was stopped on purpose (esc calls Cancel): nothing failed, and
		// nobody is waiting for the answer. A source that cannot be stopped never
		// has its cancellation taken for that: its error is a failure like another.
		return m, nil
	}
	if msg.Err != nil {
		log.Printf("ERROR [viewer] load %s: %s", msg.Name, loadLogText(msg.Err))
		return m, m.footer.Error(loadErrorMessage(msg.Err))
	}
	content := msg.Content
	if src, ok := m.maskable(); ok {
		shown, count, err := m.maskedReading(src, msg.Content)
		if err != nil {
			return m.maskFailed(msg.Name, err)
		}
		m.raw, m.masked, content = msg.Content, count, shown
	}
	m.footer.Clear()
	m.notes = msg.Notes
	// Read here and not when ctrl+r was pressed: the reader may have scrolled since.
	anchor := 0
	if msg.Reload && m.isDiff() {
		anchor = m.topDocLine()
	}
	cmd := m.applyDocument(viewer.Open(msg.Name, msg.Kind, content))
	m.landAfterLoad(anchor)
	if m.raw != nil {
		cmd = tea.Batch(cmd, m.maskNotice())
	}
	return m, cmd
}

// loadErrorMessage names the two refusals, shows the fixed sentence of an error
// that carries one, and hides the rest behind the log (Rule 128): "file is too
// large" is something the user can act on, an OS error string in a footer is not.
//
// The sentence is read through an optional `UserMessage() string` and errors.As,
// so the viewer knows no engine package: a source's error says what may be shown
// (OC-24, an inspect whose engine could not be asked).
func loadErrorMessage(err error) string {
	switch err {
	case viewer.ErrTooLarge:
		return "File is too large to view"
	case viewer.ErrBinary:
		return "Not a text file"
	}
	var sentence interface{ UserMessage() string }
	if errors.As(err, &sentence) {
		// Drawn through Printable: the sentence comes from outside the viewer, and a
		// terminal sequence or a bidi mark in it must not reach the screen.
		if message := components.Printable(sentence.UserMessage()); message != "" {
			return message
		}
	}
	return "Failed to open — check logs"
}

// loadLogText is the text of a failed load for the log: an error that holds a
// redacted cause of its own (LogText) gives that, any other its Error().
func loadLogText(err error) string {
	var logged interface{ LogText() string }
	if errors.As(err, &logged) {
		return logged.LogText()
	}
	return err.Error()
}

// handlePagerExit takes the pager's return, and says so when it failed.
//
// The report is not decoration. A pager that cannot start comes back in
// milliseconds and looks exactly like one the user quit at once, so the whole
// event is indistinguishable from `V` doing nothing — which is precisely how the
// broken Windows command line went unnoticed. The log line was already there and
// nobody reads a log to find out why a key did nothing.
func (m Model) handlePagerExit(msg PagerExitMsg) (tea.Model, tea.Cmd) {
	var report tea.Cmd
	if msg.Err != nil {
		log.Printf("ERROR [viewer] pager: %v", msg.Err)
		report = m.footer.Error("Pager failed — check logs")
	}
	// Whatever the pager showed, the document may have moved on while the TUI
	// was suspended. Reloading is the only way back to something true.
	if m.source == nil {
		return m, report
	}
	m.loading = true
	return m, tea.Batch(report, loadCmd(m.source))
}

// handlePaste gives pasted text to the go-to-line prompt or the search bar,
// whichever has the keyboard. With neither it is dropped: a paste is never read
// as keys, so none of the pane's letters fires (Rule 111).
func (m Model) handlePaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch {
	case m.gotoActive:
		m.gotoInput, cmd = m.gotoInput.Update(msg)
	case m.bar.InEditMode():
		m.bar, cmd = m.bar.Update(msg)
		m.rebuildText()
	}
	return m, cmd
}

func (m Model) handleKeyMsg(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	// The prompt is a mode: it claims every key before the pane sees one, the
	// way a confirmation modal does, so a digit cannot also scroll and `esc`
	// closes the prompt rather than leaving the viewer.
	if m.gotoActive {
		return m.handleGotoKey(msg)
	}
	if m.bar.InEditMode() {
		var cmd tea.Cmd
		m.bar, cmd = m.bar.Update(msg)
		m.rebuildText()
		return m, cmd
	}

	switch msg.String() {
	case "esc":
		return m.goBack()
	case "f":
		m.toggleDisplay()
		return m, nil
	case "c":
		m.toggleHighlight()
		return m, nil
	case "m":
		return m.toggleMask()
	case "ctrl+r":
		return m.reload()
	case keymap.Copy:
		return m.copyContent()
	case keymap.IDE:
		return m.openInIDE()
	}

	if m.display == displayTree {
		return m.handleTreeKey(msg)
	}
	return m.handleTextKey(msg)
}

// goBack returns to whoever opened the document. With no origin — the empty
// viewer the router builds for its own contract test — there is nowhere to go,
// and swallowing esc silently is better than switching to a view nobody asked
// for.
func (m Model) goBack() (tea.Model, tea.Cmd) {
	if m.OriginView == "" {
		return m, nil
	}
	// Leaving stops the clock. The router keeps this view, so a loop left
	// running would go on shelling out to docker every two seconds for a
	// document nobody is looking at — and the user would come back to a pane
	// that had scrolled itself to the bottom while they were gone.
	m = m.stopFollowing()
	// A read still running stops with the document: it was started for this
	// pane, and the router keeps the view, so nothing else would end it.
	m.cancelReads()
	origin := m.OriginView
	return m, func() tea.Msg { return BackToOriginMsg{Origin: origin} }
}

func (m Model) reload() (tea.Model, tea.Cmd) {
	if m.source == nil {
		return m, nil
	}
	if m.pending != nil {
		return m, m.footer.Warn(reasonWholeReading)
	}
	m.loading = true
	load := loadCmd(m.source)
	return m, func() tea.Msg {
		msg := load().(DocumentLoadedMsg)
		msg.Reload = true
		return msg
	}
}

func (m Model) handleTreeKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "right":
		m.toggleNode(true)
		return m, nil
	case "left":
		m.toggleNode(false)
		return m, nil
	}
	return m, m.tree.Update(msg)
}

func (m Model) handleTextKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "/":
		return m, m.bar.ActivateSearch()
	case "s":
		m.toggleCaseSensitive()
		return m, nil
	case "n":
		return m.toggleNumbers()
	case "g":
		return m.gotoKey()
	case "w":
		return m.toggleWrap()
	case "d":
		return m.toggleDiffLayout()
	case "a":
		return m.toggleWholeFile()
	case "v":
		if !m.isLog() {
			return m, nil
		}
		m.cycleVerbosity()
		return m, nil
	case "t":
		return m.toggleTimestamps()
	case keymap.Fetch:
		return m.toggleFollow()
	case keymap.Pager:
		return m.openPager()
	case "left", "right", "shift+left", "shift+right":
		return m.scrollSideways(msg.String())

	// The scroll keys. `q` is deliberately absent: it is the application's quit
	// key (Rule 111), and the logs pane this replaced was the one screen that
	// swallowed it.
	case "up":
		m.scroll(func(v *viewport.Model) { v.ScrollUp(1) })
	case "down":
		m.scroll(func(v *viewport.Model) { v.ScrollDown(1) })
	case "pgup":
		m.scroll((*viewport.Model).HalfPageUp)
	case "pgdown":
		m.scroll((*viewport.Model).HalfPageDown)
	case "home":
		m.scroll(scrollTop)
	case "end":
		m.scroll(scrollBottom)
	}
	return m, nil
}

// ── The source's optional capabilities ───────────────────────────────────────
//
// Each is probed with a type assertion, the way the router probes FooterView.
// They are three single-method interfaces rather than one with three methods
// precisely so there is no half-satisfied state: CLAUDE.md's HeaderView warning
// is about a view supplying two of four methods and silently satisfying none.

// timestamps returns the source's timestamp capability, if it has one.
func (m Model) timestamps() (viewer.Timestamped, bool) {
	src, ok := m.source.(viewer.Timestamped)
	return src, ok
}

func (m Model) followable() (viewer.Followable, bool) {
	src, ok := m.source.(viewer.Followable)
	return src, ok
}

func (m Model) pageable() (viewer.Pageable, bool) {
	src, ok := m.source.(viewer.Pageable)
	return src, ok
}

func (m Model) pathed() (viewer.Pathed, bool) {
	src, ok := m.source.(viewer.Pathed)
	return src, ok
}

// timestampsOn tracks the toggle rather than asking the source, which holds it
// but cannot be interrogated through the interface — WithTimestamps returns a
// new source rather than mutating one, so nothing is shared with a command
// already in flight (Rule 110).
func (m Model) toggleTimestamps() (tea.Model, tea.Cmd) {
	src, ok := m.timestamps()
	if !ok {
		return m, nil
	}
	m.showTimestamps = !m.showTimestamps
	m.source = src.WithTimestamps(m.showTimestamps)
	m.loading = true
	return m, loadCmd(m.source)
}

// toggleFollow is `F`. It re-reads the source on its own clock, into this pane.
//
// It used to be tea.ExecProcess over `docker logs -f`, and the defect that
// replaced it is worth keeping written down: the only way out of that process
// is ctrl+c, a suspended TUI does not intercept it, so it killed DevDesk and
// gave the terminal back in whatever mode the child had left it — after which
// keys stopped answering. A capability whose only exit kills the application is
// not one.
//
// The read is the one `ctrl+r` already does: same command, same message, same
// handler. Following is that key on a timer and nothing more, which is why it
// costs no new loading path.
func (m Model) toggleFollow() (tea.Model, tea.Cmd) {
	src, ok := m.followable()
	if !ok {
		return m, nil
	}
	if m.following {
		return m.stopFollowing(), nil
	}
	m.following = true
	m.followGen++
	// The first read is immediate. Waiting a whole interval before anything
	// moves would leave the user unsure the key did anything, and what is on
	// screen is already up to one interval old.
	return m, tea.Batch(loadCmd(m.source), followTickCmd(src.FollowInterval(), m.followGen))
}

// stopFollowing is the one place following is turned off, so no path can leave
// the flag set with no tick behind it, or a tick running with the flag clear.
func (m Model) stopFollowing() Model {
	m.following = false
	// Bumping the generation is what actually ends the loop. The tick already
	// in flight blocks for its whole interval and arrives whatever happens
	// here; the mismatch is what makes it a no-op instead of it finding the
	// flag turned back on and carrying a second loop into the new run.
	m.followGen++
	return m
}

// handleFollowTick re-reads, then schedules the next one.
//
// A stale tick — from a loop the user stopped, or restarted — returns no
// command, which is how the old loop dies rather than running beside the new.
func (m Model) handleFollowTick(msg followTickMsg) (tea.Model, tea.Cmd) {
	if !m.following || msg.gen != m.followGen || m.source == nil {
		return m, nil
	}
	src, ok := m.followable()
	if !ok {
		return m.stopFollowing(), nil
	}
	// m.loading stays false deliberately: a load is reported in the footer with
	// a dot (Rule 139), and one blinking every two seconds would read as
	// something going wrong with the thing that is working. The follow status
	// line is what says the pane is live.
	return m, tea.Batch(loadCmd(m.source), followTickCmd(src.FollowInterval(), msg.gen))
}

// openPager hands the document to the system pager: the source's command
// (`<engine> logs`) piped into the pager that app.pager, PAGER or the platform
// default names. A refused feed or an unreadable pager is reported in the
// footer and nothing is started.
//
// It survives for one source and deliberately: `less` handles a gigabyte and
// follows it, which a viewport holding the whole document in memory never will.
// Every other pager path in the application is gone.
func (m Model) openPager() (tea.Model, tea.Cmd) {
	src, ok := m.pageable()
	if !ok {
		return m, nil
	}
	configured := ""
	if m.config != nil {
		configured = m.config.App.Pager
	}
	argv, err := pager.Resolve(configured, os.Getenv("PAGER"), runtime.GOOS)
	if err != nil {
		report := m.footer.Error("Cannot read the pager — " + err.Error())
		return m, report
	}
	// Looked up before the feed is built: a pager that is not there is reported
	// at once, and no engine command is made for nothing.
	if _, err := exec.LookPath(argv[0]); err != nil {
		report := m.footer.Error("Cannot find the pager — " + err.Error())
		return m, report
	}
	feed, err := src.PagerFeed()
	if err != nil {
		report := m.footer.Error("Pager refused — " + err.Error())
		return m, report
	}
	// The pager is started directly from the argv DevDesk cut: no shell reads
	// the PAGER line or the container ID (OC-84, DEVDESK-801).
	consumer := exec.Command(argv[0], argv[1:]...) //nolint:gosec // the user's own pager
	return m, teaexec.Pipe(feed, consumer, func(err error) tea.Msg {
		return PagerExitMsg{Err: err}
	})
}

// copyContent puts the document's own text on the clipboard — the source, not
// what `f` currently renders: a rendered Markdown has its markers taken out,
// and pasting that instead of the file itself would be the wrong text under
// the right key. The document is already the masked one while values are
// hidden, so what is copied is exactly what is shown (OC-13).
func (m Model) copyContent() (tea.Model, tea.Cmd) {
	if !m.hasDocument() {
		return m, nil
	}
	text := m.doc.Text
	masked := m.raw != nil && !m.revealed
	return m, func() tea.Msg {
		return ContentCopiedMsg{Err: writeClipboard(text), Masked: masked}
	}
}

func (m Model) handleContentCopied(msg ContentCopiedMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		log.Printf("ERROR [viewer] copy content: %v", msg.Err)
		return m, m.footer.Error("Failed to copy content — check logs")
	}
	if msg.Masked {
		return m, m.footer.Info("Content copied to the clipboard — values masked")
	}
	return m, m.footer.Info("Content copied to the clipboard")
}

// openInIDE hands the document's path to the configured IDE. It unlocks only
// for a source backed by a real file (Pathed): an inspect or a container log
// has nothing on disk an editor could open.
func (m Model) openInIDE() (tea.Model, tea.Cmd) {
	src, ok := m.pathed()
	if !ok {
		return m, nil
	}
	ideCmd := m.config.App.IDECommand
	path := src.Path()
	return m, func() tea.Msg {
		cmd := exec.Command(ideCmd, path)
		return IDEOpenedMsg{Err: cmd.Start()}
	}
}

func (m Model) handleIDEOpened(msg IDEOpenedMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		log.Printf("ERROR [viewer] open IDE: %v", msg.Err)
		return m, m.footer.Error("Failed to open in the IDE — check logs")
	}
	return m, nil
}

// ── Masked values (OC-13) ────────────────────────────────────────────────────

// sensitiveMatcher is the context's classification of variable names. A bad
// entry of containers.sensitive_env never lowers the masking: the matcher it
// comes with still carries the defaults and the valid entries.
func (m Model) sensitiveMatcher() *secretenv.Matcher {
	if m.config == nil {
		return nil // the default patterns
	}
	matcher, err := m.config.Containers.SensitiveEnvMatcher()
	if err != nil {
		log.Printf("WARN [viewer] %v", err)
	}
	return matcher
}

// maskedReading is what the document is built from: the raw bytes once the
// values are revealed, the source's masked reading of them otherwise. The count
// is the number of sensitive values either way, so the header can keep it while
// they are shown.
func (m Model) maskedReading(src viewer.Maskable, raw []byte) ([]byte, int, error) {
	masked, count, err := src.Mask(raw, m.sensitiveMatcher())
	if err != nil {
		return nil, 0, err
	}
	if m.revealed {
		return raw, count, nil
	}
	return masked, count, nil
}

// maskFailed reports a source whose content could not be masked. Nothing is
// shown for it: falling back to the raw bytes would be the failure this exists
// to prevent. A document already on screen stays as it was.
func (m Model) maskFailed(name string, err error) (tea.Model, tea.Cmd) {
	log.Printf("ERROR [viewer] mask %s: %v", name, err)
	cmd := m.footer.Error("Cannot hide the sensitive values — check logs")
	return m, cmd
}

// maskNotice says, in the footer, what state the values are in. In the masked
// state it gives the count and the limit of the method: the patterns are
// blunt and a secret under an unremarkable name is shown.
func (m *Model) maskNotice() tea.Cmd {
	_, what := m.maskLabels()
	if m.revealed {
		return m.footer.Info(strings.ToUpper(what[:1]) + what[1:] + " values revealed — m masks them again")
	}
	noun := "values"
	if m.masked == 1 {
		noun = "value"
	}
	return m.footer.Info(fmt.Sprintf("%d %s %s masked — masking can miss secrets, m reveals them", m.masked, what, noun))
}

// toggleMask is `m`. It shows the same document the other way from the bytes
// already held: nothing is read again, and the reader stays where they were
// since masking changes values and not the shape of the document. Masking again
// drops the search, which may hold what was just hidden.
func (m Model) toggleMask() (tea.Model, tea.Cmd) {
	src, ok := m.maskable()
	if !ok || m.raw == nil || !m.hasDocument() {
		return m, nil
	}
	m.revealed = !m.revealed
	shown, count, err := m.maskedReading(src, m.raw)
	if err != nil {
		m.revealed = !m.revealed
		return m.maskFailed(m.doc.Name, err)
	}
	m.masked = count
	if !m.revealed {
		// A query typed while the values were shown may be the secret itself.
		m.bar.ClearSearch()
	}
	m.reshow(viewer.Open(m.doc.Name, src.Kind(), shown))
	cmd := m.maskNotice()
	return m, cmd
}
