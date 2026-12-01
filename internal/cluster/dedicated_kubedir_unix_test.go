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

// OC-63a2 (DEVDESK-880), review finding 3: ReadDedicatedFiles never opens a kubeconfig, but it opened
// ~/.kube itself (os.Open), and an open of a FIFO with no writer blocks for ever: the one read of the list,
// and with it the whole view, would hang on a ~/.kube that is not a directory. The directory is judged by
// its lstat first, like the files in it, and only a directory (or a link that resolves to one) is read.

func TestReadDedicatedFilesOfAKubeDirectoryThatIsAFIFODoesNotBlock(t *testing.T) {
	home := t.TempDir()
	kube := filepath.Join(home, ".kube")
	if err := syscall.Mkfifo(kube, 0o600); err != nil {
		t.Skipf("no FIFO on this file system: %v", err)
	}
	t.Cleanup(func() { // frees a reader that a regression would leave blocked in open(2)
		if f, err := os.OpenFile(kube, os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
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
		if a.err == nil && len(a.got) != 0 {
			t.Errorf("got %v from a ~/.kube that is a FIFO, want nothing invented", a.got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ReadDedicatedFiles blocked on ~/.kube that is a FIFO: the directory was opened before it was judged (OC-66 criterion 4)")
	}
}

// A ~/.kube that is a link to a directory is read as before: it is the way many people keep it.
func TestReadDedicatedFilesOfAKubeDirectoryThatIsALinkToADirectoryIsStillRead(t *testing.T) {
	home := t.TempDir()
	target := writeSized(t, t.TempDir(), "dev", 28, 0o600) // <elsewhere>/.kube/devdesk-dev.yaml
	if err := os.Symlink(filepath.Dir(target), filepath.Join(home, ".kube")); err != nil {
		t.Fatal(err)
	}

	got, err := cluster.ReadDedicatedFiles(home)
	if err != nil || got["dev"] != cluster.DedicatedResidue {
		t.Errorf("got %v, %v, want dev = DedicatedResidue through the link", got, err)
	}
}
