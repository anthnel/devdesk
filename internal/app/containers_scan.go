package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
)

// handleContainerImageScanRequested hands the Containers view's `S` to the OCI view, which owns
// the scan of an image (OC-46, DEVDESK-857): one implementation, one guard, one run in `:jobs`.
//
// The OCI view is built if it does not exist, like an agent's request (invoke.go), and
// the message is handed to it with the user staying where they are: unlike J, nothing here
// goes anywhere, the scan runs in the background. The view built now has the router's detection
// of the scanners (createView), so the guard it applies is the real one, and the run it answers
// with (jobs.StartMsg) reaches the registry like any other.
func (a *App) handleContainerImageScanRequested(msg ociresources.ContainerImageScanRequestedMsg) (tea.Model, tea.Cmd) {
	a.createView(command.ViewOCIResources)
	return a.routeToView(command.ViewOCIResources, msg)
}

// routeImageScanFinished delivers the end of an image scan to the OCI view, which wrote it
// (routeWork: the registry hears about it too), and to the Containers view when the router holds
// one, wherever the user is: its C, H and Scanned columns read that entry (OC-46). The Containers
// view is not built for it, and a view that has nothing to do with images does not hear it.
func (a *App) routeImageScanFinished(msg ociresources.ImageScanFinishedMsg) (tea.Model, tea.Cmd) {
	_, workCmd := a.routeWork(command.ViewOCIResources, msg)
	_, containersCmd := a.routeToView(command.ViewContainers, msg)
	return a, tea.Batch(workCmd, containersCmd)
}
