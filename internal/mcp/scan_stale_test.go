package mcp

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/scan"
)

// DEVDESK-975. After `G` pulled a tag again, the entry cached under the tag describes the image the
// tag named BEFORE. The server reads the same cache as :sec and the dashboard and follows the same
// rule: an entry is the scan of the image its name designates now, or it is hidden, never deleted
// (this server writes nothing). The enumeration that cannot be read keeps everything.

const (
	oldImage = "sha256:aaaaaaaaaaaa00000000000000000000000000000000000000000000000000aa"
	newImage = "sha256:bbbbbbbbbbbb00000000000000000000000000000000000000000000000000bb"
)

// stubImageIndex makes the daemon answer with exactly this index (or fail, known false) and list
// exactly these images, and counts how often the enumeration was asked.
func stubImageIndex(t *testing.T, index docker.ImageIndex, known bool, images ...docker.Image) *int {
	t.Helper()
	asked := new(int)
	swapImageNames(t, func() (docker.ImageIndex, bool) { *asked++; return index, known })
	swapListImages(t, func() ([]docker.Image, error) { return images, nil })
	return asked
}

// storedScan puts the entry AND the full result of one image on disk, as a scan does.
func storedScan(t *testing.T, name string, entry cache.ImageScanEntry) {
	t.Helper()
	storeImageEntry(t, name, entry)
	storeImageResult(t, name, &scan.Result{
		Target:   name,
		Counts:   scan.SeverityCounts{Critical: entry.Critical},
		Findings: []scan.Finding{{ID: "CVE-1", Severity: "CRITICAL", Source: scan.SourceTrivy}},
	})
}

// The reported case, end to end for scan_inventory.
func TestAnImageWhoseTagMovedSinceItsScanIsNotListed(t *testing.T) {
	fakeCacheHome(t)
	storeImageEntry(t, "nginx:1.27", cache.ImageScanEntry{ImageID: oldImage, Critical: 3})
	storeImageEntry(t, "web:1", cache.ImageScanEntry{ImageID: newImage, Critical: 1})
	stubImageIndex(t, docker.ImageIndex{"nginx:1.27": {newImage}, "web:1": {newImage}}, true)

	var out scanInventoryOut
	callTool(t, connect(t, testEnv(nil)), "scan_inventory", nil, &out)

	if len(out.Targets) != 1 || out.Targets[0].Name != "web:1" {
		t.Errorf("the inventory holds %+v, want only web:1: nginx:1.27 names another image than the one scanned", out.Targets)
	}
}

func TestScanResultRefusesTheScanOfAnImageTheNameNoLongerNames(t *testing.T) {
	fakeCacheHome(t)
	storedScan(t, "nginx:1.27", cache.ImageScanEntry{ImageID: oldImage, Critical: 3})
	index := docker.ImageIndex{"nginx:1.27": {oldImage}}
	stubImageIndex(t, index, true)

	// The control: while the tag names the scanned image, the result is served. Without it the
	// refusal below could be a fixture that was never readable.
	var served scanResultOut
	callTool(t, connect(t, testEnv(nil)), "scan_result", map[string]any{"target": "nginx:1.27"}, &served)
	if served.Critical != 3 {
		t.Fatalf("setup: the result of the current image is not served: %+v", served)
	}

	index["nginx:1.27"] = []string{newImage} // `G` pulled the tag again
	refused := callToolExpectingError(t, connect(t, testEnv(nil)), "scan_result", map[string]any{"target": "nginx:1.27"})

	// The sentence of a target nobody scanned, unchanged: scan_inventory lists what there is.
	unknown := callToolExpectingError(t, connect(t, testEnv(nil)), "scan_result", map[string]any{"target": "never:scanned"})
	if want := strings.ReplaceAll(unknown, "never:scanned", "nginx:1.27"); refused != want {
		t.Errorf("the refusal reads %s, want the existing sentence %s", refused, want)
	}
}

func TestScanResultServesTheScanWhenTheImagesCannotBeListed(t *testing.T) {
	fakeCacheHome(t)
	storedScan(t, "nginx:1.27", cache.ImageScanEntry{ImageID: oldImage, Critical: 3})
	stubImageIndex(t, nil, false)

	var out scanResultOut
	callTool(t, connect(t, testEnv(nil)), "scan_result", map[string]any{"target": "nginx:1.27"}, &out)

	if out.Critical != 3 {
		t.Errorf("scan_result = %+v, want the stored scan: a daemon that cannot be asked is not a tag that moved", out)
	}
}

// Only an image entry costs an enumeration: a repository path never reaches the daemon.
func TestScanResultStillServesARepository(t *testing.T) {
	fakeCacheHome(t)
	repo := existingDir(t)
	storeWorkspaceEntry(t, "work", repo, cache.WorkspaceScanEntry{RepoPath: repo, Critical: 2})
	if err := cache.SaveWorkspaceScanResult(repo, &scan.Result{
		Target: repo, Counts: scan.SeverityCounts{Critical: 2},
		Findings: []scan.Finding{{ID: "CVE-1", Severity: "CRITICAL", Source: scan.SourceTrivy}},
	}); err != nil {
		t.Fatal(err)
	}
	asked := stubImageIndex(t, docker.ImageIndex{}, true)

	var out scanResultOut
	callTool(t, connect(t, testEnv(nil)), "scan_result", map[string]any{"target": repo}, &out)

	if out.TargetKind != kindRepository || out.Critical != 2 {
		t.Errorf("scan_result = %+v, want the repository's scan", out)
	}
	if *asked != 0 {
		t.Errorf("the daemon was asked %d times for a repository target", *asked)
	}
}

