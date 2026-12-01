package clusters

import (
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-66 (DEVDESK-884): helpers of the tests of `Y`. What the production code must provide for them to
// compile is in export.go: writeClipboard (func(string) error), KubeconfigExportCopiedMsg{Cluster, Err}
// and exportLine(path) (line, ok).

// kubeconfigText is what the tool writes: a client key where the canary stands.
const kubeconfigText = "apiVersion: v1\nkind: Config\nusers:\n- name: u\n  user:\n    client-key-data: " + canary.Value + "\n"

// useClipboard replaces the clipboard seam for one test: every write is recorded and answered with err.
// The default of the test binary panics (TestMain), so a test that does not call this one cannot reach
// the machine's clipboard.
func useClipboard(t *testing.T, err error) *canary.Recorder {
	t.Helper()
	rec := &canary.Recorder{}
	previous := writeClipboard
	writeClipboard = func(text string) error { rec.Record(text); return err }
	t.Cleanup(func() { writeClipboard = previous })
	return rec
}

// writeKubeconfigs makes ~/.kube (0700) under home and a dedicated file (0600) for each name.
func writeKubeconfigs(t *testing.T, home string, names ...string) {
	t.Helper()
	dir := filepath.Join(home, ".kube")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, "devdesk-"+name+".yaml"), []byte(kubeconfigText), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// dedicatedPath is where the dedicated kubeconfig of name stands under home.
func dedicatedPath(home, name string) string {
	return filepath.Join(home, ".kube", "devdesk-"+name+".yaml")
}

// exportOf is the line `Y` must copy for the dedicated kubeconfig of name, for a home whose path holds
// nothing a shell would read.
func exportOf(home, name string) string {
	return "export KUBECONFIG='" + dedicatedPath(home, name) + "'"
}

// listedWithKubeconfigs is the whole path a list takes: the files are written under a home of the test, the
// fake backend lists the clusters, ReadOrigin judges the files (Origin DevDesk) and the answer is fed back.
func listedWithKubeconfigs(t *testing.T, names ...string) (Model, string) {
	t.Helper()
	home := isolateHome(t)
	writeKubeconfigs(t, home, names...)
	var clusters []cluster.Cluster
	for _, name := range names {
		clusters = append(clusters, clusterOf(name, 1, 0))
	}
	m := listedBy(t, modelAtHome(t), fakeBackend(clusters...), prereqOK())
	if got := len(m.table.Items()); got != len(names) {
		t.Fatalf("the list holds %d rows, want %d", got, len(names))
	}
	return m, home
}

// pressY presses Y and runs the Cmd the way the program would, feeding every message back. It returns the
// model after the answer, the messages, and the Cmd's messages before they were fed.
func pressY(t *testing.T, m Model) (Model, []tea.Msg) {
	t.Helper()
	m, cmd := press(t, m, "Y")
	return run(t, m, cmd)
}

// pressRefused presses Y on a model where it must be refused: the Cmd it returns is only the expiry of the
// footer message, and the model returned still shows the refusal (the expiry is not fed back).
func pressRefused(t *testing.T, m Model) Model {
	t.Helper()
	next, cmd := press(t, m, "Y")
	for _, msg := range testutil.Msgs(cmd) {
		if _, ok := msg.(components.ClearFooterMsg); !ok {
			t.Errorf("a refused Y produced %T, want only the expiry of its message", msg)
		}
	}
	return next
}
