package containers

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// OC-53 (DEVDESK-868): `K` on a container of a Compose project offers a scope, then Stop,
// Restart or Start on the whole project, through the batch of OC-52. The project is the label
// the engine reported (Container.Project): text a container's image can declare, so it is
// only used to pick the members of the list in memory, shown to the user, and compared
// exactly. It is never an argv, a file name or a path (guard G9): the engine is asked
// `<verb> <full id>` and nothing else.

// thisContainerLabel is the first button of the scope modal: the OC-29 path, unchanged.
const thisContainerLabel = "This container"

// What the modals draw of engine text, in cells. A project is at most 256 bytes and a name at most
// as long as the engine allows, and ChoiceModal puts its buttons on ONE line, so an unbounded
// project would push Cancel off the screen: the button holds the longest label that still fits 80
// columns with the three-digit count of a full lot (the comparison and the key stay the full value).
const (
	projectDisplayCells = 14
	nameDisplayCells    = 40
	modalTextWidth      = 56
)

// How many names each modal lists before "and N more". The scope modal is a first look; the verb
// modal is the confirmation, so it lists more and puts first what the action changes.
const (
	scopeNamesShown = 8
	verbNamesShown  = 20
)

// projectResolveDeadline bounds the one `ps` that reads the full IDs of the members.
const projectResolveDeadline = 30 * time.Second

// Sentences of a project action (Rule 129: English US).
const (
	projectScopeTitle    = "Compose Project"
	projectVerbsNote     = "Stop and Restart interrupt running containers; Start does nothing to one that already runs. The order in which they start is not guaranteed."
	projectNamesNote     = "Names beyond those shown are not listed: Stop acts on the running containers, Start on the others, Restart on all of them."
	projectResolveFail   = "Could not identify the containers of the project — nothing was done, check logs"
	projectReadingNotice = "Already reading the containers of a project — esc cancels it"
	projectReadCancelled = "Cancelled — nothing was done"
)

// projectVerbs are the buttons of the verb modal, in order, and the batch verb each one is.
// Pause, Resume and Kill stay per container, and Delete is `D`'s (OC-54, project_delete.go).
var projectVerbs = []struct {
	action lifecycleAction
	verb   docker.BatchVerb
}{
	{actionStop, docker.BatchStop},
	{actionRestart, docker.BatchRestart},
	{actionStart, docker.BatchStart},
}

// projectSeq numbers the reads of full IDs of the process, like batchSeq numbers the batches: a
// view rebuilt in the middle of a read (a context switch) starts a new Model whose reading is
// empty, so a late answer of the old one, which carries an old number, is dropped.
var projectSeq atomic.Uint64

// displayCells makes engine text drawable and at most n cells wide, with an ellipsis.
func displayCells(s string, n int) string {
	return ansi.Truncate(sharedcomponents.Printable(s), n, "…")
}

// shownProject is how a project is drawn in a modal, a button and the status.
func shownProject(project string) string { return displayCells(project, projectDisplayCells) }

// frozenProject is what `K` or `D` froze when it opened the scope modal: the members the user was
// shown, in list order, whatever the list holds by the time they answer, and the target of the row
// for `This container` (OC-29 for `K`, OC-25 for `D`). Only Update writes it (Rule 110).
type frozenProject struct {
	project string
	members []docker.Container
	row     *frozenLifecycle
	// confirming is true once `All N` is picked: the modal that is open is the second one, the
	// confirmation (K: the verb to apply, D: Delete), not the scope modal.
	confirming bool
	// deleting is true when `D` opened the scope (OC-54): `This container` is then the OC-25
	// deletion and `All N` asks for one confirmation, Delete, instead of a verb.
	deleting bool
}

// allLabel is the second button of the scope modal.
func (p *frozenProject) allLabel() string {
	return fmt.Sprintf("All %d containers of '%s'", len(p.members), shownProject(p.project))
}

