package containers

import (
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-46 (DEVDESK-857): `S` scans the image a container runs, and the optional columns C, H and
// Scanned say what the last scan of that image found.
//
// The cache is joined to a container by the ID of the image the container runs (the image it was
// created from), never by a tag or by the name `ps` prints: a tag that moved since the container
// was created names another image. The ID comes from ONE grouped engine read per change of the
// list; the counts come from the scan cache on disk and from the scans that end while the view
// lives. The scan itself is the OCI view's (ociresources.ContainerImageScanRequestedMsg): one
// implementation, one guard, one place in `:jobs`.

// ContainerImageIDsMsg carries, for the listed containers, the ID of the image each one runs
// (the image it was created from, never the image its tag names today): container ID to
// image ID, as the engine prints it, with or without "sha256:". A container absent from the
// map has an image ID that is unknown.
type ContainerImageIDsMsg struct {
	IDs map[string]string
}

// ImageScansLoadedMsg carries the image scan cache read from disk: the entries of
// cache.ImageScanCache, keyed by repository:tag, each holding the ID of the image it describes.
type ImageScansLoadedMsg struct {
	Entries map[string]cache.ImageScanEntry
}

// The seams tests replace: no engine and no disk is reached from a test.
var (
	// containerImageIDs asks the engine for the image ID of every container in ONE call.
	containerImageIDs = docker.ContainerImageIDs
	// loadImageScans reads the image scan cache; nil when it cannot be read.
	loadImageScans = func() map[string]cache.ImageScanEntry {
		c, err := cache.NewImageScanCache()
		if err != nil {
			return nil
		}
		return c.GetAll()
	}
)

// reasonImageIDUnknown is why `S` is greyed while the engine has not said which image the
// selected container runs (the grouped read is not in yet, or failed). PROPOSED wording.
const reasonImageIDUnknown = "Image ID not read yet"

// scanLookup is the cached scan of the image a container runs.
type scanLookup func(docker.Container) (cache.ImageScanEntry, bool)

// containerScans is what the view knows of the images its containers run and of their scans.
type containerScans struct {
	// imageIDs is container ID to image ID, as the engine printed it.
	imageIDs map[string]string
	// entries is the scan cache, keyed by the name a scan was cached under.
	entries map[string]cache.ImageScanEntry
	// joined is, per container ID, the entry of its image: the most recent one when several
	// names were scanned for the same image.
	joined map[string]cache.ImageScanEntry
	// requested is the set of containers the image IDs were last asked for, so they are read
	// again when it changes and not on every two-second refresh.
	requested string
}

// of is the scan of the image the container runs, if its ID is known and an entry records it.
func (s *containerScans) of(c docker.Container) (cache.ImageScanEntry, bool) {
	if s == nil {
		return cache.ImageScanEntry{}, false
	}
	e, ok := s.joined[c.ID]
	return e, ok
}

// imageID is the ID of the image the container runs, "" while unknown.
func (s *containerScans) imageID(containerID string) string {
	if s == nil {
		return ""
	}
	return s.imageIDs[containerID]
}

// rebuild joins the entries to the containers by image ID. An entry that records no ID
// (written before OC-46) or a malformed one matches nothing.
func (s *containerScans) rebuild() {
	s.joined = make(map[string]cache.ImageScanEntry, len(s.imageIDs))
	for containerID, imageID := range s.imageIDs {
		if !docker.IsImageID(imageID) {
			continue
		}
		for _, e := range s.entries {
			if !docker.IsImageID(e.ImageID) || !docker.SameImageID(e.ImageID, imageID) {
				continue
			}
			if best, ok := s.joined[containerID]; !ok || e.ScannedAt.After(best.ScannedAt) {
				s.joined[containerID] = e
			}
		}
	}
}

// imageIDsCmd returns the grouped engine read a new list calls for, or nil: only when the set of
// containers changed, never on an identical list and never once per row. It marks what it asks for.
func (s *containerScans) imageIDsCmd(containers []docker.Container) tea.Cmd {
	ids := make([]string, 0, len(containers))
	for _, c := range containers {
		ids = append(ids, c.ID)
	}
	slices.Sort(ids)
	listed := strings.Join(ids, ",")
	if listed == s.requested {
		return nil
	}
	s.requested = listed
	if len(ids) == 0 {
		return nil
	}
	return func() tea.Msg { return ContainerImageIDsMsg{IDs: containerImageIDs(ids)} }
}

// loadImageScansCmd reads the scan cache from disk, off the Update loop.
func loadImageScansCmd() tea.Cmd {
	return func() tea.Msg { return ImageScansLoadedMsg{Entries: loadImageScans()} }
}

// handleContainerImageIDs records which image each container runs; only a value that is an image ID
// is kept. An answer with nothing to keep is a read that failed (a container removed between the
// list and the call fails the whole inspect, or the engine hiccuped): what was known stays and the
// read is made again with the next list, at most once per list and never per row.
func (m Model) handleContainerImageIDs(msg ContainerImageIDsMsg) (tea.Model, tea.Cmd) {
	kept := 0
	for containerID, imageID := range msg.IDs {
		if !docker.IsImageID(imageID) {
			continue
		}
		if m.scans.imageIDs == nil {
			m.scans.imageIDs = make(map[string]string, len(msg.IDs))
		}
		m.scans.imageIDs[containerID] = imageID
		kept++
	}
	if kept == 0 {
		m.scans.requested = ""
		return m, nil
	}
	return m.rejoinScans()
}

// handleImageScansLoaded replaces the cache the columns read. A cache that could not be read
// (nil) keeps what the view already holds.
func (m Model) handleImageScansLoaded(msg ImageScansLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.Entries == nil {
		return m, nil
	}
	m.scans.entries = msg.Entries
	return m.rejoinScans()
}

// handleImageScanFinished takes the entry of a scan that ended, wherever the user was when it
// did (the router hands it over). A failed scan changes nothing.
func (m Model) handleImageScanFinished(msg ociresources.ImageScanFinishedMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		return m, nil
	}
	if m.scans.entries == nil {
		m.scans.entries = make(map[string]cache.ImageScanEntry)
	}
	m.scans.entries[msg.ImageName] = msg.Entry
	return m.rejoinScans()
}

