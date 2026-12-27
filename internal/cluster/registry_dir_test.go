package cluster

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// OC-90, step 2: ReadRegistryDir judges a path by Lstat only.
//
// Expected production API (registry_dir.go): var registryLstat = os.Lstat; func ReadRegistryDir(string)
// RegistryDirState.

func TestReadRegistryDirAsksLstatOnce(t *testing.T) {
	old := registryLstat
	t.Cleanup(func() { registryLstat = old })
	var asked []string
	registryLstat = func(path string) (fs.FileInfo, error) {
		asked = append(asked, path)
		return nil, fs.ErrNotExist
	}
	if got := ReadRegistryDir("/x"); got != RegistryDirMissing {
		t.Errorf("state = %v, want missing", got)
	}
	if len(asked) != 1 || asked[0] != "/x" {
		t.Errorf("registryLstat calls = %q, want one for /x", asked)
	}
	registryLstat = func(string) (fs.FileInfo, error) { return nil, errors.New("name too long") }
	if got := ReadRegistryDir("/x"); got != RegistryDirUnchecked {
		t.Errorf("another error: state = %v, want unchecked", got)
	}
}

func TestReadRegistryDirOnRealFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]RegistryDirState{
		dir:                         RegistryDirFine,
		file:                        RegistryDirNotDir,
		dir + "/":                   RegistryDirFine,
		file + "/":                  RegistryDirNotDir,
		filepath.Join(root, "none"): RegistryDirMissing,
	} {
		if got := ReadRegistryDir(path); got != want {
			t.Errorf("ReadRegistryDir(%s) = %v, want %v", filepath.Base(path), got, want)
		}
	}
}