// images_list: the Scanned flag follows the rule of the inventory, so an image whose tag moved is
// not "scanned" for a scan of another image.
func TestImagesListSaysUnscannedForAnImageWhoseTagMovedSinceItsScan(t *testing.T) {
	fakeCacheHome(t)
	storeImageEntry(t, "nginx:1.27", cache.ImageScanEntry{ImageID: oldImage, Critical: 3})
	storeImageEntry(t, "web:1", cache.ImageScanEntry{ImageID: newImage, Critical: 1})
	stubImageIndex(t, docker.ImageIndex{"nginx:1.27": {newImage}, "web:1": {newImage}}, true,
		docker.Image{ID: newImage, Repository: "nginx", Tag: "1.27"},
		docker.Image{ID: newImage, Repository: "web", Tag: "1"},
	)

	var out imagesListOut
	callTool(t, connect(t, testEnv(nil)), "images_list", nil, &out)

	byRef := map[string]imageOut{}
	for _, img := range out.Images {
		byRef[img.Reference] = img
	}
	if byRef["nginx:1.27"].Scanned {
		t.Error("nginx:1.27 is reported scanned, for the scan of the image the tag named before")
	}
	if !byRef["web:1"].Scanned {
		t.Error("web:1 is reported unscanned although its entry records the image it names")
	}
}

// A scan a container asked for is cached under the short ID of its image (OC-46), and the image
// may carry any tag: it is scanned.
func TestImagesListCountsTheScanAContainerAskedFor(t *testing.T) {
	fakeCacheHome(t)
	storeImageEntry(t, "aaaaaaaaaaaa", cache.ImageScanEntry{ImageID: oldImage, Critical: 2})
	stubImageIndex(t, docker.ImageIndex{"nginx:1.27": {oldImage}, "aaaaaaaaaaaa": {oldImage}}, true,
		docker.Image{ID: oldImage, Repository: "nginx", Tag: "1.27"},
	)

	var out imagesListOut
	callTool(t, connect(t, testEnv(nil)), "images_list", nil, &out)

	if len(out.Images) != 1 || !out.Images[0].Scanned {
		t.Errorf("images_list = %+v, want nginx:1.27 scanned through the entry cached under its short ID", out.Images)
	}
}

// It hides, it never deletes: this server writes nothing, whatever it refuses to show.
func TestTheMCPServerHidesAStaleScanAndDeletesNothing(t *testing.T) {
	home := fakeCacheHome(t)
	storedScan(t, "nginx:1.27", cache.ImageScanEntry{ImageID: oldImage, Critical: 3})
	stubImageIndex(t, docker.ImageIndex{"nginx:1.27": {newImage}}, true,
		docker.Image{ID: newImage, Repository: "nginx", Tag: "1.27"})
	index := filepath.Join(home, ".devdesk", "cache", "image-scans.json")
	result := filepath.Join(home, ".devdesk", "cache", "image-results", fmt.Sprintf("%x.json", sha256.Sum256([]byte("nginx:1.27"))))
	indexBefore, resultBefore := mustRead(t, index), mustRead(t, result)

	cs := connect(t, testEnv(nil))
	var inv scanInventoryOut
	callTool(t, cs, "scan_inventory", nil, &inv)
	callToolExpectingError(t, cs, "scan_result", map[string]any{"target": "nginx:1.27"})
	var list imagesListOut
	callTool(t, cs, "images_list", nil, &list)

	if len(inv.Targets) != 0 {
		t.Fatalf("setup: the stale scan is still listed: %+v", inv.Targets)
	}
	if !bytes.Equal(indexBefore, mustRead(t, index)) {
		t.Error("the index of image scans changed: hiding a scan must not rewrite it")
	}
	if !bytes.Equal(resultBefore, mustRead(t, result)) {
		t.Error("the stored result changed or vanished: hiding a scan must not delete it")
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// An index that cannot be read cannot say whether the tag moved: scan_inventory lists nothing in that
// case, and scan_result does not serve a report it could not check (fail closed).
func TestScanResultRefusesAReportWhenTheIndexCannotBeRead(t *testing.T) {
	home := fakeCacheHome(t)
	storedScan(t, "nginx:1.27", cache.ImageScanEntry{ImageID: oldImage, Critical: 3})
	stubImageIndex(t, docker.ImageIndex{"nginx:1.27": {oldImage}}, true)
	index := filepath.Join(home, ".devdesk", "cache", "image-scans.json")
	var served scanResultOut
	callTool(t, connect(t, testEnv(nil)), "scan_result", map[string]any{"target": "nginx:1.27"}, &served)
	if served.Critical != 3 {
		t.Fatalf("setup: the report is not served with a readable index: %+v", served)
	}
	if err := os.WriteFile(index, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	refused := callToolExpectingError(t, connect(t, testEnv(nil)), "scan_result", map[string]any{"target": "nginx:1.27"})

	unknown := callToolExpectingError(t, connect(t, testEnv(nil)), "scan_result", map[string]any{"target": "never:scanned"})
	if want := strings.ReplaceAll(unknown, "never:scanned", "nginx:1.27"); refused != want {
		t.Errorf("the refusal reads %s, want the existing sentence %s", refused, want)
	}
}
