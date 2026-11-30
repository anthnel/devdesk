//go:build unix

package cluster_test

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-63a2 (DEVDESK-880), step 11: the half of ReadDedicatedFiles that needs a link, a FIFO or a mode.
// The file is judged by the lstat of its directory entry: a link is not followed, a FIFO is not opened
// (an open with no writer blocks for ever), and a file the user cannot read is still looked at.

func TestReadDedicatedFilesOfALinkIsOtherAndItsTargetIsNotRead(t *testing.T) {
	home := t.TempDir()
	outside := filepath.Join(t.TempDir(), "elsewhere.yaml")
	if err := os.WriteFile(outside, make([]byte, 500), 0o600); err != nil {
		t.Fatal(err)
	}
	path := dedicatedPath(home, "dev")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "nowhere"), dedicatedPath(home, "dangling")); err != nil {
		t.Fatal(err)
	}

	got, err := cluster.ReadDedicatedFiles(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dev", "dangling"} {
		if got[name] != cluster.DedicatedOther {
			t.Errorf("%s = %v, want DedicatedOther: a link is not followed, whatever its target weighs", name, got[name])
		}
	}
}

func TestReadDedicatedFilesOfADirectoryIsOther(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(dedicatedPath(home, "dev"), 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := cluster.ReadDedicatedFiles(home)
	if err != nil || got["dev"] != cluster.DedicatedOther {
		t.Errorf("got %v, %v, want dev = DedicatedOther", got, err)
	}
}

func TestReadDedicatedFilesOfAFIFODoesNotBlock(t *testing.T) {
	home := t.TempDir()
	path := dedicatedPath(home, "dev")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("no FIFO on this file system: %v", err)
	}
	t.Cleanup(func() { // frees a reader that a regression would leave blocked in open(2)
		if f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	})

	type answer struct {
		got map[string]cluster.DedicatedFile
		err error
	}
	done := make(chan answer, 1)
	go func() {
		got, err := cluster.ReadDedicatedFiles(home)
		done <- answer{got, err}
	}()
	select {
	case a := <-done:
		if a.err != nil || a.got["dev"] != cluster.DedicatedOther {
			t.Errorf("got %v, %v, want dev = DedicatedOther", a.got, a.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ReadDedicatedFiles blocked on a FIFO: the file was opened, and DevDesk must only lstat it (OC-66 criterion 4)")
	}
}

// A file the user cannot read is still looked at: opening it would fail, the lstat does not.
func TestReadDedicatedFilesNeverOpensAFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file, so the test proves nothing")
	}
	home := t.TempDir()
	path := writeSized(t, home, "dev", 200, 0o600)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	got, err := cluster.ReadDedicatedFiles(home)
	if err != nil || got["dev"] != cluster.DedicatedHeld {
		t.Errorf("got %v, %v, want dev = DedicatedHeld: the size comes from the directory entry, never from a read", got, err)
	}
}

// At most 1 000 entries are read: a directory with many more says what it read and stops, with no error.
func TestReadDedicatedFilesStopsAfterAThousandEntries(t *testing.T) {
	home := t.TempDir()
	kube := filepath.Join(home, ".kube")
	if err := os.MkdirAll(kube, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range 1200 {
		if err := os.WriteFile(filepath.Join(kube, fmt.Sprintf("devdesk-c%04d.yaml", i)), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	got, err := cluster.ReadDedicatedFiles(home)
	if err != nil {
		t.Fatalf("a directory with many entries is not an error: %v", err)
	}
	if len(got) == 0 || len(got) > 1000 {
		t.Errorf("got %d entries, want between 1 and 1000", len(got))
	}
}

// ~/.kube that cannot be searched is an error, not "nothing there": a view that took it for an empty
// directory would offer a name that is taken.
func TestReadDedicatedFilesOfAnUnreadableDirectoryIsAnError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root searches every directory")
	}
	home := t.TempDir()
	path := writeSized(t, home, "dev", 200, 0o600)
	kube := filepath.Dir(path)
	if err := os.Chmod(kube, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(kube, 0o700) })

	if got, err := cluster.ReadDedicatedFiles(home); err == nil {
		t.Errorf("got %v with no error: not knowing is not knowing it is empty", got)
	}
}
