package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/containers"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-25 (DEVDESK-823), the outcome of `Stop and delete` reaches the containers view
// wherever the user is, like the outcome of a `P` (prune_routing_test.go): the stop can
// take the engine's whole grace delay (10 s by default) and the user may have left the
// view since. Without the route the message lands on the view on screen, the row stays
// marked busy for the life of the view, and the bilan is lost.

const stopDeleteChoice = "Stop and delete" // the label the choice modal offers

// seedStopAndDelete opens the containers view with one running container and starts
// `Stop and delete` on it. The Cmd it returns (the blocking stop and rm) is never run:
// PATH is emptied as a second guard against reaching an engine.
func seedStopAndDelete(t *testing.T, a *App, id string) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	a.createView(command.ViewContainers)
	var m tea.Model = a.views[command.ViewContainers]
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: a.width, Height: a.height},
		containers.ContainersListMsg{Containers: []docker.Container{{ID: id, Name: "web", State: "running"}}},
		testutil.Key(keymap.Delete),
		components.ChoiceModalPickedMsg{Index: 0, Label: stopDeleteChoice},
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewContainers, m)
	if !strings.Contains(containersFooter(a), "Stopping and deleting") {
		t.Fatalf("setup: Stop and delete did not mark the row busy; footer = %q", containersFooter(a))
	}
}

func containersFooter(a *App) string {
	return ansi.Strip(a.views[command.ViewContainers].(interface{ RenderFooter(int) string }).RenderFooter(180))
}

// The user left the containers view while the engine worked: the view still hears the
// answer, the busy marker is lifted and the bilan is there when the user comes back.
func TestStopAndDeleteOutcomeReachesTheContainersViewOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	id := strings.Repeat("ab", 32)
	seedStopAndDelete(t, a, id)

	a.Update(containers.ContainerStopRemoveMsg{ID: id, Name: "web", Report: docker.RemovalReport{{Target: id, Status: docker.RemovalRemoved}}})

	if got := containersFooter(a); strings.Contains(got, "Stopping and deleting") || !footerSays(got, "Deleted 'web'") {
		t.Errorf("footer = %q, want the wait ended and `Deleted 'web'` there (OC-34, DEVDESK-832)", got)
	}
	if a.currentView != command.ViewDashboard {
		t.Errorf("current view = %s: delivering the answer changed which view is on screen", a.currentView)
	}
}

// A refusal arrives the same way, with its own level: a container that started again is
// a Warning in the fixed words.
func TestAStopAndDeleteRefusalReachesTheContainersViewOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	id := strings.Repeat("cd", 32)
	seedStopAndDelete(t, a, id)

	a.Update(containers.ContainerStopRemoveMsg{ID: id, Name: "web", Report: docker.RemovalReport{
		{Target: id, Status: docker.RemovalRefused, Reason: docker.ReasonRunning},
	}})

	if got := containersFooter(a); strings.Contains(got, "Stopping and deleting") || !footerSays(got, "1 container could not be removed (running)") {
		t.Errorf("footer = %q, want the wait ended and the refusal said", got)
	}
}

// On screen it still works: the message goes through the active view.
func TestStopAndDeleteOutcomeOnScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	id := strings.Repeat("ef", 32)
	seedStopAndDelete(t, a, id)
	a.currentView = command.ViewContainers

	a.Update(containers.ContainerStopRemoveMsg{ID: id, Name: "web", Report: docker.RemovalReport{{Target: id, Status: docker.RemovalGone}}})

	if got := containersFooter(a); strings.Contains(got, "Stopping and deleting") || !footerSays(got, "1 container already gone") {
		t.Errorf("footer = %q, want the wait ended and `1 container already gone`", got)
	}
}