// nameParagraph draws names as one comma-separated paragraph wrapped to the modal's width, with
// `and N more` for the hidden ones.
func nameParagraph(names []string, hidden int) string {
	shown := make([]string, 0, len(names))
	for _, n := range names {
		shown = append(shown, displayCells(n, nameDisplayCells))
	}
	text := strings.Join(shown, ", ")
	if hidden > 0 {
		text += fmt.Sprintf("\nand %d more", hidden)
	}
	return ansi.Wrap(text, modalTextWidth, " ")
}

func namesOfContainers(cs []docker.Container) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Name)
	}
	return out
}

// scopeNames lists the first members, in list order.
func (p *frozenProject) scopeNames() string {
	shown := min(len(p.members), scopeNamesShown)
	return nameParagraph(namesOfContainers(p.members[:shown]), len(p.members)-shown)
}

// verbNames is the listing of the confirmation. One modal serves three verbs, so it lists the
// containers by what the verbs change: the running ones (Stop changes them) and the others (Start
// changes them), each group in list order, sharing verbNamesShown; Restart changes them all, and
// the names beyond the budget are only counted.
func (p *frozenProject) verbNames() string {
	var running, other []docker.Container
	for _, c := range p.members {
		if c.State == "running" {
			running = append(running, c)
		} else {
			other = append(other, c)
		}
	}
	nOther := min(len(other), verbNamesShown-min(len(running), verbNamesShown/2))
	nRunning := min(len(running), verbNamesShown-nOther)
	var b strings.Builder
	for _, g := range []struct {
		title string
		all   []docker.Container
		n     int
	}{{"Running", running, nRunning}, {"Not running", other, nOther}} {
		if len(g.all) == 0 {
			continue
		}
		fmt.Fprintf(&b, "%s (%d):\n%s\n", g.title, len(g.all), nameParagraph(namesOfContainers(g.all[:g.n]), len(g.all)-g.n))
	}
	if nRunning < len(running) || nOther < len(other) {
		b.WriteString("\n" + ansi.Wrap(projectNamesNote, modalTextWidth, " ") + "\n")
	}
	return b.String()
}

// projectMembers returns the containers of the list in memory whose project is exactly c's, in
// list order and in every state, whatever the filters hide. It is nil when c has no project, and
// when its project may have been cut at the bound of parseProject: two distinct projects can
// share that prefix, so no scope is offered for it.
func (m Model) projectMembers(c *docker.Container) []docker.Container {
	if c.Project == "" || docker.ProjectMayBeCut(c.Project) {
		return nil
	}
	var members []docker.Container
	for _, other := range m.containerTable.Items() {
		if other.Project == c.Project {
			members = append(members, other)
		}
	}
	return members
}

// openProjectScope freezes the members and the target of the row and opens the scope modal, for
// `K` (OC-29 target) or, with deleting, for `D` (OC-25 target). Cancel is the default: the second
// choice changes several containers.
func (m Model) openProjectScope(row *frozenLifecycle, members []docker.Container, deleting bool) (tea.Model, tea.Cmd) {
	switch {
	case m.batch != nil:
		return m, m.footer.Warn(batchBusyMessage)
	case m.reading != nil:
		return m, m.footer.Warn(projectReadingNotice)
	}
	scope := &frozenProject{project: row.container.Project, members: members, row: row, deleting: deleting}
	m.projectScope = scope
	m.choiceModal = sharedcomponents.NewChoiceModal(
		projectScopeTitle,
		fmt.Sprintf("'%s' has %d containers:\n\n%s\n\nAct on this container only, or on all of them?",
			shownProject(scope.project), len(members), scope.scopeNames()),
		thisContainerLabel, scope.allLabel(),
	)
	return m, nil
}

// handleProjectChoice answers a pick of the scope modal or of the verb modal.
func (m Model) handleProjectChoice(msg sharedcomponents.ChoiceModalPickedMsg) (tea.Model, tea.Cmd) {
	scope := m.projectScope
	m.projectScope = nil
	switch {
	case scope.confirming && scope.deleting:
		return m.runProjectDelete(scope, msg.Label)
	case scope.confirming:
		return m.runProjectVerb(scope, msg.Label)
	case msg.Label == thisContainerLabel && scope.deleting:
		return m.openDeleteModal(scope.row.container)
	case msg.Label == thisContainerLabel:
		return m.openLifecycleModal(scope.row)
	case msg.Label == scope.allLabel() && scope.deleting:
		return m.openProjectDeleteConfirmation(scope)
	case msg.Label == scope.allLabel():
		return m.openProjectVerbs(scope)
	}
	return m, nil
}

