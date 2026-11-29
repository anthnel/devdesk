package ociresources

import (
	"fmt"
	"log"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/jobs"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// openLaunchForm fetches exposed ports then opens the launch form
func (m Model) openLaunchForm() (tea.Model, tea.Cmd) {
	img := m.getSelectedImage()
	if img == nil {
		return m, nil
	}
	name := img.Name()
	return m, fetchImageExposedPortsCmd(name)
}

// getSelectedImage returns the selected image or nil.
//
// The cursor is resolved against the very slice the rows were built from, so it
// cannot point at one ordering while the screen shows another.
func (m Model) getSelectedImage() *docker.Image {
	row, ok := m.imageTable.Selected()
	if !ok {
		return nil
	}
	return &row.Image
}

// deleteSelectedImage shows confirm modal for deletion
func (m Model) deleteSelectedImage() (tea.Model, tea.Cmd) {
	img := m.getSelectedImage()
	if img == nil {
		return m, nil
	}
	name := imageLabel(*img)
	if m.imageTable.IsBusy(img.ID) {
		return m, m.footer.Warn(busyMessage)
	}
	m.deleting = &deleteTarget{key: img.ID, label: name}
	m.pendingAction = "delete-image"
	m.confirmModal = sharedcomponents.NewConfirmModal("Delete Image", fmt.Sprintf("Delete '%s'?", sharedcomponents.Printable(name)))
	return m, nil
}

// pruneImages starts the preview of `P` on the Images tab. The candidates are the
// dangling images the list says no container uses; the engine is then asked, image by
// image, which containers were created from each (VolumePruneUsersMsg's twin,
// ImagePruneUsersMsg), because the list's count is joined by repository:tag, which
// every dangling image shares, and podman always reports 0. The confirmation opens
// from that answer. Nothing is removed here.
func (m Model) pruneImages() (tea.Model, tea.Cmd) {
	if m.pruning != "" {
		return m, m.footer.Warn(busyMessage)
	}
	candidates := danglingImageIDs(m.images)
	if len(candidates) == 0 {
		return m, m.footer.Info(sharedcomponents.NothingToPrune)
	}
	m.pruning = "images"
	return m, readImageUsersCmd(candidates)
}

// handleImagePruneUsers freezes the dangling images no container uses and asks for
// confirmation. When the engine could not say, nothing is unused: no confirmation.
// An answer that arrives after the view moved on (another modal, another tab) is
// dropped, never turned into a confirmation over something else.
func (m Model) handleImagePruneUsers(msg ImagePruneUsersMsg) (tea.Model, tea.Cmd) {
	if m.pruning != "images" {
		return m, nil
	}
	m.pruning = ""
	if msg.Abandoned {
		return m, nil // the user is in another view: the wait ends, nothing opens
	}
	if m.confirmModal != nil || m.activeTab != tabImages {
		return m, m.footer.Info(lateAnswerMessage)
	}
	if msg.Err != nil {
		log.Printf("ERROR [oci_resources] prune images: reading which containers use the images: %q", msg.Err.Error())
		return m, m.footer.Error("Cannot tell which images are in use — check logs")
	}
	m.pruneTargets = nil
	for _, id := range msg.Candidates {
		if len(msg.Users[id]) == 0 {
			m.pruneTargets = append(m.pruneTargets, id)
		}
	}
	if len(m.pruneTargets) == 0 {
		return m, m.footer.Info(sharedcomponents.NothingToPrune)
	}
	m.pruneSizes = imageSizes(m.images, m.pruneTargets)
	m.pendingAction = "prune-images"
	m.confirmModal = sharedcomponents.NewConfirmModal("Prune Images",
		sharedcomponents.RemovalPreview("dangling images", shortIDs(m.pruneTargets)))
	return m, nil
}

// lateAnswerMessage is what the footer says when the engine's answer to a preview
// arrives after the user went elsewhere.
const lateAnswerMessage = "Prune cancelled — the view changed while the engine was asked"

// danglingImageIDs lists, once each and in order, the images that have no tag and
// that the list does not show used (the engine is asked next, see pruneImages). An ID a tagged row also carries is not dangling, and a
// malformed ID is left out.
func danglingImageIDs(images []docker.Image) []string {
	tagged := map[string]bool{}
	for _, img := range images {
		if !isDangling(img) {
			tagged[img.ID] = true
		}
	}
	var ids []string
	for _, img := range images {
		if !isDangling(img) || img.Containers != 0 || tagged[img.ID] || slices.Contains(ids, img.ID) {
			continue
		}
		if !docker.IsImageID(img.ID) {
			log.Printf("ERROR [oci_resources] prune: skipped an image with a malformed ID %q", img.ID)
			continue
		}
		ids = append(ids, img.ID)
	}
	return ids
}

// isDangling reports whether an image has neither a repository nor a tag.
func isDangling(img docker.Image) bool {
	return img.Repository == "<none>" && img.Tag == "<none>"
}

// shortIDs shortens image IDs to the 12 characters `image ls` prints.
func shortIDs(ids []string) []string {
	short := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimPrefix(id, "sha256:")
		short = append(short, id[:min(len(id), 12)])
	}
	return short
}

