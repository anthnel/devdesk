package containers

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-46 (DEVDESK-857), criteria 2 and 3: the columns `C` and `H`. See scan_support_test.go for
// what the tests hold.

// scanFixtures: web1 runs image A (scanned: 2 critical, 5 high), api1 runs image C (scanned and
// clean), raw1 runs an image nobody scanned, and twin1 runs image A too.
func scanFixtures() ([]docker.Container, map[string]string, map[string]cache.ImageScanEntry) {
	cs := []docker.Container{
		scanContainer("c1", "web1", "nginx:1.27"),
		scanContainer("c2", "api1", "redis:7"),
		scanContainer("c3", "raw1", "busybox"),
		scanContainer("c4", "twin1", "nginx:1.27"),
	}
	ids := map[string]string{
		cs[0].ID: idImgA, cs[1].ID: idImgC, cs[2].ID: "sha256:" + hex64("d"), cs[3].ID: idImgA,
	}
	entries := map[string]cache.ImageScanEntry{
		"nginx:1.27": scanOf(idImgA, 2, 5, daysAgo(5)),
		"redis:7":    scanOf(idImgC, 0, 0, daysAgo(2)),
	}
	return cs, ids, entries
}

// ── The columns exist, are optional and fall before Health ───────────────────

// `C` and `H` are the columns of the Images tab under the same titles. They are optional, they
// sit after Health (so they fall first: Health stays the last optional column to go, the
// argument of OC-35), and on a wide terminal both are on screen.
func TestCAndHAreColumnsAfterHealth(t *testing.T) {
	cs, ids, entries := scanFixtures()
	m := scanned(t, 300, ids, entries, cs...)

	health := columnIndex(m, "Health")
	for _, title := range []string{"C", "H"} {
		idx := columnIndex(m, title)
		if idx < 0 {
			t.Fatalf("the table has no column %q", title)
		}
		if idx <= health {
			t.Errorf("column %q is at %d, before or on Health (%d): it would outlive Health on a narrow terminal", title, idx, health)
		}
		if w := columnWidth(m, title); w <= 0 {
			t.Errorf("column %q is dropped at width 300", title)
		}
	}
	if columnIndex(m, "C") > columnIndex(m, "H") {
		t.Error("H comes before C: the Images tab says C then H")
	}
}

// Rule 116 and the drop order: at every width the table spans the terminal, `C` and `H` go
// before Health does, never before a required column, and the drop is a threshold.
func TestCAndHDropBeforeHealthAndBeforeAnyRequiredColumn(t *testing.T) {
	cs, ids, entries := scanFixtures()
	required := []string{"Name", "Image", "CPU", "Mem", "Ports"}

	reported := map[string]bool{}
	once := func(property, format string, args ...any) {
		if !reported[property] {
			reported[property] = true
			t.Errorf(format, args...)
		}
	}
	var shown, dropped = map[string]bool{}, map[string]bool{}
	previous := map[string]bool{}
	for width := 30; width <= 300; width += 2 {
		m := scanned(t, width, ids, entries, cs...)
		if got, want := m.containerTable.RenderedWidth(), width-2; got != want {
			once("rule116", "width %d: the table spans %d, want %d (Rule 116)", width, got, want)
		}
		health := columnWidth(m, "Health") > 0
		for _, title := range []string{"C", "H"} {
			on := columnWidth(m, title) > 0
			shown[title], dropped[title] = shown[title] || on, dropped[title] || !on
			if on && !health {
				once(title+" before health", "width %d: %s is on screen and Health is not: Health must be the last optional column to go", width, title)
			}
			if on {
				for _, req := range required {
					if columnWidth(m, req) <= 0 {
						once(title+" before "+req, "width %d: %s is on screen and the required column %q is not", width, title, req)
					}
				}
			}
			if previous[title] && !on {
				once(title+" threshold", "width %d: %s was on screen at a narrower width and is not here", width, title)
			}
			previous[title] = on
		}
	}
	for _, title := range []string{"C", "H"} {
		if !shown[title] {
			t.Errorf("%s is on screen at no width up to 300", title)
		}
		if !dropped[title] {
			t.Errorf("%s is on screen at every width down to 30: it never drops", title)
		}
	}
}

// ── What the cells say ───────────────────────────────────────────────────────

