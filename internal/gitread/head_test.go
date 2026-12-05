package gitread

import (
	"testing"

	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func TestReadHead(t *testing.T) {
	tests := []struct {
		name string
		repo func(testing.TB) *gitrepo.Repo
		want func(r *gitrepo.Repo) HeadInfo
	}{
		{"a branch", gitrepo.New, func(r *gitrepo.Repo) HeadInfo {
			return HeadInfo{Branch: "main", Full: "refs/heads/main", Commit: r.Head()}
		}},
		{"detached", gitrepo.Detached, func(r *gitrepo.Repo) HeadInfo {
			return HeadInfo{Detached: true, Commit: r.Head()}
		}},
		{"empty", gitrepo.Empty, func(*gitrepo.Repo) HeadInfo {
			return HeadInfo{Branch: "main", Full: "refs/heads/main", Unborn: true}
		}},
		{"unborn", gitrepo.Unborn, func(*gitrepo.Repo) HeadInfo {
			return HeadInfo{Branch: "unborn", Full: "refs/heads/unborn", Unborn: true}
		}},
		{"a linked worktree", gitrepo.Worktree, func(r *gitrepo.Repo) HeadInfo {
			return HeadInfo{Branch: "feature", Full: "refs/heads/feature", Commit: r.Head()}
		}},
		{"a bare repository", gitrepo.Bare, func(r *gitrepo.Repo) HeadInfo {
			return HeadInfo{Branch: "main", Full: "refs/heads/main", Commit: r.Head()}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := tt.repo(t)
			got, err := ReadHead(t.Context(), r.Root)
			if err != nil {
				t.Fatal(err)
			}
			if want := tt.want(r); got != want {
				t.Errorf("head = %+v, want %+v", got, want)
			}
		})
	}
}

// a branch of any name, one that reads as an option included
func TestReadHeadOnABranchNamedLikeAnOption(t *testing.T) {
	r := gitrepo.New(t)
	setRef(t, r, "refs/heads/-p", r.Head())
	rawGit(t, r, "symbolic-ref", "HEAD", "refs/heads/-p")
	got, err := ReadHead(t.Context(), r.Root)
	if err != nil || got.Branch != "-p" || got.Detached {
		t.Errorf("%+v %v", got, err)
	}
}

func TestReadHeadRefusesWhatIsNotARepository(t *testing.T) {
	if _, err := ReadHead(t.Context(), gitrepo.NotARepository(t)); err == nil {
		t.Error("no error")
	}
}

func TestLazyFetchRisk(t *testing.T) {
	v := func(minor int) gitversion.Version { return gitversion.Version{Major: 2, Minor: minor} }
	for _, tt := range []struct {
		name string
		s    RepoState
		v    gitversion.Version
		want bool
	}{
		{"a full clone is never at risk", RepoState{}, v(32), false},
		{"a partial clone on 2.43", RepoState{Partial: true}, v(43), true},
		{"a partial clone on 2.44", RepoState{Partial: true}, v(44), false},
		{"a partial clone on 3.0", RepoState{Partial: true}, gitversion.Version{Major: 3}, false},
		{"a partial clone on 2.32", RepoState{Partial: true}, v(32), true},
		{"an unreadable version is the old one", RepoState{Partial: true}, gitversion.Version{}, true},
	} {
		if got := LazyFetchRisk(tt.s, tt.v); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}
