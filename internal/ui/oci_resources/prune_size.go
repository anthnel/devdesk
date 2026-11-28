package ociresources

import "github.com/anthnel/devdesk/internal/docker"

// prunedUpTo is the upper bound, in bytes, of the space the images a prune removed
// held: the sum of the sizes frozen when the confirmation opened (ID to Image.Size),
// counted for the results that were removed and for no other. It reports false, and the
// bilan then carries no size at all, when nothing was removed or when the size of any
// removed image is absent or not above zero: a sum with a missing term is no longer an
// upper bound (docs/measurements/2026-11-28-image-size-vs-freed.md).
func prunedUpTo(report docker.RemovalReport, sizes map[string]int64) (int64, bool) {
	var sum int64
	removed := 0
	for _, r := range report {
		if r.Status != docker.RemovalRemoved {
			continue
		}
		size := sizes[r.Target]
		if size <= 0 {
			return 0, false
		}
		sum += size
		removed++
	}
	return sum, removed > 0
}

// imageSizes freezes the content size of the images a prune is about to remove, by ID,
// from the list the confirmation was built on. A later refresh of the list does not
// change what the bilan sums.
func imageSizes(images []docker.Image, ids []string) map[string]int64 {
	sizes := make(map[string]int64, len(ids))
	for _, id := range ids {
		for _, img := range images {
			if img.ID == id {
				sizes[id] = img.Size
				break
			}
		}
	}
	return sizes
}
