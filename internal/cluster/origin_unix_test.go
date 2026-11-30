//go:build unix

package cluster_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-62 (DEVDESK-879), step 62a.1, the half that needs a link, a FIFO or a mode: DevDesk judges the
// dedicated kubeconfig by os.Lstat and never opens it, so it neither follows a link nor blocks on a
// FIFO nor needs the right to read the file.

func TestReadOriginOfALinkIsOther(t *testing.T) {
	home := t.TempDir()
	outside := filepath.Join(t.TempDir(), "elsewhere.yaml")
	if err := os.WriteFile(outside, []byte("a regular file outside ~/.kube"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := dedicatedPath(home, "dev")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}

	origin, got := cluster.ReadOrigin(home, mustName(t, "dev"))

	if origin != cluster.OriginOther {
		t.Errorf("origin = %v, want OriginOther: a link is not the file the tool wrote, and it is not followed", origin)
	}
	if got != path {
		t.Errorf("path = %q, want %q", got, path)
	}
}

func TestReadOriginOfADanglingLinkIsOther(t *testing.T) {
	home := t.TempDir()
	path := dedicatedPath(home, "dev")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "nowhere"), path); err != nil {
		t.Fatal(err)
	}
	if origin, _ := cluster.ReadOrigin(home, mustName(t, "dev")); origin != cluster.OriginOther {
		t.Errorf("origin = %v, want OriginOther", origin)
	}
}

func TestReadOriginOfADirectoryIsOther(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(dedicatedPath(home, "dev"), 0o700); err != nil {
		t.Fatal(err)
	}
	if origin, _ := cluster.ReadOrigin(home, mustName(t, "dev")); origin != cluster.OriginOther {
		t.Errorf("origin = %v, want OriginOther: a directory is not a kubeconfig", origin)
	}
}

// A FIFO with no writer blocks an open for ever: the answer arriving proves the file was never
// opened (OC-66 criterion 4).
func TestReadOriginOfAFIFOIsOtherAndDoesNotBlock(t *testing.T) {
	home := t.TempDir()
	path := dedicatedPath(home, "dev")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("no FIFO on this file system: %v", err)
	}
	// Frees a reader that a regression would leave blocked in open(2).
	t.Cleanup(func() {
		if f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	})

	done := make(chan cluster.Origin, 1)
	go func() {
		origin, _ := cluster.ReadOrigin(home, mustName(t, "dev"))
		done <- origin
	}()
	select {
	case origin := <-done:
		if origin != cluster.OriginOther {
			t.Errorf("origin = %v, want OriginOther: a FIFO is not a regular file", origin)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ReadOrigin blocked on a FIFO: the file was opened, and DevDesk must only Lstat it")
	}
}

// A regular file the user cannot read is still the dedicated one: the mode is not looked at, and the
// file is not opened (a read would fail with EACCES and say Unknown).
func TestReadOriginDoesNotNeedTheRightToReadTheFile(t *testing.T) {
	home := t.TempDir()
	path := writeDedicated(t, home, "dev", 0o600)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	if origin, _ := cluster.ReadOrigin(home, mustName(t, "dev")); origin != cluster.OriginDevDesk {
		t.Errorf("origin = %v, want OriginDevDesk: Lstat needs no read permission, opening would", origin)
	}
}

// Not knowing is not knowing it is a no: when ~/.kube cannot be searched, the answer is Unknown, not
// "other".
func TestReadOriginOfAnUnreadableDirectoryIsUnknown(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root searches every directory")
	}
	home := t.TempDir()
	path := writeDedicated(t, home, "dev", 0o600)
	kube := filepath.Dir(path)
	if err := os.Chmod(kube, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(kube, 0o700) })

	origin, got := cluster.ReadOrigin(home, mustName(t, "dev"))

	if origin != cluster.OriginUnknown {
		t.Errorf("origin = %v, want OriginUnknown: the presence of the file could not be read", origin)
	}
	if got != path {
		t.Errorf("path = %q, want %q: the path is computed, not read", got, path)
	}
}
