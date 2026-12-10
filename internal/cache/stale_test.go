package cache

import (
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
)

// DEVDESK-975. ImageGone says the image of a cached entry is not on this machine. ImageStale says
// more: that the entry must not be SHOWN, because its image is gone or because the name it is
// cached under now names another image (`G` pulled the same tag again). Both hide, neither deletes,
// and neither ever hides on a failed enumeration (the `known` guard: "docker is stopped" and "the
// image changed" are the same silence, and reading the first as the second would make the
// dashboard say 0 CRITICAL).

const (
	imageA = "sha256:aaaaaaaaaaaa00000000000000000000000000000000000000000000000000aa"
	imageB = "sha256:bbbbbbbbbbbb00000000000000000000000000000000000000000000000000bb"
	imageC = "sha256:cccccccccccc00000000000000000000000000000000000000000000000000cc"
)

func TestImageStaleKeepsEverythingWhenTheImagesCannotBeListed(t *testing.T) {
	entry := ImageScanEntry{ImageID: imageA, Critical: 3}

	if ImageStale("nginx:1.27", entry, nil, false) {
		t.Error("a failed enumeration hid a scan: a stopped daemon would read as a mass replacement")
	}
	// Even when the index a caller holds names another image under that name: known is the only
	// thing that says the index can be trusted.
	if ImageStale("nginx:1.27", entry, docker.ImageIndex{"nginx:1.27": {imageB}}, false) {
		t.Error("a scan was hidden by an index the enumeration said it could not read")
	}
}

func TestImageStaleHidesAnImageThatIsGone(t *testing.T) {
	present := docker.ImageIndex{"other:1": {imageB}}

	for name, entry := range map[string]ImageScanEntry{
		"with an ID":    {ImageID: imageA},
		"without an ID": {},
	} {
		if !ImageStale("nginx:1.27", entry, present, true) {
			t.Errorf("%s: a scan of an image no listing names was kept", name)
		}
	}
}

// The bug: the tag still exists, so ImageGone keeps the entry, and it describes the image the tag
// named before the update.
func TestImageStaleHidesTheScanOfAnImageTheNameNoLongerNames(t *testing.T) {
	entry := ImageScanEntry{ImageID: imageA, Critical: 3}
	present := docker.ImageIndex{"nginx:1.27": {imageB}}

	if ImageGone("nginx:1.27", present, true) {
		t.Fatal("setup: the name is listed, ImageGone must keep it (that is the reported bug)")
	}
	if !ImageStale("nginx:1.27", entry, present, true) {
		t.Error("the scan of image A is still shown for a tag that now names image B")
	}
}

// The three forms an engine gives an ID: the full ID with its sha256: prefix, the 12 digits
// `image ls` prints, and Podman's full ID with no prefix.
func TestImageStaleKeepsTheScanOfTheImageTheNameNames(t *testing.T) {
	forms := map[string]string{
		"full with prefix":  imageA,
		"short":             "aaaaaaaaaaaa",
		"podman, no prefix": "aaaaaaaaaaaa00000000000000000000000000000000000000000000000000aa",
	}
	for recorded, rid := range forms {
		for listed, lid := range forms {
			entry := ImageScanEntry{ImageID: rid}
			present := docker.ImageIndex{"nginx:1.27": {lid}}
			if ImageStale("nginx:1.27", entry, present, true) {
				t.Errorf("entry recorded as %s hidden although the name lists the same image as %s", recorded, listed)
			}
		}
	}
}

// An entry written before the cache recorded IDs cannot be told apart: it stays, as it did.
// (`G` marks it when it replaces the image; a pull made outside DevDesk is a written limit.)
func TestImageStaleKeepsAnEntryThatRecordsNoID(t *testing.T) {
	present := docker.ImageIndex{"nginx:1.27": {imageB}}

	if ImageStale("nginx:1.27", ImageScanEntry{Critical: 1}, present, true) {
		t.Error("an entry that records no ID was hidden: nothing says it describes another image")
	}
}

// `<none>` is shared by every untagged image: the entry is the scan of whichever one it records,
// and it stays while that one is listed under the key.
func TestImageStaleMatchesAnyImageAnUntaggedNameCovers(t *testing.T) {
	present := docker.ImageIndex{"<none>": {imageA, imageB}}

	if ImageStale("<none>", ImageScanEntry{ImageID: imageB}, present, true) {
		t.Error("the scan of one of the two untagged images was hidden")
	}
	if ImageStale("<none>", ImageScanEntry{ImageID: imageA}, present, true) {
		t.Error("the scan of the other untagged image was hidden")
	}
	if !ImageStale("<none>", ImageScanEntry{ImageID: imageC}, present, true) {
		t.Error("the scan of a third image, which `<none>` does not cover, was kept")
	}
}

// A scan a container asked for is cached under the short ID of its image (OC-46): it lives as long
// as that image is here, whatever tag it carries or lost.
func TestImageStaleKeepsAShortIDEntryWhileItsImageIsHere(t *testing.T) {
	entry := ImageScanEntry{ImageID: imageA}

	if ImageStale("aaaaaaaaaaaa", entry, docker.ImageIndex{"aaaaaaaaaaaa": {imageA}}, true) {
		t.Error("the scan a container asked for was hidden while its image is listed")
	}
	if !ImageStale("aaaaaaaaaaaa", entry, docker.ImageIndex{"bbbbbbbbbbbb": {imageB}}, true) {
		t.Error("the scan a container asked for was kept after its image went away")
	}
}
