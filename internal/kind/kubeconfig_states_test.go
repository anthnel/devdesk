//go:build unix

package kind

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b3a (DEVDESK-970), step A3, first half: the dedicated file gets a fourth state (plan E2).
//
// A regular file of the user, of mode exactly 0600 with one link, is either the residue the tool
// keeps after a deletion (28 bytes, OC-58 section 5) or a kubeconfig that holds a cluster: a
// certificate in base64 alone is over 1 KiB. The size tells them apart WITHOUT reading the content
// (OC-66 criterion 4: DevDesk never reads a kubeconfig):
//
//	const residueMaxBytes = 64
//	fileResidue:     private, regular, one link, size <= residueMaxBytes
//	fileCredentials: private, regular, one link, size  > residueMaxBytes   (new, after fileResidue)
//	fileUnsafe, fileAbsent: as before
//
// Delete treats the two alike (it starts the tool, then removes the file); Create (59b3b) refuses
// fileCredentials as a name taken: a dedicated kubeconfig with credentials exists while no cluster
// of this name is listed.

func TestInspectDedicatedTellsTheResidueFromCredentialsBySize(t *testing.T) {
	for _, tt := range []struct {
		name string
		size int
		want fileState
	}{
		{"an empty file", 0, fileResidue},
		{"the 28 bytes the tool keeps", len(measuredEmptiedKubeconfig), fileResidue},
		{"63 bytes", 63, fileResidue},
		{"exactly 64 bytes", 64, fileResidue},
		{"65 bytes", 65, fileCredentials},
		{"4 KiB, a kubeconfig that holds a certificate", 4096, fileCredentials},
		{"1 MiB", 1 << 20, fileCredentials},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, dir, path := kubeFixture(t)
			mkdirMode(t, dir, 0o700)
			content := strings.Repeat("x", tt.size) // opaque: the state never depends on what is inside
			if tt.size == len(measuredEmptiedKubeconfig) {
				content = measuredEmptiedKubeconfig
			}
			writeMode(t, path, content, 0o600)

			state, err := inspectDedicated(path)

			if err != nil || state != tt.want {
				t.Errorf("inspectDedicated(%d bytes) = (%v, %v), want (%v, nil)", tt.size, state, err, tt.want)
			}
			if got := readFile(t, path); got != content || modeOf(t, path) != 0o600 {
				t.Error("inspecting changed the file")
			}
		})
	}
}

func TestTheFourStatesOfTheDedicatedFileAreDistinct(t *testing.T) {
	states := map[fileState]string{fileAbsent: "absent", fileResidue: "residue", fileCredentials: "credentials", fileUnsafe: "unsafe"}
	if len(states) != 4 {
		t.Errorf("%d distinct states, want 4: two of fileAbsent, fileResidue, fileCredentials and fileUnsafe are equal", len(states))
	}
}

// Whatever its size, a file that is not a private regular file of the user, with one name, is
// unsafe: the size only splits the good ones.
func TestInspectDedicatedALargeFileIsUnsafeWhenItIsNotPrivate(t *testing.T) {
	big := strings.Repeat("x", 4096)
	t.Run("another mode", func(t *testing.T) {
		for _, mode := range []fs.FileMode{0o644, 0o640, 0o400, 0o700, 0o666} {
			_, dir, path := kubeFixture(t)
			mkdirMode(t, dir, 0o700)
			writeMode(t, path, big, mode)
			if state, err := inspectDedicated(path); err != nil || state != fileUnsafe {
				t.Errorf("mode %o: inspectDedicated = (%v, %v), want (unsafe, nil)", mode, state, err)
			}
		}
	})
	t.Run("another owner", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		writeMode(t, path, big, 0o600)
		useOwner(t, foreignUID(), true)
		if state, err := inspectDedicated(path); err != nil || state != fileUnsafe {
			t.Errorf("inspectDedicated = (%v, %v), want (unsafe, nil)", state, err)
		}
	})
	t.Run("an owner that cannot be read", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		writeMode(t, path, big, 0o600)
		useOwner(t, uint32(os.Getuid()), false) //nolint:gosec // a uid is never negative
		if state, err := inspectDedicated(path); err != nil || state != fileUnsafe {
			t.Errorf("inspectDedicated = (%v, %v), want (unsafe, nil)", state, err)
		}
	})
	t.Run("a second name", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		config := filepath.Join(dir, "config")
		writeMode(t, config, big, 0o600)
		if err := os.Link(config, path); err != nil {
			t.Skipf("no hard link here: %v", err)
		}
		if state, err := inspectDedicated(path); err != nil || state != fileUnsafe {
			t.Errorf("inspectDedicated = (%v, %v), want (unsafe, nil)", state, err)
		}
	})
	t.Run("a link", func(t *testing.T) {
		home, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		target := filepath.Join(home, "elsewhere.yaml")
		writeMode(t, target, big, 0o600)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		if state, err := inspectDedicated(path); err != nil || state != fileUnsafe {
			t.Errorf("inspectDedicated = (%v, %v), want (unsafe, nil)", state, err)
		}
	})
}

// Delete of a dedicated kubeconfig that holds credentials (the cluster of the same name on the
// other engine, or one deleted outside DevDesk): the tool is started and the file goes after an
// exit 0, exactly as for the residue, and stays after a failure.
func TestDeleteOfAKubeconfigThatHoldsCredentials(t *testing.T) {
	credentials := "apiVersion: v1\nclusters:\n- cluster:\n    certificate-authority-data: " + strings.Repeat("A", 2048) + "\n  name: kind-dev\nkind: Config\n"
	t.Run("an exit 0 removes it", func(t *testing.T) {
		forEachEngine(t, func(t *testing.T, shape engine.Shape) {
			w := newWorld(t)
			mkdirMode(t, w.dir, 0o700)
			writeMode(t, w.path, credentials, 0o600)
			writeMode(t, filepath.Join(w.dir, "config"), "user: me\n", 0o600)
			fake := install(t, shape, []fakecli.Exchange{kindExchange(w.argv("dev"), "", deleteStderr(shape, measuredDeleteOneNode), 0)})

			if err := open(t, shape).Delete(context.Background(), w.name, w.path); err != nil {
				t.Fatalf("Delete = %v, want nil", err)
			}
			if got := toolsRun(fake); len(got) != 1 || got[0] != toolBinary {
				t.Errorf("processes started = %v, want the tool once", got)
			}
			if w.exists() {
				t.Error("the kubeconfig with credentials is still there after the cluster was deleted")
			}
			if readFile(t, filepath.Join(w.dir, "config")) != "user: me\n" {
				t.Error("the config of the user was touched")
			}
		})
	})
	t.Run("a failure leaves it", func(t *testing.T) {
		forEachEngine(t, func(t *testing.T, shape engine.Shape) {
			w := newWorld(t)
			mkdirMode(t, w.dir, 0o700)
			writeMode(t, w.path, credentials, 0o600)
			install(t, shape, []fakecli.Exchange{kindExchange(w.argv("dev"), "", deleteStderr(shape, "ERROR: failed to delete cluster \"dev\": something broke\n"), 1)})

			err := open(t, shape).Delete(context.Background(), w.name, w.path)

			_ = wantClass(t, err, cluster.ClassUnknown, cluster.OpDelete)
			if got := readFile(t, w.path); got != credentials {
				t.Error("the kubeconfig was touched after a failure of the tool")
			}
		})
	})
}
