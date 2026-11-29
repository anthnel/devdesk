package ociresources

import (
	tea "charm.land/bubbletea/v2"
)

// What J says when it leads nowhere, written once (Rule 129 — English US).
const (
	// noContainerUsesImage is the Info line of an image the usage snapshot says nobody uses.
	noContainerUsesImage = "No container uses this image"
	// usageNotAvailable is the Warn line when the snapshot was never read or its last read
	// failed: the users of the image are unknown, which is not "nobody".
	usageNotAvailable = "Container usage is not available yet"
)

// ContainersOfImageRequestMsg asks the router to open the Containers view filtered on one
// image (keymap.Jump on the Images tab, OC-39, DEVDESK-850).
//
// Image is the label of the image as the Images tab shows it (repository:tag, or the short
// ID of an untagged one). Names are the names of the containers created from it, stopped
// ones included, as docker.ContainerUsage.ImageUsers reports them: the join is the one the
// Used column and D already use (OC-25), never a second reading of the engine.
type ContainersOfImageRequestMsg struct {
	Image string
	Names []string
}

// jumpToContainers answers J on the Images tab from the usage snapshot the view holds,
// without asking the engine anything. An image with users sends the request; one with none
// says so (Info) and stays; an unknown usage says that (Warn) and sends nothing, never the
// sentence of an unused image.
func (m Model) jumpToContainers() (tea.Model, tea.Cmd) {
	if act := m.imageJump(); !act.Enabled() {
		return m, m.footer.Warn(act.Reason)
	}
	img := m.getSelectedImage()
	users, known := m.usage.ImageUsers(img.ID)
	switch {
	case !known:
		return m, m.footer.Warn(usageNotAvailable)
	case len(users) == 0:
		return m, m.footer.Info(noContainerUsesImage)
	}
	req := ContainersOfImageRequestMsg{Image: imageLabel(*img), Names: users}
	return m, func() tea.Msg { return req }
}