// openProjectVerbs opens the second modal, which is the confirmation: it names the project, the
// count and the members again. More than the cap of a batch is refused here, before anything is
// asked of the engine.
func (m Model) openProjectVerbs(scope *frozenProject) (tea.Model, tea.Cmd) {
	if len(scope.members) > maxBatchTargets {
		return m, m.footer.Warn(batchTooManyMessage)
	}
	scope.confirming = true
	m.projectScope = scope
	labels := make([]string, 0, len(projectVerbs))
	for _, v := range projectVerbs {
		labels = append(labels, v.action.label())
	}
	m.choiceModal = sharedcomponents.NewChoiceModal(
		projectScopeTitle,
		m.withUnreadNote(paragraph(
			fmt.Sprintf("What should happen to all %d containers of '%s'?\n\n%s\n%s",
				len(scope.members), shownProject(scope.project), scope.verbNames(), ansi.Wrap(projectVerbsNote, modalTextWidth, " ")),
			m.nodesNote(scope.members))),
		labels...,
	)
	return m, nil
}

// projectReading is the read of the full IDs that Update started: the number that identifies it
// (an answer with another number is dropped), what the status says, and the way to abandon it.
type projectReading struct {
	seq     uint64
	project string
	cancel  context.CancelFunc
	// selection is true when the read is that of a selection's targets (OC-55): the status does
	// not name a project and the launch of the lot clears the marks of marked, the IDs of the
	// frozen selection (a mark set while the IDs are read is not one of them).
	selection bool
	marked    []string
}

// runProjectVerb starts the action the verb modal returned: one Cmd reads the full IDs, and its
// answer carries the request of OC-52. Update asks the engine nothing.
func (m Model) runProjectVerb(scope *frozenProject, label string) (tea.Model, tea.Cmd) {
	i := slices.IndexFunc(projectVerbs, func(v struct {
		action lifecycleAction
		verb   docker.BatchVerb
	}) bool {
		return v.action.label() == label
	})
	if i < 0 {
		log.Printf("ERROR [containers] K: %q is not a project action", label)
		return m, nil
	}
	return m.startProjectRead(scope, projectVerbs[i].verb)
}

// startProjectRead starts the read of the full IDs of the frozen members, for the batch verb. It is
// the one place a project action starts: K's verbs and D's deletion share it.
func (m Model) startProjectRead(scope *frozenProject, verb docker.BatchVerb) (tea.Model, tea.Cmd) {
	if m.reading != nil {
		return m, m.footer.Warn(projectReadingNotice)
	}
	ctx, cancel := context.WithTimeout(context.Background(), projectResolveDeadline)
	m.reading = &projectReading{seq: projectSeq.Add(1), project: scope.project, cancel: cancel}
	return m, resolveProjectCmd(ctx, m.reading.seq, verb, scope.members)
}

// ProjectResolvedMsg is the answer of the read of the full IDs: the request of the batch, which
// the view takes only if it is still the read it started (Seq).
type ProjectResolvedMsg struct {
	Seq     uint64
	Request BatchActionRequestMsg
}

// ProjectActionFailedMsg says the full IDs of a project's members could not be read: nothing
// was run.
type ProjectActionFailedMsg struct {
	Seq uint64
	Err error
}

