package clusters

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-62 (DEVDESK-879), step 62a.3, OC-66 criterion 4 (seen from this view): the view lists the clusters of
// the machine and judges each dedicated kubeconfig by its presence. A kubeconfig is a secret: the view
// never reads it, so nothing of it can be on any surface. The full canary of OC-66 (the node level, `Y`,
// the clipboard) is canary_kubeconfig_test.go; this is the part the clusters level owes.

func TestAKubeconfigThatHoldsASecretIsNeverReadByTheView(t *testing.T) {
	home, _ := canary.Home(t)
	logs := canary.CaptureLog(t, "DevDesk log")

	// The Files surface of the whole home would read the kubeconfig the test wrote: one surface per
	// directory DevDesk could write to, each proved wired, and ~/.kube checked by its names.
	var surfaces canary.Surfaces
	for _, dir := range []string{".devdesk", ".cache", ".config", ".local"} {
		root := filepath.Join(home, dir)
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		files := canary.Files("files under ~/"+dir, root)
		canary.AssertWired(t, root, files)
		surfaces.Add(files)
	}

	kube := filepath.Join(home, ".kube")
	if err := os.MkdirAll(kube, 0o700); err != nil {
		t.Fatal(err)
	}
	// What the tool writes holds a client key: the canary stands where it would be.
	content := "apiVersion: v1\nkind: Config\nusers:\n- user:\n    client-key-data: " + canary.Value + "\n"
	if err := os.WriteFile(filepath.Join(kube, "devdesk-dev.yaml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	canary.AssertPresent(t, canary.Static("the kubeconfig the test wrote", content))

	m := listedBy(t, modelAtHome(t), fakeBackend(clusterOf("dev", 3, 0), clusterOf("ci", 0, 2)), prereqOK())
	m = feed(t, m, testutil.Key("down"))
	m, _ = press(t, m, "Y") // Y on this row opens the choice of the two lines, and nothing is picked: the read is what is under test

	surfaces.Add(
		logs, canary.Environ("DevDesk process environment"),
		canary.Text("table", func() string { return ansi.Strip(m.Render()) }),
		canary.Text("footer", func() string { return ansi.Strip(m.RenderFooter(160)) }),
		canary.Lines("header", func() []string {
			var out []string
			for _, i := range m.GetHeaderInfo("work") {
				out = append(out, i.Key, i.Value)
			}
			return out
		}),
		canary.Lines("shortcuts", func() []string {
			var out []string
			for _, s := range m.GetShortcuts() {
				out = append(out, s.Key, s.Description)
			}
			return out
		}),
		canary.Lines("help", func() []string { return helpText(m.GetHelpContent()) }),
		canary.Lines("rows", func() []string {
			var out []string
			for _, r := range m.table.Items() {
				out = append(out, r.Cluster.Name, r.Kubeconfig, r.Origin.String())
			}
			return out
		}),
	)
	surfaces.AssertAbsent(t)

	// ~/.kube gained nothing: DevDesk wrote no file there.
	entries, err := os.ReadDir(kube)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "devdesk-dev.yaml" {
		t.Errorf("~/.kube holds %d entries (%v), want only the file the test wrote", len(entries), entries)
	}
}
