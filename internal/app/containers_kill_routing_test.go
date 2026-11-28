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

// OC-30 (DEVDESK-828): the answer of a `Kill (SIGKILL)` reaches the containers view wherever
// the user is, like the other actions `K` starts (containers_action_routing_test.go). `kill`
// returns fast, but the user may leave the view between the Yes and the answer; without the
// route the row stays marked busy for the life of the view and `K` says `Already busy` on it.
//
// What the code does today (and what these tests fail on): `K` does not offer `Kill (SIGKILL)`,
// so the setup cannot reach the busy state.

// seedKKill opens the containers view with one running container and walks `K`, `Kill (SIGKILL)`
// and a Yes (a move to Yes, then the answer message). The Cmd the Yes returns (the blocking
// kill) is never run: PATH is emptied as a second guard against reaching an engine.
func seedKKill(t *testing.T, a *App, id string) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	a.createView(command.ViewContainers)
	var m tea.Model = a.views[command.ViewContainers]
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: a.width, Height: a.height},
		containers.ContainersListMsg{Containers: []docker.Container{{ID: id, Name: "web", State: "running"}}},
		testutil.Key(keymap.Kill),
		components.ChoiceModalPickedMsg{Index: 3, Label: "Kill (SIGKILL)"},
		testutil.Key("left"),
		components.ConfirmModalYesMsg{},
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewContainers, m)
	if !strings.Contains(containersFooter(a), "Killing web") {
		t.Fatalf("setup: Kill (SIGKILL) from K did not mark the row busy; footer = %q", containersFooter(a))
	}
}

// The user left the containers view while the engine worked: the view still hears the answer, its
// row is released, and the screen the user is on does not receive a message that is not its.
func TestAKillEndsItsBusyStateOffScreen(t *testing.T) {
	bare := &bareView{}
	a := routerAt(t, bare, 180, 40)
	id := strings.Repeat("ab", 32)
	seedKKill(t, a, id)

	a.Update(containers.ContainerActionMsg{Action: "kill", ID: id, Name: "web"})

	if got := containersFooter(a); strings.Contains(got, "Killing web") {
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

// A failed kill arrives the same way and is said where the view is read again: Error, the fixed
// words, none of the engine's, and the row released.
func TestAFailedKillReachesTheContainersViewOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	id := strings.Repeat("cd", 32)
	seedKKill(t, a, id)

	a.Update(containers.ContainerActionMsg{Action: "kill", ID: id, Name: "web", Err: errors.New("engine said no")})

	got := containersFooter(a)
	if strings.Contains(got, "Killing web") || !footerSays(got, "Action failed — check logs") {
		t.Errorf("footer = %q, want the wait ended and `Action failed — check logs` said", got)
	}
	if strings.Contains(got, "engine said no") {
		t.Errorf("footer = %q shows the engine's words", got)
	}
}
