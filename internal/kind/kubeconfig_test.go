//go:build unix

package kind

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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
// Review of 59b2 (security M1, M2, review M4), pinned here and in delete_review_test.go:
//
//	var groupOf = func(info fs.FileInfo) (gid uint32, ok bool) // the seam of the group of a file, next to ownerOf
//
// A directory that already exists (or the directory a ~/.kube link reaches) is refused,
// ClassKubeconfigUnsafe, when anyone but the user can write in it: a write bit for others
// (mode&0o002, the sticky bit does not excuse it) or a write bit for the group (mode&0o020) when
// the group of the directory is not the primary group of the user (os.Getgid()). A group that
// cannot be read is a refusal when the group may write. A 0775 directory of the user's own
// primary group stays accepted (Ubuntu gives every user a private group). A file with more than
// one hard link is unsafe whatever its mode and owner. The file layer never changes a mode
// through a path (no os.Chmod, no os.Chown): a path can become a link between two calls.
//
// The file is POSIX only (O_NOFOLLOW, Stat_t); kubeconfig_other.go answers ClassUnknown elsewhere
// (plan D27) and has no test: no platform but Linux and WSL2 is declared.

// useGroup swaps the group seam for the test: every file looks to be of group gid.
func useGroup(t testing.TB, gid uint32, ok bool) {
	t.Helper()
	previous := groupOf
	groupOf = func(fs.FileInfo) (uint32, bool) { return gid, ok }
	t.Cleanup(func() { groupOf = previous })
}

// foreignGroup is a group that is not the primary group of the user.
func foreignGroup() uint32 { return uint32(os.Getgid()) + 1 } //nolint:gosec // a gid is never negative

// useOwner swaps the seam for the test: every file looks owned by uid.
func useOwner(t testing.TB, uid uint32, ok bool) {
	t.Helper()
	previous := ownerOf
	ownerOf = func(fs.FileInfo) (uint32, bool) { return uid, ok }
	t.Cleanup(func() { ownerOf = previous })
}

// useOwnerFor swaps the owner seam for the test with a reader that answers for the files it knows
// (by info.Name(), the base name Lstat gives) and leaves every other file to the real reading.
// handled is false for a file it does not know. Under OC-59b3a the ancestors of ~/.kube are judged
// too: one of them has to look foreign, root or unreadable while the home and ~/.kube stay the
// user's, which useOwner (every file at once) cannot do.
func useOwnerFor(t testing.TB, answer func(info fs.FileInfo) (uid uint32, ok, handled bool)) {
	t.Helper()
	previous := ownerOf
	ownerOf = func(info fs.FileInfo) (uint32, bool) {
		if uid, ok, handled := answer(info); handled {
			return uid, ok
		}
		return previous(info)
	}
	t.Cleanup(func() { ownerOf = previous })
}

// useGroupPrivacy swaps the seam that says whether a group is the private group of the user (the
// convention of the private groups: its name is the name of the user), for the test.
func useGroupPrivacy(t testing.TB, private func(gid uint32) bool) {
	t.Helper()
	previous := groupIsPrivate
	groupIsPrivate = private
	t.Cleanup(func() { groupIsPrivate = previous })
}

// isolateGroups makes the primary group of the user a private one for the test, whatever the machine
// calls it (`users` or `domain users` are shared groups there and would turn every 0775 below into a
// refusal). The tests of the rule itself set the seam to what they need after this.
func isolateGroups(t testing.TB) {
	t.Helper()
	useGroupPrivacy(t, func(gid uint32) bool { return gid == uint32(os.Getgid()) }) //nolint:gosec // a gid is never negative
}

// kubeFixture is the home of a test and the dedicated path of cluster dev under it.
func kubeFixture(t testing.TB) (home, dir, path string) {
	t.Helper()
	home = t.TempDir()
	// The home is judged since OC-59b3a (it is an ancestor of ~/.kube): t.TempDir() makes it with
	// the umask (0775 under a umask of 002, a group the tests below pretend is foreign), so it is
	// made private here, as a real home is.
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	isolateGroups(t)
	// Delete expects the dedicated path to be the one of the user's own home (review M2): the
	// isolated home of the test is that home.
	t.Setenv("HOME", home)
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
	// The group of the directory is the primary group of the user, whatever the group of the
	// temporary directory it sits in (a setgid parent would give it another one).
	_ = os.Chown(dir, -1, os.Getgid())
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
	if !errors.As(err, &classified) || classified.Class != cluster.ClassKubeconfigUnsafe {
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

// An existing directory of the user is left as it is: no chmod, whatever its mode, as long as no
// one else can write in it (0775 stays accepted here because its group is the user's own: review
// M1 of the security review refuses it for another group, see below).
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

// ── Review of 59b2, M1: a directory others can write in is not ours to put a kubeconfig in ──

// A directory is accepted or refused by who can write in it; nothing is changed either way.
func TestPrepareKubeDirJudgesWhoCanWriteInAnExistingDirectory(t *testing.T) {
	tests := []struct {
		name  string
		mode  fs.FileMode
		group func(testing.TB) // nil: the primary group of the user
		want  bool             // accepted
	}{
		{"0700", 0o700, nil, true},
		{"0755", 0o755, nil, true},
		{"0750", 0o750, nil, true},
		{"0775, the primary group of the user", 0o775, nil, true},
		{"0770, the primary group of the user", 0o770, nil, true},
		{"0755, another group that cannot write", 0o755, func(t testing.TB) { useGroup(t, foreignGroup(), true) }, true},
		{"0777", 0o777, nil, false},
		{"0777 and sticky (/tmp style)", fs.ModeSticky | 0o777, nil, false},
		{"0757, others can write", 0o757, nil, false},
		{"0772, others can write", 0o772, nil, false},
		{"0702, others can write, group cannot", 0o702, nil, false},
		{"0775, another group", 0o775, func(t testing.TB) { useGroup(t, foreignGroup(), true) }, false},
		{"0770, another group", 0o770, func(t testing.TB) { useGroup(t, foreignGroup(), true) }, false},
		{"0775, a group that cannot be read", 0o775, func(t testing.TB) { useGroup(t, 0, false) }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, dir, path := kubeFixture(t)
			mkdirMode(t, dir, tt.mode)
			before := modeOf(t, dir)
			if tt.group != nil {
				tt.group(t)
			}

			err := prepareKubeDir(path)

			if tt.want && err != nil {
				t.Errorf("prepareKubeDir = %v, want the directory accepted", err)
			}
			if !tt.want {
				wantUnsafe(t, err)
			}
			if got := modeOf(t, dir); got != before {
				t.Errorf("the mode of the directory went from %o to %o: it is judged, never changed", before, got)
			}
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Errorf("the dedicated file exists or cannot be read (%v): nothing is written", err)
			}
		})
	}
}

