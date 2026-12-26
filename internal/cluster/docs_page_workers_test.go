package cluster_test

import (
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
)

// OC-88 and OC-91 (DEVDESK-991, DEVDESK-994): the Clusters page says how the workers are chosen, gives
// profiles of several nodes that load, their limits, and how to prepare a node image offline; the
// configuration page holds profiles of several nodes too.

const docsConfiguration = "../../docs/architecture/configuration.md"

// documentedTopologies loads every yaml block of page that holds profiles, as a context file would, and
// returns the topology of each profile as "control-planes/workers". A profile that is refused fails the test.
func documentedTopologies(t *testing.T, page string) []string {
	t.Helper()
	var out []string
	for _, block := range regexp.MustCompile("(?s)```yaml\n(.*?)```").FindAllStringSubmatch(page, -1) {
		var doc struct {
			Kubernetes config.KubernetesConfig `yaml:"kubernetes"`
		}
		if !strings.Contains(block[1], "profiles:") {
			continue
		}
		source := strings.ReplaceAll(block[1], "<64 hex>", strings.Repeat("0", 64))             // the placeholder of a digest
		source = strings.ReplaceAll(source, "~/", filepath.ToSlash(absPath("home", "you"))+"/") // loading a context expands it
		if err := yaml.Unmarshal([]byte(source), &doc); err != nil {
			t.Fatalf("a documented profile does not parse: %v", err)
		}
		profiles, err := doc.Kubernetes.Neutral()
		if err != nil {
			t.Fatalf("a documented profile is refused: %v", err)
		}
		for _, p := range profiles {
			controlPlanes, workers := p.Topology()
			out = append(out, strconv.Itoa(controlPlanes)+"/"+strconv.Itoa(workers))
		}
	}
	return out
}

func TestTheDocumentedProfilesOfSeveralNodesLoad(t *testing.T) {
	for _, path := range []string{docsPage, docsConfiguration} {
		got := documentedTopologies(t, readFile(t, path))
		for _, want := range []string{"1/2", "3/0"} {
			if !slices.Contains(got, want) {
				t.Errorf("%s has no profile of %s control-planes/workers, got %v", path, want, got)
			}
		}
	}
}

func TestTheClustersPageDescribesWorkersAndProfilesOfSeveralNodes(t *testing.T) {
	page := readFile(t, docsPage)
	var text strings.Builder
	for _, heading := range []string{"### Workers", "### Profiles of several nodes", "### Preparing the node image offline"} {
		text.WriteString(pageSection(t, page, heading))
		text.WriteString("\n")
	}
	body := text.String()
	flat := strings.Join(strings.Fields(body), " ")
	for _, want := range []string{
		"from 0 to " + strconv.Itoa(cluster.MaxFormWorkers),
		"40 characters", "first control plane", "Delete cluster", "estimate",
		cluster.EvenControlPlanesWarning(2),
		"docker load", "podman load", "Not tested by DevDesk", "not pinned by a digest",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("the sections on several nodes never say %q", want)
		}
	}
	// The code blocks are data the reader types; the prose around them names no tool.
	prose := regexp.MustCompile("(?s)```.*?```").ReplaceAllString(body, "")
	if toolWord.MatchString(prose) {
		t.Error("a sentence of the sections on several nodes names the tool")
	}
}
