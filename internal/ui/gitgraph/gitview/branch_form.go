package gitview

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync/atomic"
	"unicode"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The form that makes a branch (GG-28): N at the Graph and Branches levels. It IS the confirmation: nothing comes
// after Create. The name is judged while it is typed, by the rule of the registry (gitgraph.BranchNameProblem) and
// by the branches the view lists, and then by git (gitread.CheckBranchName) in ONE numbered Cmd at a time, for the
// latest value only; Create waits for a verdict that covers the text in the field. What the creation does is
// branch_create.go.

// branchFocus is where the focus of the form is: the field, then three buttons.
type branchFocus int

const (
	focusField branchFocus = iota
	focusCreate
	focusCreateSwitch
	focusCancel
)

// Labels of the buttons.
const (
	createLabel = "Create"
	// createSwitchLabel is also the label of the confirmation that follows when the switch has something to ask.
	createSwitchLabel = "Create and switch"
	cancelLabel       = "Cancel"
)

// noteCheckingName is what the footer says while git has not answered about the name in the field.
const noteCheckingName = "Checking the name..."

// noteKeepChanges is what the form says when the branch starts where HEAD is: the work tree is not compared with
// anything, so what is in it stays as it is.
const noteKeepChanges = "Your local changes stay as they are."

// maxBranchNameInput bounds what the field takes: far over the 255 bytes a name may have, so that a longer paste
// is said as too long and not silently cut.
const maxBranchNameInput = 4096

// branchFormSeq numbers the forms and branchCheckSeq the checks of a name, both of the whole process and moved only
// in Update: the router builds the view again on a context switch, and a counter of the model would restart at 0, so
// an answer of an older form could be taken for the new one's.
var (
	branchFormSeq  atomic.Int64
	branchCheckSeq atomic.Int64
)

// nameVerdict is git's answer about one name: accepted, refused, or not possible to give.
type nameVerdict struct {
	name   string
	ok     bool
	failed bool
}

// branchForm is the open form.
type branchForm struct {
	id    int
	input textinput.Model
	focus branchFocus
	// startRef is the FULL hash the branch will be made at, frozen when the form opens: never a name that could mean
	// something else later. startShort and startSubject are how the form says it, and atHead that it is HEAD.
	startRef, startShort, startSubject string
	atHead                             bool
	// attempted says a Create was refused: an empty name is an error from then on.
	attempted  bool
	validation components.Validation
	marks      components.InvalidMarks
	// the check by git: its context ends with the form, at most one is in flight (inflightSeq), and verdict is the
	// last answer, which covers the text in the field only while the two are equal.
	ctx         context.Context
	cancel      context.CancelFunc
	inflight    bool
	inflightSeq int
	verdict     *nameVerdict
}

func (f *branchForm) name() string { return f.input.Value() }

// verdictCovers says git has answered about the text in the field now.
func (f *branchForm) verdictCovers() bool { return f.verdict != nil && f.verdict.name == f.name() }

// branchNameCheckedMsg is git's answer about a name, with the numbers of the form and of the check it answers.
type branchNameCheckedMsg struct {
	form int
	seq  int
	repo string
	name string
	ok   bool
	err  error
}

func (branchNameCheckedMsg) gitviewAnswer() {}

// startPoint is the commit a press of N makes the branch at, as the view displays it: the commit under the cursor at
// the Graph level (the one whose files are listed while they are), the commit HEAD is on at the Branches level.
func (m Model) startPoint() (hash, subject string, ok bool) {
	switch {
	case m.level == keymap.GitBranches:
		hash = m.facts.Head.Commit
	case m.files != nil:
		hash = m.files.hash
	default:
		row, has := m.graph.Selected()
		if !has {
			return "", "", false
		}
		hash = row.Commit.Hash
	}
	if hash == "" {
		return "", "", false
	}
	for _, row := range m.graph.Items() {
		if row.Commit.Hash == hash {
			subject = row.subject
			break
		}
	}
	return hash, subject, true
}

// newBranchAvailability is N at the Graph and Branches levels, the one reading of the header, the key and the check
// of startWrite (Rule 130): a repository with no commit has nothing to start at, the Graph level needs a commit under
// the cursor, and a write needs a platform that writes. A bare repository, a partial clone and an unfinished operation
// do not grey it: creating a reference reads and writes no file (only "Create and switch" is greyed by those).
func (m Model) newBranchAvailability() shortcut.Availability {
	return m.createAvailability(m.level == keymap.GitGraph)
}

