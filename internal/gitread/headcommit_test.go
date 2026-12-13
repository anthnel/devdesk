package gitread

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-33a (DEVDESK-935): the read that proves a commit was made. The contract the tests hold:
//
//	type HeadCommit struct { Hash string; Parents []string; Born bool }
//	func ReadHeadCommit(ctx context.Context, repo string) (HeadCommit, error)
//
// It is ONE `log --max-count=1 -z --format=%H%x00%P --ignore-missing HEAD` of the Read profile, 2 processes. The commit
// HEAD is on is the first one `log` shows whatever the dates or the number of commits, so no page of a history is
// searched for it. An unborn HEAD is (HeadCommit{Born: false}, nil); an output that is not the shape the format says is
// ErrUnexpectedOutput and nothing is returned.

func TestReadHeadCommit(t *testing.T) {
	merged := func(t *testing.T) *gitrepo.Repo {
		r := gitrepo.New(t)
		branched(t, r)
		return r
	}
	tests := []struct {
		name string
		repo func(*testing.T) *gitrepo.Repo
		// parents is how many parents the commit HEAD is on has
		parents int
		born    bool
	}{
		{"a simple commit", func(t *testing.T) *gitrepo.Repo { return gitrepo.New(t) }, 1, true},
		{"a merge", merged, 2, true},
		{"a detached HEAD", func(t *testing.T) *gitrepo.Repo { return gitrepo.Detached(t) }, 1, true},
		{"an empty repository", func(t *testing.T) *gitrepo.Repo { return gitrepo.Empty(t) }, 0, false},
		{"an unborn branch", func(t *testing.T) *gitrepo.Repo { return gitrepo.Unborn(t) }, 0, false},
		{"a bare repository", func(t *testing.T) *gitrepo.Repo { return gitrepo.Bare(t) }, 1, true},
		{"a linked work tree", func(t *testing.T) *gitrepo.Repo { return gitrepo.Worktree(t) }, 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := tt.repo(t)
			got, err := ReadHeadCommit(t.Context(), r.Root)
			if err != nil {
				t.Fatal(err)
			}
			if got.Born != tt.born || len(got.Parents) != tt.parents {
				t.Fatalf("%+v, want born=%v and %d parents", got, tt.born, tt.parents)
			}
			if !tt.born {
				if got.Hash != "" {
					t.Errorf("an unborn HEAD has a hash: %+v", got)
				}
				return
			}
			if want := rawGit(t, r, "rev-parse", "HEAD"); got.Hash != want {
				t.Errorf("hash %s, want %s", got.Hash, want)
			}
			want := strings.Fields(rawGit(t, r, "rev-list", "--parents", "--max-count=1", "HEAD"))[1:]
			if !slices.Equal(got.Parents, want) {
				t.Errorf("parents %v, want %v", got.Parents, want)
			}
		})
	}
}

func TestReadHeadCommitOfARootCommitHasNoParent(t *testing.T) {
	r := gitrepo.Empty(t)
	r.CommitFile("a.txt", "a\n", "the root")
	got, err := ReadHeadCommit(t.Context(), r.Root)
	if err != nil || !got.Born || got.Hash != r.Head() || len(got.Parents) != 0 {
		t.Fatalf("%+v, %v", got, err)
	}
}

