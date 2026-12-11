package cache

import (
	"os"
	"path/filepath"
	"testing"
)

// DEVDESK-975: the index is replaced, never rewritten in place, so a reader that opens it while a
// writer saves sees the old file or the new one and never a truncated one. There is no file lock:
// a lost update between two writers stays possible, and is written down.

func TestTheImageIndexIsReplacedByRenameNotRewrittenInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image-scans.json")
	c := openImageCache(t, path)
	if err := c.Set("a:1", ImageScanEntry{Critical: 1}); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path) // a reader that opened the old file keeps reading the old one whole
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })

	if err := c.Set("b:1", ImageScanEntry{Critical: 2}); err != nil {
		t.Fatal(err)
	}

	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Error("the index was rewritten in place: a concurrent reader could see it truncated")
	}
	if info, _ := reader.Stat(); info.Size() != before.Size() {
		t.Errorf("the file a reader had open changed size from %d to %d", before.Size(), info.Size())
	}
	if after.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", after.Mode().Perm())
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("the directory holds %d files after a save, want only the index (no temporary left)", len(entries))
	}
}