// scanSelectedImage launches a scan for the selected image using saved options
func (m Model) scanSelectedImage() (tea.Model, tea.Cmd) {
	img := m.getSelectedImage()
	if img == nil {
		return m, nil
	}
	name := img.Name()
	if m.scanningImage(name) {
		return m, m.footer.Warn("Scan already in progress")
	}
	return m, jobs.Start(
		m.scanRun([]string{name}),
		batchScanCmd([]imageScanJob{scanJobOf(*img)}, m.scanOptions()),
	)
}

// scanAllUnscanned triggers batch scanning of all unscanned images using config defaults
// confirmScanAll asks before scanning every image, and the purge is the modal's
// checkbox rather than a second key.
//
// A and ctrl+a differed only by a modifier, and nothing in their shape said
// which one purged the cache — the closest this application came to losing data
// by accident (§3.26). The destructive half is a deliberate gesture now.
func (m Model) confirmScanAll() (tea.Model, tea.Cmd) {
	if m.anyScanRunning() {
		return m, m.footer.Warn("A scan is already running")
	}
	m.scanAllModal = sharedcomponents.NewOptionConfirmModal(
		"Scan All",
		"Scan every image in this list?",
		"Purge cached results first (rescans everything)",
	)
	return m, nil
}

// scanAll scans the whole list when the cache was purged, and only what has
// never been scanned otherwise.
func (m Model) scanAll(purge bool) (tea.Model, tea.Cmd) {
	if purge {
		return m.requestScanAll()
	}
	return m.scanAllUnscanned()
}

func (m Model) scanAllUnscanned() (tea.Model, tea.Cmd) {
	if m.anyScanRunning() {
		return m, nil
	}
	var queue []imageScanJob
	for _, img := range m.images {
		if img.Repository == "<none>" {
			continue
		}
		name := img.Name()
		if _, ok := m.scanCache[name]; !ok {
			queue = append(queue, scanJobOf(img))
		}
	}
	if len(queue) == 0 {
		return m, m.footer.Warn("All images are already scanned")
	}
	return m, jobs.Start(
		m.scanRun(jobNames(queue)),
		batchScanCmd(queue, m.scanOptions()),
	)
}

// requestScanAll launches a batch scan for all images with the configured options.
// Rule 126: purges the in-memory and disk cache before scanning.
func (m Model) requestScanAll() (tea.Model, tea.Cmd) {
	if m.anyScanRunning() {
		return m, nil
	}
	var queue []imageScanJob
	var cacheKeys []string
	for _, img := range m.images {
		if img.Repository == "<none>" {
			continue
		}
		name := img.Name()
		queue = append(queue, scanJobOf(img))
		cacheKeys = append(cacheKeys, name)
		delete(m.scanCache, name)
	}
	if len(queue) == 0 {
		return m, nil
	}
	return m, tea.Batch(
		deleteScanCacheCmd(cacheKeys),
		jobs.Start(m.scanRun(cacheKeys), batchScanCmd(queue, m.scanOptions())),
	)
}

// handleImageScanStarting drops whatever the footer still said about the last
// attempt.
//
// The row is already spinning: the router recorded the transition before handing
// the message on, and the snapshot that carried it rebuilt the table. There is
// no chain to restart either — the router holds the only one (D5).
func (m Model) handleImageScanStarting(_ ImageScanStartingMsg) (tea.Model, tea.Cmd) {
	m.footer.Clear()
	return m, nil
}

// handleImageScanFinished updates scan results for a completed image scan.
func (m Model) handleImageScanFinished(msg ImageScanFinishedMsg) (tea.Model, tea.Cmd) {
	if msg.Err == nil {
		m.scanCache[msg.ImageName] = msg.Entry
		m.footer.Clear()
	}
	m.updateImageTable()
	if m.registryBrowser != nil {
		m.registryBrowser.SetScanCache(m.scanCache)
	}
	return m, nil
}

// handleScanRequest rescans one image by name, whoever asked.
//
// The router sends this when a cached scan's stored result has gone missing:
// the row is still in the list, and the scan that would replace it belongs
// here, next to the cache it writes. The name is both the cache key and the
// scan target, as it is for an image typed rather than picked.
func (m Model) handleScanRequest(msg ScanRequestMsg) (tea.Model, tea.Cmd) {
	if msg.ImageName == "" || m.scanningImage(msg.ImageName) {
		return m, nil
	}
	job := imageScanJob{Name: msg.ImageName, Target: msg.ImageName}
	// The row is still in the list: its ID goes with the scan, so the rescan does not
	// overwrite an entry that recorded it with one that does not (OC-46).
	for _, img := range m.images {
		if img.Name() == msg.ImageName {
			job.ImageID = img.ID
			break
		}
	}
	return m, jobs.Start(
		m.scanRun([]string{msg.ImageName}),
		batchScanCmd([]imageScanJob{job}, m.scanOptions()),
	)
}

// jobNames is the target list of a queue of scan jobs, in order.
func jobNames(queue []imageScanJob) []string {
	out := make([]string, 0, len(queue))
	for _, job := range queue {
		out = append(out, job.Name)
	}
	return out
}
