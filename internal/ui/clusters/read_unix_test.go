//go:build unix

package clusters

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-62 (DEVDESK-879), step 62a.3, the half that needs a FIFO or a mode: the view never opens the
// dedicated kubeconfig (OC-66 criterion 4: it is judged by os.Lstat and nothing else).

// A FIFO with no writer blocks an open for ever: the list arriving proves the file was not opened.
func TestTheListNeverOpensTheDedicatedKubeconfig(t *testing.T) {
	home := isolateHome(t)
	path := filepath.Join(home, ".kube", "devdesk-dev.yaml")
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
	_, cmd := step(t, modelAtHome(t), answerOf(fakeBackend(clusterOf("dev", 3, 0)), prereqOK()))

	done := make(chan ClustersListedMsg, 1)
	go func() {
		if msg, ok := testutil.MsgOf[ClustersListedMsg](cmd); ok {
			done <- msg
		}
	}()
	select {
	case msg := <-done:
		if msg.Err != nil || len(msg.Rows) != 1 {
			t.Fatalf("the read produced %+v", msg)
		}
		if got := msg.Rows[0].Origin; got != cluster.OriginOther {
			t.Errorf("origin = %v, want other: a FIFO is not the file the tool wrote", got)
		}
		if got := msg.Rows[0].Kubeconfig; got != path {
			t.Errorf("kubeconfig = %q, want %q", got, path)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the read blocked: the dedicated kubeconfig was opened, and DevDesk must only Lstat it")
	}
}

// A file the user cannot read is the dedicated one all the same.
func TestAnUnreadableKubeconfigIsStillDevDesks(t *testing.T) {
	home := isolateHome(t)
	path := filepath.Join(home, ".kube", "devdesk-dev.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	m := listedBy(t, modelAtHome(t), fakeBackend(clusterOf("dev", 3, 0)), prereqOK())

	if got := m.table.Items()[0].Origin; got != cluster.OriginDevDesk {
		t.Errorf("origin = %v, want DevDesk: the presence is what counts, and opening would have failed", got)
	}
}
