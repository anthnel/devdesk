package app

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/containers"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-27 (DEVDESK-825), the words of `P` through the router. The view's own tests read the
// text (internal/ui/containers/prune_bilan_test.go, internal/ui/oci_resources/prune_bilan_test.go,
// prune_size_test.go); what the router adds is where the answer goes: the answer to a
// preview heard on screen says `Nothing to prune`, one heard off screen says nothing (it
// opens nothing), and the size the confirmation froze is still the bilan's when the answer
// of the removal arrives while the user is elsewhere.
//
// The footers are read through footerSays (prune_routing_test.go): one rendered line, equal
// to the text once the centring is trimmed. No engine is reached (PATH is emptied).

// seedOCIPruningWithSize is seedOCIPruning for an image whose size the list read.
func seedOCIPruningWithSize(t *testing.T, a *App, size int64) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	a.createView(command.ViewOCIResources)
	var m tea.Model = a.views[command.ViewOCIResources]
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: a.width, Height: a.height},
		ociresources.ImagesListMsg{Images: []docker.Image{{ID: danglingID, Repository: "<none>", Tag: "<none>", Size: size}}},
		testutil.Key(keymap.Prune),
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewOCIResources, m)
	if !strings.Contains(ociFooter(a), "Pruning images") {
		t.Fatalf("setup: P did not mark the prune pending; footer = %q", ociFooter(a))
	}
}

// The engine says a container was created from the only candidate: on screen the footer
// says `Nothing to prune` and no confirmation opens.
func TestAPreviewWithNothingToRemoveSaysNothingToPruneOnScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	seedOCIPruning(t, a)
	a.currentView = command.ViewOCIResources

	a.Update(ociresources.ImagePruneUsersMsg{Candidates: []string{danglingID}, Users: map[string][]string{danglingID: {"web"}}})

	if ociHoldsAConfirmation(a) {
		t.Error("a confirmation opened with nothing to remove")
	}
	if got := ociFooter(a); strings.Contains(got, "Pruning") || !footerSays(got, "Nothing to prune") {
		t.Errorf("footer = %q, want the wait ended and `Nothing to prune`", got)
	}
}

// The same answer heard while the user is in another view ends the wait and says nothing:
// the footer of the OCI view does not announce a result nobody asked to read.
func TestAPreviewWithNothingToRemoveSaysNothingOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	seedOCIPruning(t, a)

	a.Update(ociresources.ImagePruneUsersMsg{Candidates: []string{danglingID}, Users: map[string][]string{danglingID: {"web"}}})

	got := ociFooter(a)
	if strings.Contains(got, "Pruning") || footerSays(got, "Nothing to prune") {
		t.Errorf("footer = %q, want the wait ended and nothing said off screen", got)
	}
	if ociHoldsAConfirmation(a) {
		t.Error("a confirmation opened for a user who is in another view")
	}
}

// The user opens the confirmation, confirms, and leaves while the engine removes: the sizes
// the confirmation froze are what the bilan says when the outcome arrives off screen.
func TestTheSizeFrozenByThePreviewSurvivesAnOffScreenOutcome(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	seedOCIPruningWithSize(t, a, 100_000_000)
	var m tea.Model = a.views[command.ViewOCIResources]
	for _, msg := range []tea.Msg{
		ociresources.ImagePruneUsersMsg{Candidates: []string{danglingID}},
		components.ConfirmModalYesMsg{},
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewOCIResources, m)

	a.Update(ociresources.PruneCompleteMsg{Report: docker.RemovalReport{{Target: danglingID, Status: docker.RemovalRemoved}}})

	if got := ociFooter(a); strings.Contains(got, "Pruning") || !footerSays(got, "Removed 1 image (up to 100.0 MB)") {
		t.Errorf("footer = %q, want the wait ended and `Removed 1 image (up to 100.0 MB)`", got)
	}
}

// The same removal when the size of the image was never read: no size, said in the same
// sentence without it.
func TestAnOffScreenOutcomeOfAnImageWithoutSizeSaysNoSize(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	seedOCIPruningWithSize(t, a, 0)
	var m tea.Model = a.views[command.ViewOCIResources]
	for _, msg := range []tea.Msg{
		ociresources.ImagePruneUsersMsg{Candidates: []string{danglingID}},
		components.ConfirmModalYesMsg{},
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewOCIResources, m)

	a.Update(ociresources.PruneCompleteMsg{Report: docker.RemovalReport{{Target: danglingID, Status: docker.RemovalRemoved}}})

	if got := ociFooter(a); !footerSays(got, "Removed 1 image") {
		t.Errorf("footer = %q, want `Removed 1 image` with no size", got)
	}
}

// A partial outcome of the containers prune reaches the view off screen in the grammar of
// the criterion 5, and ends the wait.
func TestAPartialContainerPruneOutcomeReachesTheContainersViewOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	t.Setenv("PATH", t.TempDir())
	a.createView(command.ViewContainers)
	ids := []string{strings.Repeat("a1", 32), strings.Repeat("b2", 32), strings.Repeat("c3", 32)}
	var list []docker.Container
	for i, id := range ids {
		list = append(list, docker.Container{ID: id, Name: "old" + string(rune('a'+i)), State: "exited"})
	}
	var m tea.Model = a.views[command.ViewContainers]
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: a.width, Height: a.height},
		containers.ContainersListMsg{Containers: list},
		testutil.Key(keymap.Prune),
		components.ConfirmModalYesMsg{},
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewContainers, m)

	a.Update(containers.ContainerPruneMsg{Report: docker.RemovalReport{
		{Target: ids[0], Status: docker.RemovalRemoved},
		{Target: ids[1], Status: docker.RemovalRemoved},
		{Target: ids[2], Status: docker.RemovalRefused, Reason: docker.ReasonRunning, Err: errors.New("refused")},
	}})

	got := containersFooter(a)
	if strings.Contains(got, "Pruning") || !footerSays(got, "Removed 2 of 3 containers — 1 could not be removed (running)") {
		t.Errorf("footer = %q, want the wait ended and `Removed 2 of 3 containers — 1 could not be removed (running)`", got)
	}
}

// The volumes prune outcome follows the same route.
func TestAVolumePruneOutcomeReachesTheOCIViewOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	t.Setenv("PATH", t.TempDir())
	a.createView(command.ViewOCIResources)
	var m tea.Model = a.views[command.ViewOCIResources]
	vols := []docker.Volume{{Name: "scratch", Driver: "local"}, {Name: "spare", Driver: "local"}}
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: a.width, Height: a.height},
		ociresources.VolumesListMsg{Volumes: vols},
		testutil.Key("tab"), testutil.Key("tab"),
		testutil.Key(keymap.Prune),
		ociresources.VolumePruneUsersMsg{Volumes: vols},
		components.ConfirmModalYesMsg{},
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewOCIResources, m)
	if !strings.Contains(ociFooter(a), "Pruning volumes") {
		t.Fatalf("setup: the removal is not pending; footer = %q", ociFooter(a))
	}

	a.Update(ociresources.VolumePruneCompleteMsg{Report: docker.RemovalReport{
		{Target: "scratch", Status: docker.RemovalRemoved},
		{Target: "spare", Status: docker.RemovalRemoved},
	}})

	if got := ociFooter(a); strings.Contains(got, "Pruning") || !footerSays(got, "Removed 2 volumes") {
		t.Errorf("footer = %q, want the wait ended and `Removed 2 volumes`", got)
	}
}
