package kind

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// OC-97 (DEVDESK-1058): the Clusters page lists the Kubernetes versions of the table, so a bump of the tool
// that forgets the page fails here.
func TestTheClustersPageListsTheKubernetesVersions(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs-site", "docs", "reference", "clusters.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n### Kubernetes version\n")
	if !found {
		t.Fatal("the page has no section \"### Kubernetes version\"")
	}
	section, _, _ = strings.Cut(section, "\n### ")

	for tool, images := range kubernetesImages {
		versions := make([]string, 0, len(images))
		for _, image := range images {
			versions = append(versions, image.Version)
		}
		row := "| " + tool + " | " + strings.Join(versions, ", ") + " |"
		if !strings.Contains(section, "\n"+row+"\n") {
			t.Errorf("the section does not hold the row %q", row)
		}
	}
	if !strings.Contains(section, "From profile") {
		t.Error("the section does not say `From profile`")
	}
	if regexp.MustCompile(`(?i)\bkind\b`).MatchString(section) {
		t.Error("the section names the tool: say \"cluster tool\"")
	}
}