// createAvailability is the ONE reading of what greys a creation (Rule 130), for the key and for the check before the
// write: a repository with no commit, a Graph level with no row under the cursor (needsRow: only the key has a row to
// look at, the write has the commit the form froze), then the platform.
func (m Model) createAvailability(needsRow bool) shortcut.Availability {
	if m.unborn() {
		return gitgraph.ReasonNoCommit.Availability()
	}
	if needsRow {
		if _, _, ok := m.startPoint(); !ok {
			return m.noRow()
		}
	}
	if a, ok := m.writesRefusal(); ok {
		return a
	}
	return shortcut.Availability{}
}

// handleNewBranch is N at the Graph and Branches levels. It reads nothing: opening the form starts no process.
func (m Model) handleNewBranch(a shortcut.Availability) (tea.Model, tea.Cmd) {
	if !a.Enabled() {
		return m.refuse(a)
	}
	if m.numberedReadRunning() {
		return m, nil
	}
	if r, held := m.heldElsewhere(); held {
		return m, r.Post(&m.footer)
	}
	if m.reading() || m.repoFail != nil || !m.haveHead || !m.haveState {
		return m, reasonStateUnread.Post(&m.footer)
	}
	hash, subject, ok := m.startPoint()
	if !ok {
		return m.refuse(m.noRow())
	}
	in := textinput.New()
	theme.StyleTextInput(&in)
	in.Placeholder = "branch name"
	in.CharLimit = maxBranchNameInput
	// what a creation that was refused left comes back, to be fixed in place
	in.SetValue(m.branchDraft)
	in.CursorEnd()
	f := &branchForm{
		id: int(branchFormSeq.Add(1)), input: in, startRef: hash, startShort: shortHash(hash), startSubject: subject,
		atHead: hash == m.facts.Head.Commit,
	}
	f.ctx, f.cancel = context.WithCancel(context.Background())
	m.branchForm = f
	m.fitBranchForm()
	focus := f.input.Focus()
	check := m.requestNameCheck()
	m.syncBranchMarks()
	return m, tea.Batch(focus, check)
}

// closeBranchForm drops the form and ends the check of a name that runs.
func (m *Model) closeBranchForm() {
	if m.branchForm != nil {
		m.branchForm.cancel()
		m.branchForm = nil
	}
}

// fitBranchForm gives the field the width the window has (called from Update and resize: the input is state).
func (m *Model) fitBranchForm() {
	if m.branchForm != nil {
		m.branchForm.input.SetWidth(min(max(m.width-16, 10), 80))
	}
}

// localNameProblem is what the view knows of the name without asking git: the rule of the registry, a branch with
// that name and a branch the name would be a folder of, or sit in. The branches are the ones the view lists.
func (m Model) localNameProblem(text string) (string, bool) {
	if s, bad := gitgraph.BranchNameProblem(text); bad {
		return s, true
	}
	names := make([]string, 0, len(m.refs.Branches))
	for _, r := range m.refs.Branches {
		if r.Name == text {
			return gitgraph.BranchExists(text).Text, true
		}
		names = append(names, r.Name)
	}
	return gitgraph.BranchConflict(text, names)
}

// nameErrors are the problems the form shows for the text in the field now, in the order a person reads them. An
// empty field is one only after a Create was refused (Rule 140).
func (m Model) nameErrors() []components.FieldError {
	f := m.branchForm
	text := f.name()
	if text == "" {
		if f.attempted {
			return []components.FieldError{{Key: "name", Text: "Enter a branch name"}}
		}
		return nil
	}
	if s, bad := m.localNameProblem(text); bad {
		return []components.FieldError{{Key: "name", Text: s}}
	}
	if f.verdictCovers() {
		switch {
		case f.verdict.failed:
			return []components.FieldError{{Key: "name", Text: gitgraph.ReasonCheckFailed.Text}}
		case !f.verdict.ok:
			return []components.FieldError{{Key: "name", Text: gitgraph.GitRefusesThisName}}
		}
	}
	return nil
}

