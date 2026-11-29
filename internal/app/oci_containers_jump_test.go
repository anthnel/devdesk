package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/ui/containers"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
)

// OC-39 (DEVDESK-850), criterion 2, the router's half: `J` on an image of the OCI view sends
// ociresources.ContainersOfImageRequestMsg, and the router opens the Containers view filtered
// on that image's containers.
//
// The same route as containers' `J` the other way (FocusImageRequestMsg, oci_focus.go): switch
// first, so a view that refuses to be left keeps the user and the request is dropped rather
// than served to a view nobody is looking at; build the view if it does not exist; hand it the
// request; and never leave the request to the screen the user is leaving.

// imageContainers are what the engine lists: three containers of nginx (one stopped) and two
// others. The names are unique substrings of what the table renders.
func imageContainers() []docker.Container {
	return []docker.Container{
		{ID: "aaaa111122223333", Name: "web-ngx", Image: "nginx:1.27", State: "running"},
		{ID: "bbbb111122223333", Name: "api-ngx", Image: "nginx:1.27", State: "running"},
		{ID: "cccc111122223333", Name: "old-ngx", Image: "nginx:1.27", State: "exited"},
		{ID: "dddd111122223333", Name: "cache-rd", Image: "redis:7", State: "running"},
		{ID: "eeee111122223333", Name: "db-pg", Image: "postgres:16", State: "exited"},
	}
}

func nginxJump() ociresources.ContainersOfImageRequestMsg {
	return ociresources.ContainersOfImageRequestMsg{Image: "nginx:1.27", Names: []string{"api-ngx", "old-ngx", "web-ngx"}}
}

// containersScreen is what the containers view draws, escape sequences stripped.
func containersScreen(t *testing.T, a *App) string {
	t.Helper()
	view, ok := a.views[command.ViewContainers].(containers.Model)
	if !ok {
		t.Fatalf("the containers view is %T, want containers.Model", a.views[command.ViewContainers])
	}
	return ansi.Strip(view.Render())
}

// wantRows fails unless the containers screen shows every name in shown and none in hidden.
func wantRows(t *testing.T, screen string, shown, hidden []string) {
	t.Helper()
	for _, name := range shown {
		if !strings.Contains(screen, name) {
			t.Errorf("the containers view does not show %q:\n%s", name, screen)
		}
	}
	for _, name := range hidden {
		if strings.Contains(screen, name) {
			t.Errorf("the containers view shows %q, which is not a container of the image:\n%s", name, screen)
		}
	}
}

// From the OCI view, the containers view does not exist yet: the router builds it, the listing
// arrives after the request (the list the router asks for at the switch), and it is filtered.
func TestAContainersOfImageRequestBuildsAndFiltersTheContainersView(t *testing.T) {
	isolateHome(t)
	t.Setenv("PATH", t.TempDir()) // the Init of the new view reads the engine: nothing there
	a := newWithSize(testConfig(), 180, 40)
	a.currentView = command.ViewOCIResources

	a.Update(nginxJump())

	if a.currentView != command.ViewContainers {
		t.Fatalf("currentView = %q, want containers", a.currentView)
	}
	if _, ok := a.views[command.ViewContainers]; !ok {
		t.Fatal("the containers view was not built")
	}
	a.Update(tea.WindowSizeMsg{Width: 180, Height: 40})
	a.Update(containers.ContainersListMsg{Containers: imageContainers()})
	wantRows(t, containersScreen(t, a), []string{"web-ngx", "api-ngx", "old-ngx"}, []string{"cache-rd", "db-pg"})
}

// The containers view already exists, off screen, with its listing: the filter is put on it
// as the user arrives, the stopped container included although the default view hides it, and
// the screen the user leaves never receives a request that is not its own.
func TestAContainersOfImageRequestFiltersAnExistingViewOffScreen(t *testing.T) {
	bare := &bareView{}
	a := routerAt(t, bare, 180, 40)
	t.Setenv("PATH", t.TempDir())
	a.createView(command.ViewContainers)
	var m tea.Model = a.views[command.ViewContainers]
	for _, msg := range []tea.Msg{
		tea.WindowSizeMsg{Width: 180, Height: 40},
		containers.ContainersListMsg{Containers: imageContainers()},
	} {
		m, _ = m.Update(msg)
	}
	a.setView(command.ViewContainers, m)
	wantRows(t, containersScreen(t, a), []string{"web-ngx", "cache-rd"}, []string{"old-ngx"}) // setup: the default view

	a.Update(nginxJump())

	if a.currentView != command.ViewContainers {
		t.Fatalf("currentView = %q, want containers", a.currentView)
	}
	wantRows(t, containersScreen(t, a), []string{"web-ngx", "api-ngx", "old-ngx"}, []string{"cache-rd", "db-pg"})
	for _, msg := range bare.received {
		if _, ok := msg.(ociresources.ContainersOfImageRequestMsg); ok {
			t.Errorf("the screen the user left received %T, a request that is not its own", msg)
		}
	}
}

// A view that refuses to be left keeps the user, and the request is dropped: the containers
// view is neither built nor filtered behind its back.
func TestAContainersOfImageRequestIsDroppedWhenTheCurrentViewRefusesToBeLeft(t *testing.T) {
	isolateHome(t)
	a, _ := newAppWithLeaver(t, false)

	a.Update(nginxJump())

	if a.currentView != command.ViewConfiguration {
		t.Errorf("currentView = %q, want to have stayed on configuration", a.currentView)
	}
	if _, built := a.views[command.ViewContainers]; built {
		t.Error("the containers view was built despite the refusal")
	}
}