// The counts of the cached scan of the image the container runs; "-" for an image nobody scanned.
// Two containers of one image say the same thing.
func TestCAndHShowTheCountsOfTheScanOfTheImage(t *testing.T) {
	cs, ids, entries := scanFixtures()
	m := scanned(t, 300, ids, entries, cs...)

	want := map[string][2]string{
		"web1":  {"2", "5"},
		"twin1": {"2", "5"},
		"api1":  {"0", "0"},
		"raw1":  {"-", "-"},
	}
	for name, cells := range want {
		if got := cellOf(t, m, name, "C"); got != cells[0] {
			t.Errorf("%s: C = %q, want %q", name, got, cells[0])
		}
		if got := cellOf(t, m, name, "H"); got != cells[1] {
			t.Errorf("%s: H = %q, want %q", name, got, cells[1])
		}
	}
}

// Rule 122: a cell is plain text, the colour is the Style's. A non-zero count carries the colour
// of its severity, exactly as on the Images tab; a zero and a "-" carry none of them (they are
// dim: four coloured zeroes on a clean image would read as four findings).
func TestCAndHAreColouredBySeverityOnlyWhenThereIsSomethingToSee(t *testing.T) {
	cs, ids, entries := scanFixtures()
	m := scanned(t, 300, ids, entries, cs...)

	for _, row := range tableRows(m) {
		for i, cell := range row {
			if strings.Contains(cell, "\x1b") {
				t.Errorf("row %v cell %d carries an escape sequence (Rule 122): %q", row[columnName], i, cell)
			}
		}
	}
	critical := sgr(theme.SeverityTextStyle("CRITICAL"))
	high := sgr(theme.SeverityTextStyle("HIGH"))
	if critical == high {
		t.Fatal("setup: CRITICAL and HIGH share a colour, the test cannot tell the two columns apart")
	}
	web := renderedRowFor(t, m, "web1")
	for what, seq := range map[string]string{"CRITICAL": critical, "HIGH": high} {
		if !strings.Contains(web, seq) {
			t.Errorf("web1 has a non-zero %s count and its row does not carry the colour of that severity", what)
		}
	}
	for _, name := range []string{"api1", "raw1"} {
		row := renderedRowFor(t, m, name)
		for what, seq := range map[string]string{"CRITICAL": critical, "HIGH": high} {
			if strings.Contains(row, seq) {
				t.Errorf("%s has nothing to flag and its row carries the %s colour: a zero and a dash are dim", name, what)
			}
		}
	}
}

// "The age of the scan is readable". Where it is said is the coder's choice (a column of its
// own, or the line of the selected row in the footer, or both): the age of the scan of the
// selected container must be readable on the screen, and it is a scan five days old.
func TestTheAgeOfTheScanIsReadable(t *testing.T) {
	cs, ids, entries := scanFixtures()
	m := scanned(t, 300, ids, entries, cs...)
	m = selectNamed(t, m, "web1")

	want := theme.TimeAgo(entries["nginx:1.27"].ScannedAt) // "5 days ago"
	screen := ansi.Strip(m.Render()) + "\n" + footerText(m, 300)
	if !strings.Contains(screen, want) {
		t.Errorf("the age of the scan (%q) is nowhere on the screen:\n%s", want, screen)
	}
	// A container whose image was never scanned says no age of a scan.
	raw := selectNamed(t, m, "raw1")
	if line := detailLine(footerText(raw, 300)); strings.Contains(line, "scan") && strings.Contains(line, "ago") {
		t.Errorf("raw1 was never scanned and its detail line says %q", line)
	}
}

// ── Criterion 3: the join is the image ID, never a tag ───────────────────────