// rejoinScans joins the cache to the containers again and rebuilds the rows.
func (m Model) rejoinScans() (tea.Model, tea.Cmd) {
	m.scans.rebuild()
	m.containerTable.SetItems(m.containerTable.Items())
	return m, nil
}

// handleScanJobsChanged keeps the registry's snapshot, which `S` reads to refuse a second scan of
// an image already being scanned. The rows do not change: a scan's progress is in `:jobs`.
func (m Model) handleScanJobsChanged(msg jobs.ChangedMsg) (tea.Model, tea.Cmd) {
	m.jobs = msg.Runs
	if m.batch != nil {
		m.batch.learnRun(msg.Runs)
	}
	return m, nil
}

// handleScanTools keeps the router's detection of the scanners.
func (m Model) handleScanTools(msg shared.ScanToolsMsg) (tea.Model, tea.Cmd) {
	m.scanTools = msg.Report
	return m, nil
}

// imageScan is `S`'s availability for the selected row, read by GetShortcuts and by the `S`
// handler (one computation, Rule 130). The guard on the scanners is the Images tab's, not a copy
// of it (ociresources.ImageScanGuard).
func (m Model) imageScan() shortcut.Availability {
	c := m.getSelectedContainer()
	if c == nil {
		return shortcut.Unavailable(reasonNoContainer)
	}
	if a := ociresources.ImageScanGuard(m.scanTools, m.config); !a.Enabled() {
		return a
	}
	if m.imageBeingScanned(*c) {
		return shortcut.Unavailable(ociresources.ReasonImageScanned)
	}
	if !docker.IsImageID(m.scans.imageID(c.ID)) {
		return shortcut.Unavailable(reasonImageIDUnknown)
	}
	return shortcut.Availability{}
}

