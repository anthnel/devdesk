package ociresources

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// OC-27 (DEVDESK-825), criterion 3 for images: `Removed 2 images (up to 150.3 MB)`. The
// size is the SUM of the `Size` (`image inspect`, an integer number of bytes) the list
// held for the images that were actually removed, frozen when the confirmation opened, and
// it is an upper bound only (shared layers are kept): the mesure
// docs/measurements/2026-11-28-image-size-vs-freed.md shows the sum above the space freed
// on the six configurations, from 1.8 times to unbounded. So:
//
//   - the text says "up to", never "freed", and never "unused";
//   - the size appears only when the size of EVERY removed image was read (an integer,
//     above zero): a sum with a missing term is no longer an upper bound, and no
//     approximate value and no zero replaces it;
//   - an image that was refused, already gone, tagged or used is not counted;
//   - the sizes are the ones the preview saw: a list refreshed after it does not change
//     the bilan.
//
// No test here calls t.Parallel (the seams are global).

const (
	sizeD1 = 100_000_000 // imgDangle1, the first dangling image
	sizeD2 = 50_300_000  // imgDangle2, the second one
)

// sizedImages is ociImages() with sizes: two dangling images nobody uses (to be removed),
// a dangling one a container uses, and two tagged ones. Only the first two may ever be
// counted; the others carry a size that would show in a wrong sum.
func sizedImages() []docker.Image {
	images := ociImages()
	sizes := map[string]int64{
		imgAPI: 700_000_000, imgCache: 800_000_000, imgDangle1: sizeD1, imgDangle2: sizeD2, imgInUse: 900_000_000,
	}
	for i := range images {
		images[i].Size = sizes[images[i].ID]
	}
	return images
}

func TestPrunedUpToSumsOnlyWhatWasRemoved(t *testing.T) {
	removed := func(ids ...string) docker.RemovalReport {
		var r docker.RemovalReport
		for _, id := range ids {
			r = append(r, docker.RemovalResult{Target: id, Status: docker.RemovalRemoved})
		}
		return r
	}
	with := func(r docker.RemovalReport, status docker.RemovalStatus, reason docker.RefusalReason, id string) docker.RemovalReport {
		return append(r, docker.RemovalResult{Target: id, Status: status, Reason: reason})
	}
	sizes := map[string]int64{imgDangle1: sizeD1, imgDangle2: sizeD2, imgInUse: 900_000_000, imgLate: 0, "d5d5d5d5d5d5": -7}

	tests := []struct {
		name   string
		report docker.RemovalReport
		sizes  map[string]int64
		want   int64
		wantOK bool
	}{
		{"two removed are summed", removed(imgDangle1, imgDangle2), sizes, sizeD1 + sizeD2, true},
		{"one removed", removed(imgDangle2), sizes, sizeD2, true},
		{"a refused image is not counted",
			with(removed(imgDangle1), docker.RemovalRefused, docker.ReasonInUse, imgDangle2), sizes, sizeD1, true},
		{"an unexplained refusal is not counted either",
			with(removed(imgDangle1), docker.RemovalRefused, docker.ReasonOther, imgDangle2), sizes, sizeD1, true},
		{"an image already gone is not counted",
			with(removed(imgDangle1), docker.RemovalGone, "", imgDangle2), sizes, sizeD1, true},
		{"a refused image with no size does not take the size away from the removed one",
			with(removed(imgDangle1), docker.RemovalRefused, docker.ReasonInUse, imgLate), sizes, sizeD1, true},
		{"an image already gone with no size does not either",
			with(removed(imgDangle1), docker.RemovalGone, "", "d6d6d6d6d6d6"), sizes, sizeD1, true},
		{"a size of zero among the removed leaves the size out", removed(imgDangle1, imgLate), sizes, 0, false},
		{"a size that was never read leaves the size out", removed(imgDangle1, "d6d6d6d6d6d6"), sizes, 0, false},
		{"a negative size leaves the size out", removed(imgDangle1, "d5d5d5d5d5d5"), sizes, 0, false},
		{"only one removed and its size unread", removed("d6d6d6d6d6d6"), sizes, 0, false},
		{"no sizes frozen at all", removed(imgDangle1, imgDangle2), nil, 0, false},
		{"an empty map is no sizes", removed(imgDangle1), map[string]int64{}, 0, false},
		{"nothing removed: a refusal", with(nil, docker.RemovalRefused, docker.ReasonInUse, imgDangle1), sizes, 0, false},
		{"nothing removed: already gone", with(nil, docker.RemovalGone, "", imgDangle1), sizes, 0, false},
		{"an empty report", nil, sizes, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := prunedUpTo(tt.report, tt.sizes)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("prunedUpTo() = (%d, %v), want (%d, %v)", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// Both dangling images removed and both sizes read: Info, exactly the criterion's
// sentence with the sum. Neither the tagged images nor the dangling one a container uses is
// in it, and the confirmation itself shows no size.
func TestPruneImagesBilanSaysUpToTheSumOfTheRemovedSizes(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, fakeUsers{},
			exchange(fakecli.Reply{}, "rmi", imgDangle1), exchange(fakecli.Reply{}, "rmi", imgDangle2))
		m := previewP(t, imagesModel(t, sizedImages()...))

		for _, line := range modalLines(t, m) {
			if strings.Contains(line, "up to") || strings.Contains(line, " MB") {
				t.Errorf("the confirmation carries a size: %q (the size is the bilan's, not the preview's)", line)
			}
		}
		m = confirmYes(t, m)

		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 2 images (up to 150.3 MB)")
		if strings.Contains(strings.ToLower(m.footer.Text()), "freed") {
			t.Errorf("footer = %q: the sum is an upper bound, never the space freed", m.footer.Text())
		}
	})
}

// One removed, one refused (the recorded `in use` of each configuration): only the removed
// one is summed, and the size sits after the head, before the tail.
func TestPruneImagesBilanCountsOnlyTheImagesThatWereRemoved(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		for name, refusal := range recorded(t, "images", "rmi-used", enginefixture.Tool(shape.Name)) {
			t.Run(name, func(t *testing.T) {
				engineWith(t, shape, fakeUsers{},
					exchange(fakecli.Reply{}, "rmi", imgDangle1), exchange(refusal, "rmi", imgDangle2))
				m := confirmYes(t, previewP(t, imagesModel(t, sizedImages()...)))

				footerIsExactly(t, m, sharedcomponents.LevelWarning,
					"Removed 1 of 2 images (up to 100.0 MB) — 1 could not be removed (in use)")
			})
		}
	})
}

