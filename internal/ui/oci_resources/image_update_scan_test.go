package ociresources

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/imageupdate"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/trust"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// DEVDESK-975. After `G` replaced an image by another that carries the same name, the views showed
// the scan of the OLD image. Rows read an entry by the ID it records (OC-46), which is right for an
// entry that has an ID and silent for one that has none (written before OC-46, or by a rescan from
// :sec). `G` holds the proof the name designated the old ID just before the pull, so after a pull
// that changed the image it STAMPS that ID into the entry cached under the old name, when that
// entry has none. It deletes nothing: the entry and the full result stay on disk, hidden.
//
// What the tests hold: the stamp happens once, before the removal, only for a pull that replaced the
// image; it reaches the model (Update, Rule 110) and the disk; a stamp that fails fails nothing; the
// row of the new image is not scanned, in this session and after a restart; and a scan of the new
// image shows its counters.

// isolateScanHome gives the test a HOME of its own: the stamp writes ~/.devdesk/cache and the test
// reads it back byte for byte. The package shares one HOME otherwise.
func isolateScanHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

const (
	oldFull   = "sha256:aaaaaaaaaaaa00000000000000000000000000000000000000000000000000aa"
	freshFull = "sha256:cccccccccccc00000000000000000000000000000000000000000000000000cc"
)

var (
	newBuildFacts = func() imageupdate.Facts { return imageupdate.Facts{CheckedAt: time.Now(), Digest: "sha256:new"} }
	freshAlpine   = docker.Image{ID: "cccccccccccc", Repository: "alpine", Tag: "latest"}
)

// seedScan writes what a scan leaves: the entry of the index and the full report.
func seedScan(t *testing.T, name string, entry cache.ImageScanEntry) {
	t.Helper()
	c, err := cache.NewImageScanCache()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Set(name, entry); err != nil {
		t.Fatal(err)
	}
	if err := cache.SaveImageScanResult(name, &scan.Result{Target: name, Counts: scan.SeverityCounts{Critical: entry.Critical}}); err != nil {
		t.Fatal(err)
	}
}

func diskEntry(t *testing.T, name string) *cache.ImageScanEntry {
	t.Helper()
	c, err := cache.NewImageScanCache()
	if err != nil {
		t.Fatal(err)
	}
	return c.Get(name)
}

