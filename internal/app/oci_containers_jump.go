package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
)

// handleContainersOfImage switches to the Containers view and hands it the request, which
// it holds until its first listing if it was built just now (OC-39, DEVDESK-850).
//
// Same route as handleOCIFocusImage the other way: switching first is what lets a view that
// refuses to be left keep the user, the request being dropped rather than served to a view
// nobody is looking at, and the Containers view is then not built either. The request never
// reaches the screen the user is leaving.
func (a *App) handleContainersOfImage(msg ociresources.ContainersOfImageRequestMsg) (tea.Model, tea.Cmd) {
	return a.openContainersWith(msg)
}

// handleContainersOfVolume is the same for the containers that mount a volume (OC-43,
// DEVDESK-854): same route, same refusal, another request.
func (a *App) handleContainersOfVolume(msg ociresources.ContainersOfVolumeRequestMsg) (tea.Model, tea.Cmd) {
	return a.openContainersWith(msg)
}

// openContainersWith is the route both requests share: switch first, then hand over.
func (a *App) openContainersWith(request tea.Msg) (tea.Model, tea.Cmd) {
	switchCmd := a.switchView(command.ViewContainers)
	if a.currentView != command.ViewContainers {
		return a, switchCmd
	}
	_, filterCmd := a.routeToView(command.ViewContainers, request)
	return a, tea.Batch(switchCmd, filterCmd)
}