func TestTheScanIsJoinedByImageIDAndNeverByTag(t *testing.T) {
	cases := []struct {
		name         string
		image        string // what `ps` prints for the container
		ids          map[string]string
		entries      map[string]cache.ImageScanEntry
		wantC, wantH string
	}{
		{
			name:    "the tag moved to another image since the container was created",
			image:   "nginx:1.27",
			ids:     map[string]string{"c100000000000000": idImgA},
			entries: map[string]cache.ImageScanEntry{"nginx:1.27": scanOf(idImgB, 9, 9, daysAgo(1))},
			wantC:   "-", wantH: "-",
		},
		{
			name:    "the container's image was scanned under another name",
			image:   "nginx:1.27",
			ids:     map[string]string{"c100000000000000": idImgA},
			entries: map[string]cache.ImageScanEntry{"nginx:old": scanOf(idImgA, 3, 4, daysAgo(1))},
			wantC:   "3", wantH: "4",
		},
		{
			name:    "the image ID of the container is unknown",
			image:   "nginx:1.27",
			ids:     map[string]string{},
			entries: map[string]cache.ImageScanEntry{"nginx:1.27": scanOf(idImgA, 3, 4, daysAgo(1))},
			wantC:   "-", wantH: "-",
		},
		{
			name:    "an entry written before the cache recorded the ID",
			image:   "nginx:1.27",
			ids:     map[string]string{"c100000000000000": idImgA},
			entries: map[string]cache.ImageScanEntry{"nginx:1.27": scanOf("", 3, 4, daysAgo(1))},
			wantC:   "-", wantH: "-",
		},
		{
			name:    "podman prints the ID without the sha256: prefix",
			image:   "nginx:1.27",
			ids:     map[string]string{"c100000000000000": hex64("a")},
			entries: map[string]cache.ImageScanEntry{"nginx:1.27": scanOf(idImgA, 3, 4, daysAgo(1))},
			wantC:   "3", wantH: "4",
		},
		{
			name:    "the cache holds the ID without the prefix, the engine with it",
			image:   "nginx:1.27",
			ids:     map[string]string{"c100000000000000": idImgA},
			entries: map[string]cache.ImageScanEntry{"nginx:1.27": scanOf(hex64("a"), 3, 4, daysAgo(1))},
			wantC:   "3", wantH: "4",
		},
		{
			name:    "another image has the same name and another ID",
			image:   "nginx:1.27",
			ids:     map[string]string{"c100000000000000": idImgA},
			entries: map[string]cache.ImageScanEntry{"nginx:1.27": scanOf(idImgC, 1, 1, daysAgo(1))},
			wantC:   "-", wantH: "-",
		},
		{
			name:    "a container created from an image ID (the tag is gone) is found by that ID",
			image:   hex64("a")[:12],
			ids:     map[string]string{"c100000000000000": idImgA},
			entries: map[string]cache.ImageScanEntry{"nginx:1.27": scanOf(idImgA, 6, 8, daysAgo(1))},
			wantC:   "6", wantH: "8",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := scanned(t, 300, tc.ids, tc.entries, scanContainer("c1", "web1", tc.image))
			if got := cellOf(t, m, "web1", "C"); got != tc.wantC {
				t.Errorf("C = %q, want %q", got, tc.wantC)
			}
			if got := cellOf(t, m, "web1", "H"); got != tc.wantH {
				t.Errorf("H = %q, want %q", got, tc.wantH)
			}
		})
	}
}

// Before anything is read, every cell is "-" and the table is still a table (Rule 139).
func TestBeforeTheReadsEveryScanCellIsADash(t *testing.T) {
	cs, _, _ := scanFixtures()
	m := activityModel(t, 300, cs...)
	for _, c := range cs {
		for _, title := range []string{"C", "H"} {
			if got := cellOf(t, m, c.Name, title); got != "-" {
				t.Errorf("%s: %s = %q before any read, want \"-\"", c.Name, title, got)
			}
		}
	}
}

// ── How the data arrives ─────────────────────────────────────────────────────

// A scan that ends while the user is in the Containers view (or anywhere: the router hands the
// view the message wherever the user is) fills the cells of the containers of that image, with
// the entry the message carries, joined by ID. A failed scan changes nothing.
func TestAFinishedScanFillsTheCellsAndAFailedOneChangesNothing(t *testing.T) {
	cs, ids, _ := scanFixtures()
	m := scanned(t, 300, ids, nil, cs...)
	if got := cellOf(t, m, "web1", "C"); got != "-" {
		t.Fatalf("setup: C = %q, want \"-\"", got)
	}

	failed := feed(t, m, ociresources.ImageScanFinishedMsg{ImageName: "nginx:1.27", Err: errScan})
	if got := cellOf(t, failed, "web1", "C"); got != "-" {
		t.Errorf("a failed scan changed C to %q", got)
	}

	done := feed(t, m, ociresources.ImageScanFinishedMsg{ImageName: "nginx:1.27", Entry: scanOf(idImgA, 4, 1, daysAgo(0))})
	for _, name := range []string{"web1", "twin1"} {
		if got := cellOf(t, done, name, "C"); got != "4" {
			t.Errorf("%s: C = %q after the scan, want 4", name, got)
		}
		if got := cellOf(t, done, name, "H"); got != "1" {
			t.Errorf("%s: H = %q after the scan, want 1", name, got)
		}
	}
	if got := cellOf(t, done, "raw1", "C"); got != "-" {
		t.Errorf("raw1 runs another image and C = %q after the scan of nginx", got)
	}
}

