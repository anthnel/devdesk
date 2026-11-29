package containers

import (
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
)

// Helpers of the OC-46 (DEVDESK-857) tests: scan the image of a container with `S`, and the
// optional columns `C` and `H` of the Containers table.
//
// What the story decides, and the tests hold (a coder who disagrees asks, never loosens):
//
//   - `C` and `H` are the columns of the same names of the Images tab of the OCI view
//     (cveColumn in oci_resources/table.go): the count of CRITICAL and of HIGH vulnerabilities
//     of the cached scan, "-" when the image was never scanned, a zero and a "-" dim, a non-zero
//     count in theme.SeverityTextStyle("CRITICAL") / ("HIGH"). The cell is plain text, the
//     colour is the Style's (Rule 122);
//   - the cache is joined to a container by the ID of the image the container runs
//     (cache.ImageScanEntry.ImageID against the image ID the engine reported for the container),
//     NEVER by tag nor by the name `ps` prints. A container whose image ID is unknown has no
//     scan, and so has an entry that records no ID (every entry written before this story);
//   - the view learns the image IDs through ONE engine read per change of the list
//     (containerImageIDs, container ID -> image ID), never one call per row;
//   - it learns the cache through ImageScansLoadedMsg (read from disk at Init and on ctrl+r,
//     seam loadImageScans) and through the ImageScanFinishedMsg the router hands it when a scan
//     ends, wherever the user is.
//
// No test here calls t.Parallel (the engine, the seams and the fake CLI are global).

// hex64 is a 64-digit image ID made of one repeated digit, the way an engine prints it.
func hex64(digit string) string { return strings.Repeat(digit, 64) }

// The IDs the fixtures use. They differ from the first digit on, so that a prefix comparison
// cannot confuse them.
var (
	idImgA = "sha256:" + hex64("a") // nginx:1.27 as it was pulled
	idImgB = "sha256:" + hex64("b") // what nginx:1.27 points to after a pull of a newer one
	idImgC = "sha256:" + hex64("c") // redis:7
)

// daysAgo is a scan five days old: an age no other cell of the fixtures says.
func daysAgo(n int) time.Time { return time.Now().Add(-time.Duration(n) * 24 * time.Hour) }

// scanOf is a cache entry for the image with the given ID.
func scanOf(imageID string, critical, high int, at time.Time) cache.ImageScanEntry {
	return cache.ImageScanEntry{ImageID: imageID, Critical: critical, High: high, Medium: 7, Low: 9, ScannedAt: at}
}

// scanContainer is a running container with an image name and no age fact (the footer then says
// only "Running"), so that no cell of the fixtures says "5 days ago" but the scan.
func scanContainer(id, name, image string) docker.Container {
	return docker.Container{ID: id + strings.Repeat("0", 16-len(id)), Name: name, Image: image, State: "running"}
}

// scanned builds the view at width with the containers listed, then tells it which image each
// one runs and what the scan cache holds, the way the two reads do.
func scanned(t *testing.T, width int, ids map[string]string, entries map[string]cache.ImageScanEntry, cs ...docker.Container) Model {
	t.Helper()
	m := activityModel(t, width, cs...)
	return feed(t, m, ContainerImageIDsMsg{IDs: ids}, ImageScansLoadedMsg{Entries: entries})
}

// columnWidth is the width the table gave the column called title, 0 when it was dropped for
// want of room, and -1 when there is no such column.
func columnWidth(m Model, title string) int {
	for _, col := range m.containerTable.Table().Columns() {
		if strings.TrimRight(strings.TrimSuffix(strings.TrimSuffix(col.Title, " ▲"), " ▼"), " ") == title {
			return col.Width
		}
	}
	return -1
}

// columnIndex is the position of the column called title, -1 when there is none.
func columnIndex(m Model, title string) int {
	for i, col := range m.containerTable.Table().Columns() {
		if strings.TrimRight(strings.TrimSuffix(strings.TrimSuffix(col.Title, " ▲"), " ▼"), " ") == title {
			return i
		}
	}
	return -1
}

// cellOf is the text the table built for the column title of the container called name.
func cellOf(t *testing.T, m Model, name, title string) string {
	t.Helper()
	col := columnIndex(m, title)
	if col < 0 {
		t.Fatalf("the table has no column %q", title)
	}
	for _, row := range tableRows(m) {
		if row[columnName] == name {
			if col >= len(row) {
				t.Fatalf("the row of %s has %d cells, no cell %d for %q", name, len(row), col, title)
			}
			return row[col]
		}
	}
	t.Fatalf("no row for %q", name)
	return ""
}

// sgr is the escape sequence a style opens with: what a rendered cell of that colour starts with.
func sgr(style lipgloss.Style) string {
	rendered := style.Render("X")
	prefix, _, _ := strings.Cut(rendered, "X")
	return prefix
}

// errScan is a scan that failed.
var errScan = errString("scan failed")

type errString string

func (e errString) Error() string { return string(e) }
