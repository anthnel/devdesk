package app

import (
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

// OC-34 (DEVDESK-832): a view the user left is kept alive, and Containers and OCI set
// footer messages there (the line a success ends with, the bilan of a P). Their expiry
// (components.ClearFooterMsg) reaches them wherever the user is: it used to land in the
// view on screen, which ignores an ID that is not its own, so the line was still there on
// the way back and nothing would ever clear it.

// answeredOffScreen hands msg to the router, returns the one footer expiry the answer armed.
// The engine is not asked: PATH is empty, so the refresh the view asks for fails at once.
func answeredOffScreen(t *testing.T, a *App, msg tea.Msg) components.ClearFooterMsg {
	t.Helper()
	testutil.FastTimers(t, &components.FooterMsgDuration)
	_, cmd := a.update(msg)
	var clears []components.ClearFooterMsg
	for _, m := range testutil.Msgs(cmd) {
		if c, ok := m.(components.ClearFooterMsg); ok {
			clears = append(clears, c)
		}
	}
	if len(clears) != 1 {
		t.Fatalf("the answer armed %d footer expiries (%v), want exactly one", len(clears), clears)
	}
	return clears[0]
}

// wantLineLeaves checks the line is there, survives an expiry that is not its own, and is
// gone once its own arrives, the user being elsewhere all along.
func wantLineLeaves(t *testing.T, a *App, footer func() string, line string, expiry components.ClearFooterMsg) {
	t.Helper()
	if !footerSays(footer(), line) {
		t.Fatalf("setup: footer = %q, want %q there", footer(), line)
	}
	a.Update(components.ClearFooterMsg{ID: expiry.ID + 1000})
	if !footerSays(footer(), line) {
		t.Errorf("footer = %q after an expiry that is not its own, want %q kept", footer(), line)
	}
	a.Update(expiry)
	if got := footer(); strings.Contains(got, line) {
		t.Errorf("footer = %q after its own expiry, want %q gone on the way back", got, line)
	}
	if a.currentView != command.ViewDashboard {
		t.Errorf("current view = %s: delivering the expiry changed which view is on screen", a.currentView)
	}
}

func TestTheSuccessLineLeavesWithItsOwnTimerOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	id := strings.Repeat("ab", 32)
	seedKStop(t, a, id)

	expiry := answeredOffScreen(t, a, containers.ContainerActionMsg{Action: "stop", ID: id, Name: "web"})

	wantLineLeaves(t, a, func() string { return containersFooter(a) }, "Stopped 'web'", expiry)
}

func TestTheContainerPruneBilanLeavesWithItsOwnTimerOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	t.Setenv("PATH", t.TempDir())
	a.createView(command.ViewContainers)
	id := strings.Repeat("cd", 32)
	var m tea.Model = a.views[command.ViewContainers]
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: a.width, Height: a.height},
		containers.ContainersListMsg{Containers: []docker.Container{{ID: id, Name: "old", State: "exited"}}},
		testutil.Key(keymap.Prune),
		components.ConfirmModalYesMsg{},
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewContainers, m)

	expiry := answeredOffScreen(t, a, containers.ContainerPruneMsg{Report: docker.RemovalReport{{Target: id, Status: docker.RemovalRemoved}}})

	wantLineLeaves(t, a, func() string { return containersFooter(a) }, "Removed 1 container", expiry)
}

func TestTheOCIPruneBilanLeavesWithItsOwnTimerOffScreen(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	seedOCIPruning(t, a)
	var m tea.Model = a.views[command.ViewOCIResources]
	for _, msg := range []tea.Msg{
		ociresources.ImagePruneUsersMsg{Candidates: []string{danglingID}},
		components.ConfirmModalYesMsg{},
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewOCIResources, m)

	expiry := answeredOffScreen(t, a, ociresources.PruneCompleteMsg{Report: docker.RemovalReport{{Target: danglingID, Status: docker.RemovalRemoved}}})

	wantLineLeaves(t, a, func() string { return ociFooter(a) }, "Removed 1 image", expiry)
}

// The view on screen still gets every expiry, as before, and an expiry of the footer on
// screen reaches the other view without clearing what is not its own.
func TestAnExpiryStillReachesTheViewOnScreen(t *testing.T) {
	bare := &bareView{}
	a := routerAt(t, bare, 180, 40)
	id := strings.Repeat("ef", 32)
	seedKStop(t, a, id)

	a.Update(components.ClearFooterMsg{ID: 1})

	got := 0
	for _, msg := range bare.received {
		if _, ok := msg.(components.ClearFooterMsg); ok {
			got++
		}
	}
	if got != 1 {
		t.Errorf("the screen on display received %d expiries, want 1", got)
	}
}

// An expiry that is not the ID of a line another view holds does not clear it.
func TestAnExpiryOfAnotherViewDoesNotClearTheLineOfContainers(t *testing.T) {
	a := routerAt(t, &bareView{}, 180, 40)
	id := strings.Repeat("12", 32)
	seedKStop(t, a, id)
	expiry := answeredOffScreen(t, a, containers.ContainerActionMsg{Action: "stop", ID: id, Name: "web"})

	a.Update(components.ClearFooterMsg{ID: expiry.ID - 1})

	if got := containersFooter(a); !footerSays(got, "Stopped 'web'") {
		t.Errorf("footer = %q, want the line kept by an expiry of another message", got)
	}
}