// imageBeingScanned reports whether a scan that would write the same cache entry, or that reads
// the same image, is queued or running, whoever started it. A run is matched by the name it was
// started under (the cache key), and by the image when it was started on an image ID: that is how
// the OCI view names a scan a container asked for (its short ID), so a retag does not hide it.
func (m Model) imageBeingScanned(c docker.Container) bool {
	imageID := m.scans.imageID(c.ID)
	for _, run := range jobs.Unfinished(m.jobs) {
		if run.Kind != jobs.KindScan {
			continue
		}
		for _, item := range run.Items {
			if item.State.Terminal() {
				continue
			}
			if item.Target == c.Image || (docker.IsImageID(imageID) && docker.IsImageID(item.Target) && docker.SameImageID(item.Target, imageID)) {
				return true
			}
		}
	}
	return false
}

// scanSelectedContainerImage answers `S`: it asks the OCI view, through the router, to scan the
// image the selected container runs. No engine call is made here and no footer message is set:
// the progress is in `:jobs` and the counts arrive in the columns.
func (m Model) scanSelectedContainerImage() (tea.Model, tea.Cmd) {
	if cmd, refused := m.refuse(keymap.Scan, m.imageScan()); refused {
		return m, cmd
	}
	c := m.getSelectedContainer()
	request := ociresources.ContainerImageScanRequestedMsg{Image: c.Image, ImageID: m.scans.imageID(c.ID)}
	return m, func() tea.Msg { return request }
}

// scanColumns are the optional C, H and Scanned columns (OC-46). C and H are the Images tab's
// columns of the same names: the count of CRITICAL and of HIGH vulnerabilities of the cached scan,
// "-" for an image nobody scanned, a zero and a dash dim, a non-zero count in the colour of its
// severity. The cell is plain text, the colour is the Style's (Rule 122). None sorts: a sortable
// column costs two cells for its arrow. All three are plain Optional: after the gauges, which
// are the only DropFirst columns, they go before every other optional column and Health
// outlives them (rightmost first, so Created, Scanned, H, then C).
func scanColumns(scanOf scanLookup) []datatable.Column[docker.Container] {
	if scanOf == nil {
		scanOf = func(docker.Container) (cache.ImageScanEntry, bool) { return cache.ImageScanEntry{}, false }
	}
	count := func(title, severity string, get func(cache.ImageScanEntry) int) datatable.Column[docker.Container] {
		return datatable.Column[docker.Container]{
			Title: title, Sizing: datatable.SizingFixed, Optional: true, MinWidth: 4,
			Cell: func(c docker.Container) string {
				if e, ok := scanOf(c); ok {
					return strconv.Itoa(get(e))
				}
				return "-"
			},
			Style: func(c docker.Container) lipgloss.Style {
				if e, ok := scanOf(c); ok && get(e) > 0 {
					return theme.SeverityTextStyle(severity)
				}
				return theme.DimStyle
			},
		}
	}
	return []datatable.Column[docker.Container]{
		count("C", "CRITICAL", func(e cache.ImageScanEntry) int { return e.Critical }),
		count("H", "HIGH", func(e cache.ImageScanEntry) int { return e.High }),
		{
			// How long ago the scan of the image ended, as the Images tab says it.
			Title: "Scanned", Sizing: datatable.SizingFixed, Optional: true, MinWidth: 11,
			Cell: func(c docker.Container) string {
				if e, ok := scanOf(c); ok {
					if age := theme.TimeAgo(e.ScannedAt); age != "" {
						return age
					}
				}
				return "-"
			},
			Style: func(c docker.Container) lipgloss.Style {
				if _, ok := scanOf(c); ok {
					return lipgloss.NewStyle()
				}
				return theme.DimStyle
			},
		},
	}
}
