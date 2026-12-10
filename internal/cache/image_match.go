package cache

import "github.com/anthnel/devdesk/internal/docker"

// Describes reports whether the entry may be read as the scan of the image imageID: true when it
// records no ID (an entry written before the cache did, or by a scan that could not read it:
// nothing says it describes another image), otherwise when the recorded ID is that image's.
func (e ImageScanEntry) Describes(imageID string) bool {
	return e.ImageID == "" || docker.SameImageID(e.ImageID, imageID)
}

// LookupImageScan is the one reader of the scan cache for a listed image (OC-46, DEVDESK-975).
// The entry cached under the image's name is the image's only if it describes it: a tag that moved
// since the scan names another image, and the scan of the old one must not read as the new one's.
// Failing that, the entry cached under the image's short ID, which is where a scan started from a
// container puts it, and which must record exactly that image. It returns the key that matched.
func LookupImageScan(entries map[string]ImageScanEntry, name, imageID string) (string, ImageScanEntry, bool) {
	if e, ok := entries[name]; ok && e.Describes(imageID) {
		return name, e, true
	}
	if short := docker.ShortImageID(imageID); short != "" {
		if e, ok := entries[short]; ok && docker.SameImageID(e.ImageID, imageID) {
			return short, e, true
		}
	}
	return "", ImageScanEntry{}, false
}
