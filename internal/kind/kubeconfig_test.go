//go:build unix

package kind

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b2 (DEVDESK-970), step 2.1: kubeconfig.go and kubeconfig_unix.go (plan D23 to D29). The
// dedicated kubeconfig of a cluster is <home>/.kube/devdesk-<name>.yaml (cluster.CheckKubeconfig
// accepts that path and no other). Before the tool runs, its directory is prepared and the file
// itself is judged; after a successful delete the residue the tool leaves is removed. What the
// code is expected to offer:
//
//	type fileState int
//	const (fileAbsent fileState = iota; fileResidue; fileUnsafe) // names chosen by the tests
//	var ownerOf = func(info fs.FileInfo) (uid uint32, ok bool)   // the seam of the owner of a file
//	func prepareKubeDir(kubeconfig string) error
//	func inspectDedicated(kubeconfig string) (fileState, error)
//	func removeDedicated(kubeconfig string) error
//
// fileAbsent: nothing at the path. fileResidue: a regular file, owned by the user, of mode
// exactly 0600 (what the tool leaves behind, plan D23). fileUnsafe: anything else (a symbolic
// link, a directory, a special file, another mode, another owner, an owner that cannot be
// read); it is a state, not an error: inspectDedicated returns (fileUnsafe, nil). The functions
// that REFUSE (prepareKubeDir, removeDedicated) return a *cluster.Error of
// ClassKubeconfigUnsafe (the operation and the name are set by the caller, as preflight does).
//
// The foreign owner cannot be simulated without root: ownerOf is the seam (plan 2.1). It reads
// the owner out of an os.FileInfo; the code compares it with os.Getuid().
//
// The file is POSIX only (O_NOFOLLOW, Stat_t); kubeconfig_other.go answers ClassUnknown elsewhere
// (plan D27) and has no test: no platform but Linux and WSL2 is declared.

// useOwner swaps the seam for the test: every file looks owned by uid.
func useOwner(t testing.TB, uid uint32, ok bool) {
	t.Helper()
	previous := ownerOf
	ownerOf = func(fs.FileInfo) (uint32, bool) { return uid, ok }
	t.Cleanup(func() { ownerOf = previous })
}

// kubeFixture is the home of a test and the dedicated path of cluster dev under it.
func kubeFixture(t testing.TB) (home, dir, path string) {
	t.Helper()
	home = t.TempDir()
	path, err := cluster.KubeconfigPath(home, mustNewName(t, "dev"))
	if err != nil {
		t.Fatal(err)
	}
	return home, filepath.Dir(path), path
}

func mkdirMode(t testing.TB, dir string, mode fs.FileMode) {
	t.Helper()
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
}

func writeMode(t testing.TB, path, content string, mode fs.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func modeOf(t testing.TB, path string) fs.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func isLink(t testing.TB, path string) bool {
	t.Helper()
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&fs.ModeSymlink != 0
}

func wantUnsafe(t testing.TB, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("no error, want ClassKubeconfigUnsafe")
	}
	var classified *cluster.Error
	if !errors.As(err, &classified) || classified.Class != classKubeconfigUnsafe {
		t.Fatalf("error = %v (%T), want a *cluster.Error of the unsafe-file class", err, err)
	}
	assertNeutral(t, err)
}

