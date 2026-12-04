package cluster_test

import (
	"bufio"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-61a (DEVDESK-877), step 61a.6: the sentence of a missing tool sends the user to "the Clusters page
// of the documentation" (criterion 2), and that page is the one place that names the tool. A sentence
// must not point at nothing: the page exists, its title is `Clusters`, the navigation lists it under
// Reference, and it names the tool and the two versions that were tested.
//
// The test reads files and imports no backend (internal/kind is not imported here, the views and the
// neutral package never import one): the versions come from tools/engine-vms/versions.env by a local
// parse.

const (
	docsPage     = "../../docs-site/docs/reference/clusters.md"
	docsMkdocs   = "../../docs-site/mkdocs.yml"
	docsVersions = "../../tools/engine-vms/versions.env"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the Clusters page of the documentation is missing or unreadable: %v", err)
	}
	return string(b)
}

// versionsEnvOf reads the named variables of versions.env ("NAME=value   # comment").
func versionsEnvOf(t *testing.T, names ...string) map[string]string {
	t.Helper()
	f, err := os.Open(docsVersions)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	found := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		found[strings.TrimSpace(name)] = strings.Trim(strings.TrimSpace(value), `"'`)
	}
	out := map[string]string{}
	for _, name := range names {
		if found[name] == "" {
			t.Fatalf("%s holds no %s", docsVersions, name)
		}
		out[name] = found[name]
	}
	return out
}

func TestTheClustersPageExists(t *testing.T) {
	page := readFile(t, docsPage)

	var first string
	for line := range strings.Lines(page) {
		if strings.TrimSpace(line) != "" {
			first = strings.TrimSpace(line)
			break
		}
	}
	if first != "# Clusters" {
		t.Errorf("the first line of the page is %q, want %q", first, "# Clusters")
	}
}

func TestTheClustersPageIsInTheNavigationUnderReference(t *testing.T) {
	nav := readFile(t, docsMkdocs)
	entry := regexp.MustCompile(`^\s+-\s+Clusters:\s+reference/clusters\.md\s*$`)

	inReference := false
	found := false
	for line := range strings.Lines(nav) {
		line = strings.TrimRight(line, "\r\n")
		switch {
		case regexp.MustCompile(`^  -\s+[^:]+:\s*$`).MatchString(line): // a section of the navigation
			inReference = strings.TrimSpace(line) == "- Reference:"
		case inReference && entry.MatchString(line):
			found = true
		}
	}
	if !found {
		t.Errorf("%s has no `- Clusters: reference/clusters.md` entry under `Reference`", docsMkdocs)
	}
}

// The page names the tool (the sentence of the footer cannot, guard G10) and the versions that were
// tested, read from versions.env, so a bump of N or N-1 asks for a page to be revised.
func TestTheClustersPageNamesTheToolAndTheTestedVersions(t *testing.T) {
	page := readFile(t, docsPage)

	if !toolWord.MatchString(page) {
		t.Error("the page does not name the cluster tool: it is the one place that does (the footer says \"see the Clusters page\")")
	}
	versions := versionsEnvOf(t, "KIND_N_VERSION", "KIND_N1_VERSION")
	for name, version := range versions {
		if !strings.Contains(page, version) {
			t.Errorf("the page does not mention %s = %s: update the page with versions.env", name, version)
		}
	}
	for _, topic := range []struct{ why, text string }{
		{"the platforms", "WSL2"},
		{"the platforms", "Linux"},
		{"the engine setting", "app.container_engine"},
		{"the backend setting", "kubernetes.backend"},
	} {
		if !strings.Contains(page, topic.text) {
			t.Errorf("the page does not cover %s: it never says %q", topic.why, topic.text)
		}
	}
	// The sentences the view says point here (or concern what is here): the page says what each means.
	// MsgEngineNotSupported (OC-59b3a) says what to write in app.container_engine; the page says what it
	// means, and the part before the dash is what the page must quote.
	for _, sentence := range []string{sentenceToolAbsent, sentencePlatform, sentenceUntested, sentenceUnanswered, cluster.MsgEngineNotSupported,
		sentencePodmanOnWindows, cluster.ReasonWindowsContainers} {
		head, _, _ := strings.Cut(sentence, " — ") // the part before the dash is the sentence; the rest points or reassures
		if !strings.Contains(page, head) {
			t.Errorf("the page does not explain the sentence %q", sentence)
		}
	}
}

// OC-62b (DEVDESK-879): the page says how to open the nodes of a cluster and what their columns mean.
func TestTheClustersPageDescribesTheNodesLevel(t *testing.T) {
	page := readFile(t, docsPage)
	for _, want := range []string{"→", "`esc`", "Ports", "control-plane", "load-balancer"} {
		if !strings.Contains(page, want) {
			t.Errorf("the Clusters page does not describe the nodes level: %q is missing", want)
		}
	}
	if strings.Contains(page, "opening the nodes of a cluster arrive") {
		t.Error("the Clusters page still says opening the nodes of a cluster arrives in a later release")
	}
}

// OC-87h (DEVDESK-987): the page says what Windows needs and what is not validated there: Docker Desktop in
// Linux containers mode, no Podman, who can read the kubeconfig, and that no Windows machine has run it.
func TestTheClustersPageCoversWindows(t *testing.T) {
	page := readFile(t, docsPage)
	for _, want := range []string{
		"Docker Desktop", "Linux containers", "Podman is not supported", "Administrators", "SYSTEM",
		"has not been run on a Windows machine",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the Clusters page does not cover Windows: %q is missing", want)
		}
	}
	for _, stale := range []string{
		"native Windows and WSL1 are not supported", "Clusters are not available on native Windows yet",
		"is not one of the platforms DevDesk's cluster backend declares",
	} {
		if strings.Contains(page, stale) {
			t.Errorf("the Clusters page still says %q", stale)
		}
	}
}
