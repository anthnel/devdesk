package gitexec

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheEmptyHooksDirectoryIsARealEmptyDirectory(t *testing.T) {
	d, err := emptyHooksDir()
	if err != nil {
		t.Fatal(err)
	}
	if d == os.DevNull || !filepath.IsAbs(d) {
		t.Errorf("dir = %q: the null device is NUL on Windows and no directory at all", d)
	}
	if entries, err := os.ReadDir(d); err != nil || len(entries) != 0 {
		t.Errorf("%q: %v %v", d, entries, err)
	}
	again, _ := emptyHooksDir()
	if again != d {
		t.Errorf("a second call made %q, the first %q", again, d)
	}
}

// A directory that was removed, or that something wrote a hook into, is not used again.
func TestTheEmptyHooksDirectoryIsMadeAgainWhenItIsNotEmpty(t *testing.T) {
	first, _ := emptyHooksDir()
	if err := os.WriteFile(filepath.Join(first, "pre-commit"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	second, err := emptyHooksDir()
	if err != nil || second == first {
		t.Fatalf("second = %q (%v), the polluted %q must be given up", second, err, first)
	}
	if err := os.RemoveAll(second); err != nil {
		t.Fatal(err)
	}
	third, err := emptyHooksDir()
	if err != nil || third == second {
		t.Fatalf("third = %q (%v), the removed %q must be given up", third, err, second)
	}
	if entries, err := os.ReadDir(third); err != nil || len(entries) != 0 {
		t.Errorf("%q: %v %v", third, entries, err)
	}
	_ = os.RemoveAll(first)
	_ = os.RemoveAll(third)
}
