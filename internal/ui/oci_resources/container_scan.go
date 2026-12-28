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

// scanJobOf is the scan of one listed image: cached under its scan key, run on its target, and
// recording its ID so a reader can join on the image and not on the tag (OC-46).
func scanJobOf(img docker.Image) imageScanJob {
	job := imageScanJob{Name: scanKeyOf(img), Target: img.ScanTarget(), ImageID: img.ID}
	if job.Name != img.Name() {
		job.Display = imageLabel(img)
	}
	return job
}

// scanKeyOf is what a scan of a listed image is keyed by, in the registry and in the cache: its
// name when a tag names it, otherwise its short ID. The name of an untagged image is the bare
// repository, which every untagged image of that repository shares (DEVDESK-1083).
func scanKeyOf(img docker.Image) string {
	if short := shortImageID(img.ID); img.Untagged() && short != "" {
		return short
	}
	return img.Name()
}

// startScans starts a queue of scans as one run, each key once: one image listed untagged under two
// repositories, or named twice by an agent, has one key, and a run that listed it twice would wait
// for a second finish that never comes (DEVDESK-1083). It is the one way the Images tab, `A`, the
// rescan the router asks for and MCP start scans; the first job of a key wins.
func (m Model) startScans(queue []imageScanJob) tea.Cmd {
	seen := make(map[string]bool, len(queue))
	unique := make([]imageScanJob, 0, len(queue))
	for _, job := range queue {
		if seen[job.Name] {
			continue
		}
		seen[job.Name] = true
		unique = append(unique, job)
	}
	return jobs.Start(m.scanRunOf(unique), batchScanCmd(unique, m.scanOptions()))
}

// scanRunOf is the run of a queue of scan jobs: the keys as targets, and the label of an untagged
// image as the display of its key, so `:jobs` tells two of them apart.
func (m Model) scanRunOf(queue []imageScanJob) jobs.Run {
	run := m.scanRun(jobNames(queue))
	for _, job := range queue {
		if job.Display != "" {
			run = run.WithDisplay(job.Name, job.Display)
		}
	}
	return run
}

// shortImageID is the 12 hex digits `image ls` prints for an image ID, "" when id is not an image
// ID. It is the cache key of a scan that is not cached under a tag (OC-46).
func shortImageID(id string) string { return docker.ShortImageID(id) }

// lookupScan is the one reader of the scan cache for a listed image (OC-46, DEVDESK-975): the rule
// is cache.LookupImageScan's, shared with :sec, the dashboard and MCP. It returns the key that
// matched.
func lookupScan(entries map[string]cache.ImageScanEntry, img docker.Image) (string, cache.ImageScanEntry, bool) {
	return cache.LookupImageScan(entries, img.Name(), img.ID)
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
// was started under: its name, or its short ID when a container asked for it. The name of an
// untagged image names every untagged image of its repository, so it is not read (DEVDESK-1083).
func (m Model) scanningImageRow(img docker.Image) bool {
	if !img.Untagged() && m.scanningImage(img.Name()) {
		return true
	}
	short := shortImageID(img.ID)
	return short != "" && m.scanningImage(short)
}

// scanRunningRow is scanningImageRow for a scan that runs now.
func (m Model) scanRunningRow(img docker.Image) bool {
	if !img.Untagged() && m.scanRunning(img.Name()) {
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
			keep = keep || e.Describes(img.ID)
		}
		if keep {
			out[key] = e
		}
	}
	return out
}

// scanJobNamed is the rescan of the image cached under key: a name or a short ID. The row is
// still listed in the usual case, and its ID goes with the scan, so the rescan does not overwrite
// an entry that recorded it with one that does not. A name with no tag designates no one image
// (DEVDESK-1083): it is resolved through the ID its entry records, and refused when that names no
// listed image, since scanning the bare repository would pull `repository:latest`.
func (m Model) scanJobNamed(key string) (imageScanJob, bool) {
	for _, img := range m.images {
		if key != "" && shortImageID(img.ID) == key {
			return imageScanJob{Name: key, Target: key, ImageID: img.ID}, true
		}
		if !img.Untagged() && img.Name() == key {
			return imageScanJob{Name: key, Target: key, ImageID: img.ID}, true
		}
	}
	if !docker.IsUntaggedReference(key) {
		return imageScanJob{Name: key, Target: key}, true
	}
	recorded := m.scanCache[key].ImageID
	for _, img := range m.images {
		if img.Name() == key && docker.SameImageID(img.ID, recorded) {
			return scanJobOf(img), true
		}
	}
	return imageScanJob{}, false
}

// containerScanKey is what a scan asked for by a container is cached and named under: the short
// ID of its image, so the entry belongs to that image and to no tag; or the name `ps` prints when
// the image listed under that name is this very image, so the Images tab finds it by name too.
func (m Model) containerScanKey(msg ContainerImageScanRequestedMsg) string {
	for _, img := range m.images {
		if !img.Untagged() && img.Name() == msg.Image && docker.SameImageID(img.ID, msg.ImageID) {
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
