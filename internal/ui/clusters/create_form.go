package clusters

import (
	"slices"
	"strconv"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The creation form (OC-63a2, DEVDESK-880). `N` opens it in the viewport and it IS the confirmation: it
// shows the profile, the name, the image, the ports, the mounts, the kubeconfig, the tool and the warnings,
// and only its Create button starts a creation (guard G11b: (*createForm).confirm is the one place that
// builds a confirmedCreation). ↑ and ↓ go between the stops with no wrap, enter moves on and creates
// from the button, esc cancels; ←→ cycles the profile, the workers, the Kubernetes version or the routing
// (Rule 132) and a letter is text in Name and in the ports of a routing (Rule 135).

// formField is a stop of the form.
type formField int

const (
	fieldProfile formField = iota
	fieldWorkers
	fieldKubernetes
	fieldRouting
	fieldHTTPPort  // on screen only with a routing
	fieldHTTPSPort // on screen only with a routing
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

// The reasons ←→ gives for not changing the workers: the profile is then shown and created as written.
const (
	reasonWorkersControlPlanes = "The profile has several control-planes: its nodes are set in the configuration"
	reasonWorkersMany          = "The profile has more than 3 workers: its nodes are set in the configuration"
)

// The reasons ←→ gives for not changing the Kubernetes version (OC-97): creation stays possible.
const (
	reasonKubernetesUnknownTool = "Kubernetes versions are offered only when the version of the cluster tool can be read"
	reasonKubernetesUntested    = "Kubernetes versions are offered only for a tested version of the cluster tool"
	reasonKubernetesOne         = "There is only one Kubernetes version for this cluster tool"
)

// The values of the Kubernetes field that are no version.
const (
	labelFromProfile = "From profile"
	labelToolDefault = "Cluster tool default"
)

// nameKey is the key of the Name field in the form's validation.
const nameKey = "name"

// profileChoice is one entry of the Profile cycle.
type profileChoice struct {
	label   string
	profile cluster.Profile
	images  []imageChoice // the values of the Kubernetes field for this profile, never empty
}

// imageChoice is one value of the Kubernetes field.
type imageChoice struct {
	label      string // "1.37.0", "From profile", "Cluster tool default"
	image      string // "" keeps the images of the profile
	kubernetes string // the version, "" for From profile and the tool default
}

// imageChoicesOf lists the values of the field: From profile when the profile gives its own image, then
// the table, newest first. With no table there is one fixed value.
func imageChoicesOf(own bool, table []cluster.KubernetesImage) []imageChoice {
	var out []imageChoice
	if own {
		out = append(out, imageChoice{label: labelFromProfile})
	}
	for _, entry := range table {
		out = append(out, imageChoice{label: entry.Version, image: entry.Image, kubernetes: entry.Version})
	}
	if len(out) == 0 {
		out = append(out, imageChoice{label: labelToolDefault})
	}
	return out
}

// createForm is the creation form. The model holds it by pointer: nil while the form is closed.
type createForm struct {
	choices  []profileChoice // [0] is the default profile
	idx      int
	dropped  int // profiles of the context left out by validation
	toolLine string
	caps     cluster.Capabilities
	tool     cluster.Tool

	workers int // the workers asked for, the profile's own until ←→ moves them; never saved
	image   int // the value of the Kubernetes field, an index into the images of the profile; never saved

	mode      cluster.RoutingMode // never saved
	httpPort  textinput.Model
	httpsPort textinput.Model

	// What the warnings of a routing read, frozen when the form opened; portHolder is set with warnings.
	facts      formFacts
	rootless   cluster.Known
	portHolder func(cluster.PortMapping) (cluster.PortHolder, bool)

	name     textinput.Model
	pristine bool // the name is still the proposal, so it follows the profile and the list
	focus    formField

	validation components.Validation
	marks      components.InvalidMarks

	checkSeq int
	warnings [][][]cluster.Warning // [choice][variant]; nil until the checks are back

	refusals []string // per choice, why Create is greyed; set with warnings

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

	table := caps.KubernetesImagesFor(tool)
	// The image of the default profile is generated, not the user's: it never offers From profile.
	def := profileChoice{label: cluster.DefaultProfileLabel, profile: cluster.DefaultProfile(caps, tool), images: imageChoicesOf(false, table)}
	f := &createForm{
		choices:   []profileChoice{def},
		dropped:   dropped,
		toolLine:  toolLine,
		caps:      caps,
		tool:      tool,
		name:      in,
		httpPort:  newPortInput(),
		httpsPort: newPortInput(),
		pristine:  true,
		focus:     fieldName,
		width:     width,
		height:    height,
	}
	for _, p := range profiles {
		f.choices = append(f.choices, profileChoice{label: p.Name, profile: p.Clone(), images: imageChoicesOf(p.GivesNodeImage(), table)})
	}
	if len(f.choices) > 1 {
		f.focus = fieldProfile
	}
	f.resetFields()
	f.sizeInput()
	return f
}

// sizeInput gives the input of the name what is left of the content width.
func (f *createForm) sizeInput() {
	room := f.contentWidth() - ansi.StringWidth(fieldLead("Name", false, false))
	f.name.SetWidth(max(room-1, 8))     // one cell for the cursor
	f.name.SetCursor(f.name.Position()) // SetWidth alone does not scroll to the cursor
}

// resize takes a new size and keeps the focus in the window.
func (f *createForm) resize(width, height int) {
	f.width, f.height = width, height
	f.sizeInput()
	f.followFocus()
}

// choice is the entry of the Profile cycle on screen.
func (f *createForm) choice() profileChoice { return f.choices[f.idx] }

// profile is the profile on screen.
func (f *createForm) profile() cluster.Profile { return f.choice().profile }

// effective is the profile that Create would create: the one on screen with the workers and the
// Kubernetes version asked for.
func (f *createForm) effective() cluster.Profile {
	return f.profile().WithWorkers(f.workers).WithNodeImage(f.choice().images[f.image].image)
}

// resetFields takes the values of the profile on screen: an override never survives a profile change.
func (f *createForm) resetFields() {
	_, f.workers = f.profile().Topology()
	f.image = 0
	f.resetRouting()
}

// kubernetesStep is the one availability of ←→ on the Kubernetes field: read by the header, the handler and
// the note under the field.
func (f *createForm) kubernetesStep() shortcut.Availability {
	switch {
	case f.tool.Version == "":
		return shortcut.Unavailable(reasonKubernetesUnknownTool)
	case !f.tool.Tested(f.caps):
		return shortcut.Unavailable(reasonKubernetesUntested)
	case len(f.choice().images) < 2:
		return shortcut.Unavailable(reasonKubernetesOne)
	}
	return shortcut.Availability{}
}

// workersStep is the one availability of ←→ on the Workers field: read by the header and by the handler.
func (f *createForm) workersStep() shortcut.Availability {
	switch controlPlanes, workers := f.profile().Topology(); {
	case controlPlanes > 1:
		return shortcut.Unavailable(reasonWorkersControlPlanes)
	case workers > cluster.MaxFormWorkers:
		return shortcut.Unavailable(reasonWorkersMany)
	}
	return shortcut.Availability{}
}

// variants is what the Cmd of the checks judges: the variants of every choice of the form.
func (f *createForm) variants() [][]cluster.Profile {
	out := make([][]cluster.Profile, len(f.choices))
	for i, c := range f.choices {
		out[i] = variantsOf(c)
	}
	return out
}

// covers reports whether an answer holds exactly one entry per variant of every choice.
func (f *createForm) covers(warnings [][][]cluster.Warning) bool {
	return slices.EqualFunc(warnings, f.variants(), func(w [][]cluster.Warning, v []cluster.Profile) bool {
		return len(w) == len(v)
	})
}

// checked reports whether the answer of the checks is in.
func (f *createForm) checked() bool { return f.warnings != nil }

// createStep is the one availability of the Create button for the profile on screen: read by the button,
// the header, the footer and the handler.
func (f *createForm) createStep() shortcut.Availability {
	if a := f.profileRefusal(); !a.Enabled() {
		return a
	}
	if faults := f.routingErrors(); len(faults) > 0 {
		return shortcut.Unavailable(faults[0].Text)
	}
	return shortcut.Availability{}
}

// profileRefusal is the part of createStep that no field of the form can correct.
func (f *createForm) profileRefusal() shortcut.Availability {
	if f.idx >= len(f.refusals) {
		return shortcut.Availability{}
	}
	return shortcut.Availability{Reason: f.refusals[f.idx]}
}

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

// input is the text field that has the focus, nil for any other stop.
func (f *createForm) input() *textinput.Model {
	switch f.focus {
	case fieldName:
		return &f.name
	case fieldHTTPPort:
		return &f.httpPort
	case fieldHTTPSPort:
		return &f.httpsPort
	}
	return nil
}

// focusInput gives the keyboard to the text field of the focus, and takes it from the others.
func (f *createForm) focusInput() tea.Cmd {
	f.name.Blur()
	f.httpPort.Blur()
	f.httpsPort.Blur()
	if in := f.input(); in != nil {
		return in.Focus()
	}
	return nil
}

// move goes to the next or previous stop, bounded: there is no wrap.
func (f *createForm) move(delta int) tea.Cmd {
	next := formField(min(max(int(f.focus)+delta, int(fieldProfile)), int(fieldCreate)))
	if f.mode == cluster.RoutingNone && (next == fieldHTTPPort || next == fieldHTTPSPort) {
		next = fieldRouting // no port on screen: the neighbor on the other side
		if delta > 0 {
			next = fieldName
		}
	}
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
	c = confirmedCreation{backend: b, name: name, profile: f.effective(), routing: f.routing()}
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
	f.facts, f.rootless = m.formFacts(), m.prereq.Host.Rootless
	m.form = f
	m.proposeName()
	checks := profileChecksCmd(f.checkSeq, f.variants(), m.prereq.Caps, f.facts)
	return m, tea.Batch(checks, f.focusInput())
}

// handleChecks takes the answer of the checks. One that is not the open form's, or that does not hold
// exactly one entry per variant of every choice, is dropped.
func (m Model) handleChecks(msg ProfileChecksMsg) (tea.Model, tea.Cmd) {
	f := m.form
	if f == nil || msg.Seq != f.checkSeq {
		return m, nil
	}
	if !f.covers(msg.Warnings) {
		return m, nil // an answer that does not cover every variant would show "No warnings" for one nobody checked
	}
	f.warnings = append([][][]cluster.Warning{}, msg.Warnings...)
	f.refusals = msg.Refusals
	f.portHolder = portHolderOf(f.caps.DefaultListenAddress, f.facts, msg.Table, msg.TableRead)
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
		switch f.focus {
		case fieldName, fieldHTTPPort, fieldHTTPSPort: // the cursor of the text field
		case fieldRouting:
			return m.stepRouting(msg.String())
		case fieldWorkers:
			return m.stepWorkers(msg.String())
		case fieldKubernetes:
			return m.stepKubernetes(msg.String())
		default:
			return m.stepProfile(msg.String())
		}
	}
	return m.typeInField(msg)
}

// stepProfile cycles the profile with ←→ (Rule 132), or says why it cannot.
func (m Model) stepProfile(key string) (tea.Model, tea.Cmd) {
	f := m.form
	if a := f.profileStep(); !a.Enabled() {
		return m.refuse(a)
	}
	f.idx = (f.idx + arrowDelta(key) + len(f.choices)) % len(f.choices)
	f.resetFields()
	m.proposeName()
	m.revalidate()
	f.followFocus()
	return m, nil
}

// stepWorkers cycles the workers from 0 to MaxFormWorkers with ←→ (Rule 132), or says why it cannot. The
// checks of every count are already in, so it runs no Cmd.
func (m Model) stepWorkers(key string) (tea.Model, tea.Cmd) {
	f := m.form
	if a := f.workersStep(); !a.Enabled() {
		return m.refuse(a)
	}
	const choices = cluster.MaxFormWorkers + 1
	f.workers = (f.workers + arrowDelta(key) + choices) % choices
	m.revalidate()
	f.followFocus()
	return m, nil
}

// stepKubernetes cycles the Kubernetes version with ←→ (Rule 132), or says why it cannot. The checks of
// every version are already in, so it runs no Cmd.
func (m Model) stepKubernetes(key string) (tea.Model, tea.Cmd) {
	f := m.form
	if a := f.kubernetesStep(); !a.Enabled() {
		return m.refuse(a)
	}
	n := len(f.choice().images)
	f.image = (f.image + arrowDelta(key) + n) % n
	m.revalidate()
	f.followFocus()
	return m, nil
}

// arrowDelta is the step of a cycle field for "left" or "right".
func arrowDelta(key string) int {
	if key == "left" {
		return -1
	}
	return 1
}

// typeInField hands a key to the text field that has the focus; anywhere else a key does nothing.
func (m Model) typeInField(msg tea.Msg) (tea.Model, tea.Cmd) {
	f := m.form
	in := f.input()
	if in == nil {
		return m, nil
	}
	before := in.Value()
	var cmd tea.Cmd
	*in, cmd = in.Update(msg)
	if in.Value() != before {
		if f.focus == fieldName {
			f.pristine = false
		}
		m.revalidate()
	}
	f.followFocus()
	return m, cmd
}

// handleFormPaste is a paste while the form is open: text for the focused text field, nothing elsewhere
// (Rule 111).
func (m Model) handleFormPaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	return m.typeInField(msg)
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
// availability as N), waits for the checks, judges the ports and the name like the backend does and only
// then freezes the choice and starts the creation.
func (m Model) submitCreate() (tea.Model, tea.Cmd) {
	f := m.form
	if a := m.createAvailability(); !a.Enabled() {
		return m.refuse(a)
	}
	if !f.checked() {
		return m, m.footer.Warn(reasonChecking)
	}
	if a := f.profileRefusal(); !a.Enabled() {
		return m.refuse(a)
	}
	if faults := m.formErrors(); !f.validation.Submit(faults) {
		cmd := f.focusFirstInvalid(faults)
		f.syncMarks()
		f.followFocus()
		return m, cmd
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
	if err := cluster.CheckNameLimit(m.backend, name, m.form.effective()); err != nil {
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

// formErrors are the faults of the fields, in the order of the form.
func (m Model) formErrors() []components.FieldError {
	return append(m.form.routingErrors(), m.nameErrors(m.form.name.Value())...)
}

// revalidate judges the fields again after a change. Nothing is invalid before the first refused Create;
// after it every change revalidates (Rule 140).
func (m Model) revalidate() {
	f := m.form
	f.validation.Revalidate(m.formErrors())
	f.syncMarks()
}

// syncMarks underlines the invalid inputs and only when that changed: restyling an input resets the blink
// of its cursor.
func (f *createForm) syncMarks() {
	f.marks.Sync(nameKey, &f.name, f.validation.Invalid(nameKey))
	f.marks.Sync(routingHTTPKey, &f.httpPort, f.validation.Invalid(routingHTTPKey))
	f.marks.Sync(routingHTTPSKey, &f.httpsPort, f.validation.Invalid(routingHTTPSKey))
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
	arrows := shortcut.Shortcut{Key: "←→", Description: "Change profile", Disabled: !m.form.profileStep().Enabled()}
	switch m.form.focus {
	case fieldWorkers:
		arrows.Description, arrows.Disabled = "Change workers", !m.form.workersStep().Enabled()
	case fieldKubernetes:
		arrows.Description, arrows.Disabled = "Change version", !m.form.kubernetesStep().Enabled()
	case fieldRouting:
		arrows.Description, arrows.Disabled = "Change routing", !m.form.routingArrows().Enabled()
	}
	return []shortcut.Shortcut{
		arrows,
		{Key: "enter", Description: "Confirm", Disabled: m.form.focus == fieldCreate && !m.form.createStep().Enabled()},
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
	if a := f.createStep(); !a.Enabled() {
		return components.Status{Text: a.Reason}
	}
	switch n := len(f.currentWarnings()); n {
	case 0:
		return components.Status{Text: "Create"}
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
