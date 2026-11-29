package ociresources

import (
	"log"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/jobs"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// handleConfirmYes executes the pending action
func (m Model) handleConfirmYes() (tea.Model, tea.Cmd) {
	action := m.pendingAction
	target := m.deleting // frozen when the confirmation opened, not the row under the cursor now
	m.confirmModal = nil
	m.pendingAction = ""
	m.deleting = nil

	switch action {
	case "delete-image":
		if target == nil {
			return m, nil
		}
		m.imageTable.MarkBusy(target.key, "Removing "+sharedcomponents.Printable(target.label))
		// Rebuild so the rows' activity (read by WantsBlink) follows the marker.
		m.updateImageTable()
		return m, removeImageCmd(target.key, target.label)
	case "prune-images":
		m.pruning = "images"
		return m, removeImagesCmd(m.pruneTargets)
	case "delete-network":
		if target == nil {
			return m, nil
		}
		m.networkTable.MarkBusy(target.key, "Removing "+sharedcomponents.Printable(target.label))
		return m, removeUnusedNetworkCmd(target.network)
	case "prune-networks":
		m.pruning = "networks"
		return m, pruneNetworksCmd()
	case "delete-volume":
		if target == nil {
			return m, nil
		}
		m.volumeTable.MarkBusy(target.key, "Removing "+sharedcomponents.Printable(target.label))
		return m, removeVolumeCmd(target.key)
	case "prune-volumes":
		m.pruning = "volumes"
		return m, removeVolumesCmd(m.pruneTargets)
	case "delete-registry":
		idx := m.getSelectedRegistryIndex()
		if idx < 0 {
			return m, nil
		}
		regs := m.config.Registry.Registries
		m.config.Registry.Registries = append(regs[:idx], regs[idx+1:]...)
		m.registries = m.config.Registry.Registries
		m.updateRegistryTable()
		if err := config.Save(m.config); err != nil {
			log.Printf("ERROR [oci_resources] delete registry: %v", err)
			// The timer was missing here: the message was set and left until
			// something else happened to clear it (Rule 128).
			return m, m.footer.Error("Failed to save config — check logs")
		}
		return m, nil
	}
	return m, nil
}

// handleImagesList processes the image list response
func (m Model) handleImagesList(msg ImagesListMsg) (tea.Model, tea.Cmd) {
	m.loading = false
	if msg.Err != nil {
		log.Printf("ERROR [oci_resources] list: %s", docker.LogText(msg.Err))
		// Whatever an agent asked for while this was loading is refused with
		// the reason rather than left waiting (§3.61). The reason is the fixed
		// sentence of an engine that could not be asked, never the engine's text
		// (OC-24): an agent is a client of the MCP server.
		refused := m.refusePendingRequests(imagesRefusal(msg.Err))
		if m.imagesDown.Observe(msg.Err) {
			// The rows would offer actions bound to fail, and "listed" no longer
			// holds: a request that comes next waits for a list that answers.
			m.footer.ClearUnlessRemoval()
			m.images, m.listed = nil, false
			m.updateImageTable()
			return m, refused
		}
		return m, tea.Batch(m.footer.Error("Failed to load images — check logs"), refused)
	}
	m.imagesDown.Clear()
	m.footer.ClearUnlessRemoval() // the bilan of a P or a D outlives the refresh that follows it
	m.images = msg.Images
	m.listed = true
	now := time.Now()
	check := tea.Batch(checkImageUpdatesCmd(m.updates.Due(pulledImageRefs(m.images), now)),
		m.startLocalSignatureChecks(now))
	m.updateImageTable()
	if cmd := m.drainPendingRequests(); cmd != nil {
		return m, tea.Batch(cmd, check)
	}
	return m, check
}

// pulledImageRefs are the images worth asking a registry about: tagged, and
// pulled — an image with no registry digest was built or loaded here, and its
// name would send the question to a registry that has never heard of it.
func pulledImageRefs(images []docker.Image) []string {
	var refs []string
	for _, img := range images {
		if img.Tag == "" || img.Tag == "<none>" || len(img.RepoDigests) == 0 {
			continue
		}
		refs = append(refs, img.Name())
	}
	return refs
}

// handleImageUpdatesChecked records the registries' answers.
func (m Model) handleImageUpdatesChecked(msg ImageUpdatesCheckedMsg) (tea.Model, tea.Cmd) {
	m.updates.Store(msg.Facts)
	m.updateImageTable()
	return m, nil
}

// handleScanCacheLoaded updates the scan cache data
func (m Model) handleScanCacheLoaded(msg ScanCacheLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.Entries != nil {
		m.scanCache = msg.Entries
	}
	m.updateImageTable()
	return m, nil
}

// handleImageAction processes action results.
//
// The marker is lifted first, and on every outcome. Clearing it only on success
// would leave the row spinning for the life of the view.
func (m Model) handleImageAction(msg ImageActionMsg) (tea.Model, tea.Cmd) {
	m.imageTable.ClearBusy(msg.ID)
	m.updateImageTable() // drop the Running activity the marker put on the row
	if msg.Err != nil {
		log.Printf("ERROR [oci_resources] %s %s: %s", msg.Action, msg.Name, docker.LogText(msg.Err))
		if msg.Action == "remove" {
			// `D` reads like `P`: an image already gone is an information, one a
			// container uses a refusal that says why (OC-22).
			cmd := m.readUsageAfterChange()
			return m, tea.Batch(m.footer.Removal(sharedcomponents.ItemImage, docker.SingleRemoval(msg.ID, msg.Err)), fetchImages(), cmd)
		}
		if m.imagesDown.Observe(msg.Err) {
			return m, nil
		}
		return m, m.footer.Error("Action failed — check logs")
	}
	// The tag is gone: the registry must not keep a failure for it.
	cmd := m.readUsageAfterChange()
	line := m.deletedLine(msg.Action, sharedcomponents.ItemImage, msg.Name) // before m is returned
	return m, tea.Batch(line, jobs.ForgetTarget(msg.Name), fetchImages(), cmd)
}

// deletedLine ends a successful `D` with `Deleted '<name>'` (OC-34). The creations (and the
// pull) are not in the story's list: they keep clearing the footer as they did.
func (m *Model) deletedLine(action string, kind sharedcomponents.ItemKind, name string) tea.Cmd {
	if action != "remove" {
		m.footer.Clear()
		return nil
	}
	return m.footer.Succeeded("Deleted", kind, name)
}

// handlePruneComplete reports what the removal of the frozen list of images did.
func (m Model) handlePruneComplete(msg PruneCompleteMsg) (tea.Model, tea.Cmd) {
	m.pruning = ""
	m.pruneTargets = nil
	sizes := m.pruneSizes
	m.pruneSizes = nil
	logNotRemoved("images", msg.Report)
	cmd := m.readUsageAfterChange()
	upTo := ""
	if n, ok := prunedUpTo(msg.Report, sizes); ok {
		upTo = formatBytes(n)
	}
	return m, tea.Batch(m.footer.RemovalUpTo(sharedcomponents.ItemImage, msg.Report, upTo), fetchImages(), cmd)
}

// logNotRemoved logs what a batch did not remove, one line each.
func logNotRemoved(what string, report docker.RemovalReport) {
	for _, r := range report {
		switch r.Status {
		case docker.RemovalRefused:
			log.Printf("ERROR [oci_resources] prune %s: %q refused (%s): %q", what, r.Target, r.Reason, docker.LogText(r.Err))
		case docker.RemovalGone:
			log.Printf("INFO [oci_resources] prune %s: %q was already gone", what, r.Target)
		}
	}
}

// handleNetworksList processes the network list response
func (m Model) handleNetworksList(msg NetworksListMsg) (tea.Model, tea.Cmd) {
	m.loadingNets = false
	if msg.Err != nil {
		log.Printf("ERROR [oci_resources] network list: %s", docker.LogText(msg.Err))
		if m.networksDown.Observe(msg.Err) {
			m.footer.ClearUnlessRemoval()
			m.networkTable.SetItems(nil)
			return m, nil
		}
		return m, m.footer.Error("Failed to load networks — check logs")
	}
	m.networksDown.Clear()
	// The footer is shared by the tabs and every refresh lists the three: the
	// bilan of a P or a D on Images or Volumes outlives this list.
	m.footer.ClearUnlessRemoval()
	m.networkTable.SetItems(msg.Networks)

	return m, nil
}

// handleNetworkAction processes network action results
func (m Model) handleNetworkAction(msg NetworkActionMsg) (tea.Model, tea.Cmd) {
	m.networkTable.ClearBusy(msg.ID)
	if msg.Err != nil {
		log.Printf("ERROR [oci_resources] network %s: %s", msg.Action, docker.LogText(msg.Err))
		if msg.Action == "remove" {
			// `D` reads like `P` (OC-22, OC-25): already gone is an information, a
			// network a container uses a refusal that says so, in the fixed words.
			cmd := m.readUsageAfterChange()
			return m, tea.Batch(m.footer.Removal(sharedcomponents.ItemNetwork, networkRemoval(msg.ID, msg.Err)), fetchNetworks(), cmd)
		}
		if m.networksDown.Observe(msg.Err) {
			return m, nil
		}
		return m, m.footer.Error("Network action failed — check logs")
	}
	cmd := m.readUsageAfterChange()
	line := m.deletedLine(msg.Action, sharedcomponents.ItemNetwork, msg.Name) // before m is returned
	return m, tea.Batch(line, fetchNetworks(), cmd)
}

// handleNetworkPruneComplete processes network prune results
func (m Model) handleNetworkPruneComplete(msg NetworkPruneCompleteMsg) (tea.Model, tea.Cmd) {
	m.pruning = ""
	if msg.Err != nil {
		log.Printf("ERROR [oci_resources] network prune: %s", docker.LogText(msg.Err))
		if m.networksDown.Observe(msg.Err) {
			return m, nil
		}
		cmd := m.readUsageAfterChange()
		return m, tea.Batch(m.footer.Error("Network prune failed — check logs"), cmd)
	}
	m.footer.Clear()
	cmd := m.readUsageAfterChange()
	return m, tea.Batch(fetchNetworks(), cmd)
}

// handleVolumesList processes the volume list response
func (m Model) handleVolumesList(msg VolumesListMsg) (tea.Model, tea.Cmd) {
	m.loadingVols = false
	if msg.Err != nil {
		log.Printf("ERROR [oci_resources] volume list: %s", docker.LogText(msg.Err))
		if m.volumesDown.Observe(msg.Err) {
			m.footer.ClearUnlessRemoval()
			m.volumes = nil
			m.updateVolumeTable()
			return m, nil
		}
		return m, m.footer.Error("Failed to load volumes — check logs")
	}
	m.volumesDown.Clear()
	m.footer.ClearUnlessRemoval()
	m.volumes = msg.Volumes
	m.updateVolumeTable()

	return m, nil
}

// handleVolumeAction processes volume action results
func (m Model) handleVolumeAction(msg VolumeActionMsg) (tea.Model, tea.Cmd) {
	m.volumeTable.ClearBusy(msg.Name)
	if msg.Err != nil {
		log.Printf("ERROR [oci_resources] volume %s: %s", msg.Action, docker.LogText(msg.Err))
		if msg.Action == "remove" {
			cmd := m.readUsageAfterChange()
			return m, tea.Batch(m.footer.Removal(sharedcomponents.ItemVolume, docker.SingleRemoval(msg.Name, msg.Err)), fetchVolumes(), cmd)
		}
		if m.volumesDown.Observe(msg.Err) {
			return m, nil
		}
		return m, m.footer.Error("Volume action failed — check logs")
	}
	cmd := m.readUsageAfterChange()
	line := m.deletedLine(msg.Action, sharedcomponents.ItemVolume, msg.Name) // before m is returned
	return m, tea.Batch(line, fetchVolumes(), cmd)
}

// handleVolumePruneComplete reports what the removal of the frozen list of volumes did.
func (m Model) handleVolumePruneComplete(msg VolumePruneCompleteMsg) (tea.Model, tea.Cmd) {
	m.pruning = ""
	m.pruneTargets = nil
	sizes := m.pruneSizes
	m.pruneSizes = nil
	logNotRemoved("volumes", msg.Report)
	cmd := m.readUsageAfterChange()
	about := ""
	if n, ok := volumesPrunedAbout(msg.Report, sizes); ok {
		about = formatBytes(n)
	}
	return m, tea.Batch(m.footer.RemovalAbout(sharedcomponents.ItemVolume, msg.Report, about), fetchVolumes(), cmd)
}

// imagesRefusal is the reason an agent's pending request is refused with when the
// image list failed: the fixed sentence when the engine could not be asked, a
// generic one otherwise.
func imagesRefusal(err error) string {
	if message, ok := docker.UnavailableMessage(err); ok {
		return "Cannot list images: " + message
	}
	return "Cannot list images — check logs"
}