// The cache on disk is read at Init and on ctrl+r (the seam loadImageScans), and what it holds
// reaches the view as an ImageScansLoadedMsg. The scan of a container never waits on this read.
func TestTheScanCacheIsReadAtInitAndOnRefresh(t *testing.T) {
	testutil.FastTimers(t, &refreshInterval)
	t.Setenv("PATH", t.TempDir()) // the list Init asks for finds no engine
	reads := 0
	want := map[string]cache.ImageScanEntry{"nginx:1.27": scanOf(idImgA, 2, 5, daysAgo(5))}
	previous := loadImageScans
	loadImageScans = func() map[string]cache.ImageScanEntry { reads++; return want }
	t.Cleanup(func() { loadImageScans = previous })

	loaded := func(cmd tea.Cmd) (ImageScansLoadedMsg, bool) {
		for _, msg := range testutil.Msgs(cmd) {
			if l, ok := msg.(ImageScansLoadedMsg); ok {
				return l, true
			}
		}
		return ImageScansLoadedMsg{}, false
	}

	m := newTestModel(t)
	msg, ok := loaded(m.Init())
	if !ok {
		t.Fatal("Init reads no scan cache: the columns would stay at \"-\" until a scan ends")
	}
	if len(msg.Entries) != 1 || msg.Entries["nginx:1.27"].Critical != 2 {
		t.Errorf("the message carries %+v, want what the seam read", msg.Entries)
	}

	before := reads
	_, cmd := step(t, m, testutil.Key("ctrl+r"))
	if _, ok := loaded(cmd); !ok {
		t.Error("ctrl+r does not read the scan cache again")
	}
	if reads <= before {
		t.Error("ctrl+r did not go through the loadImageScans seam")
	}
}

// ── No engine call per row ───────────────────────────────────────────────────

// The image IDs come from ONE engine read for the whole list, issued when the set of containers
// changes, not on every two-second refresh and never once per row.
func TestTheImageIDsAreReadOnceForTheWholeList(t *testing.T) {
	var calls [][]string
	previous := containerImageIDs
	containerImageIDs = func(ids []string) map[string]string {
		calls = append(calls, append([]string(nil), ids...))
		out := map[string]string{}
		for _, id := range ids {
			out[id] = idImgA
		}
		return out
	}
	t.Cleanup(func() { containerImageIDs = previous })

	cs, _, _ := scanFixtures()
	m := activityModel(t, 200)
	m, cmd := step(t, m, ContainersListMsg{Containers: cs})
	var answer *ContainerImageIDsMsg
	for _, msg := range testutil.Msgs(cmd) {
		if got, ok := msg.(ContainerImageIDsMsg); ok {
			answer = &got
		}
	}
	if len(calls) != 1 {
		t.Fatalf("%d engine reads for a list of %d containers, want exactly one", len(calls), len(cs))
	}
	if len(calls[0]) != len(cs) {
		t.Errorf("the read was asked about %v, want the %d containers of the list", calls[0], len(cs))
	}
	if answer == nil {
		t.Fatal("the read produced no ContainerImageIDsMsg")
	}
	if len(answer.IDs) != len(cs) {
		t.Errorf("the message carries %d IDs, want %d", len(answer.IDs), len(cs))
	}

	// The same containers again (the 2 s refresh): nothing is asked.
	_, cmd = step(t, m, ContainersListMsg{Containers: cs})
	for _, msg := range testutil.Msgs(cmd) {
		if _, ok := msg.(ContainerImageIDsMsg); ok {
			t.Error("an unchanged list read the image IDs again")
		}
	}
	if len(calls) != 1 {
		t.Errorf("an unchanged list made %d engine reads in all, want 1", len(calls))
	}

	// One more container: one more read, whatever the number of rows.
	more := append(append([]docker.Container(nil), cs...), scanContainer("c9", "new1", "nginx:1.27"))
	_, cmd = step(t, m, ContainersListMsg{Containers: more})
	testutil.Msgs(cmd)
	if len(calls) != 2 {
		t.Errorf("a new container made %d engine reads in all, want 2", len(calls))
	}
}

// A read that fails (nil) leaves every image ID unknown: dashes, no crash, and a later answer
// fills the cells in.
func TestAFailedImageIDReadLeavesDashesAndALaterOneFillsThem(t *testing.T) {
	cs, ids, entries := scanFixtures()
	m := scanned(t, 300, nil, entries, cs...)
	if got := cellOf(t, m, "web1", "C"); got != "-" {
		t.Fatalf("C = %q with no image ID known, want \"-\"", got)
	}
	m = feed(t, m, ContainerImageIDsMsg{IDs: ids})
	if got := cellOf(t, m, "web1", "C"); got != "2" {
		t.Errorf("C = %q once the IDs arrived, want 2", got)
	}
}
