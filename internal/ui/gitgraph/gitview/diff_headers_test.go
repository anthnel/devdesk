package gitview

import (
	"testing"

	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/viewer"
)

// GG-43: the source says how the technical headers of its files fold.
func TestFileHeadersFoldByTheKindOfDiff(t *testing.T) {
	r := newRepo(t)
	r.CommitFile("src/c.txt", "one\n", "adds c")
	r.WriteFile("src/c.txt", "two\n")
	r.WriteFile("src/a.txt", "staged\n")
	r.Git("add", "--", "src/a.txt")
	m := opened(t, r.Root)

	check := func(name string, src *DiffSource, want viewer.FileHeaderMode) {
		t.Helper()
		foldable, ok := any(src).(viewer.HeaderFoldable)
		if !ok {
			t.Fatalf("%s: the source does not say how its headers fold", name)
		}
		if got := foldable.FileHeaders(); got != want {
			t.Errorf("%s: FileHeaders = %d, want %d", name, got, want)
		}
		// the other reading of the same diff folds the same way
		other := src.WithWholeFile(!src.WholeFile()).(viewer.HeaderFoldable)
		if got := other.FileHeaders(); got != want {
			t.Errorf("%s, read the other way: FileHeaders = %d, want %d", name, got, want)
		}
	}

	_, src := diffOf(t, atRow(t, m, areaUnstaged, "src/c.txt"))
	check("unstaged", src, viewer.FileHeadersOneFile)
	_, src = diffOf(t, atRow(t, m, areaStaged, "src/a.txt"))
	check("staged", src, viewer.FileHeadersOneFile)

	commit := listed(t, onLevel(t, m, keymap.GitGraph))
	_, src = diffOf(t, commit)
	check("All files", src, viewer.FileHeadersPerFile)
	_, src = diffOf(t, onFile(t, commit, "src/c.txt"))
	check("a file of a commit", src, viewer.FileHeadersOneFile)
}
