package ociresources

import (
	"log"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// ContainerImageScanRequestedMsg asks this view to scan the image a container runs, from the
// Containers view's `S` (OC-46, DEVDESK-857). It is self-sufficient: it needs no listing of the
// images, so it is served even by a view the router built for it and never listed.
//
//   - Image is what the container's image is called, as `ps` prints it. It is the cache key,
//     the name of the run in `:jobs`, and what the scanner is given when ImageID is empty.
//   - ImageID is the ID of the image the container runs, as the engine printed it. It is what
//     the scanner is given and what the cache entry records.
type ContainerImageScanRequestedMsg struct {
	Image   string
	ImageID string
}

// ImageScanGuard is the one answer to "can an image be scanned now", read by the Images tab, by
// the Containers view's `S` and by the handler of the request (Rule 130): the router's detection
// of the scanners and the engine's socket. A nil detection is not a no: nothing has looked yet.
func ImageScanGuard(deps *scan.Report, cfg *config.Config) shortcut.Availability {
	if deps == nil {
		return shortcut.Availability{}
	}
	if !deps.CanScan(cfg.Scan.Categories, scan.TargetImage) {
		return shortcut.Unavailable(reasonNoScanner)
	}
	if deps.Status(scan.ToolTrivy).Source != scan.ToolSourceContainer {
		// A Trivy binary reads the image through the engine itself and needs
		// no socket of its own.
		return shortcut.Availability{}
	}
	// The server address goes through OptionsFromConfig rather than being read
	// off the config: it is ignored unless the client-server checkbox is on,
	// and a second reading of that rule is a second chance to get it wrong.
	server := scan.OptionsFromConfig(cfg).TrivyServer
	if reason := deps.ImageScanBlocked(engine.Current().Name, server); reason != "" {
		return shortcut.Unavailable(reason)
	}
	return shortcut.Availability{}
}

// ReasonImageScanned is the sentence a scan refused because the image is already being scanned
// says, shared with the Containers view.
const ReasonImageScanned = reasonImageScanned

// scanJobOf is the scan of one listed image: cached under its name, run on its target, and
// recording its ID so a reader can join on the image and not on the tag (OC-46).
func scanJobOf(img docker.Image) imageScanJob {
	return imageScanJob{Name: img.Name(), Target: img.ScanTarget(), ImageID: img.ID}
}

// shortImageID is the 12 hex digits `image ls` prints for an image ID, "" when id is not an image
// ID. It is the cache key of a scan that is not cached under a tag (OC-46).
func shortImageID(id string) string {
	if !docker.IsImageID(id) {
		return ""
	}
	return id[strings.Index(id, ":")+1:][:12]
}

// lookupScan is the one reader of the scan cache for a listed image (OC-46). The entry cached under
// the image's name is the image's only if it records no ID (an entry written before the cache did)
// or records this image's ID: a tag that moved since the scan names another image, and the scan of
// the old one must not read as the new one's. Failing that, the entry cached under the image's short
// ID, which is where a scan started from a container puts it. It returns the key that matched.
func lookupScan(entries map[string]cache.ImageScanEntry, img docker.Image) (string, cache.ImageScanEntry, bool) {
	if e, ok := entries[img.Name()]; ok && (e.ImageID == "" || docker.SameImageID(e.ImageID, img.ID)) {
		return img.Name(), e, true
	}
	if short := shortImageID(img.ID); short != "" {
		if e, ok := entries[short]; ok && docker.SameImageID(e.ImageID, img.ID) {
			return short, e, true
		}
	}
	return "", cache.ImageScanEntry{}, false
}

// scanEntryFor is the cached scan of a listed image, if any.
func scanEntryFor(entries map[string]cache.ImageScanEntry, img docker.Image) (cache.ImageScanEntry, bool) {
	_, e, ok := lookupScan(entries, img)
	return e, ok
}

// scanKeyFor is the key a listed image's scan is cached under, its name when it has none.
func scanKeyFor(entries map[string]cache.ImageScanEntry, img docker.Image) string {
	if key, _, ok := lookupScan(entries, img); ok {
		return key
	}
	return img.Name()
}

// scanningImageRow reports whether a scan of the listed image is queued or running, whatever key it
// was started under: its name, or its short ID when a container asked for it.
func (m Model) scanningImageRow(img docker.Image) bool {
	if m.scanningImage(img.Name()) {
		return true
	}
	short := shortImageID(img.ID)
	return short != "" && m.scanningImage(short)
}

// scanRunningRow is scanningImageRow for a scan that runs now.
func (m Model) scanRunningRow(img docker.Image) bool {
	if m.scanRunning(img.Name()) {
		return true
	}
	short := shortImageID(img.ID)
	return short != "" && m.scanRunning(short)
}

// browserScanCache is the cache the registry browser reads by name: an entry cached under the name
// of a local image is dropped when it records another image's ID (the tag moved), as lookupScan
// does. A name no local image carries is a remote tag, which nothing can check, and stays.
func (m Model) browserScanCache() map[string]cache.ImageScanEntry {
	byName := make(map[string][]docker.Image, len(m.images))
	for _, img := range m.images {
		byName[img.Name()] = append(byName[img.Name()], img)
	}
	out := make(map[string]cache.ImageScanEntry, len(m.scanCache))
	for key, e := range m.scanCache {
		keep := e.ImageID == "" || len(byName[key]) == 0
		for _, img := range byName[key] {
			keep = keep || docker.SameImageID(e.ImageID, img.ID)
		}
		if keep {
			out[key] = e
		}
	}
	return out
}

// scanJobNamed is the rescan of the image cached under key: a name or a short ID. The row is
// still listed in the usual case, and its ID goes with the scan, so the rescan does not overwrite
// an entry that recorded it with one that does not.
func (m Model) scanJobNamed(key string) imageScanJob {
	job := imageScanJob{Name: key, Target: key}
	for _, img := range m.images {
		if img.Name() == key || (key != "" && shortImageID(img.ID) == key) {
			job.ImageID = img.ID
			break
		}
	}
	return job
}

// containerScanKey is what a scan asked for by a container is cached and named under: the short
// ID of its image, so the entry belongs to that image and to no tag; or the name `ps` prints when
// the image listed under that name is this very image, so the Images tab finds it by name too.
func (m Model) containerScanKey(msg ContainerImageScanRequestedMsg) string {
	for _, img := range m.images {
		if img.Name() == msg.Image && docker.SameImageID(img.ID, msg.ImageID) {
			return msg.Image
		}
	}
	return shortImageID(msg.ImageID)
}

// handleContainerImageScanRequested runs the scan a container's `S` asked for, with the guard of
// the Images tab. The run is the one of `S` there (same kind and origin), cached under the image's
// short ID (containerScanKey) with the name `ps` printed as its display in `:jobs`, and what the
// scanner is given is the image ID, so a tag that moved since the container was created cannot
// redirect the scan to another image. Nothing is listed or asked of the engine. A refusal is logged
// and starts nothing: the sender greys its key with the same guard, and this view may be off
// screen. A request that carries no image ID, a malformed one, or an image name that is empty or
// reads as a flag is refused before anything else, and the log line holds none of its values.
func (m Model) handleContainerImageScanRequested(msg ContainerImageScanRequestedMsg) (tea.Model, tea.Cmd) {
	if msg.Image == "" || strings.HasPrefix(msg.Image, "-") || !docker.IsImageID(msg.ImageID) {
		log.Printf("ERROR [oci_resources] container image scan: refused a malformed request")
		return m, nil
	}
	if reason := ImageScanGuard(m.deps, m.config).Reason; reason != "" {
		log.Printf("INFO [oci_resources] container image scan: refused: %s", reason)
		return m, nil
	}
	key := m.containerScanKey(msg)
	if m.scanningImage(key) {
		log.Printf("INFO [oci_resources] container image scan: refused: %s", reasonImageScanned)
		return m, nil
	}
	run := m.scanRun([]string{key})
	if key != msg.Image {
		run = run.WithDisplay(key, msg.Image)
	}
	job := imageScanJob{Name: key, Target: msg.ImageID, ImageID: msg.ImageID}
	return m, jobs.Start(run, batchScanCmd([]imageScanJob{job}, m.scanOptions()))
}
