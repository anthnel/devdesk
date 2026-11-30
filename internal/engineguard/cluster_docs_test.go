package engineguard

import (
	"os"
	"strings"
	"testing"
)

// OC-62 (DEVDESK-879), PR 62b, step 8: the architecture notes follow the code in the same change. Two
// facts moved with 62b: `:jobs` titles its column `Type` and is read by G10, and `:clusters` has a nodes
// level whose table is a second table of the activity guard.

func readDoc(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return string(b)
}

func TestTheClustersNoteSaysJobsIsInThePerimeter(t *testing.T) {
	doc := readDoc(t, "../../docs/architecture/clusters.md")
	if !strings.Contains(doc, "`internal/ui/jobsview`") {
		t.Error("clusters.md does not list internal/ui/jobsview among the packages guard G10 reads (OC-62b)")
	}
	if strings.Contains(doc, "`:jobs`, whose column is titled `Kind`") {
		t.Error("clusters.md still says :jobs, whose column is titled Kind, is outside the perimeter")
	}
	if strings.Contains(doc, "The `:jobs` column titled\n  `Kind` is a homonym left alone") {
		t.Error("clusters.md still says the :jobs column titled Kind is a homonym left alone")
	}
}

func TestTheClustersNoteDescribesTheNodesLevel(t *testing.T) {
	doc := readDoc(t, "../../docs/architecture/clusters.md")
	for _, want := range []string{"clusters/nodes", "levelNodes", "no longer listed"} {
		if !strings.Contains(doc, want) {
			t.Errorf("clusters.md does not describe the nodes level: %q is missing (OC-62b)", want)
		}
	}
	if strings.Contains(doc, "the nodes level is OC-62b") {
		t.Error("clusters.md still says the nodes level is to come (OC-62b)")
	}
}

func TestTheAppShellNoteTitlesTheJobsColumnType(t *testing.T) {
	doc := readDoc(t, "../../docs/architecture/app-shell.md")
	if !strings.Contains(doc, "Type, Label, Progress, State, Started") {
		t.Error("app-shell.md does not list the columns of :jobs with Type (OC-62b)")
	}
	if strings.Contains(doc, "Kind, Label, Progress, State, Started") || strings.Contains(doc, "The Kind column") {
		t.Error("app-shell.md still calls the first text column of :jobs Kind")
	}
}
