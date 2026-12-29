package gitview

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
)

// GG-43: the technical headers of the diffs git really writes are folded, in one column and in two.

func paneRows(v uiviewer.Model) []string {
	var out []string
	for _, l := range strings.Split(ansi.Strip(v.Render()), "\n") {
		if l = strings.TrimRight(l, " "); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func linesOf(v uiviewer.Model) string {
	for _, h := range v.GetHeaderInfo("ctx") {
		if h.Key == "Lines" {
			return h.Value
		}
	}
	return ""
}

// atWidth loads a source and gives the viewer a width: 100 is one column, 150 two.
func atWidth(t *testing.T, src *DiffSource, width int) uiviewer.Model {
	t.Helper()
	next, _ := loaded(t, src).Update(tea.WindowSizeMsg{Width: width, Height: testHeight})
	return next.(uiviewer.Model)
}

// wantOneFile checks a diff of one file: nothing technical, the shown lines counted and numbered from 1.
func wantOneFile(t *testing.T, name string, src *DiffSource, note string, rows ...string) {
	t.Helper()
	for _, width := range []int{100, 150} {
		v := atWidth(t, src, width)
		screen := ansi.Strip(v.Render())
		for _, s := range []string{"diff --git", "index ", "--- a/", "+++ b/", "/dev/null", "file mode", "old mode"} {
			if strings.Contains(screen, s) {
				t.Errorf("%s at %d: the pane shows %q:\n%s", name, width, s, screen)
				break
			}
		}
		if note != "" && !strings.Contains(ansi.Strip(v.RenderFooter(width)), note) {
			t.Errorf("%s at %d: the footer does not say %q: %q", name, width, note, ansi.Strip(v.RenderFooter(width)))
		}
		want := len(rows)
		if strings.HasPrefix(rows[0], "New empty") || strings.HasPrefix(rows[0], "Mode changed") {
			want = 0 // a replacement row is not a line of the diff
		}
		if got := linesOf(v); got != itoa(want) {
			t.Errorf("%s at %d: Lines = %q, want %d", name, width, got, want)
		}
		if width == 100 {
			if got := paneRows(v); !slices.Equal(got, rows) {
				t.Errorf("%s: rows = %q, want %q", name, got, rows)
			}
			if want > 0 {
				next, _ := v.Update(testutil.Key("n"))
				numbered := paneRows(next.(uiviewer.Model))
				if len(numbered) == 0 || !strings.HasPrefix(numbered[0], "1 ") {
					t.Errorf("%s: the numbers do not start at 1: %q", name, numbered)
				}
			}
		}
	}
}

func TestTheHeaderOfARealDiffOfOneFileIsHidden(t *testing.T) {
	r := newRepo(t)
	r.CommitFile("src/c.txt", "one\ntwo\n", "adds c")
	r.CommitFile("src/run.sh", "run\n", "adds run")
	r.CommitFile("src/c.txt", "one\nthree\n", "changes c")
	r.WriteFile("src/c.txt", "one\nfour\n")
	r.WriteFile("src/n.txt", "fresh\n")
	r.WriteFile("src/e.txt", "")
	r.Git("add", "--", "src/n.txt", "src/e.txt")
	r.Git("update-index", "--chmod=+x", "src/run.sh")
	m := opened(t, r.Root)

	_, src := diffOf(t, atRow(t, m, areaUnstaged, "src/c.txt"))
	wantOneFile(t, "work tree", src, "", " one", "-three", "+four")
	_, src = diffOf(t, atRow(t, m, areaStaged, "src/n.txt"))
	wantOneFile(t, "index, new file", src, "New file", "+fresh")
	_, src = diffOf(t, atRow(t, m, areaStaged, "src/e.txt"))
	wantOneFile(t, "index, new empty file", src, "", "New empty file")
	_, src = diffOf(t, atRow(t, m, areaStaged, "src/run.sh"))
	wantOneFile(t, "index, mode only", src, "", "Mode changed 100644 → 100755")

	commit := listed(t, onLevel(t, m, keymap.GitGraph))
	_, src = diffOf(t, onFile(t, commit, "src/c.txt"))
	wantOneFile(t, "a file of a commit", src, "", " one", "-two", "+three")
}

func TestTheHeadersOfARealCommitAreSeparators(t *testing.T) {
	r := newRepo(t)
	r.CommitFile("src/c.txt", "one\n", "adds c")
	r.WriteFile("src/c.txt", "two\n")
	r.WriteFile("src/d.txt", "new\n")
	r.Git("add", "--", "src/c.txt", "src/d.txt")
	r.Git("commit", "-m", "both")
	commit := listed(t, onLevel(t, opened(t, r.Root), keymap.GitGraph))
	_, src := diffOf(t, commit)

	for _, width := range []int{100, 150} {
		v := atWidth(t, src, width)
		screen := ansi.Strip(v.Render())
		for _, s := range []string{"diff --git", "index ", "--- a/", "+++ b/", "new file mode"} {
			if strings.Contains(screen, s) {
				t.Errorf("at %d: the pane shows %q:\n%s", width, s, screen)
				break
			}
		}
		for _, want := range []string{"src/c.txt", "src/d.txt — new file"} {
			if strings.Count(screen, want) != 1 {
				t.Errorf("at %d: want one separator %q:\n%s", width, want, screen)
			}
		}
	}
	// the copy and the other reading keep what git wrote
	if text, _ := textOf(t, src); strings.Count(text, "diff --git") != 2 {
		t.Errorf("the document lost its headers:\n%s", text)
	}
}
