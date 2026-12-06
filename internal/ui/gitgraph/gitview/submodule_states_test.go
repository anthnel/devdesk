package gitview

import (
	"os"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-12, criterion 1: what the Changes level says of a submodule in every state a repository can
// put it in, measured on real repositories. The status compares the commit a submodule points at and
// never looks inside it, so two of the states a user may expect have no row: the content of a
// submodule (modified, untracked) and a submodule that was never initialized. The table below is
// that measure, and the documentation says it.
func TestEverySubmoduleStateAsTheViewShowsIt(t *testing.T) {
	type row struct {
		area area
		what string
	}
	for name, tc := range map[string]struct {
		prepare func(t *testing.T, r *gitrepo.Repo) *gitrepo.Repo // returns the repository the view opens
		want    []row
	}{
		"initialized and clean": {
			func(t *testing.T, r *gitrepo.Repo) *gitrepo.Repo { return r },
			nil,
		},
		"pointer modified in the work tree": {
			func(t *testing.T, r *gitrepo.Repo) *gitrepo.Repo {
				r.Submodules["libs/sub"].CommitFile("more.txt", "more\n", "a new commit in the submodule")
				return r
			},
			[]row{{areaUnstaged, "submodule: pointer modified"}},
		},
		"pointer modified and staged": {
			func(t *testing.T, r *gitrepo.Repo) *gitrepo.Repo {
				r.Submodules["libs/sub"].CommitFile("more.txt", "more\n", "a new commit in the submodule")
				r.Git("add", "libs/sub")
				return r
			},
			[]row{{areaStaged, "submodule: pointer modified"}},
		},
		"pointer staged, then moved again": {
			func(t *testing.T, r *gitrepo.Repo) *gitrepo.Repo {
				sub := r.Submodules["libs/sub"]
				sub.CommitFile("more.txt", "more\n", "one")
				r.Git("add", "libs/sub")
				sub.CommitFile("again.txt", "again\n", "two")
				return r
			},
			[]row{{areaStaged, "submodule: pointer modified"}, {areaUnstaged, "submodule: pointer modified"}},
		},
		"content modified": {
			func(t *testing.T, r *gitrepo.Repo) *gitrepo.Repo {
				r.Submodules["libs/sub"].WriteFile("lib.txt", "edited inside the submodule\n")
				return r
			},
			nil, // the status is not asked to look inside
		},
		"untracked content": {
			func(t *testing.T, r *gitrepo.Repo) *gitrepo.Repo {
				r.Submodules["libs/sub"].WriteFile("new.txt", "untracked inside the submodule\n")
				return r
			},
			nil,
		},
		"not initialized": {
			func(t *testing.T, r *gitrepo.Repo) *gitrepo.Repo {
				clone := r.Clone("fresh")
				if entries, err := os.ReadDir(clone.Path("libs", "sub")); err != nil || len(entries) != 0 {
					t.Fatalf("the clone holds an initialized submodule: %v %v", entries, err)
				}
				return clone
			},
			nil, // an empty folder is the state of a submodule nobody asked for: nothing changed
		},
		"folder missing": {
			func(t *testing.T, r *gitrepo.Repo) *gitrepo.Repo {
				if err := os.RemoveAll(r.Path("libs", "sub")); err != nil {
					t.Fatal(err)
				}
				return r
			},
			[]row{{areaUnstaged, "submodule: folder missing"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			repo := tc.prepare(t, gitrepo.WithSubmodule(t))
			m := onLevel(t, opened(t, repo.Root), keymap.GitChanges)
			rows := m.changes.Items()
			if len(rows) != len(tc.want) {
				t.Fatalf("rows = %+v, want %+v", rows, tc.want)
			}
			for i, w := range tc.want {
				got := rows[i]
				if got.Area != w.area || got.what != w.what || got.File.Path != "libs/sub" {
					t.Errorf("row %d: %v %q on %q, want %v %q", i, got.Area, got.what, got.File.Path, w.area, w.what)
				}
				// never an ordinary file: the status says it is a submodule and the word starts with it
				if !got.File.Submodule.Is || !strings.HasPrefix(got.what, "submodule") {
					t.Errorf("row %d is taken for a file: %+v", i, got)
				}
			}
		})
	}
}

func TestTheWordsOfASubmoduleStatusThatCarriesMore(t *testing.T) {
	for _, tc := range []struct {
		letter byte
		area   area
		sub    string
		want   string
	}{
		{'M', areaUnstaged, "content", "submodule: content modified"},
		{'M', areaUnstaged, "untracked", "submodule: untracked content"},
		{'M', areaUnstaged, "none", "submodule: modified"},
		{'A', areaStaged, "none", "submodule: added"},
		{'T', areaStaged, "none", "submodule: type changed"},
		{'R', areaStaged, "none", "submodule: changed"},
	} {
		f := gitreadSub(tc.letter, tc.sub)
		if got := changeWord(f, tc.area); got != tc.want {
			t.Errorf("%c %v %s: %q, want %q", tc.letter, tc.area, tc.sub, got, tc.want)
		}
	}
}

func gitreadSub(letter byte, sub string) gitread.StatusFile {
	f := gitread.StatusFile{Kind: gitread.FileOrdinary, Index: letter, Worktree: letter}
	f.Submodule = gitread.Submodule{Is: true, ModifiedContent: sub == "content", Untracked: sub == "untracked"}
	return f
}
