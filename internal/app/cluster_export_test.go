package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/clusters"
)

// OC-66 (DEVDESK-884): the clipboard write of `Y` is a Cmd, so its answer can arrive after the user went to
// another view. The router hands it to the Clusters view wherever the user is; without a case it would go to
// the view on screen and the footer of the Clusters view would never say the line was copied.
func TestTheAnswerOfYReachesTheClustersViewOffScreen(t *testing.T) {
	for name, tc := range map[string]struct {
		msg  clusters.KubeconfigExportCopiedMsg
		want string
	}{
		"a copy":    {clusters.KubeconfigExportCopiedMsg{Cluster: "dev"}, "Copied: adds 'dev' to KUBECONFIG — paste it in your terminal"},
		"a failure": {clusters.KubeconfigExportCopiedMsg{Cluster: "dev", Err: errors.New("no clipboard")}, "Could not reach the clipboard — check logs"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newCreationBench(t)
			b.p.command("clusters")
			b.p.command("jobs") // the user leaves; the clusters view stays alive

			_, cmd := b.a.Update(tc.msg)
			b.p.run(cmd)
			b.p.settle()

			if got := footerOfClusters(t, b.a); !strings.Contains(got, tc.want) {
				t.Errorf("the footer of the Clusters view is %q, want %q", got, tc.want)
			}
		})
	}
}

// The whole gesture through the router: `Y` opens the choice, a pick copies the line of the button and the
// footer of the view says which one. Without a case in the router for the answer, the footer would stay empty.
func TestYOpensTheChoiceAndAPickCopiesALineThroughTheRouter(t *testing.T) {
	for _, tc := range []struct {
		name   string
		keys   []string
		prefix string // what the line starts with
		footer string
	}{
		{"the addition", []string{"enter"}, `export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'`, "Copied: adds 'ci' to KUBECONFIG — paste it in your terminal"},
		{"the line alone", []string{"right", "enter"}, `export KUBECONFIG='`, "Copied: only 'ci' in KUBECONFIG — paste it in your terminal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var copied []string
			previous := clusters.SwapClipboardForTest(func(line string) error { copied = append(copied, line); return nil })
			t.Cleanup(func() { clusters.SwapClipboardForTest(previous) })

			b := newCreationBench(t)
			b.let()
			home, err := os.UserHomeDir()
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(home, ".kube")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"dev", "ci"} {
				if err := os.WriteFile(filepath.Join(dir, "devdesk-"+name+".yaml"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			b.p.command("clusters")

			b.p.key("Y")
			if !strings.Contains(clustersFrame(b.a), "with kubectl") {
				t.Fatalf("Y opened no choice:\n%s", clustersFrame(b.a))
			}
			if len(copied) != 0 {
				t.Fatalf("Y copied %q before anything was picked", copied)
			}

			b.p.keys(tc.keys...)

			want := tc.prefix + filepath.Join(dir, "devdesk-ci.yaml") + "'"
			if len(copied) != 1 || copied[0] != want {
				t.Errorf("the clipboard got %q, want [%q]", copied, want)
			}
			if got := footerOfClusters(t, b.a); !strings.Contains(got, tc.footer) {
				t.Errorf("the footer of the Clusters view is %q, want %q", got, tc.footer)
			}
			if strings.Contains(clustersFrame(b.a), "with kubectl") {
				t.Error("the choice is still open after the pick")
			}
		})
	}
}