// syncBranchMarks judges the field again and restyles it when its state changed (Update only: the style is state).
// A sentence about the field takes the footer, where a message of an earlier press would hide it.
func (m *Model) syncBranchMarks() {
	f := m.branchForm
	// Submit records the errors as the whole form's: the form judges the name as it is typed, not after a press
	f.validation.Submit(m.nameErrors())
	f.marks.Sync("name", &f.input, f.validation.Invalid("name"))
	if f.validation.Status().Text != "" {
		m.footer.Clear()
	}
}

// requestNameCheck asks git about the text in the field when the rule lets it through, git has not answered about it
// and no check is in flight; it returns that Cmd, or nil. A check in flight is not interrupted: when it answers, the
// check goes again for the text then in the field, so at most one runs and the last value is the one judged.
func (m *Model) requestNameCheck() tea.Cmd {
	f := m.branchForm
	text := f.name()
	if f.inflight || text == "" || f.verdictCovers() {
		return nil
	}
	if _, bad := m.localNameProblem(text); bad {
		return nil
	}
	f.inflight = true
	f.inflightSeq = int(branchCheckSeq.Add(1))
	reads, repo, ctx, id, seq := m.reads, m.repo, f.ctx, f.id, f.inflightSeq
	return func() tea.Msg {
		ok, err := reads.checkBranchName(ctx, repo, text)
		return branchNameCheckedMsg{form: id, seq: seq, repo: repo, name: text, ok: ok, err: err}
	}
}

// handleBranchNameChecked takes git's answer: the one of the check in flight of the open form, or it is dropped.
func (m Model) handleBranchNameChecked(msg branchNameCheckedMsg) (tea.Model, tea.Cmd) {
	f := m.branchForm
	if f == nil || msg.form != f.id || msg.seq != f.inflightSeq || msg.repo != m.repo {
		return m, nil
	}
	f.inflight = false
	if errors.Is(msg.err, context.Canceled) {
		return m, nil
	}
	if msg.err != nil {
		log.Printf("ERROR [ui/gitgraph] branch name: git could not be asked: %s", gitgraph.Drawable(logText(msg.err)))
	}
	f.verdict = &nameVerdict{name: msg.name, ok: msg.ok && msg.err == nil, failed: msg.err != nil}
	next := m.requestNameCheck()
	m.syncBranchMarks()
	return m, next
}

// updateBranchForm routes a key to the open form. No letter answers a button and tab goes nowhere (Rule 135).
func (m Model) updateBranchForm(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	f := m.branchForm
	key := msg.String()
	if m.switchPre != nil {
		// the read of what the branches differ on is under way: esc ends it, the form stays with its text
		if key == "esc" {
			m.dropSwitchRead()
		}
		return m, nil
	}
	switch key {
	case "esc":
		m.closeBranchForm()
		return m, nil
	case "tab", "shift+tab":
		return m, nil
	}
	if f.focus == focusField {
		return m.updateBranchField(msg)
	}
	switch key {
	case "up":
		f.focus = focusField
		return m, f.input.Focus()
	case "left":
		f.focus = max(f.focus-1, focusCreate)
	case "right":
		f.focus = min(f.focus+1, focusCancel)
	case "enter":
		return m.pressBranchButton()
	}
	return m, nil
}

// updateBranchField hands a key to the field. enter and down leave it for the buttons and start nothing.
func (m Model) updateBranchField(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	f := m.branchForm
	switch msg.String() {
	case "down", "enter":
		f.focus = focusCreate
		f.input.Blur()
		return m, nil
	case "up":
		return m, nil
	}
	return m.editBranchName(msg)
}

// handleBranchPaste is a paste (Rule 111): text for the field, and no key. The blanks at its edges are dropped (a
// copied name usually carries its line break, which would be a space and an error); the blanks inside are the
// input's, a line break made a space. It goes nowhere when a button has the focus.
func (m Model) handleBranchPaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	if m.branchForm.focus != focusField || m.switchPre != nil {
		return m, nil
	}
	msg.Content = strings.TrimFunc(msg.Content, unicode.IsSpace)
	if msg.Content == "" {
		return m, nil
	}
	return m.editBranchName(msg)
}

// editBranchName hands a key or a paste to the input, and when the text changed judges it again and asks git.
func (m Model) editBranchName(msg tea.Msg) (tea.Model, tea.Cmd) {
	f := m.branchForm
	before := f.name()
	var cmd tea.Cmd
	f.input, cmd = f.input.Update(msg)
	if f.name() == before {
		return m, cmd
	}
	check := m.requestNameCheck()
	m.syncBranchMarks()
	return m, tea.Batch(cmd, check)
}