// resolveProjectCmd reads the full IDs of the frozen members with ONE `ps -a -q --no-trunc`
// and answers with the request of the batch, in list order. A member the engine no longer holds
// is a target that is already gone: it gets no argv and the bilan counts it. It fails closed:
// any read that cannot be trusted is a ProjectActionFailedMsg and nothing runs. It touches no
// model (Rule 110); ctx is the one Update made, so `esc` can stop the `ps`.
func resolveProjectCmd(ctx context.Context, seq uint64, verb docker.BatchVerb, members []docker.Container) tea.Cmd {
	frozen := slices.Clone(members)
	return func() tea.Msg {
		shorts := make([]string, 0, len(frozen))
		for _, c := range frozen {
			shorts = append(shorts, c.ID)
		}
		full, err := docker.ResolveContainerIDs(ctx, shorts)
		if err != nil {
			return ProjectActionFailedMsg{Seq: seq, Err: err}
		}
		targets := make([]BatchTarget, 0, len(frozen))
		for _, c := range frozen {
			if id, ok := full[c.ID]; ok {
				targets = append(targets, BatchTarget{ID: id, Name: c.Name})
			} else {
				targets = append(targets, BatchTarget{ID: c.ID, Name: c.Name, Gone: true})
			}
		}
		return ProjectResolvedMsg{Seq: seq, Request: BatchActionRequestMsg{Verb: verb, Targets: targets}}
	}
}

// takeReading ends the read an answer belongs to. It reports false, and changes nothing, for an
// answer of another read: a late one, one of a view that was rebuilt, one that `esc` abandoned.
func (m *Model) takeReading(seq uint64) bool {
	if m.reading == nil || m.reading.seq != seq {
		return false
	}
	m.reading.cancel()
	m.reading = nil
	return true
}

// handleProjectResolved starts the batch from a validated answer, right here: the request is not
// re-emitted as a message, since one queued behind a rebuilt view would reach a new Model that
// never asked for it, with the full IDs of the old one.
func (m Model) handleProjectResolved(msg ProjectResolvedMsg) (tea.Model, tea.Cmd) {
	var marked []string
	if m.reading != nil && m.reading.selection {
		marked = m.reading.marked
	}
	if !m.takeReading(msg.Seq) {
		log.Printf("INFO [containers] project action: an answer that is no longer awaited was dropped")
		return m, nil
	}
	busy := m.batch != nil
	next, cmd := m.handleBatchRequest(msg.Request)
	if marked != nil {
		next = launchedSelection(busy, next, marked)
	}
	return next, cmd
}

// handleProjectActionFailed says why nothing ran, in DevDesk's words, and logs the cause.
func (m Model) handleProjectActionFailed(msg ProjectActionFailedMsg) (tea.Model, tea.Cmd) {
	failure := projectResolveFail
	if m.reading != nil && m.reading.selection {
		failure = selectionResolveFail
	}
	if !m.takeReading(msg.Seq) {
		log.Printf("INFO [containers] project action: a failure that is no longer awaited was dropped")
		return m, nil
	}
	log.Printf("ERROR [containers] project action: %s", docker.LogText(msg.Err))
	if message, ok := docker.UnavailableMessage(msg.Err); ok {
		return m, m.footer.Error(message)
	}
	return m, m.footer.Error(failure)
}

// cancelReading is what `esc` does while the full IDs are being read: the read is abandoned (its
// number is no longer awaited, the `ps` is cut) and nothing runs. nil when nothing is read.
func (m Model) cancelReading() (Model, tea.Cmd) {
	if m.reading == nil {
		return m, nil
	}
	m.reading.cancel()
	m.reading = nil
	return m, m.footer.Info(projectReadCancelled)
}

// readingStatus is the status while the full IDs are being read: a state, derived on every
// frame, never a timed message (Rule 128).
func (m Model) readingStatus() (sharedcomponents.Status, bool) {
	if m.reading == nil {
		return sharedcomponents.Status{}, false
	}
	text := statusSelectionReading
	if !m.reading.selection {
		text = fmt.Sprintf("Reading the containers of '%s'…", shownProject(m.reading.project))
	}
	return sharedcomponents.Status{Text: text, Activity: true}, true
}

// escShortcut is the one `esc` entry of the header (Rule 130): it cancels an action on several
// containers while one is read or runs, and otherwise clears the selection when there is one.
func (m Model) escShortcut() (shortcut.Shortcut, bool) {
	switch {
	case m.batch != nil || m.reading != nil:
		return shortcut.Shortcut{Key: "esc", Description: "Cancel the action on several containers"}, true
	case m.containerTable.MarkCount() > 0:
		return shortcut.Shortcut{Key: "esc", Description: "Clear selection"}, true
	}
	return shortcut.Shortcut{}, false
}
