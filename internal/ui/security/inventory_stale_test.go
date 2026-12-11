package security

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
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The inventory is the two scan caches, and a cache outlives what it describes:
// D on an image, P, D on a repository, and any docker rmi or rm -rf outside the
// application all leave an entry naming something that is gone. The load
// reconciles rather than each of those cascading — one rule against four
// callers, one of which (the outside world) cannot call anything.

func TestAnImageStillPulledIsKept(t *testing.T) {
	images := docker.ImageIndex{"nginx:1.27": {"sha256:" + strings.Repeat("a", 64)}}

	if cache.ImageGone("nginx:1.27", images, true) {
		t.Error("an image the daemon lists was dropped")
	}
}

func TestAnImageThatIsGoneIsDropped(t *testing.T) {
	images := docker.ImageIndex{"nginx:1.27": {"sha256:" + strings.Repeat("a", 64)}}

	if !cache.ImageGone("vsc-discours-f6f52be:latest", images, true) {
		t.Error("an image the daemon does not list survived the reconciliation")
	}
}

// The guard the whole design rests on: "Docker is not running" and "the image is
// gone" are the same silence, and reading the first as the second would empty
// the inventory of every image the moment the daemon stops.
func TestNothingIsDroppedWhenTheImagesCannotBeListed(t *testing.T) {
	if cache.ImageGone("anything:1.0", nil, false) {
		t.Error("a failed enumeration dropped an image, so a stopped daemon reads as a deletion")
	}
}

// An empty listing is an answer, not a failure: a machine with no images has no
// image targets.
func TestAnEmptyListingDropsEveryImage(t *testing.T) {
	if !cache.ImageGone("nginx:1.27", docker.ImageIndex{}, true) {
		t.Error("an image survived a listing that succeeded and named nothing")
	}
}

func TestARepositoryThatIsGoneIsDropped(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "deleted-repo")

	if !cache.RepositoryGone(missing) {
		t.Errorf("%q does not exist and was not reported gone", missing)
	}
}

func TestAnExistingRepositoryIsKept(t *testing.T) {
	dir := gitrepo.NotARepository(t)

	if cache.RepositoryGone(dir) {
		t.Errorf("%q exists and was reported gone", dir)
	}
}

