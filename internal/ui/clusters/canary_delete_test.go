package clusters

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// OC-65b (DEVDESK-883), the case OC-23 asks of every story that adds a place a secret could reach: the
// deletion removes the dedicated kubeconfig, which holds a client key where the canary stands, and DevDesk
// never reads it to do so. A walk through the whole gesture, the seven states of the confirmation, a
// deletion that works and one that fails with a cause only the log may hold, asserts the canary is on no
// surface DevDesk owns, that nothing but the log holds the cause, and that DevDesk touched no file.

const causeMark = "CAUSE-MARK"

func TestTheContentOfAKubeconfigIsNeverShownLoggedOrCachedByADeletion(t *testing.T) {
	home, _ := canary.Home(t)
	useLane(t)
	useHome(t, home, nil)
	logs := capturedLog(t)
	writeKubeconfigs(t, home, "dev")
	canary.AssertPresent(t, canary.Static("the kubeconfig the test wrote", kubeconfigText))

	var surfaces canary.Surfaces
	for _, dir := range []string{".devdesk", ".cache", ".config", ".local"} {
		root := home + "/" + dir
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		files := canary.Files("files under ~/"+dir, root)
		canary.AssertWired(t, root, files)
		surfaces.Add(files)
	}

	var seen []string
	var cur Model
	var calls []string
	surfaces.Add(
		canary.Lines("log", func() []string { return []string{logs.String()} }),
		canary.Environ("DevDesk process environment"),
		canary.Text("body", func() string { return ansi.Strip(cur.Render()) }),
		canary.Text("raw body", func() string { return cur.Render() }),
		canary.Text("footer", func() string { return ansi.Strip(cur.RenderFooter(160)) }),
		canary.Lines("footer status", func() []string { return []string{cur.status().Text, cur.footer.Text()} }),
		canary.Lines("the line of the modal", func() []string {
			if cur.deleteModal == nil {
				return nil
			}
			return []string{cur.deleteModal.StateText(), cur.deleteModal.Typed()}
		}),
		canary.Lines("header", func() []string {
			var out []string
			for _, i := range cur.GetHeaderInfo("work") {
				out = append(out, i.Key, i.Value)
			}
			for _, s := range cur.GetShortcuts() {
				out = append(out, s.Key, s.Description)
			}
			return out
		}),
		canary.Lines("help", func() []string { return helpText(cur.GetHelpContent()) }),
		canary.Lines("the messages the Cmds produced", func() []string { return seen }),
		canary.Lines("what the backend was asked", func() []string { return calls }),
	)
	check := func(step string) {
		t.Helper()
		t.Logf("canary check after: %s", step)
		surfaces.AssertAbsent(t)
	}

	// The seven states of the line above the buttons.
	fake := fakeBackend(clusterOf("dev", 3, 0), clusterOf("prod", 1, 0))
	m := modelAtHome(t)
	m, cmd := step(t, m, answerOf(fake, prereqOK()))
	m = feedRecorded(t, m, cmd, &seen)
	m = fed(t, m)
	cur = m
	check("the list")
	for _, s := range deleteStates(t, m) {
		cur = s.m
		check("the confirmation, state " + s.name)
	}

	// A deletion that works.
	m = openDelete(t, m, "dev")
	cur = m
	check("D opened the confirmation")
	m, start := confirmDeletion(t, m, "dev")
	cur = m
	check("the confirmation was answered")
	deleted := runDeletion(t, start)
	calls = nil
	for _, c := range fake.Calls() {
		calls = append(calls, fmt.Sprintf("%+v", c))
	}
	m, cmd = step(t, m, deleted)
	if got := m.footer.Text(); got != "Deleted cluster 'dev'" { // read before the expiry the Cmds bring back
		t.Fatalf("the bilan is %q", got)
	}
	m = feedRecorded(t, m, cmd, &seen)
	cur = m
	check("the bilan of a deletion that worked")

	// A deletion that fails, with a cause that only the log may hold.
	failing := fakeBackend(clusterOf("dev", 3, 0), clusterOf("prod", 1, 0))
	failing.DeleteErr = cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, dev, causeMark+" client key", nil)
	n := modelAtHome(t)
	n, cmd = step(t, n, answerOf(failing, prereqOK()))
	n = feedRecorded(t, n, cmd, &seen)
	n = fed(t, n)
	n = openDelete(t, n, "dev")
	n, start = confirmDeletion(t, n, "dev")
	deleted = runDeletion(t, start)
	n, cmd = step(t, n, deleted)
	if got := n.footer.Text(); !strings.HasPrefix(got, "Failed to delete cluster 'dev' — ") || strings.Contains(got, causeMark) {
		t.Fatalf("the failure says %q: the cause belongs to the log", got)
	}
	cur = n
	check("the failure was posted")
	n = feedRecorded(t, n, cmd, &seen)
	cur = n
	check("the bilan of a deletion that failed")
	if !strings.Contains(logs.String(), causeMark) {
		t.Error("the cause of the failure is not in the log: it is the one place for it")
	}

	// ~/.kube gained nothing and the file is as the tool wrote it: DevDesk wrote and read no file there.
	entries, err := os.ReadDir(home + "/.kube")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "devdesk-dev.yaml" {
		t.Errorf("~/.kube holds %v, want only the file the test wrote (the fake backend removes nothing)", entries)
	}
	if got, err := os.ReadFile(dedicatedPath(home, "dev")); err != nil || string(got) != kubeconfigText {
		t.Errorf("the kubeconfig changed: %q, %v", got, err)
	}
}
