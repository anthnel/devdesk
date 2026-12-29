package gitread

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-43: the header of a file is recognised from git's default prefixes, whatever the user configured.
func TestReadDiffKeepsTheDefaultPrefixes(t *testing.T) {
	for _, set := range [][2]string{
		{"diff.mnemonicPrefix", "true"},
		{"diff.noprefix", "true"},
		{"diff.srcPrefix", "old/"},
		{"diff.dstPrefix", "new/"},
	} {
		t.Run(set[0], func(t *testing.T) {
			r := gitrepo.New(t)
			r.SetConfig(set[0], set[1])
			r.WriteFile("README.md", "# changed\n")
			r.WriteFile("src/a.txt", "staged\n")
			rawGit(t, r, "add", "--", "src/a.txt")
			for _, req := range []DiffRequest{{Target: DiffWorktree}, {Target: DiffStaged}, {Target: DiffCommit, Commit: r.Head()}} {
				d := readDiff(t, r, req)
				first, _, _ := strings.Cut(d.Text, "\n")
				rest, ok := strings.CutPrefix(first, "diff --git a/")
				if !ok || !strings.Contains(rest, " b/") {
					t.Errorf("target %d: %q", req.Target, first)
				}
				if strings.Contains(d.Text, "\n--- ") && !strings.Contains(d.Text, "\n--- a/") && !strings.Contains(d.Text, "\n--- /dev/null") {
					t.Errorf("target %d:\n%s", req.Target, d.Text)
				}
			}
		})
	}
}