// One removed and one already gone: the gone one is not counted, and it is Info.
func TestPruneImagesBilanDoesNotCountAnImageThatWasAlreadyGone(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, fakeUsers{},
			exchange(fakecli.Reply{}, "rmi", imgDangle1), exchange(goneImage(shape, imgDangle2), "rmi", imgDangle2))
		m := confirmYes(t, previewP(t, imagesModel(t, sizedImages()...)))

		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 1 of 2 images (up to 100.0 MB) — 1 already gone")
	})
}

// An image whose size was not read (the `image inspect` of the list failed, or left it out):
// no size at all, not a smaller sum and not a zero.
func TestAnImageWithoutSizeLeavesTheSizeOut(t *testing.T) {
	cases := map[string]func([]docker.Image){
		"one size is zero":     func(images []docker.Image) { setSize(images, imgDangle2, 0) },
		"one size is negative": func(images []docker.Image) { setSize(images, imgDangle2, -1) },
		"every size is zero": func(images []docker.Image) {
			setSize(images, imgDangle1, 0)
			setSize(images, imgDangle2, 0)
		},
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				engineWith(t, shape, fakeUsers{},
					exchange(fakecli.Reply{}, "rmi", imgDangle1), exchange(fakecli.Reply{}, "rmi", imgDangle2))
				images := sizedImages()
				edit(images)
				m := confirmYes(t, previewP(t, imagesModel(t, images...)))

				footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 2 images")
			})
		})
	}
}

// What was not removed does not need a size: the unread size of the refused image changes
// nothing for the removed one.
func TestAnImageWithoutSizeThatWasNotRemovedDoesNotCost(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		for name, refusal := range recorded(t, "images", "rmi-used", enginefixture.Tool(shape.Name)) {
			t.Run(name, func(t *testing.T) {
				engineWith(t, shape, fakeUsers{},
					exchange(fakecli.Reply{}, "rmi", imgDangle1), exchange(refusal, "rmi", imgDangle2))
				images := sizedImages()
				setSize(images, imgDangle2, 0)
				m := confirmYes(t, previewP(t, imagesModel(t, images...)))

				footerIsExactly(t, m, sharedcomponents.LevelWarning,
					"Removed 1 of 2 images (up to 100.0 MB) — 1 could not be removed (in use)")
			})
		}
	})
}

// The sizes are the ones the preview saw. A list that comes back after it, with other sizes
// (or none), does not change the bilan.
func TestTheSizeIsTheOneThePreviewSaw(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, fakeUsers{},
			exchange(fakecli.Reply{}, "rmi", imgDangle1), exchange(fakecli.Reply{}, "rmi", imgDangle2))
		m := previewP(t, imagesModel(t, sizedImages()...))

		later := sizedImages()
		setSize(later, imgDangle1, 4_000_000_000)
		setSize(later, imgDangle2, 0)
		m = feed(t, m, ImagesListMsg{Images: later})
		m = confirmYes(t, m)

		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 2 images (up to 150.3 MB)")
	})
}

// A size frozen for one prune does not leak into the next: the second preview freezes its
// own, and when it has none the bilan has none.
func TestTheSizeOfAPreviousPruneIsNotReused(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, fakeUsers{},
			exchange(fakecli.Reply{}, "rmi", imgDangle1), exchange(fakecli.Reply{}, "rmi", imgDangle2))
		m := confirmYes(t, previewP(t, imagesModel(t, sizedImages()...)))
		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 2 images (up to 150.3 MB)")

		again := ociImages() // the same two dangling images, no size read this time
		m = feed(t, m, ImagesListMsg{Images: again})
		m = confirmYes(t, previewP(t, m))

		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 2 images")
	})
}

// A volume or a container removal carries no size: the criterion is about images.
func TestOnlyImagesCarryASize(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		engineWith(t, shape, usersOf(shape, ociContainers()),
			exchange(fakecli.Reply{}, "volume", "rm", "scratch"), exchange(fakecli.Reply{}, "volume", "rm", "spare"))
		m := confirmYes(t, previewP(t, volumesModel(t, ociVolumes()...)))

		footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 2 volumes")
	})
}

func setSize(images []docker.Image, id string, size int64) {
	for i := range images {
		if images[i].ID == id {
			images[i].Size = size
		}
	}
}