// A file that cannot be read is not a file that is absent. Only os.IsNotExist
// removes a row; anything else keeps it, because "I could not look" is not an
// answer about what is there.
func TestAPathThatCannotBeReadIsKept(t *testing.T) {
	// A path under a *file* answers ENOTDIR rather than ENOENT on Unix, and
	// ERROR_DIRECTORY on Windows — either way, not a definite absence.
	file := filepath.Join(t.TempDir(), "regular-file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	under := filepath.Join(file, "child")

	if _, err := os.Stat(under); err == nil {
		t.Skip("this platform resolves a path under a file")
	} else if os.IsNotExist(err) {
		t.Skip("this platform reports a path under a file as absent")
	}

	if cache.RepositoryGone(under) {
		t.Errorf("%q could not be read and was reported gone", under)
	}
}

// The reported case, end to end: an image deleted after its scan keeps its
// cache entry, and the inventory listed it forever.
func TestAnImageDeletedSinceItsScanLeavesTheInventory(t *testing.T) {
	const deleted = "vsc-discours-f6f52be-uid:latest"
	images, err := cache.NewImageScanCache()
	if err != nil {
		t.Fatalf("open image cache: %v", err)
	}
	if err := images.Set(deleted, cache.ImageScanEntry{Critical: 1}); err != nil {
		t.Fatalf("cache an image scan: %v", err)
	}
	t.Cleanup(func() { _ = images.Delete(deleted) })
	pulled(t, "nginx:1.27")

	for _, target := range loadedTargets(t) {
		if target.Name == deleted {
			t.Fatalf("the inventory still lists %q, which no longer exists", deleted)
		}
	}

	// Hidden, not deleted. Dropping the entry would make a transient answer —
	// a daemon that came back with a shorter list, a share not yet mounted —
	// destroy a scan result nobody asked to purge. `A` only rescans the rows
	// that are there, so a hidden entry costs nothing while it waits.
	images.Reload()
	if entry := images.Get(deleted); entry == nil {
		t.Error("the cache entry was deleted; hiding a row must not destroy what it described")
	}
}

// The same entry, with the daemon unreachable: it comes back, because "I could
// not ask" is not "it is gone".
func TestAStoppedDaemonHidesNothing(t *testing.T) {
	const scanned = "registry.test/still-there:1"
	images, err := cache.NewImageScanCache()
	if err != nil {
		t.Fatalf("open image cache: %v", err)
	}
	if err := images.Set(scanned, cache.ImageScanEntry{Critical: 1}); err != nil {
		t.Fatalf("cache an image scan: %v", err)
	}
	t.Cleanup(func() { _ = images.Delete(scanned) })

	previous := docker.ImageNames
	docker.ImageNames = func() (docker.ImageIndex, bool) { return nil, false }
	t.Cleanup(func() { docker.ImageNames = previous })

	found := false
	for _, target := range loadedTargets(t) {
		if target.Name == scanned {
			found = true
		}
	}
	if !found {
		t.Errorf("%q vanished because the daemon could not be reached", scanned)
	}
}

// ── DEVDESK-975: a tag that moved ────────────────────────────────────────────
//
// `G` pulls the same tag again and removes the image it replaced: the entry cached under the tag
// still describes the OLD image, and the name still exists, so ImageGone keeps it. The load now
// asks cache.ImageStale, which also reads the ID the entry records against the IDs the name
// covers. Hidden, never deleted, and never on an enumeration that failed.

const (
	oldImageID = "sha256:aaaaaaaaaaaa00000000000000000000000000000000000000000000000000aa"
	newImageID = "sha256:bbbbbbbbbbbb00000000000000000000000000000000000000000000000000bb"
)

// isolateHome gives the test a cache of its own: the package shares one HOME, and these tests read
// the files byte for byte.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

// listedImages makes the daemon answer with exactly this index, or fail when known is false.
func listedImages(t *testing.T, index docker.ImageIndex, known bool) {
	t.Helper()
	previous := docker.ImageNames
	docker.ImageNames = func() (docker.ImageIndex, bool) { return index, known }
	t.Cleanup(func() { docker.ImageNames = previous })
}

func storeImageScan(t *testing.T, name string, entry cache.ImageScanEntry) {
	t.Helper()
	images, err := cache.NewImageScanCache()
	if err != nil {
		t.Fatalf("open image cache: %v", err)
	}
	if err := images.Set(name, entry); err != nil {
		t.Fatalf("cache an image scan: %v", err)
	}
}

func listed(targets []scanTarget, name string) bool {
	for _, target := range targets {
		if target.Name == name {
			return true
		}
	}
	return false
}

func TestAnImageWhoseTagMovedSinceItsScanLeavesTheInventory(t *testing.T) {
	isolateHome(t)
	storeImageScan(t, "nginx:1.27", cache.ImageScanEntry{ImageID: oldImageID, Critical: 2})
	storeImageScan(t, "web:1", cache.ImageScanEntry{ImageID: newImageID, Critical: 1})
	listedImages(t, docker.ImageIndex{"nginx:1.27": {newImageID}, "web:1": {newImageID}}, true)

	targets := loadedTargets(t)

	if listed(targets, "nginx:1.27") {
		t.Error("the inventory lists the scan of the image nginx:1.27 named before the update")
	}
	// The control: an entry that records the image the name designates stays.
	if !listed(targets, "web:1") {
		t.Error("the inventory dropped web:1, whose entry records the image it names")
	}
}

// "Docker is not running" and "the tag moved" are the same silence.
func TestAStoppedDaemonKeepsAScanWhoseTagMayHaveMoved(t *testing.T) {
	isolateHome(t)
	storeImageScan(t, "nginx:1.27", cache.ImageScanEntry{ImageID: oldImageID, Critical: 4})
	listedImages(t, nil, false)

	targets := loadedTargets(t)

	if !listed(targets, "nginx:1.27") {
		t.Fatal("the scan vanished because the daemon could not be reached")
	}
	if got := findTarget(t, targets, "nginx:1.27").Counts.Critical; got != 4 {
		t.Errorf("Critical = %d, want 4: a failed enumeration must never read as 0 CRITICAL", got)
	}
}

// An entry written before OC-46 records no ID: nothing says which image it describes, so it stays
// (`G` stamps the ID it replaced into such an entry, DEVDESK-975, so it does not stay for long).
func TestAnEntryWithoutAnIDStaysInTheInventory(t *testing.T) {
	isolateHome(t)
	storeImageScan(t, "nginx:1.27", cache.ImageScanEntry{Critical: 2})
	listedImages(t, docker.ImageIndex{"nginx:1.27": {newImageID}}, true)

	if !listed(loadedTargets(t), "nginx:1.27") {
		t.Error("an entry that records no ID was hidden")
	}
}

func TestTheInventoryHidesAStaleScanAndDeletesNothing(t *testing.T) {
	home := isolateHome(t)
	storeImageScan(t, "nginx:1.27", cache.ImageScanEntry{ImageID: oldImageID, Critical: 2})
	if err := cache.SaveImageScanResult("nginx:1.27", &scan.Result{Target: "nginx:1.27", Counts: scan.SeverityCounts{Critical: 2}}); err != nil {
		t.Fatal(err)
	}
	listedImages(t, docker.ImageIndex{"nginx:1.27": {newImageID}}, true)
	index := filepath.Join(home, ".devdesk", "cache", "image-scans.json")
	result := filepath.Join(home, ".devdesk", "cache", "image-results", fmt.Sprintf("%x.json", sha256.Sum256([]byte("nginx:1.27"))))
	indexBefore, resultBefore := bytesOf(t, index), bytesOf(t, result)

	if listed(loadedTargets(t), "nginx:1.27") {
		t.Fatal("setup: the stale scan is still listed")
	}

	if !bytes.Equal(indexBefore, bytesOf(t, index)) {
		t.Error("the index of image scans changed: the load must hide, not rewrite")
	}
	if !bytes.Equal(resultBefore, bytesOf(t, result)) {
		t.Error("the stored result changed or vanished: the load must hide, not delete")
	}
}

func bytesOf(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}
