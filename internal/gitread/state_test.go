package gitread

import (
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func TestReadState(t *testing.T) {
	tests := []struct {
		name string
		repo func(testing.TB) *gitrepo.Repo
		want RepoState
	}{
		{"an ordinary repository", gitrepo.New, RepoState{}},
		{"an empty repository", gitrepo.Empty, RepoState{}},
		{"an unborn branch", gitrepo.Unborn, RepoState{}},
		{"a bare repository", gitrepo.Bare, RepoState{Bare: true}},
		{"a shallow clone", gitrepo.Shallow, RepoState{Shallow: true}},
		{"a partial clone", gitrepo.Partial, RepoState{Partial: true}},
		{"a linked worktree", gitrepo.Worktree, RepoState{Linked: true}},
		{"a repository with a submodule", gitrepo.WithSubmodule, RepoState{}},
		{"a detached head", gitrepo.Detached, RepoState{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := tt.repo(t)
			got, err := ReadState(t.Context(), r.Root)
			// the fingerprint of the hooks (GG-33a) is tested on its own (commithooks_print_test.go): an unbare
			// repository has one, a bare one has none
			if tt.want.Bare == (got.CommitHooks.Print == [32]byte{}) {
				got.CommitHooks.Print = [32]byte{}
			} else if err == nil {
				t.Errorf("fingerprint = %x, bare = %v", got.CommitHooks.Print, tt.want.Bare)
			}
			// the common directory is tested on its own (state_commondir_test.go)
			if got.CommonDir == "" {
				t.Errorf("no common directory in %+v", got)
			}
			got.CommonDir = ""
			// the hooks of a commit are probed only where a push exists (hooksGOOS, D211): elsewhere a commit says it
			// cannot tell, which is the answer of the platform and not a fault (DEVDESK-1057: this test read Linux's
			// answer on macOS and Windows)
			tt.want.CommitHooks.Unknown = !tt.want.Bare && hooksGOOS != "linux"
			if err != nil || got != tt.want {
				t.Errorf("state = %+v (%v), want %+v", got, err, tt.want)
			}
		})
	}
}

func TestReadStateOfTheMainWorktreeAndOfASubmodule(t *testing.T) {
	// the main work tree of a repository that has linked worktrees is not itself a linked one
	w := gitrepo.Worktree(t)
	if got, err := ReadState(t.Context(), w.Main.Root); err != nil || got.Linked {
		t.Errorf("main worktree: %+v %v", got, err)
	}
	// the work tree of a submodule has its git directory inside the superproject's
	s := gitrepo.WithSubmodule(t)
	if got, err := ReadState(t.Context(), s.Submodules["libs/sub"].Root); err != nil || got.Linked {
		t.Errorf("submodule: %+v %v", got, err)
	}
}

// the promisor is a key of the configuration of the repository, read as a key and never run
func TestReadStateSeesAPartialCloneByItsKeys(t *testing.T) {
	for name, set := range map[string]func(r *gitrepo.Repo){
		"extension":          func(r *gitrepo.Repo) { r.SetConfig("extensions.partialClone", "origin") },
		"promisor true":      func(r *gitrepo.Repo) { r.SetConfig("remote.origin.promisor", "true") },
		"promisor yes":       func(r *gitrepo.Repo) { r.SetConfig("remote.origin.promisor", "yes") },
		"subsection of case": func(r *gitrepo.Repo) { r.SetConfig("remote.Odd Name.promisor", "true") },
	} {
		r := gitrepo.New(t)
		set(r)
		got, err := ReadState(t.Context(), r.Root)
		if err != nil || !got.Partial {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	for name, set := range map[string]func(r *gitrepo.Repo){
		"promisor false": func(r *gitrepo.Repo) { r.SetConfig("remote.origin.promisor", "false") },
		"another key":    func(r *gitrepo.Repo) { r.SetConfig("remote.origin.promisorish", "true") },
	} {
		r := gitrepo.New(t)
		set(r)
		got, err := ReadState(t.Context(), r.Root)
		if err != nil || got.Partial {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

func TestReadStateRefusesWhatIsNotARepository(t *testing.T) {
	if _, err := ReadState(t.Context(), gitrepo.NotARepository(t)); err == nil {
		t.Error("no error")
	}
}
