//go:build unix

package cluster

import (
	"os"
	"path/filepath"
	"testing"
)

// Expected seam (registry_dir_unix.go): var registryEUID = os.Geteuid.

func TestReadRegistryDirLinks(t *testing.T) {
	root := t.TempDir()
	for name, target := range map[string]string{"to-dir": root, "to-nothing": filepath.Join(root, "none")} {
		link := filepath.Join(root, name)
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if got := ReadRegistryDir(link); got != RegistryDirLink {
			t.Errorf("%s: state = %v, want link (never followed)", name, got)
		}
	}
}

// A trailing separator makes Lstat follow a link and fail on a file: it is trimmed before.
func TestReadRegistryDirTrailingSeparatorsAndPathsThroughAFile(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]RegistryDirState{
		link + "/":           RegistryDirLink,
		link + "//":          RegistryDirLink,
		file + "/sub":        RegistryDirNotDir,
		file + "/hosts.toml": RegistryDirNotDir,
		"/":                  RegistryDirFine,
	} {
		if got := ReadRegistryDir(path); got != want {
			t.Errorf("ReadRegistryDir(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestReadRegistryDirPermissions(t *testing.T) {
	for _, tt := range []struct {
		name    string
		mode    os.FileMode
		foreign bool
		want    RegistryDirState
	}{
		// The user's own directory was read whatever its mode (measurement, section D).
		{"own 0755", 0o755, false, RegistryDirFine},
		{"own 0700", 0o700, false, RegistryDirFine},
		{"own 0000", 0o000, false, RegistryDirFine},
		{"another user's 0755", 0o755, true, RegistryDirFine},
		{"another user's 0700", 0o700, true, RegistryDirNoAccess},
		{"another user's 0754: no x for others", 0o754, true, RegistryDirNoAccess},
		{"another user's 0751: no r for others", 0o751, true, RegistryDirNoAccess},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "d")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, tt.mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			old := registryEUID
			t.Cleanup(func() { registryEUID = old })
			if tt.foreign {
				registryEUID = func() int { return os.Geteuid() + 1 }
			}
			if got := ReadRegistryDir(dir); got != tt.want {
				t.Errorf("state = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestReadRegistryDirUnderAClosedParent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root traverses any directory")
	}
	parent := filepath.Join(t.TempDir(), "p")
	if err := os.MkdirAll(filepath.Join(parent, "d"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
	if got := ReadRegistryDir(filepath.Join(parent, "d")); got != RegistryDirUnchecked {
		t.Errorf("state = %v, want unchecked", got)
	}
}
