package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/ui/containers"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
)

// OC-43 (DEVDESK-854), criterion 2, the router's half: `J` on a volume of the OCI view sends
// ociresources.ContainersOfVolumeRequestMsg, and the router opens the Containers view filtered
// on the containers that mount it. The route is OC-39's (oci_containers_jump_test.go): switch
// first, so a view that refuses to be left keeps the user and the request is dropped; build the
// view if it does not exist and hand it the request, held until its first listing; never leave
// the request to the screen the user is leaving.

// volumeJump: shared-data is mounted by api-ngx and old-ngx, a stopped container.
func volumeJump() ociresources.ContainersOfVolumeRequestMsg {
	return ociresources.ContainersOfVolumeRequestMsg{Volume: "shared-data", Names: []string{"api-ngx", "old-ngx"}}
}

func TestAContainersOfVolumeRequestBuildsAndFiltersTheContainersView(t *testing.T) {
	isolateHome(t)
	t.Setenv("PATH", t.TempDir())
	a := newWithSize(testConfig(), 180, 40)
	a.currentView = command.ViewOCIResources

	a.Update(volumeJump())

	if a.currentView != command.ViewContainers {
		t.Fatalf("currentView = %q, want containers", a.currentView)
	}
	if _, ok := a.views[command.ViewContainers]; !ok {
		t.Fatal("the containers view was not built")
	}
	a.Update(tea.WindowSizeMsg{Width: 180, Height: 40})
	a.Update(containers.ContainersListMsg{Containers: imageContainers()})
	wantRows(t, containersScreen(t, a), []string{"api-ngx", "old-ngx"}, []string{"web-ngx", "cache-rd", "db-pg"})
}

func TestAContainersOfVolumeRequestFiltersAnExistingViewOffScreen(t *testing.T) {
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

	a.Update(volumeJump())

	if a.currentView != command.ViewContainers {
		t.Fatalf("currentView = %q, want containers", a.currentView)
	}
	wantRows(t, containersScreen(t, a), []string{"api-ngx", "old-ngx"}, []string{"web-ngx", "cache-rd", "db-pg"})
	for _, msg := range bare.received {
		if _, ok := msg.(ociresources.ContainersOfVolumeRequestMsg); ok {
			t.Errorf("the screen the user left received %T, a request that is not its own", msg)
		}
	}
}

func TestAContainersOfVolumeRequestIsDroppedWhenTheCurrentViewRefusesToBeLeft(t *testing.T) {
	isolateHome(t)
	a, _ := newAppWithLeaver(t, false)

	a.Update(volumeJump())

	if a.currentView != command.ViewConfiguration {
		t.Errorf("currentView = %q, want to have stayed on configuration", a.currentView)
	}
	if _, built := a.views[command.ViewContainers]; built {
		t.Error("the containers view was built despite the refusal")
	}
}

// An image request after a volume one replaces it at the router level too: one scope at a time.
func TestAnImageRequestAfterAVolumeRequestReplacesIt(t *testing.T) {
	isolateHome(t)
	t.Setenv("PATH", t.TempDir())
	a := newWithSize(testConfig(), 180, 40)
	a.currentView = command.ViewOCIResources
	a.Update(volumeJump())
	a.Update(tea.WindowSizeMsg{Width: 180, Height: 40})
	a.Update(containers.ContainersListMsg{Containers: imageContainers()})
	a.currentView = command.ViewOCIResources // the user went back to the OCI view

	a.Update(nginxJump())

	wantRows(t, containersScreen(t, a), []string{"web-ngx", "api-ngx", "old-ngx"}, []string{"cache-rd", "db-pg"})
}
