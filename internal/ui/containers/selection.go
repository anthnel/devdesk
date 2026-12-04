package containers

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// OC-55 (DEVDESK-870): `K` and `D` act on the containers marked with Space (OC-56). A selection
// of any size, even one container, beats the Compose scope of OC-53 and the row under the cursor;
// with no mark both keep the behavior of OC-29, OC-25 and OC-53. The marked containers are frozen
// when the key is pressed, the verb modal and the confirmation list what the verb will do, the
// full IDs are read by the same single `ps` as OC-53 (resolveProjectCmd) and the lot is the
// batch of OC-52. The marks are cleared when the lot is LAUNCHED (handleProjectResolved), never
// by a cancel, a refusal or a failed read. `P` ignores the selection.

// Sentences of an action on a selection (Rule 129: English US).
const (
	selectionTitle         = "Selection"
	msgSelectionNothing    = "No action applies to the selected containers"
	msgSelectionUnresolved = "The selected containers cannot be read right now — nothing was done"
	statusSelectionReading = "Reading the selected containers…"
	selectionResolveFail   = "Could not identify the selected containers — nothing was done, check logs"
	selReadingNotice       = "Already reading the containers for an action — esc cancels it"
	selectionDeleteNote    = "Each running container is stopped just before it is deleted, one after the other. Volumes are not deleted."
)

// The reasons after `N skipped (...)`, in the order they are listed: what the state of the
// container says first, `busy` last.
const (
	skipNotRunning          = "not running"
	skipNotStopped          = "not stopped"
	skipNotPaused           = "not paused"
	skipNotRunningOrStopped = "not running or stopped"
	skipBusy                = "busy"
)

// skipReasons is why a verb does not apply to a container whose state it does not accept.
var skipReasons = map[lifecycleAction]string{
	actionStop:    skipNotRunning,
	actionPause:   skipNotRunning,
	actionStart:   skipNotStopped,
	actionResume:  skipNotPaused,
	actionRestart: skipNotRunningOrStopped,
}

// selectionDeleteLabel is the one action button of the confirmation of `D`.
const selectionDeleteLabel = "Delete"

// frozenSelection is what `K` or `D` froze when it opened its first modal: the marked containers
// as the list held them, in list order, whatever the list says by the time the user answers. Only
// Update writes it (Rule 110).
type frozenSelection struct {
	members []docker.Container
	// hidden is how many of the members a filter or a search hid when the modal opened.
	hidden int
	// offered are the verbs of the picker, in button order (never Kill).
	offered []lifecycleAction
	// confirm is true once the verb is chosen: the open modal is the confirmation.
	confirm bool
	// verb and targets are what the confirmation lists and the lot applies: the members the verb
	// applies to, minus the ones an action already runs on.
	verb    docker.BatchVerb
	targets []docker.Container
}

// containerCount is `1 container`, `3 containers`.
func containerCount(n int) string {
	if n == 1 {
		return "1 container"
	}
	return fmt.Sprintf("%d containers", n)
}

// selectionHiddenLine is what the confirmations and the footer say about the marked rows a filter
// or a search hides.
func selectionHiddenLine(n int) string {
	if n == 1 {
		return "1 selected row hidden by the filter"
	}
	return fmt.Sprintf("%d selected rows hidden by the filter", n)
}

// selectionSkippedLine is `N skipped (reason, reason)`; the names of the skipped are not listed.
func selectionSkippedLine(n int, reasons []string) string {
	return fmt.Sprintf("%d skipped (%s)", n, strings.Join(reasons, ", "))
}

// hiddenMarked counts the marked containers the table does not show.
func (m Model) hiddenMarked() int {
	if m.containerTable.MarkCount() == 0 {
		return 0
	}
	shown := make(map[string]struct{}, len(m.containerTable.Visible()))
	for _, c := range m.containerTable.Visible() {
		shown[c.ID] = struct{}{}
	}
	hidden := 0
	for _, c := range m.containerTable.Marked() {
		if _, ok := shown[c.ID]; !ok {
			hidden++
		}
	}
	return hidden
}

// hiddenSelectionLine is the derived footer text while a marked row is hidden: a state, not a
// message (Rule 128). Empty otherwise.
func (m Model) hiddenSelectionLine() string {
	if n := m.hiddenMarked(); n > 0 {
		return selectionHiddenLine(n)
	}
	return ""
}

