package security

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
)

// DEVDESK-975, step 4 seen from :sec: `G` stamps the ID of the image it replaced into an entry that
// recorded none (cache.ImageScanCache.ClaimImageID), and the inventory hides the entry once the tag
// names another image.

// What `G` leaves behind: the entry has the ID of the image it replaced, and the tag names another.
// The mark is read after a restart, from the file.
func TestAnEntryClaimedByAnUpdateIsHiddenAfterARestart(t *testing.T) {
	isolateHome(t)
	storeImageScan(t, "nginx:1.27", cache.ImageScanEntry{Critical: 2})
	images, err := cache.NewImageScanCache()
	if err != nil {
		t.Fatal(err)
	}
	if wrote, err := images.ClaimImageID("nginx:1.27", oldImageID); err != nil || !wrote {
		t.Fatalf("setup: ClaimImageID = (%v, %v)", wrote, err)
	}
	listedImages(t, docker.ImageIndex{"nginx:1.27": {newImageID}}, true)

	if listed(loadedTargets(t), "nginx:1.27") {
		t.Error("the scan of the replaced image is listed after the update marked it")
	}
}
