package clusters

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/shared"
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

// exportOf is the line the choice "Use this cluster only" must copy for the dedicated kubeconfig of name,
// for a home whose path holds nothing a shell would read.
func exportOf(home, name string) string {
	return "export KUBECONFIG='" + filepath.ToSlash(dedicatedPath(home, name)) + "'"
}

// addPrefix is the half of the line "Add to KUBECONFIG" copies that the user's shell expands: the list in
// force, or the default kubectl reads when the variable is empty or unset, then the separator.
const addPrefix = `export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"`

// addOf is the line "Add to KUBECONFIG" must copy for the dedicated kubeconfig of name, for a home whose
// path holds nothing a shell would read. It is spelled out here and not built by addLine, so a test of
// the view does not stand on the function it tests.
func addOf(home, name string) string {
	return addPrefix + "'" + filepath.ToSlash(dedicatedPath(home, name)) + "'"
}

// The two actions of the choice `Y` opens, as the buttons spell them.
const (
	choiceAdd  = "Add to KUBECONFIG"
	choiceOnly = "Use this cluster only"
)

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

// choiceIsOpen reports whether the choice of Y is on screen and holds the keyboard.
func choiceIsOpen(m Model) bool {
	return m.InEditMode() && strings.Contains(joined(m.Render()), "with kubectl")
}

// yOpensChoice presses Y and requires the choice between the two lines to be open.
func yOpensChoice(t testing.TB, m Model) Model {
	t.Helper()
	next, _ := press(t, m, "Y")
	if !choiceIsOpen(next) {
		t.Fatalf("Y opened no choice (footer %q at %v)", next.footer.Text(), next.footer.Level())
	}
	return next
}

// deliverAll runs a Cmd and feeds every message it produced back to the model, then does the same with the
// Cmds that feeding produced, as the program would. The expiry of a footer message is not fed (the message
// must stay on screen for the test to read it) and a request for the router is returned, not fed. It
// returns the model and every message seen, appended to seen.
func deliverAll(t testing.TB, m Model, cmd tea.Cmd, seen []tea.Msg) (Model, []tea.Msg) {
	t.Helper()
	for depth := 0; cmd != nil && depth < 4; depth++ {
		var next []tea.Cmd
		for _, msg := range testutil.Msgs(cmd) {
			seen = append(seen, msg)
			switch msg.(type) {
			case components.ClearFooterMsg, shared.ClusterPrerequisitesRequestMsg:
				continue
			}
			var c tea.Cmd
			m, c = step(t, m, msg)
			next = append(next, c)
		}
		cmd = tea.Batch(next...)
	}
	return m, seen
}

// answerChoice presses the keys of an open choice and delivers everything they set going. It returns the
// model and every message seen.
func answerChoice(t testing.TB, m Model, keys ...string) (Model, []tea.Msg) {
	t.Helper()
	var seen []tea.Msg
	for _, key := range keys {
		var cmd tea.Cmd
		m, cmd = press(t, m, key)
		m, seen = deliverAll(t, m, cmd, seen)
	}
	return m, seen
}

// The keys that reach each button of an open choice from its first one: Add to KUBECONFIG has the focus,
// Use this cluster only is one step to the right, Cancel is the last.
var (
	keysAdd    = []string{"enter"}
	keysOnly   = []string{"right", "enter"}
	keysCancel = []string{"right", "right", "enter"}
)

// pickedCmd presses the keys of an open choice and delivers to the model only the answer the last one
// produced; it returns the model and the Cmd that handling the answer returned, not run, so a test can see
// what Update did before any Cmd did anything.
func pickedCmd(t testing.TB, m Model, keys ...string) (Model, tea.Cmd) {
	t.Helper()
	for i, key := range keys {
		var cmd tea.Cmd
		m, cmd = press(t, m, key)
		if i < len(keys)-1 {
			continue
		}
		for _, msg := range testutil.Msgs(cmd) {
			switch msg.(type) {
			case components.ChoiceModalPickedMsg, components.ChoiceModalCancelledMsg:
				return step(t, m, msg)
			}
		}
		t.Fatalf("%q answered nothing: the choice is not on a button it can pick", key)
	}
	return m, nil
}

// pressY opens the choice of Y, picks "Use this cluster only" and delivers the copy. It returns the model
// after the answer and the messages. The tests of OC-66 keep their assertions through it: that line is the
// one `Y` used to copy straight away.
func pressY(t testing.TB, m Model) (Model, []tea.Msg) {
	t.Helper()
	return answerChoice(t, yOpensChoice(t, m), keysOnly...)
}

// refusedAtThePick opens the choice, picks with keys and returns the model that shows the refusal: nothing
// was copied (the caller reads the clipboard), the footer says why at Warn, and the choice is closed.
func refusedAtThePick(t testing.TB, m Model, keys ...string) Model {
	t.Helper()
	opened := yOpensChoice(t, m)
	next, msgs := answerChoice(t, opened, keys...)
	for _, msg := range msgs {
		if copied, ok := msg.(KubeconfigExportCopiedMsg); ok {
			t.Errorf("a refused pick produced %+v: nothing may be written for a path that cannot be pasted", copied)
		}
	}
	if choiceIsOpen(next) {
		t.Error("the choice is still open after a refused pick")
	}
	return next
}