// selectionResolved is the availability both keys share: every mark must match a container of the
// list in memory. When the engine is away the list is empty and the marks wait; acting on the part
// that resolves would act on less than the user selected.
func (m Model) selectionResolved() shortcut.Availability {
	if m.containerTable.MarkCount() != len(m.containerTable.Marked()) {
		return shortcut.Unavailable(msgSelectionUnresolved)
	}
	return shortcut.Availability{}
}

// selectionLifecycle is `K`'s availability while containers are marked, read by the header and by
// the handler (Rule 130): the selection must be readable and at least one verb must apply to one
// of its containers.
func (m Model) selectionLifecycle() shortcut.Availability {
	if a := m.selectionResolved(); !a.Enabled() {
		return a
	}
	if len(selectionVerbs(m.containerTable.Marked(), engine.Current().Name)) == 0 {
		return shortcut.Unavailable(msgSelectionNothing)
	}
	return shortcut.Availability{}
}

// deletion is `D`'s availability: the selection when there is one, the row otherwise. A selection
// made only of nodes and a node row are refused (OC-86): a node is deleted with its cluster.
func (m Model) deletion() shortcut.Availability {
	if m.containerTable.MarkCount() > 0 {
		if a := m.selectionResolved(); !a.Enabled() {
			return a
		}
		if m.allNodes(m.containerTable.Marked()) {
			return shortcut.Unavailable(msgNodesOnly)
		}
		return shortcut.Availability{}
	}
	if a := m.needsRow(); !a.Enabled() {
		return a
	}
	return m.nodeRefusal(*m.getSelectedContainer())
}

