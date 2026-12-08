//go:build !windows

package fileinuse

import (
	"os"
	"path/filepath"
	"testing"
)

// Off Windows nothing is proven: no unlink fails for want of a share mode there (a file another program holds open
// is deleted all the same), so the probe says false for a file that is open, exclusively held or not.
func TestOffWindowsNothingIsEverProvenInUse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "held.txt")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	held, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	if InUse(path) {
		t.Error("a file open in this process is said to be in use off Windows: not proven")
	}
	if got := InUse(filepath.Join(filepath.Dir(path), "absent")); got {
		t.Error("an absent file is said to be in use")
	}
}
