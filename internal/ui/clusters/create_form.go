package clusters

import (
	"strconv"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The creation form (OC-63a2, DEVDESK-880). `N` opens it in the viewport and it IS the confirmation: it
// shows the profile, the name, the image, the ports, the mounts, the kubeconfig, the tool and the warnings,
// and only its Create button starts a creation (guard G11b: (*createForm).confirm is the one place that
// builds a confirmedCreation). Three stops, ↑ and ↓ between them with no wrap, enter moves on and creates
// from the button, esc cancels; ←→ cycles the profile (Rule 132) and a letter is text in Name (Rule 135).

// formField is a stop of the form.
type formField int

const (
	fieldProfile formField = iota
	fieldName
	fieldCreate
)

// reasonChecking is what enter on the button says while the checks of the profiles are out: the warnings
// the user is about to accept have not been shown yet.
const reasonChecking = "The profile is still being checked"

// The reasons ←→ gives for not changing the profile (Rule 130): the keys are greyed by the same reading.
const (
	reasonOneProfile   = "There is only one profile"
	reasonProfileField = "Move to the Profile field to change the profile"
)

// nameKey is the key of the Name field in the form's validation.
const nameKey = "name"

// profileChoice is one entry of the Profile cycle.
type profileChoice struct {
	label   string
	profile cluster.Profile
}

// createForm is the creation form. The model holds it by pointer: nil while the form is closed.
type createForm struct {
	choices  []profileChoice // [0] is the default profile
	idx      int
	dropped  int // profiles of the context left out by validation
	toolLine string

	name     textinput.Model
	pristine bool // the name is still the proposal, so it follows the profile and the list
	focus    formField

	validation components.Validation
	marks      components.InvalidMarks

	checkSeq int
	warnings [][]cluster.Warning // per choice; nil until the checks are back

	top           int // first body line of the window
	width, height int
}

// newCreateForm builds the form of the profiles the context offers, the default profile first. The
// default profile is generated here and never saved anywhere (OC-60b).
func newCreateForm(profiles []cluster.Profile, dropped int, caps cluster.Capabilities, tool cluster.Tool, toolLine string, width, height int) *createForm {
	in := textinput.New()
	in.Placeholder = namePlaceholder
	in.CharLimit = 100
	theme.StyleTextInput(&in)

	f := &createForm{
		choices:  []profileChoice{{label: cluster.DefaultProfileLabel, profile: cluster.DefaultProfile(caps, tool)}},
		dropped:  dropped,
		toolLine: toolLine,
		name:     in,
		pristine: true,
		focus:    fieldName,
		width:    width,
		height:   height,
	}
	for _, p := range profiles {
		f.choices = append(f.choices, profileChoice{label: p.Name, profile: p.Clone()})
	}
	if len(f.choices) > 1 {
		f.focus = fieldProfile
	}
	f.sizeInput()
	return f
}

// sizeInput gives the input of the name what is left of the content width.
func (f *createForm) sizeInput() {
	f.name.SetWidth(max(f.contentWidth()-12, 8))
}

// resize takes a new size and keeps the focus in the window.
func (f *createForm) resize(width, height int) {
	f.width, f.height = width, height
	f.sizeInput()
	f.followFocus()
}

// profile is the profile on screen.
func (f *createForm) profile() cluster.Profile { return f.choices[f.idx].profile }

// profiles is a copy of every profile of the form, for the Cmd that checks them.
func (f *createForm) profiles() []cluster.Profile {
	out := make([]cluster.Profile, len(f.choices))
	for i, c := range f.choices {
		out[i] = c.profile.Clone()
	}
	return out
}

// checked reports whether the answer of the checks is in.
func (f *createForm) checked() bool { return f.warnings != nil }

// profileStep is the one availability of ←→: read by the header (greyed) and by the handler (refused).
// On the Name field the keys move the cursor and are not the form's, so they are never refused there.
func (f *createForm) profileStep() shortcut.Availability {
	switch {
	case len(f.choices) < 2:
		return shortcut.Unavailable(reasonOneProfile)
	case f.focus != fieldProfile:
		return shortcut.Unavailable(reasonProfileField)
	}
	return shortcut.Availability{}
}

// focusInput gives or takes the keyboard of the Name input, as the focus moves.
func (f *createForm) focusInput() tea.Cmd {
	if f.focus == fieldName {
		return f.name.Focus()
	}
	f.name.Blur()
	return nil
}

// move goes to the next or previous stop, bounded: there is no wrap.
func (f *createForm) move(delta int) tea.Cmd {
	next := formField(min(max(int(f.focus)+delta, int(fieldProfile)), int(fieldCreate)))
	if next == f.focus {
		return nil
	}
	f.focus = next
	return f.focusInput()
}

// confirm freezes what the form showed into the one value that starts a creation: the backend that was
// judged, the name and a copy of the profile. It is the only place that builds a confirmedCreation
// (guard G11b), and it builds nothing for a name the rule of new names refuses.
func (f *createForm) confirm(b cluster.Backend) (c confirmedCreation, ok bool) {
	name, err := cluster.ParseNewName(f.name.Value())
	if err != nil || b == nil {
		return c, false
	}
	c = confirmedCreation{backend: b, name: name, profile: f.profile().Clone()}
	return c, true
}

// ── The model's side ─────────────────────────────────────────────────────────

// openCreateForm opens the form on `N`. Update only: it reads no file. The checks of every profile run in
// ONE Cmd, numbered by the package counter so that an answer of an earlier opening, of this view or of a rebuilt one,
// is never taken for this one.
func (m Model) openCreateForm() (tea.Model, tea.Cmd) {
	m.failuresSeen = jobs.LatestFailureSeq(m.failures)
	m.footer.Clear()
	f := newCreateForm(m.profiles, m.droppedProfiles, m.prereq.Caps, m.prereq.Tool, components.Printable(theme.FoldHome(m.prereq.ToolLine())), m.width, m.height)
	f.checkSeq = nextChecksSeq()
	m.form = f
	m.proposeName()
	checks := profileChecksCmd(f.checkSeq, f.profiles(), m.prereq.Caps, proxyForward().HasCredentials())
	return m, tea.Batch(checks, f.focusInput())
}

// handleChecks takes the answer of the checks. One that is not the open form's, or that does not hold
// exactly one entry per choice, is dropped.
func (m Model) handleChecks(msg ProfileChecksMsg) (tea.Model, tea.Cmd) {
	f := m.form
	if f == nil || msg.Seq != f.checkSeq {
		return m, nil
	}
	if len(msg.Warnings) != len(f.choices) {
		return m, nil // an answer that does not cover every profile would show "No warnings" for one nobody checked
	}
	f.warnings = append([][]cluster.Warning{}, msg.Warnings...)
	f.followFocus()
	return m, nil
}

// closeForm abandons the form.
func (m Model) closeForm() (tea.Model, tea.Cmd) {
	m.form = nil
	return m, nil
}

// handleFormKey routes a key while the form is open. Every key of the list is text or nothing here.
func (m Model) handleFormKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	f := m.form
	switch msg.String() {
	case "esc":
		return m.closeForm()
	case "enter":
		return m.formEnter()
	case "up", "down":
		delta := 1
		if msg.String() == "up" {
			delta = -1
		}
		cmd := f.move(delta)
		f.followFocus()
		return m, cmd
	case "pgup", "pgdown":
		direction := 1
		if msg.String() == "pgup" {
			direction = -1
		}
		f.scroll(direction)
		return m, nil
	case "left", "right":
		if f.focus != fieldName {
			return m.stepProfile(msg.String())
		}
	}
	return m.typeInName(msg)
}

