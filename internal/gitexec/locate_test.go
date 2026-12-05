package gitexec

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func sameFile(t *testing.T, got, want string) {
	t.Helper()
	g, err := os.Stat(got)
	if err != nil {
		t.Fatalf("stat %s: %v", got, err)
	}
	w, err := os.Stat(want)
	if err != nil {
		t.Fatalf("stat %s: %v", want, err)
	}
	if !os.SameFile(g, w) {
		t.Errorf("%s is not %s", got, want)
	}
}

// A directory below the top of a repository is located: the top, which is where a command
// runs, and the way from one to the other as git spells it.
func TestLocateFindsTheTopAndThePrefix(t *testing.T) {
	r := newRepo(t)
	tests := []struct {
		name, dir, prefix string
	}{
		{"the top", r.Root, ""},
		{"a subdirectory", r.Path("src"), "src/"},
		{"a directory git has never seen", mkdirs(t, r.Path("new", "deeper")), "new/deeper/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loc, err := Locate(t.Context(), tt.dir)
			if err != nil {
				t.Fatal(err)
			}
			sameFile(t, loc.Top, r.Root)
			if loc.Prefix != tt.prefix || loc.Bare {
				t.Errorf("Prefix = %q, Bare = %v; want %q, false", loc.Prefix, loc.Bare, tt.prefix)
			}
		})
	}
}

func mkdirs(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// The prefix is git's, not the spelling of the caller's path: a link to a subdirectory
// leads to the same place.
func TestLocateReadsThePrefixThroughALink(t *testing.T) {
	r := newRepo(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(r.Path("src"), link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	// the link is outside the registered roots, so the guard of the harness refuses it
	// unless it leads into one: it does
	loc, err := Locate(t.Context(), link)
	if err != nil {
		t.Fatal(err)
	}
	sameFile(t, loc.Top, r.Root)
	if loc.Prefix != "src/" {
		t.Errorf("Prefix = %q, want src/", loc.Prefix)
	}
}

func TestLocateOfABareRepositoryAnswersItsGitDirectory(t *testing.T) {
	b := gitrepo.Bare(t)
	loc, err := Locate(t.Context(), b.Root)
	if err != nil {
		t.Fatal(err)
	}
	sameFile(t, loc.Top, b.Root)
	if !loc.Bare || loc.Prefix != "" {
		t.Errorf("Bare = %v, Prefix = %q; want true, empty", loc.Bare, loc.Prefix)
	}
}

func TestLocateOfALinkedWorktreeIsTheWorktree(t *testing.T) {
	w := gitrepo.Worktree(t)
	loc, err := Locate(t.Context(), filepath.Join(w.Root, "src"))
	if err != nil {
		t.Fatal(err)
	}
	sameFile(t, loc.Top, w.Root)
	if loc.Prefix != "src/" {
		t.Errorf("Prefix = %q", loc.Prefix)
	}
}

// No repository is an answer, not a failure: the callers that ask "is it under git?" read it.
func TestLocateOfADirectoryInNoRepositoryIsErrNotARepository(t *testing.T) {
	if _, err := Locate(t.Context(), gitrepo.NotARepository(t)); !errors.Is(err, ErrNotARepository) {
		t.Errorf("err = %v, want ErrNotARepository", err)
	}
	// a directory that does not exist is another thing: git cannot even start there
	missing := filepath.Join(gitrepo.NotARepository(t), "missing")
	if _, err := Locate(t.Context(), missing); err == nil || errors.Is(err, ErrNotARepository) {
		t.Errorf("a missing directory: err = %v, want a failure that is not ErrNotARepository", err)
	}
}

func TestLocateRefusesARelativeDirectory(t *testing.T) {
	if _, err := Locate(t.Context(), "relative/dir"); !errors.Is(err, ErrInvalidSpec) {
		t.Errorf("err = %v, want ErrInvalidSpec", err)
	}
}

// An environment that aims git elsewhere (a hook, an alias) does not move the answer.
func TestLocateIgnoresGitDir(t *testing.T) {
	r, other := newRepo(t), newRepo(t)
	t.Setenv("GIT_DIR", other.GitDir)
	t.Setenv("GIT_WORK_TREE", other.Root)
	loc, err := Locate(t.Context(), r.Root)
	if err != nil {
		t.Fatal(err)
	}
	sameFile(t, loc.Top, r.Root)
}
