//go:build unix

package kind

import (
	"context"
	"os"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-70 (DEVDESK-888), criterion 2: stopping and starting a cluster leave its dedicated kubeconfig alone. The
// file holds the administrator's client key and DevDesk never opens it (D194): a FIFO at its path would block
// any `open` for good, so a call that ends proves none was made, and a mode, an inode and a directory that did
// not move prove no path was changed either. And a home that has no ~/.kube gets none: a stop is not a creation.

func TestStopAndStartNeverTouchTheKubeconfig(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tc := range []struct {
			o     op
			state string
			verb  string
		}{{powerOps[0], "running", "stop"}, {powerOps[1], "exited", "start"}} {
			t.Run(tc.o.name, func(t *testing.T) {
				home, dir, path := kubeFixture(t)
				mkdirMode(t, dir, 0o700)
				if err := syscall.Mkfifo(path, 0o600); err != nil {
					t.Fatalf("Mkfifo: %v", err)
				}
				before := lstat(t, path)
				dirBefore := lstat(t, dir)
				entries := entryNames(t, dir)
				homeEntries := entryNames(t, home)
				installPower(t, shape, oneNode(tc.state), lifecycle(shape, tc.verb, nodeID(1), "", 0))
				useProbe(t, time.Millisecond, ready)

				done := make(chan error, 1)
				go func() { done <- tc.o.call(openBackend(t, shape), context.Background(), mustNewName(t, "dev")) }()
				select {
				case err := <-done:
					if err != nil {
						t.Errorf("%s = %v", tc.o.name, err)
					}
				case <-time.After(2 * time.Second):
					t.Fatalf("%s did not end in 2 s: something opened the FIFO of the dedicated kubeconfig", tc.o.name)
				}

				after := lstat(t, path)
				if !os.SameFile(before, after) || before.Mode() != after.Mode() {
					t.Errorf("the dedicated kubeconfig changed: %v then %v", before.Mode(), after.Mode())
				}
				if dirAfter := lstat(t, dir); !os.SameFile(dirBefore, dirAfter) || dirBefore.Mode() != dirAfter.Mode() {
					t.Errorf("~/.kube changed: %v then %v", dirBefore.Mode(), dirAfter.Mode())
				}
				if got := entryNames(t, dir); !slices.Equal(got, entries) {
					t.Errorf("~/.kube holds %q after, %q before", got, entries)
				}
				if got := entryNames(t, home); !slices.Equal(got, homeEntries) {
					t.Errorf("the home holds %q after, %q before", got, homeEntries)
				}
			})
		}
	})
}

func TestStopAndStartCreateNothingUnderTheHome(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tc := range []struct {
			o     op
			state string
			verb  string
		}{{powerOps[0], "running", "stop"}, {powerOps[1], "exited", "start"}} {
			t.Run(tc.o.name, func(t *testing.T) {
				home := privateHome(t)
				installPower(t, shape, oneNode(tc.state), lifecycle(shape, tc.verb, nodeID(1), "", 0))
				useProbe(t, time.Millisecond, ready)

				if err := tc.o.call(openBackend(t, shape), context.Background(), mustNewName(t, "dev")); err != nil {
					t.Fatalf("%s = %v", tc.o.name, err)
				}

				if got := entryNames(t, home); len(got) != 0 {
					t.Errorf("the home holds %q, want nothing: a stop and a start write no file and make no directory (~/.kube included)", got)
				}
			})
		}
	})
}

func lstat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func entryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}
