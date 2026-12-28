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
//
// A name with no tag (`kindest/node`) is the one every untagged image of the repository is listed
// under (DEVDESK-1083): its entry is an image's only when it records exactly that image's ID, and
// the entry under the short ID comes first, since that is where every scan of the image is cached
// since the fix, and an older entry under the shared name must not hide it.
func LookupImageScan(entries map[string]ImageScanEntry, name, imageID string) (string, ImageScanEntry, bool) {
	untagged := docker.IsUntaggedReference(name)
	if !untagged {
		if e, ok := entries[name]; ok && e.Describes(imageID) {
			return name, e, true
		}
	}
	if short := docker.ShortImageID(imageID); short != "" {
		if e, ok := entries[short]; ok && docker.SameImageID(e.ImageID, imageID) {
			return short, e, true
		}
	}
	if e, ok := entries[name]; ok && untagged && docker.SameImageID(e.ImageID, imageID) {
		return name, e, true
	}
	return "", ImageScanEntry{}, false
}

// ImageSuperseded says the entry cached under name is a second listing of an image another entry
// already lists: an untagged name whose recorded image also has an entry under its short ID
// (DEVDESK-1083). The readers that list every entry (`:sec`, the dashboard, MCP) skip it, so an
// image is counted once; LookupImageScan reads the short ID first for the same reason.
func ImageSuperseded(entries map[string]ImageScanEntry, name string, entry ImageScanEntry) bool {
	if !docker.IsUntaggedReference(name) {
		return false
	}
	short := docker.ShortImageID(entry.ImageID)
	if short == "" || short == name {
		return false
	}
	other, ok := entries[short]
	return ok && docker.SameImageID(other.ImageID, entry.ImageID)
}