// The case that made the read: the commit HEAD is on is the first one `log` shows whatever its date is and however
// many commits other branches hold. The commit list orders by date among the tips, so a commit older than 70 commits of
// another branch is NOT in the first page of 64 of the list, where a search for it in that page missed it.
func TestReadHeadCommitFindsAHeadThatTheFirstPageOfTheHistoryDoesNotHold(t *testing.T) {
	r := gitrepo.New(t)
	base := r.Head()
	tree := rawGit(t, r, "rev-parse", base+"^{tree}")
	at := func(date string, args ...string) string {
		res := r.TryWith(append(identity(r), "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date), args...)
		if res.Err != nil {
			t.Fatalf("git %v: %v\n%s", args, res.Err, res.Stderr)
		}
		return trim(res.Stdout)
	}
	// another branch with 70 commits, all newer than the one HEAD will be on
	tip := base
	for i := range 70 {
		tip = at("2022-01-01T00:00:00Z", "commit-tree", tree, "-p", tip, "-m", "side "+string(rune('a'+i%26)))
	}
	rawGit(t, r, "update-ref", "refs/heads/side", tip)
	// HEAD (main) moves to a commit dated long before them
	head := at("2000-01-01T00:00:00Z", "commit-tree", tree, "-p", base, "-m", "old date")
	rawGit(t, r, "update-ref", "refs/heads/main", head)

	page, err := ReadCommits(t.Context(), r.Root, CommitsRequest{PageSize: 64})
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(page.Commits, func(c Commit) bool { return c.Hash == head }) {
		t.Fatal("control: HEAD is in the first page of the history; this test proves nothing")
	}
	got, err := ReadHeadCommit(t.Context(), r.Root)
	if err != nil || !got.Born || got.Hash != head || !slices.Equal(got.Parents, []string{base}) {
		t.Fatalf("%+v, %v, want %s on %s", got, err, head, base)
	}
}

func TestReadHeadCommitAsksGitTheRightQuestion(t *testing.T) {
	r := gitrepo.New(t)
	rec := recordSpecs(t)
	if _, err := ReadHeadCommit(t.Context(), r.Root); err != nil {
		t.Fatal(err)
	}
	all := rec.all()
	if len(all) != 1 {
		t.Fatalf("%d commands, want 1: %+v", len(all), all)
	}
	s := all[0]
	if s.Profile != gitexec.Read || s.Sub != "log" || !slices.Equal(s.Revs, []string{"HEAD"}) || len(s.Paths) != 0 ||
		!slices.Contains(s.Opts, "--max-count=1") || !slices.Contains(s.Opts, "--ignore-missing") || !slices.Contains(s.Opts, "-z") {
		t.Errorf("the Spec is %+v", s)
	}
	for _, o := range s.Opts {
		if o == "--all" || o == "--branches" || o == "--remotes" || o == "--tags" || strings.HasPrefix(o, "--skip") {
			t.Errorf("the option %q widens or moves the read", o)
		}
	}
}

func TestReadHeadCommitCostsOneCommandAndTwoProcesses(t *testing.T) {
	r := gitrepo.New(t)
	var events []Event
	stop := Observe(func(e Event) { events = append(events, e) })
	defer stop()
	if _, err := ReadHeadCommit(t.Context(), r.Root); err != nil {
		t.Fatal(err)
	}
	stop()
	var subs []string
	for _, e := range events {
		if e.Done {
			subs = append(subs, e.Sub)
		}
	}
	if !slices.Equal(subs, []string{"log"}) || ProcessCount(events) != 2 {
		t.Errorf("commands %q, %d processes, want [log] and 2", subs, ProcessCount(events))
	}
}

func TestReadHeadCommitOfAnOutputThatIsNotTheShapeIsUnexpected(t *testing.T) {
	r := gitrepo.New(t)
	a, b := h('a'), h('b')
	for name, out := range map[string]string{
		"a hash that is not whole":    "abc\x00\x00",
		"a record that is not ended":  a + "\x00" + b,
		"no second field":             a + "\x00",
		"a third field":               a + "\x00" + b + "\x00extra\x00",
		"two records":                 a + "\x00" + b + "\x00" + b + "\x00\x00",
		"a parent that is not a hash": a + "\x00" + "xyz" + "\x00",
		"upper case":                  strings.ToUpper(a) + "\x00\x00",
		"a line feed in the parents":  a + "\x00" + b + "\n" + "\x00",
		"text and no NUL":             "not a hash",
	} {
		t.Run(name, func(t *testing.T) {
			old := run
			run = func(context.Context, gitexec.Spec) (gitexec.Result, error) { return gitexec.Result{Stdout: out}, nil }
			t.Cleanup(func() { run = old })
			got, err := ReadHeadCommit(t.Context(), r.Root)
			if !errors.Is(err, ErrUnexpectedOutput) || got.Born || got.Hash != "" || got.Parents != nil {
				t.Errorf("%+v, %v, want ErrUnexpectedOutput and nothing", got, err)
			}
		})
	}
}

func TestReadHeadCommitFailsClosed(t *testing.T) {
	t.Run("a context that is over is an error", func(t *testing.T) {
		r := gitrepo.New(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		got, err := ReadHeadCommit(ctx, r.Root)
		if !errors.Is(err, context.Canceled) || got.Born {
			t.Errorf("%+v, %v", got, err)
		}
	})
	t.Run("not a repository is an error, not an unborn HEAD", func(t *testing.T) {
		got, err := ReadHeadCommit(t.Context(), gitrepo.NotARepository(t))
		var re *ReadError
		if !errors.As(err, &re) || re.Op == "" || got.Born {
			t.Errorf("%+v, %v", got, err)
		}
	})
}

func TestParseHeadCommit(t *testing.T) {
	a, b, c := h('a'), h('b'), h('c')
	for _, tt := range []struct {
		name string
		out  string
		want HeadCommit
	}{
		{"unborn", "", HeadCommit{}},
		{"root", a + "\x00\x00", HeadCommit{Hash: a, Born: true}},
		{"one parent", a + "\x00" + b + "\x00", HeadCommit{Hash: a, Parents: []string{b}, Born: true}},
		{"a merge", a + "\x00" + b + " " + c + "\x00", HeadCommit{Hash: a, Parents: []string{b, c}, Born: true}},
	} {
		got, err := parseHeadCommit(tt.out)
		if err != nil || got.Hash != tt.want.Hash || got.Born != tt.want.Born || !slices.Equal(got.Parents, tt.want.Parents) {
			t.Errorf("%s: %+v, %v, want %+v", tt.name, got, err, tt.want)
		}
	}
}

func FuzzParseHeadCommit(f *testing.F) {
	f.Add("")
	f.Add(h('a') + "\x00\x00")
	f.Add(h('a') + "\x00" + h('b') + " " + h('c') + "\x00")
	f.Add(h('a') + "\x00" + h('b'))
	f.Add("\x00\x00\x00")
	f.Fuzz(func(t *testing.T, out string) {
		got, err := parseHeadCommit(out)
		if err != nil {
			if got.Born || got.Hash != "" || got.Parents != nil {
				t.Fatalf("an error and a value: %+v", got)
			}
			return
		}
		if !got.Born {
			if out != "" || got.Hash != "" || got.Parents != nil {
				t.Fatalf("unborn with a value for %q: %+v", out, got)
			}
			return
		}
		if !isHash(got.Hash) {
			t.Fatalf("hash %q", got.Hash)
		}
		for _, p := range got.Parents {
			if !isHash(p) {
				t.Fatalf("parent %q", p)
			}
		}
	})
}
