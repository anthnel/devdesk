package cache

import (
	"testing"
	"time"
)

// DEVDESK-975. Which cached entry is the scan of a LISTED image. The rule was lookupScan of the OCI
// view (OC-46); the inventory, the dashboard and MCP read the same cache, so it lives here and they
// share it.

func TestAnEntryWithoutAnIDDescribesAnyImage(t *testing.T) {
	entry := ImageScanEntry{Critical: 2}

	for _, id := range []string{imageA, imageB, "aaaaaaaaaaaa", ""} {
		if !entry.Describes(id) {
			t.Errorf("an entry that records no ID refused to describe %q: nothing says it describes another image", id)
		}
	}
}

func TestAnEntryDescribesOnlyTheImageItRecords(t *testing.T) {
	entry := ImageScanEntry{ImageID: imageA}

	for _, same := range []string{imageA, "aaaaaaaaaaaa", "aaaaaaaaaaaa00000000000000000000000000000000000000000000000000aa"} {
		if !entry.Describes(same) {
			t.Errorf("the entry of image A does not describe A as %q", same)
		}
	}
	for _, other := range []string{imageB, "bbbbbbbbbbbb", ""} {
		if entry.Describes(other) {
			t.Errorf("the entry of image A describes %q", other)
		}
	}
}

func TestLookupImageScanReadsTheNameThenTheShortID(t *testing.T) {
	entries := map[string]ImageScanEntry{
		"nginx:1.27":   {ImageID: imageA, Critical: 1},
		"bbbbbbbbbbbb": {ImageID: imageB, Critical: 2},
		"legacy:1":     {Critical: 3}, // written before the cache recorded IDs
	}

	key, entry, ok := LookupImageScan(entries, "nginx:1.27", imageA)
	if !ok || key != "nginx:1.27" || entry.Critical != 1 {
		t.Errorf("by name: (%q, %+v, %v), want the entry cached under the name", key, entry, ok)
	}
	// A scan a container asked for: no tag names the image any more, the short ID does.
	key, entry, ok = LookupImageScan(entries, "<none>", imageB)
	if !ok || key != "bbbbbbbbbbbb" || entry.Critical != 2 {
		t.Errorf("by short ID: (%q, %+v, %v), want the entry cached under the short ID", key, entry, ok)
	}
	key, entry, ok = LookupImageScan(entries, "legacy:1", imageC)
	if !ok || key != "legacy:1" || entry.Critical != 3 {
		t.Errorf("an entry with no ID: (%q, %+v, %v), want it read by name", key, entry, ok)
	}
}

// The reported bug, at its source: the tag moved to image B, the entry under it is image A's.
func TestLookupImageScanRefusesTheNameEntryOfAnotherImage(t *testing.T) {
	entries := map[string]ImageScanEntry{"nginx:1.27": {ImageID: imageA, Critical: 9}}

	if key, entry, ok := LookupImageScan(entries, "nginx:1.27", imageB); ok {
		t.Errorf("the scan of image A was read as image B's: (%q, %+v)", key, entry)
	}
}

func TestLookupImageScanNeverReadsAShortIDEntryOfAnotherImage(t *testing.T) {
	// Cached under B's short ID but recording A: a key is a name, the ID is the proof.
	entries := map[string]ImageScanEntry{"bbbbbbbbbbbb": {ImageID: imageA, Critical: 9}}
	if key, entry, ok := LookupImageScan(entries, "nginx:1.27", imageB); ok {
		t.Errorf("an entry recording another image was read under the short ID: (%q, %+v)", key, entry)
	}
	// And one that records nothing cannot be proven to be B's: the short-ID key never reads it.
	entries = map[string]ImageScanEntry{"bbbbbbbbbbbb": {Critical: 9}}
	if key, entry, ok := LookupImageScan(entries, "nginx:1.27", imageB); ok {
		t.Errorf("an entry with no ID was read under a short ID: (%q, %+v)", key, entry)
	}
}

// DEVDESK-1083. Every untagged image of a repository is listed under the bare repository
// (`kindest/node`), so an entry cached under that name can be any of them. It is one image's only
// when it records that image's ID; an entry that records none is nobody's.
func TestLookupImageScanReadsAnUntaggedNameOnlyForTheImageItRecords(t *testing.T) {
	entries := map[string]ImageScanEntry{
		"kindest/node":       {ImageID: imageA, Critical: 7},
		"legacy/node":        {Critical: 3},
		"localhost:5000/app": {Critical: 4},
	}

	if key, _, ok := LookupImageScan(entries, "kindest/node", imageA); !ok || key != "kindest/node" {
		t.Errorf("image A: (%q, %v), want the entry that records A", key, ok)
	}
	if key, entry, ok := LookupImageScan(entries, "kindest/node", imageB); ok {
		t.Errorf("image B read the entry of image A under the shared untagged name: (%q, %+v)", key, entry)
	}
	for _, name := range []string{"legacy/node", "localhost:5000/app"} {
		if key, entry, ok := LookupImageScan(entries, name, imageC); ok {
			t.Errorf("an untagged name %q with no recorded ID was attributed to image C: (%q, %+v)", name, key, entry)
		}
	}
}

// Review of DEVDESK-1083: an entry cached under an untagged name before the fix, which records the
// image's ID, must not hide the scans made since, which are cached under the short ID. The short ID
// names one image and supersedes the shared name.
func TestLookupImageScanPrefersTheShortIDOverAnUntaggedName(t *testing.T) {
	entries := map[string]ImageScanEntry{
		"kindest/node": {ImageID: imageA, Critical: 9, ScannedAt: time.Unix(1, 0)},
		"aaaaaaaaaaaa": {ImageID: imageA, Critical: 1, ScannedAt: time.Unix(2, 0)},
	}
	key, entry, ok := LookupImageScan(entries, "kindest/node", imageA)
	if !ok || key != "aaaaaaaaaaaa" || entry.Critical != 1 {
		t.Errorf("(%q, %+v, %v), want the entry under the short ID", key, entry, ok)
	}
}

func TestAnUntaggedNameEntryIsSupersededByTheShortIDOfItsImage(t *testing.T) {
	entries := map[string]ImageScanEntry{
		"kindest/node": {ImageID: imageA},
		"aaaaaaaaaaaa": {ImageID: imageA},
		"other/node":   {ImageID: imageB},
		"nginx:1.27":   {ImageID: imageA},
		"<none>":       {},
	}
	cases := map[string]bool{
		"kindest/node": true,  // its image has an entry of its own
		"aaaaaaaaaaaa": false, // the short ID is the one kept
		"other/node":   false, // no short-ID entry for image B
		"nginx:1.27":   false, // a tag is a name of its own, listed apart
		"<none>":       false, // records no ID: nothing says which image
	}
	for name, want := range cases {
		if got := ImageSuperseded(entries, name, entries[name]); got != want {
			t.Errorf("ImageSuperseded(%q) = %v, want %v", name, got, want)
		}
	}
}