// selectionVerbs are the verbs that apply to at least one of the containers, in button order. Kill
// is never one of them: the story does not specify a lot of SIGKILLs.
func selectionVerbs(members []docker.Container, engineName string) []lifecycleAction {
	var out []lifecycleAction
	for _, c := range members {
		actions, _ := lifecycleActions(c.State, engineName)
		for _, a := range actions {
			if a != actionKill && !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
	}
	slices.Sort(out)
	return out
}

// refuseWhileReading is what `K` and `D` say instead of opening a modal while the full IDs of an
// action on several containers are read, whatever the scope of that read and whatever the row or
// the marks are by now (`Space` stays active during the read). A pointer receiver: the Warn sets
// the footer of the model.
func (m *Model) refuseWhileReading() (tea.Cmd, bool) {
	if m.reading == nil {
		return nil, false
	}
	if m.reading.selection {
		return m.footer.Warn(selReadingNotice), true
	}
	return m.footer.Warn(projectReadingNotice), true
}

// refuseSelectionAction is refuseWhileReading, and the same for a lot that runs.
func (m *Model) refuseSelectionAction() (tea.Cmd, bool) {
	if m.batch != nil {
		return m.footer.Warn(batchBusyMessage), true
	}
	return m.refuseWhileReading()
}

// freezeSelection takes the marked containers as the list holds them now.
func (m Model) freezeSelection() *frozenSelection {
	return &frozenSelection{members: slices.Clone(m.containerTable.Marked()), hidden: m.hiddenMarked()}
}

// openSelectionVerbs answers `K` on a selection: a modal with the verbs that apply to at least one
// marked container. The availability was checked by the caller.
func (m Model) openSelectionVerbs() (tea.Model, tea.Cmd) {
	if cmd, refused := m.refuseSelectionAction(); refused {
		return m, cmd
	}
	sel := m.freezeSelection()
	sel.offered = selectionVerbs(sel.members, engine.Current().Name)
	labels := make([]string, 0, len(sel.offered))
	for _, a := range sel.offered {
		labels = append(labels, a.label())
	}
	message := fmt.Sprintf("What should happen to the %s selected? A verb acts on the containers it applies to; the confirmation counts the others.", containerCount(len(sel.members)))
	m.selection = sel
	m.choiceModal = sharedcomponents.NewChoiceModal(selectionTitle, message, labels...)
	return m, nil
}

// openSelectionDelete answers `D` on a selection: one confirmation that names the containers.
func (m Model) openSelectionDelete() (tea.Model, tea.Cmd) {
	if cmd, refused := m.refuseSelectionAction(); refused {
		return m, cmd
	}
	sel := m.freezeSelection()
	sel.verb = docker.BatchDelete
	return m.openSelectionConfirm(sel, selectionDeleteLabel, nil)
}

// selectionTargets splits the frozen members into the ones the verb applies to and the reasons
// the others are skipped. For a delete (action nil) every container applies but the nodes of a
// cluster (counted first, a busy node once, as a node) and the busy ones.
func (m Model) selectionTargets(sel *frozenSelection, action *lifecycleAction) (targets []docker.Container, skipped int, reasons []string) {
	stateReason, busy, nodes := "", 0, 0
	for _, c := range sel.members {
		if action != nil {
			if allowed, _ := lifecycleActions(c.State, engine.Current().Name); !slices.Contains(allowed, *action) {
				skipped++
				stateReason = skipReasons[*action]
				continue
			}
		}
		if action == nil && m.isNode(c) {
			skipped++
			nodes++
			continue
		}
		if m.containerTable.IsBusy(c.ID) {
			skipped++
			busy++
			continue
		}
		targets = append(targets, c)
	}
	if stateReason != "" {
		reasons = append(reasons, stateReason)
	}
	if nodes > 0 {
		reasons = append(reasons, skipClusterNode)
	}
	if busy > 0 {
		reasons = append(reasons, skipBusy)
	}
	return targets, skipped, reasons
}

// openSelectionConfirm opens the confirmation of the verb called label (the delete when action is
// nil): the containers it will act on, their number, how many are skipped and why, and how many
// marked rows a filter hides. More than the cap of a batch is refused here, before anything is
// asked of the engine.
func (m Model) openSelectionConfirm(sel *frozenSelection, label string, action *lifecycleAction) (tea.Model, tea.Cmd) {
	targets, skipped, reasons := m.selectionTargets(sel, action)
	switch {
	case len(targets) == 0 && skipped > 0:
		return m, m.footer.Warn(msgSelectionNothing)
	case len(targets) > maxBatchTargets:
		return m, m.footer.Warn(batchTooManyMessage)
	}
	sel.confirm, sel.targets = true, targets
	if action != nil {
		sel.verb = docker.BatchVerb(action.verb())
	}

	shown := min(len(targets), verbNamesShown)
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s?\n\n%s\n", label, containerCount(len(targets)), nameParagraph(namesOfContainers(targets[:shown]), len(targets)-shown))
	if action == nil {
		b.WriteString("\n" + selectionDeleteNote + "\n")
	} else if note := m.nodesNote(targets); note != "" {
		b.WriteString("\n" + note + "\n")
	}
	if skipped > 0 {
		b.WriteString("\n" + selectionSkippedLine(skipped, reasons) + "\n")
	}
	if sel.hidden > 0 {
		b.WriteString("\n" + selectionHiddenLine(sel.hidden) + "\n")
	}
	if note := m.unreadNote(); note != "" {
		b.WriteString("\n" + note + "\n")
	}
	m.selection = sel
	m.choiceModal = sharedcomponents.NewChoiceModal(selectionTitle, strings.TrimRight(b.String(), "\n"), label)
	return m, nil
}

// handleSelectionChoice answers a pick of the verb modal of a selection, then of its confirmation.
func (m Model) handleSelectionChoice(msg sharedcomponents.ChoiceModalPickedMsg) (tea.Model, tea.Cmd) {
	sel := m.selection
	m.selection = nil
	if sel.confirm {
		return m.runSelection(sel)
	}
	i := slices.IndexFunc(sel.offered, func(a lifecycleAction) bool { return a.label() == msg.Label })
	if i < 0 {
		log.Printf("ERROR [containers] K: %q is not a selection action", msg.Label)
		return m, nil
	}
	return m.openSelectionConfirm(sel, msg.Label, &sel.offered[i])
}

// runSelection starts the lot the confirmation described: one Cmd reads the full IDs of the
// targets (OC-53), and its answer carries the request of OC-52. Update asks the engine nothing.
func (m Model) runSelection(sel *frozenSelection) (tea.Model, tea.Cmd) {
	if cmd, refused := m.refuseSelectionAction(); refused {
		return m, cmd
	}
	ctx, cancel := context.WithTimeout(context.Background(), projectResolveDeadline)
	marked := make([]string, 0, len(sel.members))
	for _, c := range sel.members {
		marked = append(marked, c.ID)
	}
	m.reading = &projectReading{seq: projectSeq.Add(1), selection: true, marked: marked, cancel: cancel}
	return m, resolveProjectCmd(ctx, m.reading.seq, sel.verb, sel.targets)
}

// launchedSelection clears the marks of the frozen selection once its lot is under way: it is the
// only moment they are spent, and a mark set since stays. A request the batch refused (another
// lot runs) leaves them all.
func launchedSelection(before bool, next tea.Model, marked []string) tea.Model {
	m, ok := next.(Model)
	if !ok || before || m.batch == nil {
		return next
	}
	m.containerTable.UnmarkKeys(marked)
	return m
}