// switchHalfRefusal is the reason "Create and switch" is greyed: the one of a switch, the bare repository too.
func (m Model) switchHalfRefusal() (gitgraph.Refusal, bool) {
	return m.switchForCreate(m.branchForm.name())
}

// pressBranchButton answers the button that has the focus.
func (m Model) pressBranchButton() (tea.Model, tea.Cmd) {
	f := m.branchForm
	if f.focus == focusCancel {
		m.closeBranchForm()
		return m, nil
	}
	f.attempted = true
	m.syncBranchMarks()
	if f.validation.Status().Text != "" {
		return m, nil
	}
	if !f.verdictCovers() {
		return m, tea.Batch(m.footer.Warn(noteCheckingName), m.requestNameCheck())
	}
	doSwitch := f.focus == focusCreateSwitch
	if doSwitch {
		if r, refused := m.switchHalfRefusal(); refused {
			return m, r.Post(&m.footer)
		}
	}
	t, ok := m.createTargetNow(f.name(), f.startRef)
	if !ok || m.reading() || m.repoFail != nil {
		return m, reasonStateUnread.Post(&m.footer)
	}
	if doSwitch && f.startRef != t.head.Head && (m.dirty() || t.head.Detached) {
		// the questions of a switch are asked, and its refusals said, before anything is made
		return m.startSwitchRead(t)
	}
	return m.startCreate(t, doSwitch)
}

// startCreate starts the write. The form closes once the write has started, and keeps the name as the draft the next
// N starts from until a creation succeeds; a write that was not started (a refusal says why) leaves the form open.
func (m Model) startCreate(t switchTarget, doSwitch bool) (tea.Model, tea.Cmd) {
	next, cmd := m.startWrite(m.createWrite(t, doSwitch))
	nm := next.(Model)
	if nm.op.running() {
		nm.closeBranchForm()
		nm.branchDraft = t.branch
	}
	return nm, cmd
}

// settleBranchDraft forgets the draft once the branch it was for exists, whether or not the switch that followed went.
func (m *Model) settleBranchDraft(msg GitOpResultMsg) {
	if msg.Op == keymap.ActCreateBranch && (msg.Outcome == OutcomeDone || msg.Refusal.Code == gitgraph.CodeCreatedNotSwitched) {
		m.branchDraft = ""
	}
}

// ── What the form shows ─────────────────────────────────────────────────────────────────────────────────────

// branchFormStatus is the derived line of the footer while the form is open: the sentence about the field, or that
// git has not answered yet.
func (m Model) branchFormStatus() components.Status {
	f := m.branchForm
	if s := f.validation.Status(); s.Text != "" {
		return s
	}
	if f.name() != "" && !f.verdictCovers() {
		return components.Status{Text: noteCheckingName, Activity: true}
	}
	return components.Status{}
}

// fieldPrefix is the label of the field with the mark of the focus (Rule 120).
func fieldPrefix(text string, focused bool) string {
	if focused {
		return theme.KeyStyle.Render(theme.IconCircleSmall + " " + text)
	}
	return theme.Bg("  " + text)
}

// renderBranchForm draws the form on the whole body, every line painted (Rules 115, 131).
func (m Model) renderBranchForm() string {
	f := m.branchForm
	w := m.width
	paint := func(s string) string { return theme.PadWithBg(s, w) }
	at := "at " + f.startShort
	if f.startSubject != "" {
		at += " " + cut(components.Printable(f.startSubject), 60)
	}
	if f.atHead {
		at += " (HEAD)"
	}
	_, switchRefused := m.switchHalfRefusal()
	button := func(focus branchFocus, text, variant string) string {
		return theme.RenderButton(text, f.focus == focus, variant)
	}
	switchVariant := "primary"
	if switchRefused {
		switchVariant = "disabled"
	}
	lines := []string{
		theme.EmptyLineBg(w),
		paint(theme.Bg("  Create a branch " + at)),
		theme.EmptyLineBg(w),
		paint(fieldPrefix("Name "+theme.IconChevronRight+" ", f.focus == focusField) + f.input.View()),
		theme.EmptyLineBg(w),
		paint(theme.Bg("  ") + button(focusCreate, createLabel, "primary") + theme.Bg(" ") +
			button(focusCreateSwitch, createSwitchLabel, switchVariant) + theme.Bg(" ") + button(focusCancel, cancelLabel, "secondary")),
	}
	var notes []string
	if f.name() != "" && !f.verdictCovers() && f.validation.Status().Text == "" {
		notes = append(notes, noteCheckingName)
	}
	if m.dirty() && f.atHead {
		notes = append(notes, noteKeepChanges)
	}
	for _, n := range notes {
		lines = append(lines, theme.EmptyLineBg(w), paint(theme.Bg("  "+n)))
	}
	for len(lines) < m.height {
		lines = append(lines, theme.EmptyLineBg(w))
	}
	return strings.Join(lines[:max(min(len(lines), m.height), 1)], "\n")
}

