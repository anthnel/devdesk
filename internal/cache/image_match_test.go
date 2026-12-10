package cache

import "testing"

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