// stepProfile cycles the profile with ←→ (Rule 132), or says why it cannot.
func (m Model) stepProfile(key string) (tea.Model, tea.Cmd) {
	f := m.form
	if a := f.profileStep(); !a.Enabled() {
		return m.refuse(a)
	}
	delta := 1
	if key == "left" {
		delta = -1
	}
	f.idx = (f.idx + delta + len(f.choices)) % len(f.choices)
	m.proposeName()
	m.revalidate()
	f.followFocus()
	return m, nil
}

// typeInName hands a key to the Name input when it has the focus; anywhere else a key does nothing.
func (m Model) typeInName(msg tea.Msg) (tea.Model, tea.Cmd) {
	f := m.form
	if f.focus != fieldName {
		return m, nil
	}
	before := f.name.Value()
	var cmd tea.Cmd
	f.name, cmd = f.name.Update(msg)
	if f.name.Value() != before {
		f.pristine = false
		m.revalidate()
	}
	f.followFocus()
	return m, cmd
}

// handleFormPaste is a paste while the form is open: text for the Name field, nothing elsewhere (Rule 111).
func (m Model) handleFormPaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	return m.typeInName(msg)
}

// formEnter is enter: it moves on, and on the button it creates. A barrier is never crossed blind: with
// the button out of the window enter only brings it back.
func (m Model) formEnter() (tea.Model, tea.Cmd) {
	f := m.form
	if f.focus != fieldCreate {
		cmd := f.move(1)
		f.followFocus()
		return m, cmd
	}
	if !f.focusVisible() {
		f.followFocus()
		return m, nil
	}
	return m.submitCreate()
}

// submitCreate is the Create button. It reads again what the form depends on (Rule 130: the same
// availability as N), waits for the checks, judges the name like the backend does and only then freezes
// the choice and starts the creation.
func (m Model) submitCreate() (tea.Model, tea.Cmd) {
	f := m.form
	if a := m.createAvailability(); !a.Enabled() {
		return m.refuse(a)
	}
	if !f.checked() {
		return m, m.footer.Warn(reasonChecking)
	}
	if !f.validation.Submit(m.nameErrors(f.name.Value())) {
		f.syncMarks()
		f.followFocus()
		return m, nil
	}
	c, ok := f.confirm(m.backend)
	if !ok {
		return m, m.footer.Warn(reasonChecking)
	}
	m.form = nil
	return m.startCreation(c)
}

// ── The name ─────────────────────────────────────────────────────────────────