func indexBytes(t *testing.T, home string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, ".devdesk", "cache", "image-scans.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// scannedAlpine is the Images tab holding alpine:latest, its scan cache as the disk has it, and a
// registry answer that says a new build exists.
func scannedAlpine(t *testing.T) Model {
	t.Helper()
	m := onImage(t, alpineOld, newBuildFacts())
	loaded, ok := run(t, loadScanCache()).(ScanCacheLoadedMsg)
	if !ok {
		t.Fatal("loadScanCache produced no ScanCacheLoadedMsg")
	}
	return feed(t, m, loaded)
}

// neverScannedCells is what a row that nobody scanned shows in every scan column: the row of the
// replaced tag must show exactly that.
func neverScannedCells(t *testing.T, row imageRow) {
	t.Helper()
	if row.Scanned {
		t.Errorf("the row of %s reads as scanned: %+v", row.RawName, row.Entry)
	}
	blank := imageRow{Image: row.Image, RawName: row.RawName}
	for _, title := range []string{"C", "H", "M", "L", "Secrets", "Scanned"} {
		col := imageColByTitle(t, title)
		if got, want := col.Cell(row), col.Cell(blank); got != want {
			t.Errorf("column %s of %s reads %q, want %q, what an image nobody scanned shows", title, row.RawName, got, want)
		}
	}
}

// ── The stamp ────────────────────────────────────────────────────────────────

func TestANewBuildMarksTheScanOfTheReplacedImageThatHadNoID(t *testing.T) {
	isolateScanHome(t)
	seedScan(t, "alpine:latest", cache.ImageScanEntry{Critical: 3, High: 1, ScannedAt: at(1)})
	e := &engineStub{newID: freshFull, realClaim: true}
	stubEngine(t, e)
	m := scannedAlpine(t)
	if row := m.imageRows()[0]; !row.Scanned {
		t.Fatalf("setup: the replaced image must read as scanned before G: %+v", row)
	}

	done := runUpdate(t, m)

	if done.Stamped != alpineOld.ID {
		t.Errorf("Stamped = %q, want the ID of the replaced image %q", done.Stamped, alpineOld.ID)
	}
	// The stamp comes after the pull and BEFORE the removal: the old image is still the proof.
	want := []string{"ps aaaaaaaaaaaa", "pull alpine:latest", "claim alpine:latest aaaaaaaaaaaa", "rmi aaaaaaaaaaaa"}
	if !slices.Equal(e.timeline, want) {
		t.Errorf("timeline = %v, want %v", e.timeline, want)
	}
	if !slices.Equal(e.calls, []string{"ps aaaaaaaaaaaa", "pull alpine:latest", "rmi aaaaaaaaaaaa"}) {
		t.Errorf("engine calls = %v: the stamp is not an engine call", e.calls)
	}

	disk := diskEntry(t, "alpine:latest")
	if disk == nil || disk.ImageID != alpineOld.ID || disk.Critical != 3 || disk.High != 1 {
		t.Errorf("the entry on disk is %+v, want the old counts and the ID %s", disk, alpineOld.ID)
	}
	if _, err := cache.LoadImageScanResult("alpine:latest"); err != nil {
		t.Errorf("the full report of the old image was deleted: %v", err)
	}

	// Update, not the Cmd, changes the model (Rule 110).
	m = feed(t, m, done)
	if got := m.scanCache["alpine:latest"].ImageID; got != alpineOld.ID {
		t.Errorf("the model's entry records %q, want the stamp %q", got, alpineOld.ID)
	}
	m = feed(t, m, ImagesListMsg{Images: []docker.Image{freshAlpine}})
	rows := m.imageRows()
	if len(rows) != 1 {
		t.Fatalf("%d rows, want the one of the new image", len(rows))
	}
	neverScannedCells(t, rows[0])
	if n := m.unscannedCount(); n != 1 {
		t.Errorf("unscannedCount = %d, want 1: the new image counts among the unscanned", n)
	}
	if _, ok := m.browserScanCache()["alpine:latest"]; ok {
		t.Error("the registry browser would read the scan of the old image under the tag the new one carries")
	}
}

// A1, A2 and A4 together, for an entry with and without an ID: whatever the entry recorded, the row
// of the new image shows nothing and counts among the unscanned.
func TestAfterGTheRowOfTheReplacedTagIsUnscannedWhateverTheEntryRecorded(t *testing.T) {
	for name, entry := range map[string]cache.ImageScanEntry{
		"an entry without an ID": {Critical: 3, ScannedAt: at(1)},
		"an entry with the ID":   {ImageID: oldFull, Critical: 3, ScannedAt: at(1)},
	} {
		t.Run(name, func(t *testing.T) {
			isolateScanHome(t)
			seedScan(t, "alpine:latest", entry)
			stubEngine(t, &engineStub{newID: freshFull, realClaim: true})
			m := scannedAlpine(t)

			m = feed(t, m, runUpdate(t, m), ImagesListMsg{Images: []docker.Image{freshAlpine}})

			neverScannedCells(t, m.imageRows()[0])
			if n := m.unscannedCount(); n != 1 {
				t.Errorf("unscannedCount = %d, want 1", n)
			}
		})
	}
}

// A newer patch is another name: the new row has no scan, and the old name has no row.
func TestAnUpdateToANewTagLeavesTheNewRowUnscannedAndTheOldTagWithoutARow(t *testing.T) {
	isolateScanHome(t)
	seedScan(t, "node:20.11.1", cache.ImageScanEntry{Critical: 2, ScannedAt: at(1)})
	stubEngine(t, &engineStub{newID: "sha256:dddddddddddd", realClaim: true})
	node := docker.Image{ID: "eeeeeeeeeeee", Repository: "node", Tag: "20.11.1", RepoDigests: []string{"node@sha256:n"}}
	m := onImage(t, node, imageupdate.Facts{CheckedAt: time.Now(), Digest: "sha256:n", NewerPatch: "20.11.4"})
	loaded := run(t, loadScanCache()).(ScanCacheLoadedMsg)
	m = feed(t, m, loaded)

	m = feed(t, m, runUpdate(t, m), ImagesListMsg{Images: []docker.Image{{ID: "dddddddddddd", Repository: "node", Tag: "20.11.4"}}})

	rows := m.imageRows()
	if len(rows) != 1 || rows[0].RawName != "node:20.11.4" {
		t.Fatalf("rows = %+v, want the one row of node:20.11.4", rows)
	}
	neverScannedCells(t, rows[0])
	if n := m.unscannedCount(); n != 1 {
		t.Errorf("unscannedCount = %d, want 1", n)
	}
}

func TestANewBuildLeavesAnEntryThatRecordsAnIDAlone(t *testing.T) {
	home := isolateScanHome(t)
	seedScan(t, "alpine:latest", cache.ImageScanEntry{ImageID: oldFull, Critical: 3, ScannedAt: at(1)})
	before := indexBytes(t, home)
	e := &engineStub{newID: freshFull, realClaim: true}
	stubEngine(t, e)
	m := scannedAlpine(t)

	done := runUpdate(t, m)

	if done.Stamped != "" {
		t.Errorf("Stamped = %q, want nothing: the entry already says which image it describes", done.Stamped)
	}
	if !bytes.Equal(before, indexBytes(t, home)) {
		t.Error("the index of image scans was rewritten for an entry that records its ID")
	}
	m = feed(t, m, done)
	if got := m.scanCache["alpine:latest"].ImageID; got != oldFull {
		t.Errorf("the model's entry records %q, want it left as %q", got, oldFull)
	}
}

// A3: the pull brought the same image, nothing was replaced, nothing is marked, the row keeps its scan.
func TestAnUnchangedPullMarksNothing(t *testing.T) {
	home := isolateScanHome(t)
	seedScan(t, "alpine:latest", cache.ImageScanEntry{Critical: 3, ScannedAt: at(1)})
	before := indexBytes(t, home)
	e := &engineStub{newID: "sha256:aaaaaaaaaaaa1234", realClaim: true}
	stubEngine(t, e)
	m := scannedAlpine(t)

	done := runUpdate(t, m)

	if !done.Unchanged || done.Stamped != "" || len(e.claims) != 0 {
		t.Errorf("done = %+v, claims = %v, want an unchanged pull that stamped nothing", done, e.claims)
	}
	if !bytes.Equal(before, indexBytes(t, home)) {
		t.Error("the index of image scans changed for a pull that replaced nothing")
	}
	m = feed(t, m, done, ImagesListMsg{Images: []docker.Image{alpineOld}})
	row := m.imageRows()[0]
	if !row.Scanned || row.Entry.Critical != 3 {
		t.Errorf("the row reads %+v (scanned %v), want its scan kept", row.Entry, row.Scanned)
	}
	if n := m.unscannedCount(); n != 0 {
		t.Errorf("unscannedCount = %d, want 0", n)
	}
}

func TestAFailedOrRefusedPullMarksNothing(t *testing.T) {
	t.Run("a pull that fails", func(t *testing.T) {
		isolateScanHome(t)
		e := &engineStub{pullErr: errors.New("denied"), realClaim: true}
		stubEngine(t, e)
		m := onImage(t, alpineOld, newBuildFacts())

		done := runUpdate(t, m)

		if done.Err == nil || done.Stamped != "" || len(e.claims) != 0 {
			t.Errorf("done = %+v, claims = %v, want a failure that stamped nothing", done, e.claims)
		}
	})
	t.Run("a pull the signature check refused", func(t *testing.T) {
		isolateScanHome(t)
		_, done, e := updateThroughTheCmd(t, trust.IdentityMismatch, "registry.example.com/api:v2", imageFixtures()[0])

		if !isBlocked(done.Err) || done.Stamped != "" || len(e.claims) != 0 {
			t.Errorf("done = %+v, claims = %v, want a refusal that stamped nothing", done, e.claims)
		}
	})
}

func TestAnImageInUseIsNotMarked(t *testing.T) {
	isolateScanHome(t)
	e := &engineStub{users: []string{"web"}, realClaim: true}
	stubEngine(t, e)
	m := onImage(t, alpineOld, newBuildFacts())

	done := runUpdate(t, m)

	if len(done.InUse) == 0 || done.Stamped != "" || len(e.claims) != 0 {
		t.Errorf("done = %+v, claims = %v, want a refusal that stamped nothing", done, e.claims)
	}
}

// The stamp is bookkeeping: failing to write it must not turn a good update into a failed one.
func TestAMarkThatFailsDoesNotFailTheUpdate(t *testing.T) {
	isolateScanHome(t)
	e := &engineStub{newID: freshFull, claimErr: errors.New("disk full")}
	stubEngine(t, e)
	m := onImage(t, alpineOld, newBuildFacts())

	done := runUpdate(t, m)

	if done.Err != nil || done.Stamped != "" {
		t.Errorf("done = %+v, want an update that went through with nothing stamped", done)
	}
	if !slices.Contains(e.calls, "rmi aaaaaaaaaaaa") {
		t.Errorf("calls = %v: the old image must still be removed", e.calls)
	}
	m = feed(t, m, done)
	// The update went through, but the user is told the old scan may still show on the new image.
	if !strings.Contains(m.footer.Text(), "Updated alpine:latest") || !strings.Contains(m.footer.Text(), "old image removed") ||
		!strings.Contains(m.footer.Text(), "could not be marked: scan it again") ||
		m.footer.Level() != sharedcomponents.LevelWarning {
		t.Errorf("footer = %q (level %v), want Updated ... — old image removed, with the Warn that the scan could not be marked", m.footer.Text(), m.footer.Level())
	}
}

// A stamp that cannot be told apart from "nothing to mark" says nothing: an image nobody scanned,
// or an entry that already records its ID, has no old scan to hide.
func TestAMarkThatHadNothingToMarkSaysNothing(t *testing.T) {
	for name, seed := range map[string]func(t *testing.T){
		"an image nobody scanned": func(t *testing.T) {},
		"an entry that records its ID": func(t *testing.T) {
			seedScan(t, "alpine:latest", cache.ImageScanEntry{ImageID: oldFull, Critical: 3, ScannedAt: at(1)})
		},
	} {
		t.Run(name, func(t *testing.T) {
			isolateScanHome(t)
			seed(t)
			stubEngine(t, &engineStub{newID: freshFull, realClaim: true})
			m := onImage(t, alpineOld, newBuildFacts())

			m = feed(t, m, runUpdate(t, m))

			if m.footer.Level() != sharedcomponents.LevelInfo || strings.Contains(m.footer.Text(), "marked") {
				t.Errorf("footer = %q (level %v), want the plain Info", m.footer.Text(), m.footer.Level())
			}
		})
	}
}

// The mark the cache refuses to write (the entry has no ID and the ID of the replaced image is not
// an image ID) is a mark that failed, not nothing to mark.
func TestAMarkTheCacheRefusesIsSaidAsAFailure(t *testing.T) {
	isolateScanHome(t)
	seedScan(t, "alpine:latest", cache.ImageScanEntry{Critical: 3, ScannedAt: at(1)})
	stubEngine(t, &engineStub{newID: freshFull, realClaim: true})
	badID := alpineOld
	badID.ID = "not-an-id"
	m := onImage(t, badID, newBuildFacts())

	m = feed(t, m, runUpdate(t, m))

	if m.footer.Level() != sharedcomponents.LevelWarning || !strings.Contains(m.footer.Text(), "could not be marked: scan it again") {
		t.Errorf("footer = %q (level %v), want the Warn that the scan could not be marked", m.footer.Text(), m.footer.Level())
	}
}

// ── What stays true ──────────────────────────────────────────────────────────

// A4: the mark is on disk, so a view built after a restart reads it.
func TestAfterARestartTheMarkedScanStaysHidden(t *testing.T) {
	isolateScanHome(t)
	seedScan(t, "alpine:latest", cache.ImageScanEntry{Critical: 3, ScannedAt: at(1)})
	stubEngine(t, &engineStub{newID: freshFull, realClaim: true})
	m := scannedAlpine(t)
	runUpdate(t, m)

	restarted := feed(t, newTestModel(t), ImagesListMsg{Images: []docker.Image{freshAlpine}})
	loaded, ok := run(t, loadScanCache()).(ScanCacheLoadedMsg)
	if !ok {
		t.Fatal("loadScanCache produced no ScanCacheLoadedMsg")
	}
	restarted = feed(t, restarted, loaded)

	rows := restarted.imageRows()
	if len(rows) != 1 {
		t.Fatalf("%d rows after the restart", len(rows))
	}
	neverScannedCells(t, rows[0])
	if n := restarted.unscannedCount(); n != 1 {
		t.Errorf("unscannedCount after the restart = %d, want 1", n)
	}
}

// A8: the mark is not a tombstone. A scan of the image the tag names now shows its counters, in this
// session and after a restart.
func TestAScanOfTheCurrentImageAfterAnUpdateShowsItsCounters(t *testing.T) {
	isolateScanHome(t)
	installFakeTrivy(t, trivyReport)
	seedScan(t, "alpine:latest", cache.ImageScanEntry{Critical: 7, ScannedAt: at(1)})
	stubEngine(t, &engineStub{newID: freshFull, realClaim: true})
	m := scannedAlpine(t)
	m = feed(t, m, runUpdate(t, m), ImagesListMsg{Images: []docker.Image{freshAlpine}})
	m.config.Scan.Categories = vulnScan().Categories

	_, cmd := step(t, m, testutil.Key(keymap.Scan))
	start, ok := testutil.MsgOf[jobs.StartMsg](cmd)
	if !ok {
		t.Fatalf("S produced %T, want the scan of the new image", testutil.Msg(cmd))
	}
	var finished ImageScanFinishedMsg
	for _, msg := range testutil.Msgs(start.Work("")) {
		if f, ok := msg.(ImageScanFinishedMsg); ok {
			finished = f
		}
	}
	if finished.Err != nil || finished.ImageName != "alpine:latest" {
		t.Fatalf("the scan finished with %+v", finished)
	}
	m = feed(t, m, finished)

	row := m.imageRows()[0]
	if !row.Scanned || row.Entry.Critical != 1 || row.Entry.High != 2 {
		t.Errorf("the row reads %+v (scanned %v), want the counters of the new scan (1 critical, 2 high)", row.Entry, row.Scanned)
	}
	if n := m.unscannedCount(); n != 0 {
		t.Errorf("unscannedCount = %d, want 0", n)
	}

	restarted := feed(t, newTestModel(t), ImagesListMsg{Images: []docker.Image{freshAlpine}})
	restarted = feed(t, restarted, run(t, loadScanCache()))
	if row := restarted.imageRows()[0]; !row.Scanned || row.Entry.Critical != 1 {
		t.Errorf("after a restart the row reads %+v (scanned %v), want the new scan", row.Entry, row.Scanned)
	}
}