// The directory a ~/.kube link reaches is the one judged, and neither it nor the link is touched.
func TestPrepareKubeDirJudgesTheDirectoryBehindALink(t *testing.T) {
	for name, tt := range map[string]struct {
		mode fs.FileMode
		want bool
	}{
		"0755": {0o755, true}, "0700": {0o700, true},
		"0777": {0o777, false}, "0777 and sticky": {fs.ModeSticky | 0o777, false}, "0757": {0o757, false},
	} {
		t.Run(name, func(t *testing.T) {
			home, dir, path := kubeFixture(t)
			target := filepath.Join(home, "dotfiles", "kube")
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			mkdirMode(t, target, tt.mode)
			before := modeOf(t, target)
			if err := os.Symlink(target, dir); err != nil {
				t.Fatal(err)
			}

			err := prepareKubeDir(path)

			if tt.want && err != nil {
				t.Errorf("prepareKubeDir = %v, want the directory behind the link accepted", err)
			}
			if !tt.want {
				wantUnsafe(t, err)
			}
			if got := modeOf(t, target); got != before {
				t.Errorf("the directory behind the link went from mode %o to %o: a link is never a reason to chmod", before, got)
			}
			if !isLink(t, dir) {
				t.Error("~/.kube is not a link any more")
			}
		})
	}
}

// ── Review of 59b2, M2 b: no change of mode through a path ──────────────────

// prepareKubeDir makes a directory with Mkdir and then must give it 0700 whatever the umask. A
// chmod by path follows a link planted between the two calls and would change the mode of
// whatever the link reaches. That window cannot be opened from a test without a seam in the
// production code (and the tests do not name one: a descriptor-based chmod, a creation under a
// private umask in a locked thread or another design are all fine), so this is the static half:
// the file layer calls no path-based chmod or chown. The run-time half is the other tests of
// this file (0700 under every umask, the target of a ~/.kube link keeps its mode).
func TestTheFileLayerChangesNoModeThroughAPath(t *testing.T) {
	forbidden := map[string]bool{
		"os.Chmod": true, "os.Chown": true, "os.Lchown": true, "os.Chtimes": true,
		"syscall.Chmod": true, "syscall.Chown": true, "syscall.Lchown": true,
		"unix.Chmod": true, "unix.Chown": true, "unix.Lchown": true, "unix.Fchmodat": true,
		// OC-87d: the same rule for an access list and an attribute on Windows (the full guard is N-W2,
		// TestNoACLIsChangedThroughAPath in internal/engineguard).
		"windows.SetNamedSecurityInfo": true, "windows.SetFileAttributes": true, "windows.SetFileSecurity": true,
		"syscall.SetFileAttributes": true,
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, "kubeconfig") || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		read++
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && forbidden[pkg.Name+"."+sel.Sel.Name] {
				t.Errorf("%s calls %s.%s: a mode is changed through a descriptor, never through a path that can become a link (review M2)", name, pkg.Name, sel.Sel.Name)
			}
			return true
		})
	}
	if read < 2 {
		t.Fatalf("read %d kubeconfig*.go files of the package, want the file layer", read)
	}
}

// ── Review of 59b2, M4: a file with other names is not ours ──────────────────

// A hard link to a file of the user's (here ~/.kube/config, mode 0600, same owner) passes the mode
// and the owner and is still not the dedicated file: whatever is written through that name is
// written to the other one too.
func TestInspectDedicatedAHardLinkIsUnsafe(t *testing.T) {
	_, dir, path := kubeFixture(t)
	mkdirMode(t, dir, 0o700)
	config := filepath.Join(dir, "config")
	writeMode(t, config, "users: [me]\n", 0o600)
	if err := os.Link(config, path); err != nil {
		t.Skipf("no hard link here: %v", err)
	}

	state, err := inspectDedicated(path)

	if err != nil || state != fileUnsafe {
		t.Errorf("inspectDedicated = (%v, %v), want (unsafe, nil): the file has two names", state, err)
	}
	if got := readFile(t, config); got != "users: [me]\n" || modeOf(t, config) != 0o600 {
		t.Error("the other name of the file was touched")
	}
}