// listed reports whether a cluster of that name is in the list in memory.
func (m Model) listed(name string) bool {
	for _, row := range m.table.Items() {
		if row.Cluster.Name == name || row.Cluster.Ref.String() == name {
			return true
		}
	}
	return false
}

// nameInFlight reports whether a creation of that name is queued or running, in any context, or was
// started here and has no outcome yet.
func (m Model) nameInFlight(name string) bool { return m.inFlight[name] || m.beingCreated(name) }

// kubeconfigOf is what stands in ~/.kube under the dedicated name, as the last read saw it.
func (m Model) kubeconfigOf(name string) cluster.DedicatedFile { return m.dedicated[name] }

// nameTaken is what a proposal avoids: a listed cluster, a creation under way, or a kubeconfig that is not
// the residue of a deletion (Create replaces that one).
func (m Model) nameTaken(name string) bool {
	if m.listed(name) || m.nameInFlight(name) {
		return true
	}
	file := m.kubeconfigOf(name)
	return file == cluster.DedicatedHeld || file == cluster.DedicatedOther
}

// proposeName sets the Name to the first free name of the profile on screen, while nobody edited it.
func (m Model) proposeName() {
	f := m.form
	if f == nil || !f.pristine {
		return
	}
	proposal, err := cluster.FirstFreeName(f.profile().Name, m.nameTaken)
	if err != nil {
		return
	}
	f.name.SetValue(proposal.String())
	f.name.CursorEnd()
}

// nameErrors judges the name like the backend does, one sentence at a time and in this order: the rule of
// new names, the limit of the profile, a listed cluster, a creation under way, a kubeconfig that is left.
// It reads the list and the files in memory and runs no I/O (Rule 110).
func (m Model) nameErrors(value string) []components.FieldError {
	refuse := func(text string) []components.FieldError {
		return []components.FieldError{{Key: nameKey, Text: text}}
	}
	name, err := cluster.ParseNewName(value)
	if err != nil {
		return refuse(cluster.UserMessage(err))
	}
	if err := cluster.CheckNameLimit(m.backend, name, m.form.profile()); err != nil {
		return refuse(cluster.UserMessage(err))
	}
	switch {
	case m.listed(value):
		return refuse(cluster.NameTakenMessage(name))
	case m.nameInFlight(value):
		return refuse(cluster.NameBeingCreatedMessage(name))
	}
	switch m.kubeconfigOf(value) {
	case cluster.DedicatedHeld:
		return refuse(cluster.KubeconfigLeftMessage(name))
	case cluster.DedicatedOther:
		return refuse(cluster.KubeconfigUnsafeMessage(name))
	}
	return nil
}

// revalidate judges the name again after a change. Nothing is invalid before the first refused Create;
// after it every change revalidates (Rule 140).
func (m Model) revalidate() {
	f := m.form
	f.validation.Revalidate(m.nameErrors(f.name.Value()))
	f.syncMarks()
}

// syncMarks underlines the input of the name when it is invalid and only when that changed: restyling an
// input resets the blink of its cursor.
func (f *createForm) syncMarks() {
	f.marks.Sync(nameKey, &f.name, f.validation.Invalid(nameKey))
}

// refreshForm follows a list or a registry that arrived while the form is open: a proposal nobody edited
// is computed again, and an error that is live is judged again.
func (m Model) refreshForm() {
	if m.form == nil {
		return
	}
	m.proposeName()
	m.revalidate()
}

// ── What the view says while the form is open ───────────────────────────────

// formTitle is the title line of the view while the form is open.
func formTitle() string {
	return theme.IconKubernetes + " Clusters " + theme.IconChevronRight + " New cluster"
}

// formShortcuts are the three keys of the form (Rules 130, 138); ←→ is greyed by the same reading the
// handler refuses with.
func (m Model) formShortcuts() shortcut.Shortcuts {
	return []shortcut.Shortcut{
		{Key: "←→", Description: "Change profile", Disabled: !m.form.profileStep().Enabled()},
		{Key: "enter", Description: "Confirm"},
		{Key: "esc", Description: "Cancel"},
	}
}

// formStatus is the derived footer of the form, with no timer (Rule 128). A timed message, when there is
// one, is drawn before it by FooterMessage.View. In this order: the error of a field (Rule 140), the checks
// that are out, and, on the button, what the button is about to accept.
func (m Model) formStatus() components.Status {
	f := m.form
	if st := f.validation.Status(); st.Text != "" {
		return st
	}
	if !f.checked() {
		return components.Status{Text: msgCheckingLabel, Activity: true}
	}
	if f.focus != fieldCreate {
		return components.Status{}
	}
	switch n := len(f.currentWarnings()); n {
	case 0:
		return components.Status{Text: "Create — no warnings"}
	case 1:
		return components.Status{Text: "Create anyway — 1 warning above"}
	default:
		return components.Status{Text: "Create anyway — " + strconv.Itoa(n) + " warnings above"}
	}
}

// footerStatus is the derived footer of the view: the form's while it is open, else the list's.
func (m Model) footerStatus() components.Status {
	if m.form != nil {
		return m.formStatus()
	}
	return m.status()
}
