package containers

import (
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// OC-54 (DEVDESK-869): `D` on a container of a Compose project offers the same scope as `K`
// (OC-53), then one confirmation, Delete, that stops the running members and removes every member
// through the batch of OC-52 (docker.BatchDelete: `stop <full id>` then `rm <full id>`, never
// forced). Containers only: a volume is never named, so none is deleted. The members are the ones
// frozen when the scope opened, as for `K`.

// Sentences of a project deletion (Rule 129: English US).
const (
	projectDeleteTitle   = "Delete Compose Project"
	projectDeleteAction  = "Delete"
	projectDeleteNote    = "Each running container is stopped just before it is deleted, one after the other."
	projectDeleteVolumes = "Volumes are not deleted."
)

// allContainers is `all 3 containers`, and `1 container` once nodes were left out and one is left.
func allContainers(n int) string {
	if n == 1 {
		return containerCount(n)
	}
	return "all " + containerCount(n)
}

// projectDeleteNames lists the first members in list order, then how many more there are. Unlike
// the verbs of `K`, one action changes every member, so the order is the list's.
func (p *frozenProject) projectDeleteNames() string {
	shown := min(len(p.members), verbNamesShown)
	return nameParagraph(namesOfContainers(p.members[:shown]), len(p.members)-shown)
}

// openProjectDeleteConfirmation opens the confirmation after `All N`: it names the project, the
// count and the members, and says what happens to the running ones and to the volumes. More than
// the cap of a batch is refused here, before anything is asked of the engine.
func (m Model) openProjectDeleteConfirmation(scope *frozenProject) (tea.Model, tea.Cmd) {
	// A node is deleted with its cluster, never with a project that happens to hold it: the lot is
	// built without the nodes, and their count is said.
	nodes := len(scope.members)
	scope.members = slices.DeleteFunc(slices.Clone(scope.members), m.isNode)
	nodes -= len(scope.members)
	if len(scope.members) == 0 {
		return m, m.footer.Warn(msgNodesOnly)
	}
	if len(scope.members) > maxBatchTargets {
		return m, m.footer.Warn(batchTooManyMessage)
	}
	scope.confirming = true
	m.projectScope = scope
	text := fmt.Sprintf("Delete %s of '%s'?\n\n%s\n\n%s",
		allContainers(len(scope.members)), shownProject(scope.project), scope.projectDeleteNames(),
		ansi.Wrap(projectDeleteNote+" "+projectDeleteVolumes, modalTextWidth, " "))
	if nodes > 0 {
		text = paragraph(text, selectionSkippedLine(nodes, []string{skipClusterNode}))
	}
	m.choiceModal = sharedcomponents.NewChoiceModal(projectDeleteTitle, m.withUnreadNote(text), projectDeleteAction)
	return m, nil
}

// runProjectDelete starts the deletion the confirmation returned: one Cmd reads the full IDs and
// its answer carries the request of OC-52. Update asks the engine nothing.
func (m Model) runProjectDelete(scope *frozenProject, label string) (tea.Model, tea.Cmd) {
	if label != projectDeleteAction {
		return m, nil
	}
	return m.startProjectRead(scope, docker.BatchDelete)
}
