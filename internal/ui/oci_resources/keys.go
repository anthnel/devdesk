package ociresources

import (
	tea "charm.land/bubbletea/v2"

	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// handleImagesKeyMsg handles keys on the Images tab
func (m Model) handleImagesKeyMsg(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case keymap.Browser:
		return m.openMultiRegistryBrowser()
	case "enter":
		if open := m.imageOpen(); !open.Enabled() {
			return m, m.footer.Warn(open.Reason)
		}
		// The report of a row that shows a scan: the key the scan is cached under, its name or its
		// short ID when a container asked for it. A row that shows none is not opened: the report
		// stored under its name may be the one of the image the tag named before an update
		// (DEVDESK-975), so `enter` does what `S` does, guard included.
		img := *m.getSelectedImage()
		if key, _, ok := lookupScan(m.scanCache, img); ok {
			return m, func() tea.Msg { return ScanDetailsRequestMsg{ImageName: key} }
		}
		if act := m.imageScan(); !act.Enabled() {
			return m, m.footer.Warn(act.Reason)
		}
		return m.scanSelectedImage()
	// Launching a container from an image is "create a resource from the
	// selected row", and nothing else is created from this tab — so it is N,
	// with no collision (§3.26).
	//
	// The three row actions share one guard and one reason (Rule 130): they
	// used to return in silence, with the header dropping them and putting a
	// spinner in the shortcut column in their place.
	//
	// N asks first (OC-49): Run container is the launch form, Add tag gives the image
	// another name. The placeholder row of a pull has no image to do either with.
	case keymap.New:
		if act := m.imageNew(); !act.Enabled() {
			return m, m.footer.Warn(act.Reason)
		}
		return m.openImageChoice()
	case keymap.Delete:
		if act := m.imageDelete(); !act.Enabled() {
			return m, m.footer.Warn(act.Reason)
		}
		return m.deleteSelectedImage()
	case keymap.Jump:
		return m.jumpToContainers()
	case "right":
		return m.openLayers()
	// The filters change nothing on the engine (OC-40): the list already holds every
	// image and the usage snapshot says who uses what.
	case "u":
		return m, m.toggleImageToken(filterTokenUnused)
	case "d":
		return m, m.toggleImageToken(filterTokenDangling)
	case "z":
		m.clearImageFilters()
		return m, nil
	case keymap.Prune:
		return m.pruneImages()
	case keymap.Get:
		return m.updateSelectedImage()
	case keymap.Scan:
		if act := m.imageScan(); !act.Enabled() {
			return m, m.footer.Warn(act.Reason)
		}
		return m.scanSelectedImage()
	case keymap.ScanAll:
		return m.confirmScanAll()
	case "ctrl+r":
		m.loading = true
		return m, tea.Batch(fetchImages(), loadScanCache())
	}
	// Navigation, `/` and `.` are the table's, not the view's.
	return m, m.imageTable.Update(msg)
}

// handleNetworkInspectKeyMsg handles keys when the network inspect overlay is open.
func (m Model) handleNetworkInspectKeyMsg(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.networkInspectForm = nil
		return m, nil
	}
	var cmd tea.Cmd
	m.networkInspectForm, cmd = m.networkInspectForm.Update(msg)
	return m, cmd
}

// handleNetworksKeyMsg handles keys on the Networks tab
func (m Model) handleNetworksKeyMsg(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		return m.openNetworkInspect()
	case keymap.New:
		m.resourceForm = NewResourceForm(resourceFormNetwork, m.width-2)
		return m, nil
	case keymap.Delete:
		if act := m.networkDelete(); !act.Enabled() {
			return m, m.footer.Warn(act.Reason)
		}
		return m.deleteSelectedNetwork()
	case keymap.Prune:
		m.pendingAction = "prune-networks"
		m.confirmModal = sharedcomponents.NewConfirmModal("Prune Networks", "Remove all unused networks?")
		return m, nil
	case "ctrl+r":
		m.loadingNets = true
		return m, fetchNetworks()
	}
	// Anything the tab does not claim goes to the table. It used to be an
	// allow-list of four navigation keys followed by `return m, nil`, which is
	// why pgup/pgdown died here: datatable has handled them since it existed,
	// but they were never among the four. Forwarding by default is the shape
	// that cannot go stale — the next key datatable gains arrives working.
	return m, m.networkTable.Update(msg)
}

// handleVolumesKeyMsg handles keys on the Volumes tab
func (m Model) handleVolumesKeyMsg(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		return m.inspectSelectedVolume()
	case keymap.New:
		m.resourceForm = NewResourceForm(resourceFormVolume, m.width-2)
		return m, nil
	case keymap.Delete:
		if act := m.volumeDelete(); !act.Enabled() {
			return m, m.footer.Warn(act.Reason)
		}
		return m.deleteSelectedVolume()
	case keymap.Jump:
		return m.jumpToVolumeContainers()
	case keymap.Prune:
		return m.pruneVolumes()
	case "ctrl+r":
		m.loadingVols = true
		sizes := m.readVolumeSizes()
		return m, tea.Batch(fetchVolumes(), sizes)
	}
	return m, m.volumeTable.Update(msg)
}

// handleRegistriesKeyMsg handles keys on the Registries tab
func (m Model) handleRegistriesKeyMsg(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case keymap.New:
		// A member is discovered, not declared, so there is nothing to add here.
		if create := m.registryCreate(); !create.Enabled() {
			return m, m.footer.Warn(create.Reason)
		}
		m.registryForm = NewRegistryForm(m.registries, m.width-2)
		return m, nil
	case keymap.Edit:
		return m.editSelectedRegistry()
	// One key for both directions, because the row already says which way it
	// goes: `l` and `L` were login and logout, a distinction carried by the
	// shift alone on two operations that are each other's opposite (§3.26).
	case keymap.Auth:
		return m.toggleSelectedRegistryAuth()
	case keymap.Delete:
		return m.deleteSelectedRegistry()
	case "ctrl+r":
		return m.refreshRegistries()
	case "right":
		return m.enterSelectedGroup()
	case "left", "esc":
		return m.leaveGroup()
	}
	return m, m.registryTable.Update(msg)
}
