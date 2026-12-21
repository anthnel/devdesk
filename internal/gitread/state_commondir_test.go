package gitread

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-35 (DEVDESK-924, D246): the stack of stashes belongs to the common git directory, so the memory of the entries DevDesk
// made is keyed by it. ReadState says that directory as an absolute path, the same one for a main work tree and for every
// linked work tree of it (git itself prints it relative to the work tree outside a linked one).

func commonDirOf(t *testing.T, r *gitrepo.Repo) string {
	t.Helper()
	got, err := ReadState(t.Context(), r.Root)
	if err != nil {
		t.Fatal(err)
	}
	return got.CommonDir
}

func TestReadStateSaysTheCommonDirectoryAsAnAbsolutePath(t *testing.T) {
	r := gitrepo.New(t)
	got := commonDirOf(t, r)
	if !filepath.IsAbs(got) {
		t.Fatalf("CommonDir = %q, want an absolute path", got)
	}
	want, err := filepath.EvalSymlinks(filepath.Join(r.Root, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	if g, _ := filepath.EvalSymlinks(got); filepath.Clean(g) != filepath.Clean(want) {
		t.Errorf("CommonDir = %q, want the .git of %s (%q)", got, r.Root, want)
	}
}

func TestAMainWorkTreeAndItsLinkedOnesShareOneCommonDirectory(t *testing.T) {
	w := gitrepo.Worktree(t)
	main, linked := commonDirOf(t, w.Main), commonDirOf(t, w)
	if main == "" || linked == "" {
		t.Fatalf("CommonDir of the main tree %q and of the linked one %q: both must be said", main, linked)
	}
	if main != linked {
		t.Errorf("the main work tree says %q and the linked one %q: one stack of stashes, one directory", main, linked)
	}
	if strings.Contains(linked, "worktrees") {
		t.Errorf("CommonDir %q is the private git directory of the linked work tree, not the shared one", linked)
	}
}