func readFile(t testing.TB, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ── ownerOf ──────────────────────────────────────────────────────────────────

func TestTheOwnerOfAFileIsTheUserThatCreatedIt(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	uid, ok := ownerOf(info)
	if !ok || uid != uint32(os.Getuid()) { //nolint:gosec // a uid is never negative
		t.Errorf("ownerOf = (%d, %v), want (%d, true): the seam reads the real owner by default", uid, ok, os.Getuid())
	}
}

// ── prepareKubeDir (D25) ─────────────────────────────────────────────────────

// A missing ~/.kube is created by DevDesk, 0700, whatever the umask: the tool would create it
// 0755 (measurement OC-58, section 5) and the directory holds kubeconfigs.
func TestPrepareKubeDirCreatesAMissingDirectoryPrivate(t *testing.T) {
	for name, umask := range map[string]int{"umask 022": 0o022, "umask 0": 0, "a umask that removes owner bits": 0o277} {
		t.Run(name, func(t *testing.T) {
			_, dir, path := kubeFixture(t)
			previous := syscall.Umask(umask)
			defer syscall.Umask(previous)

			if err := prepareKubeDir(path); err != nil {
				t.Fatal(err)
			}
			info, err := os.Lstat(dir)
			if err != nil || !info.IsDir() {
				t.Fatalf("~/.kube was not created as a directory: %v", err)
			}
			if got := info.Mode().Perm(); got != 0o700 {
				t.Errorf("~/.kube has the mode %o, want 700 (the umask must not decide)", got)
			}
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Errorf("the dedicated file exists or cannot be read (%v): the tool writes it, DevDesk never pre-creates it", err)
			}
			if err := prepareKubeDir(path); err != nil {
				t.Errorf("a second call = %v, want nil: the directory exists now", err)
			}
		})
	}
}

// An existing directory of the user is left as it is: no chmod, whatever its mode.
func TestPrepareKubeDirLeavesAnExistingDirectoryAlone(t *testing.T) {
	for _, mode := range []fs.FileMode{0o700, 0o755, 0o775} {
		t.Run(mode.String(), func(t *testing.T) {
			_, dir, path := kubeFixture(t)
			mkdirMode(t, dir, mode)
			writeMode(t, filepath.Join(dir, "config"), "user: me\n", 0o644)

			if err := prepareKubeDir(path); err != nil {
				t.Fatal(err)
			}
			if got := modeOf(t, dir); got != mode {
				t.Errorf("~/.kube mode %o became %o: an existing directory is left as it is", mode, got)
			}
			if got := readFile(t, filepath.Join(dir, "config")); got != "user: me\n" {
				t.Errorf("the user's own config was touched: %q", got)
			}
		})
	}
}

// A ~/.kube that is a link to the user's dotfiles is common: accepted when it resolves to a
// directory of the user, and the link itself is not replaced.
func TestPrepareKubeDirAcceptsALinkToADirectory(t *testing.T) {
	home, dir, path := kubeFixture(t)
	target := filepath.Join(home, "dotfiles", "kube")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, dir); err != nil {
		t.Fatal(err)
	}

	if err := prepareKubeDir(path); err != nil {
		t.Fatalf("prepareKubeDir = %v, want a link to a directory accepted", err)
	}
	if !isLink(t, dir) {
		t.Error("~/.kube is not a link any more: it must not be replaced")
	}
	if got := modeOf(t, target); got != 0o755 {
		t.Errorf("the directory behind the link has the mode %o, want 755 untouched", got)
	}
}

func TestPrepareKubeDirRefusesWhatIsNotADirectoryOfTheUser(t *testing.T) {
	t.Run("a regular file", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		writeMode(t, dir, "not a directory\n", 0o600)
		wantUnsafe(t, prepareKubeDir(path))
		if got := readFile(t, dir); got != "not a directory\n" {
			t.Errorf("the file was modified: %q", got)
		}
	})
	t.Run("a link to a file", func(t *testing.T) {
		home, dir, path := kubeFixture(t)
		target := filepath.Join(home, "a-file")
		writeMode(t, target, "x\n", 0o600)
		if err := os.Symlink(target, dir); err != nil {
			t.Fatal(err)
		}
		wantUnsafe(t, prepareKubeDir(path))
		if !isLink(t, dir) || readFile(t, target) != "x\n" {
			t.Error("the link or its target was touched")
		}
	})
	t.Run("a link to nothing", func(t *testing.T) {
		home, dir, path := kubeFixture(t)
		if err := os.Symlink(filepath.Join(home, "missing"), dir); err != nil {
			t.Fatal(err)
		}
		wantUnsafe(t, prepareKubeDir(path))
		if !isLink(t, dir) {
			t.Error("the dangling link was replaced")
		}
		if _, err := os.Lstat(filepath.Join(home, "missing")); !os.IsNotExist(err) {
			t.Errorf("the target of the dangling link now exists (%v): DevDesk created the directory behind a link", err)
		}
	})
	t.Run("a directory of another user", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o755)
		useOwner(t, uint32(os.Getuid())+1, true) //nolint:gosec // a uid is never negative
		wantUnsafe(t, prepareKubeDir(path))
		if got := modeOf(t, dir); got != 0o755 {
			t.Errorf("the mode of the foreign directory changed to %o", got)
		}
	})
	t.Run("a directory whose owner cannot be read", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o755)
		useOwner(t, 0, false)
		wantUnsafe(t, prepareKubeDir(path))
	})
}

