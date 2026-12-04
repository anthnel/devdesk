//go:build unix

package clusters

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// Criterion 4: whichever line is picked, neither the file of the cluster nor the user's own ~/.kube/config
// is opened. A FIFO with no writer blocks an open for ever, so a choice that returns proves neither was
// opened (a read, a write, a stat that follows nothing would not block, but an open does).
func TestTheChoiceNeverOpensTheDedicatedKubeconfigNorTheUserOne(t *testing.T) {
	for _, tc := range choiceCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := useClipboard(t, nil)
			home := isolateHome(t)
			dir := filepath.Join(home, ".kube")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{dedicatedPath(home, "dev"), filepath.Join(dir, "config")} {
				if err := syscall.Mkfifo(path, 0o600); err != nil {
					t.Skipf("no FIFO on this file system: %v", err)
				}
				t.Cleanup(func() { // frees a reader that a regression would leave blocked in open(2)
					if f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
						_ = f.Close()
					}
				})
			}
			// The row is built by hand with Origin DevDesk: what the choice does about a file that is not what
			// the list said is not decided here, only that it never opens it.
			m := loadedWith(t, modelAtHome(t), prereqOK(), rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk))

			type outcome struct {
				opened bool
				footer string
			}
			done := make(chan outcome, 1)
			go func() {
				after, opened := tryPicking(t, m, tc.keys...)
				done <- outcome{opened: opened, footer: after.footer.Text()}
			}()
			select {
			case got := <-done:
				if !got.opened {
					t.Fatalf("Y opened no choice (footer %q)", got.footer)
				}
				if items := rec.Items(); len(items) != 1 || items[0] != tc.line(home, "dev") {
					t.Errorf("the clipboard received %q, want %q", items, tc.line(home, "dev"))
				}
				if got.footer == "" {
					t.Error("the pick said nothing: it either copies or says why it does not")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("the choice blocked: a kubeconfig was opened, and DevDesk must never read either of them")
			}
		})
	}
}

// A kubeconfig the user cannot read is the dedicated one all the same: both lines name the path to it.
func TestTheChoiceCopiesThePathOfAFileItCannotRead(t *testing.T) {
	for _, tc := range choiceCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := useClipboard(t, nil)
			home := isolateHome(t)
			writeKubeconfigs(t, home, "dev")
			if err := os.Chmod(dedicatedPath(home, "dev"), 0); err != nil {
				t.Fatal(err)
			}
			m := listedBy(t, modelAtHome(t), fakeBackend(clusterOf("dev", 1, 0)), prereqOK())

			answerChoice(t, yOpensChoice(t, m), tc.keys...)

			if got, want := rec.Items(), []string{tc.line(home, "dev")}; len(got) != 1 || got[0] != want[0] {
				t.Errorf("the clipboard received %q, want %q", got, want)
			}
		})
	}
}
