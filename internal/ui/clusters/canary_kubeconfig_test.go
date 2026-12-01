package clusters

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-66 (DEVDESK-884), criterion 4 and the case OC-23 asks of every story that adds a place a secret could
// reach: the content of a kubeconfig is neither logged, nor shown, nor cached, nor copied. The file holds a
// client key where the canary stands; a walk through the whole gesture (the list, the nodes, `Y` at both
// levels, a read again) asserts the canary is on no surface DevDesk owns, and that the one thing `Y` put
// on the clipboard is a line that points at the file.

func TestTheContentOfAKubeconfigIsNeverLoggedShownCachedOrCopied(t *testing.T) {
	home, _ := canary.Home(t) // the Files surface of the whole home would read the kubeconfig itself: see below
	logs := canary.CaptureLog(t, "DevDesk log")
	rec := useClipboard(t, nil)

	var surfaces canary.Surfaces
	// One Files surface per directory DevDesk could write to, each proved wired: ~/.kube is judged by its names.
	for _, dir := range []string{".devdesk", ".cache", ".config", ".local"} {
		root := filepath.Join(home, dir)
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		files := canary.Files("files under ~/"+dir, root)
		canary.AssertWired(t, root, files)
		surfaces.Add(files)
	}
	writeKubeconfigs(t, home, "dev")
	kube := filepath.Join(home, ".kube")
	canary.AssertPresent(t, canary.Static("the kubeconfig the test wrote", kubeconfigText))
	canary.AssertWired(t, kube, canary.Files("files under ~/.kube", kube)) // a Files surface here would see the file itself

	var seen []string // every message a Cmd produced, as a log line could print it
	var cur Model
	surfaces.Add(
		logs, canary.Environ("DevDesk process environment"), rec.Surface("the clipboard"),
		canary.Text("body", func() string { return ansi.Strip(cur.Render()) }),
		canary.Text("raw body", func() string { return cur.Render() }),
		canary.Text("footer", func() string { return ansi.Strip(cur.RenderFooter(160)) }),
		canary.Lines("footer status", func() []string { return []string{cur.status().Text, cur.footer.Text()} }),
		canary.Lines("header", func() []string {
			var out []string
			for _, i := range cur.GetHeaderInfo("work") {
				out = append(out, i.Key, i.Value)
			}
			return out
		}),
		canary.Lines("shortcuts", func() []string {
			var out []string
			for _, s := range cur.GetShortcuts() {
				out = append(out, s.Key, s.Description)
			}
			return out
		}),
		canary.Lines("help", func() []string { return helpText(cur.GetHelpContent()) }),
		canary.Lines("rows", func() []string {
			var out []string
			for _, r := range cur.table.Items() {
				out = append(out, fmt.Sprintf("%+v", r))
			}
			return out
		}),
		canary.Lines("the messages the Cmds produced", func() []string { return seen }),
	)
	check := func(step string) {
		t.Helper()
		t.Logf("canary check after: %s", step)
		surfaces.AssertAbsent(t)
	}

	fake := fakeBackend(clusterOf("dev", 3, 0), clusterOf("ci", 0, 2))
	m := modelAtHome(t)
	m, cmd := step(t, m, answerOf(fake, prereqOK()))
	m = feedRecorded(t, m, cmd, &seen)
	cur = m
	check("the list")

	m = selectName(t, m, "dev")
	cur = m
	check("the cursor on dev")

	m, cmd = press(t, m, "right")
	m = feedRecorded(t, m, cmd, &seen)
	cur = m
	check("the nodes of dev")

	m, cmd = press(t, m, "Y") // greyed inside a cluster: nothing is copied
	m = feedRecorded(t, m, cmd, &seen)
	cur = m
	check("Y inside a cluster")
	if got := rec.Items(); len(got) != 0 {
		t.Fatalf("Y inside a cluster wrote to the clipboard: %q", got)
	}

	m, _ = press(t, m, "esc")
	m, cmd = press(t, m, "Y")
	m = feedRecorded(t, m, cmd, &seen)
	cur = m
	check("Y on dev")

	m, cmd = press(t, m, "ctrl+r")
	for _, msg := range testutil.Msgs(cmd) {
		if _, ok := msg.(shared.ClusterPrerequisitesRequestMsg); ok {
			seen = append(seen, fmt.Sprintf("%+v", msg))
		}
	}
	m, cmd = step(t, m, answerOf(fake, prereqOK()))
	m = feedRecorded(t, m, cmd, &seen)
	cur = m
	check("a read again")

	// The one thing Y put on the clipboard points at the file, and the proof the test could see it.
	want := exportOf(home, "dev")
	if got := rec.Items(); !slices.Equal(got, []string{want}) {
		t.Fatalf("the clipboard received %q, want exactly %q", got, want)
	}
	if strings.Contains(want, canary.Value) {
		t.Fatalf("the line %q holds the canary: the test cannot tell the path from the content", want)
	}

	// ~/.kube gained nothing and the file is as the tool wrote it: DevDesk wrote no file there.
	entries, err := os.ReadDir(kube)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "devdesk-dev.yaml" {
		t.Errorf("~/.kube holds %v, want only the file the test wrote", entries)
	}
	if got, err := os.ReadFile(dedicatedPath(home, "dev")); err != nil || string(got) != kubeconfigText {
		t.Errorf("the kubeconfig changed: %q, %v", got, err)
	}
}

// feedRecorded runs a Cmd the way the program would, feeds every message back (a request for the router is
// kept, not fed), and records each message as a log line could print it.
func feedRecorded(t *testing.T, m Model, cmd tea.Cmd, seen *[]string) Model {
	t.Helper()
	for _, msg := range testutil.Msgs(cmd) {
		*seen = append(*seen, fmt.Sprintf("%+v %#v", msg, msg))
		if _, ok := msg.(shared.ClusterPrerequisitesRequestMsg); ok {
			continue
		}
		m, _ = step(t, m, msg)
	}
	return m
}