// ── inspectDedicated (D23, D26) ──────────────────────────────────────────────

func TestInspectDedicatedAbsent(t *testing.T) {
	t.Run("in an existing directory", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		if state, err := inspectDedicated(path); err != nil || state != fileAbsent {
			t.Errorf("inspectDedicated = (%v, %v), want (absent, nil)", state, err)
		}
	})
	t.Run("in a directory that does not exist", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		if state, err := inspectDedicated(path); err != nil || state != fileAbsent {
			t.Errorf("inspectDedicated = (%v, %v), want (absent, nil)", state, err)
		}
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Errorf("inspecting created ~/.kube (%v): it only reads", err)
		}
	})
}

// What the tool leaves behind: a regular file of the user, exactly 0600.
func TestInspectDedicatedResidue(t *testing.T) {
	_, dir, path := kubeFixture(t)
	mkdirMode(t, dir, 0o700)
	writeMode(t, path, measuredEmptiedKubeconfig, 0o600)

	state, err := inspectDedicated(path)
	if err != nil || state != fileResidue {
		t.Fatalf("inspectDedicated = (%v, %v), want (residue, nil)", state, err)
	}
	if got := readFile(t, path); got != measuredEmptiedKubeconfig || modeOf(t, path) != 0o600 {
		t.Error("inspecting changed the file")
	}
}

func TestInspectDedicatedWithAnotherModeIsUnsafe(t *testing.T) {
	for _, mode := range []fs.FileMode{0o644, 0o640, 0o660, 0o400, 0o700, 0o666} {
		t.Run(mode.String(), func(t *testing.T) {
			_, dir, path := kubeFixture(t)
			mkdirMode(t, dir, 0o700)
			writeMode(t, path, "apiVersion: v1\n", mode)
			if state, err := inspectDedicated(path); err != nil || state != fileUnsafe {
				t.Errorf("mode %o: inspectDedicated = (%v, %v), want (unsafe, nil)", mode, state, err)
			}
			if got := modeOf(t, path); got != mode {
				t.Errorf("inspecting changed the mode %o to %o", mode, got)
			}
		})
	}
}

// A link is never followed: the state is unsafe even when its target is a perfect residue, and
// the target is not touched.
func TestInspectDedicatedALinkIsUnsafeAndNeverFollowed(t *testing.T) {
	t.Run("to a file that would be a residue", func(t *testing.T) {
		home, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		target := filepath.Join(home, "elsewhere.yaml")
		writeMode(t, target, measuredEmptiedKubeconfig, 0o600)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		if state, err := inspectDedicated(path); err != nil || state != fileUnsafe {
			t.Errorf("inspectDedicated = (%v, %v), want (unsafe, nil)", state, err)
		}
		if readFile(t, target) != measuredEmptiedKubeconfig || modeOf(t, target) != 0o600 {
			t.Error("the target of the link was touched")
		}
	})
	t.Run("to nothing", func(t *testing.T) {
		home, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		if err := os.Symlink(filepath.Join(home, "missing"), path); err != nil {
			t.Fatal(err)
		}
		if state, err := inspectDedicated(path); err != nil || state != fileUnsafe {
			t.Errorf("inspectDedicated = (%v, %v), want (unsafe, nil): a dangling link is not an absent file", state, err)
		}
	})
}

