//go:build unix

package kind

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b3a (DEVDESK-970), step A3, second half: secureCreated (plan E7, contract of OC-59a: after a
// nil error, the dedicated kubeconfig is 0600).
//
// What the code is expected to offer (kubeconfig_unix.go; kubeconfig_other.go answers
// fileFailure(errUnsupportedFiles)):
//
//	func secureCreated(kubeconfig string) error
//
// It runs after the tool reported a creation done (exit 0, with or without the `WARNING` of an
// expired wait). The file is opened O_RDONLY|O_NOFOLLOW|O_NONBLOCK and judged on the DESCRIPTOR
// (Stat of what was opened): a regular file of the user with one link; a mode other than 0600 is
// changed through that descriptor (Fchmod), never through the path. A file that is absent is
// ClassUnknown (the tool said done and wrote nothing: "not private to you" would be false);
// anything that is not a private regular file of the user (a link, a directory, a FIFO, another
// owner, a second name, an owner that cannot be read) is ClassKubeconfigUnsafe and nothing is
// changed. The operation and the name are set by the caller (as for the other file functions).

func writeCreated(t testing.TB, mode fs.FileMode) (home, dir, path string) {
	t.Helper()
	home, dir, path = kubeFixture(t)
	mkdirMode(t, dir, 0o700)
	writeMode(t, path, "apiVersion: v1\nclusters: []\n", mode)
	return home, dir, path
}

// A private file passes untouched; a file the tool made with the umask of the user becomes 0600.
func TestSecureCreatedMakesTheFilePrivate(t *testing.T) {
	for _, mode := range []fs.FileMode{0o600, 0o644, 0o640, 0o660, 0o666, 0o400, 0o700, 0o777} {
		t.Run(mode.String(), func(t *testing.T) {
			_, _, path := writeCreated(t, mode)

			if err := secureCreated(path); err != nil {
				t.Fatalf("secureCreated = %v, want nil", err)
			}
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode(); !got.IsRegular() || got.Perm() != 0o600 {
				t.Errorf("mode after = %v, want a regular file of 0600", got)
			}
			if got := readFile(t, path); got != "apiVersion: v1\nclusters: []\n" {
				t.Errorf("the content was changed: %q", got)
			}
		})
	}
}

func TestSecureCreatedOfAnAbsentFileIsUnknownNotUnsafe(t *testing.T) {
	for name, setup := range map[string]func(testing.TB) string{
		"~/.kube exists":         func(t testing.TB) string { _, dir, path := kubeFixture(t); mkdirMode(t, dir, 0o700); return path },
		"~/.kube is missing too": func(t testing.TB) string { _, _, path := kubeFixture(t); return path },
	} {
		t.Run(name, func(t *testing.T) {
			path := setup(t)

			err := secureCreated(path)

			var classified *cluster.Error
			if !errors.As(err, &classified) {
				t.Fatalf("secureCreated = %v (%T), want a *cluster.Error", err, err)
			}
			if classified.Class != cluster.ClassUnknown {
				t.Errorf("class = %q, want %q: a file that is not there is not a file that is not private", classified.Class, cluster.ClassUnknown)
			}
			if got := classified.LogText(); !strings.Contains(got, "no kubeconfig after a creation the tool reported as done") {
				t.Errorf("LogText = %q, want the reason of plan E7", got)
			}
			assertNeutral(t, err)
		})
	}
}

// A link is never followed, to a perfect file or to nothing, and what it reaches is not changed:
// the proof is a target of 0644 that stays 0644.
func TestSecureCreatedNeverFollowsALink(t *testing.T) {
	t.Run("to a file of the user", func(t *testing.T) {
		home, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		target := filepath.Join(home, "elsewhere.yaml")
		writeMode(t, target, "users: [me]\n", 0o644)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}

		wantUnsafe(t, secureCreated(path))

		if got := modeOf(t, target); got != 0o644 {
			t.Errorf("the target went from 644 to %o: a mode is never changed through a link", got)
		}
		if readFile(t, target) != "users: [me]\n" || !isLink(t, path) {
			t.Error("the target or the link was touched")
		}
	})
	t.Run("to nothing", func(t *testing.T) {
		home, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		if err := os.Symlink(filepath.Join(home, "missing"), path); err != nil {
			t.Fatal(err)
		}
		wantUnsafe(t, secureCreated(path))
		if _, err := os.Lstat(filepath.Join(home, "missing")); !os.IsNotExist(err) {
			t.Errorf("something now exists behind the dangling link (%v)", err)
		}
	})
}

func TestSecureCreatedRefusesWhatIsNotARegularFile(t *testing.T) {
	t.Run("a directory", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		mkdirMode(t, path, 0o755)
		wantUnsafe(t, secureCreated(path))
		if got := modeOf(t, path); got != 0o755 {
			t.Errorf("the directory went from 755 to %o", got)
		}
	})
	// Opening a FIFO for reading blocks until a writer comes: the file is opened without waiting.
	t.Run("a named pipe, without blocking", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		if err := syscall.Mkfifo(path, 0o644); err != nil {
			t.Skipf("no named pipe here: %v", err)
		}
		done := make(chan error, 1)
		go func() { done <- secureCreated(path) }()
		select {
		case err := <-done:
			wantUnsafe(t, err)
		case <-time.After(2 * time.Second):
			// Let the blocked open go, so the test binary does not keep a stuck goroutine.
			if f, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
				_ = f.Close()
			}
			t.Fatal("secureCreated blocked on a named pipe: open it with O_NONBLOCK")
		}
		if got := modeOf(t, path); got != 0o644 {
			t.Errorf("the pipe went from 644 to %o", got)
		}
	})
}

// A file with a second name is not the dedicated one: whatever is written through one is written
// through the other. Nothing is changed, the other name included.
func TestSecureCreatedRefusesAFileWithASecondName(t *testing.T) {
	_, dir, path := kubeFixture(t)
	mkdirMode(t, dir, 0o700)
	config := filepath.Join(dir, "config")
	writeMode(t, config, "users: [me]\n", 0o644)
	if err := os.Link(config, path); err != nil {
		t.Skipf("no hard link here: %v", err)
	}

	wantUnsafe(t, secureCreated(path))

	if modeOf(t, config) != 0o644 || modeOf(t, path) != 0o644 || readFile(t, config) != "users: [me]\n" {
		t.Error("the file (or its other name) was changed")
	}
}

func TestSecureCreatedRefusesAFileOfAnotherOwner(t *testing.T) {
	for name, set := range map[string]func(testing.TB){
		"another user":          func(t testing.TB) { useOwner(t, foreignUID(), true) },
		"an owner not readable": func(t testing.TB) { useOwner(t, uint32(os.Getuid()), false) }, //nolint:gosec // a uid is never negative
	} {
		t.Run(name, func(t *testing.T) {
			_, _, path := writeCreated(t, 0o644)
			set(t)

			wantUnsafe(t, secureCreated(path))

			if got := modeOf(t, path); got != 0o644 {
				t.Errorf("the file went from 644 to %o: a file that is not ours is not changed", got)
			}
		})
	}
}