// branchFormShortcuts is the header while the form is open: the same three keys on every stop, enter saying what it
// does there and greyed where it cannot, ←→ greyed in the field where they move the cursor (Rule 130).
func (m Model) branchFormShortcuts() shortcut.Shortcuts {
	f := m.branchForm
	enter := shortcut.Shortcut{Key: "enter", Description: "Continue"}
	switch f.focus {
	case focusCreate:
		enter.Description = createLabel
	case focusCreateSwitch:
		enter.Description = createSwitchLabel
		_, enter.Disabled = m.switchHalfRefusal()
	case focusCancel:
		enter.Description = cancelLabel
	}
	return shortcut.Shortcuts{
		enter,
		{Key: "←→", Description: "Choose", Disabled: f.focus == focusField},
		{Key: "esc", Description: "Cancel"},
	}
}

// createTargetNow is the target of a creation, from what the view displays now: the branch is the new name and the
// tip the commit it will be made at. It is the target of the switch that follows "Create and switch", for the
// checks and the questions of a switch (create is set).
func (m Model) createTargetNow(name, start string) (switchTarget, bool) {
	basis, ok := m.basis()
	if !ok {
		return switchTarget{}, false
	}
	return switchTarget{branch: name, tip: start, head: basis, create: true}, true
}

// switchForCreate is the availability of the switch half of "Create and switch": the reasons of a switch that do not
// depend on the branch, and the bare repository (it has no work tree to switch).
func (m Model) switchForCreate(name string) (gitgraph.Refusal, bool) {
	if m.bare() {
		return gitgraph.ReasonBareRepository, true
	}
	return m.switchStateRefusal(name)
}

// handleCreatePicked is the Create and switch button of the question: the frozen target is compared with what the
// view displays now, the half that switches is greyed or not as a switch is, and the write starts.
func (m Model) handleCreatePicked(t switchTarget) (tea.Model, tea.Cmd) {
	now, ok := m.createTargetNow(t.branch, t.tip)
	if !ok || !t.sameAs(now) {
		return m, tea.Batch(gitgraph.ReasonRepositoryChanged.Post(&m.footer), m.startReread(RereadEverything))
	}
	if r, refused := m.switchForCreate(t.branch); refused {
		return m, r.Post(&m.footer)
	}
	return m.startCreate(t, true)
}

// handleCreateRead takes the answer of the read a "Create and switch" waits for (handleSwitchRead sends it here): a
// refusal of a switch is said in the footer and the form stays open with its text, nothing having been made; else the
// question of GG-26a and GG-27 is asked with the title of the creation, or the write starts when nothing is to be
// asked.
func (m Model) handleCreateRead(t switchTarget, msg switchReadMsg) (tea.Model, tea.Cmd) {
	if m.branchForm == nil {
		return m, nil
	}
	now, ok := m.createTargetNow(t.branch, t.tip)
	if !ok || !t.sameAs(now) {
		return m, tea.Batch(gitgraph.ReasonRepositoryChanged.Post(&m.footer), m.startReread(RereadEverything))
	}
	if r, refused := m.switchForCreate(t.branch); refused {
		return m, r.Post(&m.footer)
	}
	if r, refused := m.switchReadRefusal(t.branch, msg); refused {
		return m, r.Post(&m.footer)
	}
	t = t.withRead(msg)
	if !m.dirty() && !t.behind.asks() {
		return m.startCreate(t, true)
	}
	// the form gives way to the question: its text is the draft, so Cancel comes back to a form that has it
	m.branchDraft = t.branch
	m.closeBranchForm()
	return m.openSwitch(t)
}