func TestInspectDedicatedWhatIsNotARegularFileIsUnsafe(t *testing.T) {
	t.Run("a directory", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		mkdirMode(t, path, 0o700)
		if state, err := inspectDedicated(path); err != nil || state != fileUnsafe {
			t.Errorf("inspectDedicated = (%v, %v), want (unsafe, nil)", state, err)
		}
	})
	t.Run("a named pipe", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Skipf("no named pipe here: %v", err)
		}
		if state, err := inspectDedicated(path); err != nil || state != fileUnsafe {
			t.Errorf("inspectDedicated = (%v, %v), want (unsafe, nil)", state, err)
		}
	})
}

func TestInspectDedicatedOfAnotherOwnerIsUnsafe(t *testing.T) {
	for name, set := range map[string]func(testing.TB){
		"another user":          func(t testing.TB) { useOwner(t, uint32(os.Getuid())+1, true) }, //nolint:gosec // a uid is never negative
		"an owner not readable": func(t testing.TB) { useOwner(t, uint32(os.Getuid()), false) },  //nolint:gosec // a uid is never negative
	} {
		t.Run(name, func(t *testing.T) {
			_, dir, path := kubeFixture(t)
			mkdirMode(t, dir, 0o700)
			writeMode(t, path, measuredEmptiedKubeconfig, 0o600)
			set(t)
			if state, err := inspectDedicated(path); err != nil || state != fileUnsafe {
				t.Errorf("inspectDedicated = (%v, %v), want (unsafe, nil): a perfect residue of another owner is not ours", state, err)
			}
		})
	}
}

// ── removeDedicated (D26) ────────────────────────────────────────────────────

func TestRemoveDedicatedRemovesTheFileAndNothingElse(t *testing.T) {
	_, dir, path := kubeFixture(t)
	mkdirMode(t, dir, 0o700)
	writeMode(t, path, measuredEmptiedKubeconfig, 0o600)
	writeMode(t, filepath.Join(dir, "config"), "user: me\n", 0o600)
	writeMode(t, filepath.Join(dir, "devdesk-other.yaml"), "apiVersion: v1\n", 0o600)

	if err := removeDedicated(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("the dedicated file is still there (%v)", err)
	}
	if readFile(t, filepath.Join(dir, "config")) != "user: me\n" || readFile(t, filepath.Join(dir, "devdesk-other.yaml")) != "apiVersion: v1\n" {
		t.Error("a sibling file of ~/.kube was touched: only the dedicated file of the cluster goes")
	}
	if got := modeOf(t, dir); got != 0o700 {
		t.Errorf("~/.kube has the mode %o after the removal, want 700 untouched", got)
	}
}

func TestRemoveDedicatedAbsentIsNil(t *testing.T) {
	_, dir, path := kubeFixture(t)
	if err := removeDedicated(path); err != nil {
		t.Errorf("removeDedicated with no ~/.kube = %v, want nil", err)
	}
	mkdirMode(t, dir, 0o700)
	if err := removeDedicated(path); err != nil {
		t.Errorf("removeDedicated with no file = %v, want nil", err)
	}
}

// A link is not followed and not removed; a directory is not removed. Both are refused, and what
// they point at is intact.
func TestRemoveDedicatedNeverFollowsALinkNorRemovesADirectory(t *testing.T) {
	t.Run("a link", func(t *testing.T) {
		home, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		target := filepath.Join(home, "precious.yaml")
		writeMode(t, target, "apiVersion: v1\nkind: Config\nusers: [me]\n", 0o600)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		wantUnsafe(t, removeDedicated(path))
		if !isLink(t, path) {
			t.Error("the link was removed")
		}
		if got := readFile(t, target); got != "apiVersion: v1\nkind: Config\nusers: [me]\n" {
			t.Errorf("the target of the link was modified: %q", got)
		}
	})
	t.Run("a directory", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		mkdirMode(t, path, 0o700)
		writeMode(t, filepath.Join(path, "inside"), "x\n", 0o600)
		wantUnsafe(t, removeDedicated(path))
		if readFile(t, filepath.Join(path, "inside")) != "x\n" {
			t.Error("the content of the directory was removed")
		}
	})
}
