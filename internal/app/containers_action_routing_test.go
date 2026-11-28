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
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-29 (DEVDESK-827): the answer of an action `K` started (stop, restart, pause, start, resume)
// reaches the containers view wherever the user is. A `stop` takes the engine's whole grace delay
// (10 s by default) and the user may have left the view since; without the route the answer lands
// on the view on screen, the row stays marked busy for the life of the view, and `K` says
// `Already busy` on it ever after. The answers of `P` and of `Stop and delete` already take this
// route (prune_routing_test.go, delete_routing_test.go).
//
// What the code does today (and what these tests fail on): ContainerActionMsg is not in the
// router's list, so it goes to the active view.

// seedKStop opens the containers view with one running container and starts `Stop` from `K`. The
// Cmd it returns (the blocking stop) is never run: PATH is emptied as a second guard against
// reaching an engine.
func seedKStop(t *testing.T, a *App, id string) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	a.createView(command.ViewContainers)
	var m tea.Model = a.views[command.ViewContainers]
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: a.width, Height: a.height},
		containers.ContainersListMsg{Containers: []docker.Container{{ID: id, Name: "web", State: "running"}}},
		testutil.Key(keymap.Kill),
		components.ChoiceModalPickedMsg{Index: 0, Label: "Stop"},
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewContainers, m)
	if !strings.Contains(containersFooter(a), "Stopping web") {
		t.Fatalf("setup: Stop from K did not mark the row busy; footer = %q", containersFooter(a))
	}
}

// The user left the containers view while the engine worked: the view still hears the answer,
// its row is released, and the screen the user is on does not receive a message that is not its.
func TestAContainerActionEndsItsBusyStateOffScreen(t *testing.T) {
	bare := &bareView{}
	a := routerAt(t, bare, 180, 40)
	id := strings.Repeat("ab", 32)
	seedKStop(t, a, id)

	a.Update(containers.ContainerActionMsg{Action: "stop", ID: id, Name: "web"})

	if got := containersFooter(a); strings.Contains(got, "Stopping web") {
		t.Errorf("footer = %q, want the wait ended: the answer never reached the containers view", got)
	}
	if a.views[command.ViewContainers].(interface{ WantsBlink() bool }).WantsBlink() {
		t.Error("the containers view still asks for the blink of a row that is no longer busy")
	}
	for _, msg := range bare.received {
		if _, ok := msg.(containers.ContainerActionMsg); ok {
			t.Errorf("the screen on display received %T, an answer that is not its own", msg)
		}
	}
	if a.currentView != command.ViewDashboard {
		t.Errorf("current view = %s: delivering the answer changed which view is on screen", a.currentView)
	}
}

// A failure arrives the same way and is said where the view is read again: Error, the fixed
// words, and the row released.
func TestAFailedContainerActionReachesTheContainersViewOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	id := strings.Repeat("cd", 32)
	seedKStop(t, a, id)

	a.Update(containers.ContainerActionMsg{Action: "stop", ID: id, Name: "web", Err: errors.New("engine said no")})

	got := containersFooter(a)
	if strings.Contains(got, "Stopping web") || !footerSays(got, "Action failed — check logs") {
		t.Errorf("footer = %q, want the wait ended and `Action failed — check logs` said", got)
	}
	if strings.Contains(got, "engine said no") {
		t.Errorf("footer = %q shows the engine's words", got)
	}
}

// On screen it still works: the message goes through the active view.
func TestAContainerActionOnScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	id := strings.Repeat("ef", 32)
	seedKStop(t, a, id)
	a.currentView = command.ViewContainers

	a.Update(containers.ContainerActionMsg{Action: "stop", ID: id, Name: "web"})

	if got := containersFooter(a); strings.Contains(got, "Stopping web") {
		t.Errorf("footer = %q, want the wait ended", got)
	}
}
