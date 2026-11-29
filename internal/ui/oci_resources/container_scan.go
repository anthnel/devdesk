package ociresources

import (
	"log"

	tea "charm.land/bubbletea/v2"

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

// handleContainerImageScanRequested runs the scan a container's `S` asked for, with the guard of
// the Images tab. The run is the one of `S` there (same kind, origin and cache key), and what
// the scanner is given is the image ID when there is one, so a tag that moved since the
// container was created cannot redirect the scan to another image. Nothing is listed or asked
// of the engine. A refusal is logged and starts nothing: the sender greys its key with the same
// guard, and this view may be off screen.
func (m Model) handleContainerImageScanRequested(msg ContainerImageScanRequestedMsg) (tea.Model, tea.Cmd) {
	if msg.Image == "" {
		return m, nil
	}
	if reason := ImageScanGuard(m.deps, m.config).Reason; reason != "" {
		log.Printf("INFO [oci_resources] container image scan: refused: %s", reason)
		return m, nil
	}
	if m.scanningImage(msg.Image) {
		log.Printf("INFO [oci_resources] container image scan: refused: %s", reasonImageScanned)
		return m, nil
	}
	job := imageScanJob{Name: msg.Image, Target: msg.Image, ImageID: msg.ImageID}
	if msg.ImageID != "" {
		job.Target = msg.ImageID
	}
	return m, jobs.Start(
		m.scanRun([]string{msg.Image}),
		batchScanCmd([]imageScanJob{job}, m.scanOptions()),
	)
}
