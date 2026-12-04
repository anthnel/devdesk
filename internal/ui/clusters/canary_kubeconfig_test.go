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
// on the clipboard is a line that points at the file. OC-67 adds the user's own ~/.kube/config, which holds
// the canary too: DevDesk neither opens nor shows nor changes it, and the two lines `Y` copies name it
// only as the default the shell reads.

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
	userConfig := filepath.Join(kube, "config") // the user's own file, where a merge would have written
	if err := os.WriteFile(userConfig, []byte(kubeconfigText), 0o600); err != nil {
		t.Fatal(err)
	}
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
	m, cmd = press(t, m, "Y") // opens the choice: nothing is copied yet
	m = feedRecorded(t, m, cmd, &seen)
	cur = m
	check("the choice of Y on dev")
	if !choiceIsOpen(m) {
		t.Fatal("Y on dev opened no choice")
	}
	if got := rec.Items(); len(got) != 0 {
		t.Fatalf("the choice wrote to the clipboard before anything was picked: %q", got)
	}

	for _, keys := range [][]string{keysAdd, keysOnly} {
		var got []tea.Msg
		m, got = answerChoice(t, m, keys...)
		for _, msg := range got {
			seen = append(seen, fmt.Sprintf("%+v %#v", msg, msg))
		}
		cur = m
		check("a line was copied: " + strings.Join(keys, ","))
		m, cmd = press(t, m, "Y")
		m = feedRecorded(t, m, cmd, &seen)
		cur = m
		check("the choice again")
	}
	m, _ = answerChoice(t, m, "esc")
	cur = m
	check("the choice cancelled")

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

	// The two lines Y put on the clipboard point at the file, and the proof the test could see them.
	want := []string{addOf(home, "dev"), exportOf(home, "dev")}
	if got := rec.Items(); !slices.Equal(got, want) {
		t.Fatalf("the clipboard received %q, want exactly %q", got, want)
	}
	for _, line := range want {
		if strings.Contains(line, canary.Value) {
			t.Fatalf("the line %q holds the canary: the test cannot tell the path from the content", line)
		}
	}

	// ~/.kube gained nothing and both files are as they were written: DevDesk wrote no file there, and the
	// user's own kubeconfig is untouched.
	entries, err := os.ReadDir(kube)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"config", "devdesk-dev.yaml"}) {
		t.Errorf("~/.kube holds %v, want only the two files the test wrote", names)
	}
	for _, path := range []string{dedicatedPath(home, "dev"), userConfig} {
		if got, err := os.ReadFile(path); err != nil || string(got) != kubeconfigText {
			t.Errorf("%s changed: %q, %v", filepath.Base(path), got, err)
		}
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
