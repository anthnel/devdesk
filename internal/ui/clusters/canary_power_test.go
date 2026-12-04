package clusters

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// OC-70 (DEVDESK-888), the case OC-23 asks of every story that adds a place a secret could reach: a stop and a
// start leave the dedicated kubeconfig, which holds a client key where the canary stands, exactly where it is.
// DevDesk never opens, reads, logs or copies it to stop or start a cluster. A walk through the whole gesture,
// the choice in every state of its focus, a stop and a start that work and a stop that fails with a cause only
// the log may hold, asserts the canary is on no surface DevDesk owns and that the file did not move.

func TestTheContentOfAKubeconfigIsNeverShownLoggedOrCachedByAStopOrAStart(t *testing.T) {
	home, _ := canary.Home(t)
	useLane(t)
	useHome(t, home, nil)
	logs := capturedLog(t)
	writeKubeconfigs(t, home, "dev")
	canary.AssertPresent(t, canary.Static("the kubeconfig the test wrote", kubeconfigText))
	before, err := os.Stat(dedicatedPath(home, "dev"))
	if err != nil {
		t.Fatal(err)
	}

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

	var seen, calls []string
	var cur Model
	surfaces.Add(
		canary.Lines("log", func() []string { return []string{logs.String()} }),
		canary.Environ("DevDesk process environment"),
		canary.Text("body", func() string { return ansi.Strip(cur.Render()) }),
		canary.Text("raw body", func() string { return cur.Render() }),
		canary.Text("footer", func() string { return ansi.Strip(cur.RenderFooter(160)) }),
		canary.Lines("footer status", func() []string { return []string{cur.status().Text, cur.footer.Text()} }),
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
	asked := func(fake *clustertest.Stopping) {
		calls = nil
		for _, c := range fake.PowerCalls() {
			calls = append(calls, fmt.Sprintf("%+v", c))
		}
		for _, c := range fake.Calls() {
			calls = append(calls, fmt.Sprintf("%+v", c))
		}
	}

	build := func(failStop error) (Model, *clustertest.Stopping) {
		fake := clustertest.NewStopping(clusterOf("dev", 1, 0), clusterOf("prod", 1, 0))
		fake.Caps = gestureCaps(1)
		fake.ToolResult = cluster.Tool{Path: toolPath, Version: toolVersion}
		fake.StopErr = failStop
		p := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: fake.Caps, Detected: true,
			Tool: cluster.Tool{Path: toolPath, Version: toolVersion}})
		m, cmd := step(t, modelAtHome(t), answerOf(fake, p))
		m = feedRecorded(t, m, cmd, &seen)
		return fed(t, m), fake
	}

	m, fake := build(nil)
	cur = m
	check("the list")

	// The choice, with the focus on each button.
	m = kOpens(t, m, "dev")
	cur = m
	check("K opened the choice")
	for range 2 {
		m, _ = press(t, m, "left")
		cur = m
		check("the focus moved")
	}

	// A stop that works.
	m, picked := pick(t, m, btnStop)
	start, ok := registrationIn(picked)
	if !ok {
		t.Fatal("picking Stop cluster registered no run")
	}
	cur = m
	check("Stop cluster was picked")
	done := runOf(t, start)
	asked(fake)
	m, cmd := step(t, m, done)
	if got := m.footer.Text(); got != "Stopped cluster 'dev'" {
		t.Fatalf("the bilan is %q", got)
	}
	m = feedRecorded(t, m, cmd, &seen)
	cur = m
	check("the bilan of a stop that worked")

	// A start of the cluster that is stopped now (the list was read again).
	m = kOpens(t, selectName(t, m, "dev"), "dev")
	if got := actionsOf(t, m); got[0] != btnStart {
		t.Fatalf("after the stop the choice offers %q, want Start cluster first", got)
	}
	cur = m
	check("K opened the choice on the stopped cluster")
	m, picked = pick(t, m, btnStart)
	start, ok = registrationIn(picked)
	if !ok {
		t.Fatal("picking Start cluster registered no run")
	}
	done = runOf(t, start)
	asked(fake)
	m, cmd = step(t, m, done)
	m = feedRecorded(t, m, cmd, &seen)
	cur = m
	check("the bilan of a start that worked")

	// A stop that fails, with a cause that only the log may hold.
	failing, ffake := build(cluster.NewError(cluster.ClassUnknown, cluster.OpStop, dev, causeMark+" client key", nil))
	failing = kOpens(t, selectName(t, failing, "dev"), "dev")
	failing, picked = pick(t, failing, btnStop)
	start, ok = registrationIn(picked)
	if !ok {
		t.Fatal("picking Stop cluster registered no run on the failing backend")
	}
	done = runOf(t, start)
	asked(ffake)
	failing, cmd = step(t, failing, done)
	if got := failing.footer.Text(); !strings.HasPrefix(got, "Failed to stop cluster 'dev' — ") || strings.Contains(got, causeMark) {
		t.Fatalf("the failure says %q: the cause belongs to the log", got)
	}
	cur = failing
	check("the failure was posted")
	failing = feedRecorded(t, failing, cmd, &seen)
	cur = failing
	check("the bilan of a stop that failed")
	if !strings.Contains(logs.String(), causeMark) {
		t.Error("the cause of the failure is not in the log: it is the one place for it")
	}

	// Delete cluster from the choice: the confirmation, then nothing.
	m = kOpens(t, selectName(t, m, "dev"), "dev")
	m, _ = pick(t, m, btnDelete)
	cur = m
	check("Delete cluster opened the confirmation")

	// The kubeconfig is where the tool left it, as it left it: DevDesk wrote and read no file there.
	entries, err := os.ReadDir(home + "/.kube")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "devdesk-dev.yaml" {
		t.Errorf("~/.kube holds %v, want only the file the test wrote", entries)
	}
	after, err := os.Stat(dedicatedPath(home, "dev"))
	if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) || after.Mode() != before.Mode() {
		t.Errorf("the kubeconfig moved: %v then %v (%v)", before, after, err)
	}
	if got, err := os.ReadFile(dedicatedPath(home, "dev")); err != nil || string(got) != kubeconfigText {
		t.Errorf("the kubeconfig changed: %q, %v", got, err)
	}
}
