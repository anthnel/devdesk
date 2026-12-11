package cache

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// DEVDESK-975. `G` replaces an image by another that carries the same name. An entry that records
// no ID (written before OC-46, or by a rescan of :sec) cannot be told apart from the new image's, so
// `G`, which holds the proof (the name designated the old ID just before the pull), writes that ID
// into the entry. It only ever ADDS an ID to an entry that has none: it never overwrites one, and
// it never deletes anything.

func TestClaimImageIDStampsOnlyAnEntryWithoutAnID(t *testing.T) {
	c := newTestImageCache(t)
	scannedAt := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	sensitive := true
	if err := c.Set("nginx:latest", ImageScanEntry{Critical: 3, High: 2, Sensitive: &sensitive, ScannedAt: scannedAt}); err != nil {
		t.Fatal(err)
	}
	if err := c.Set("kept:1", ImageScanEntry{ImageID: imageB, Critical: 1}); err != nil {
		t.Fatal(err)
	}

	wrote, err := c.ClaimImageID("nginx:latest", imageA)

	if err != nil || !wrote {
		t.Fatalf("ClaimImageID on an entry without an ID = (%v, %v), want (true, nil)", wrote, err)
	}
	got := c.Get("nginx:latest")
	if got == nil || got.ImageID != imageA {
		t.Fatalf("the entry now holds %+v, want it to record %s", got, imageA)
	}
	if got.Critical != 3 || got.High != 2 || got.Sensitive == nil || !*got.Sensitive || !got.ScannedAt.Equal(scannedAt) {
		t.Errorf("claiming the ID changed what the scan says: %+v", got)
	}
	if len(c.GetAll()) != 2 {
		t.Errorf("the cache holds %d entries, want both: claiming deletes nothing", len(c.GetAll()))
	}

	// An entry that records an ID is never overwritten, not even by a different one.
	wrote, err = c.ClaimImageID("nginx:latest", imageC)
	if err != nil || wrote {
		t.Errorf("ClaimImageID on an entry that has an ID = (%v, %v), want (false, nil)", wrote, err)
	}
	if got := c.Get("nginx:latest"); got.ImageID != imageA {
		t.Errorf("the recorded ID became %s", got.ImageID)
	}
	if wrote, _ := c.ClaimImageID("kept:1", imageA); wrote || c.Get("kept:1").ImageID != imageB {
		t.Errorf("an entry that recorded B was claimed for A (wrote %v, now %s)", wrote, c.Get("kept:1").ImageID)
	}
}

func TestClaimImageIDWritesNothingForAMissingKeyOrABadID(t *testing.T) {
	c := newTestImageCache(t)
	if err := c.Set("nginx:latest", ImageScanEntry{Critical: 3}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(c.path)
	if err != nil {
		t.Fatal(err)
	}

	for name, call := range map[string]func() (bool, error){
		"a key nobody cached":         func() (bool, error) { return c.ClaimImageID("ghost:1", imageA) },
		"an empty ID":                 func() (bool, error) { return c.ClaimImageID("nginx:latest", "") },
		"a tag in place of an ID":     func() (bool, error) { return c.ClaimImageID("nginx:latest", "nginx:latest") },
		"an option in place of an ID": func() (bool, error) { return c.ClaimImageID("nginx:latest", "--format") },
		"a short ID below 12 digits":  func() (bool, error) { return c.ClaimImageID("nginx:latest", "aaaaaaaaaaa") },
		"an ID in upper case":         func() (bool, error) { return c.ClaimImageID("nginx:latest", "AAAAAAAAAAAA") },
	} {
		if wrote, _ := call(); wrote {
			t.Errorf("%s: ClaimImageID reports it wrote", name)
		}
	}

	after, err := os.ReadFile(c.path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("the index file changed although nothing was claimed:\nbefore: %s\nafter:  %s", before, after)
	}
	if got := c.Get("nginx:latest"); got.ImageID != "" {
		t.Errorf("the entry records %q after refused claims", got.ImageID)
	}
}

// A restart reads the file again: the mark is on disk, not only in memory.
func TestAClaimedIDSurvivesAReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image-scans.json")
	c := openImageCache(t, path)
	if err := c.Set("nginx:latest", ImageScanEntry{Critical: 3}); err != nil {
		t.Fatal(err)
	}
	if wrote, err := c.ClaimImageID("nginx:latest", imageA); err != nil || !wrote {
		t.Fatalf("ClaimImageID = (%v, %v)", wrote, err)
	}

	reopened := openImageCache(t, path)

	got := reopened.Get("nginx:latest")
	if got == nil || got.ImageID != imageA || got.Critical != 3 {
		t.Errorf("the reopened cache holds %+v, want the entry with its ID claimed", got)
	}
}
