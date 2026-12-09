package gitread

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-29 (DEVDESK-931): what the view must know about a LOCAL branch right before it deletes it, fresh and in two
// commands: whether it still exists, what it is (current, checked out elsewhere, its upstream and how far it is from
// it) and how many commits it holds that HEAD does not. The contract the tests hold, for the code to be written
// against (internal/gitread/branchmerge.go):
//
//	const MaxUnmerged = 1000                 // the count past which the read stops; the sentence says `more than 1000 commits`
//	var unmergedCap = MaxUnmerged            // a test lowers it instead of filling it
//	type BranchMergeRequest struct {
//		Branch string // the SHORT name of a local branch, a name gitexec.ValidBranchRef("refs/heads/"+Branch) accepts
//		Tip    string // the full hash of the commit the view displayed, frozen
//		Head   string // the full hash of HEAD, frozen; "" for an unborn HEAD
//	}
//	type BranchMerge struct {
//		Found           bool   // the branch exists NOW (an exact match of refs/heads/<Branch>, never a directory of it)
//		Tip             string // the commit it is on NOW (Ref.Commit)
//		Current         bool   // checked out in this work tree
//		Worktree        string // the path of another work tree that has it checked out
//		Upstream, UpstreamFull, UpstreamRemote string // as gitread.Ref
//		Track           Track  // as gitread.Ref: Ahead, Behind, Gone
//		NotInHead       int    // commits of Tip that Head does not hold; the cap when NotInHeadCapped
//		NotInHeadCapped bool   // more than unmergedCap
//	}
//	func ReadBranchMerge(ctx context.Context, repo string, req BranchMergeRequest) (BranchMerge, error)
//
// TWO commands of the Read profile, both in noFilterForms (4 processes): `for-each-ref <refsFormat> refs/heads/<Branch>`
// with the match made on the FULL name (`for-each-ref refs/heads/x` also lists refs/heads/x/y), then, only when the
// branch exists AND is still on req.Tip, `rev-list --count --max-count=<cap+1> --end-of-options <Tip> ^<Head> --` (no
// `^` for an unborn HEAD; no new option in rules.go: `^<hash>` is what ReadUnreachable already passes). A branch that
// moved is Found with its NEW Tip and a count of zero, and the caller refuses with repository-changed: the count is
// never of anything but the commit the user saw. A request no read can answer is ErrInvalidRequest with no zero value
// to mistake for "merged" and no command started; every failure (a read that fails, an output not in the shape, a
// non-canonical count) is an error and the zero BranchMerge, never "merged". The error is a *ReadError{Op: "branch
// merge"}.

func mergeOf(t *testing.T, r *gitrepo.Repo, branch string) BranchMerge {
	t.Helper()
	tip := rawGit(t, r, "rev-parse", "refs/heads/"+branch)
	head := rawGit(t, r, "rev-parse", "HEAD")
	m, err := ReadBranchMerge(t.Context(), r.Root, BranchMergeRequest{Branch: branch, Tip: tip, Head: head})
	if err != nil {
		t.Fatalf("ReadBranchMerge: %v", err)
	}
	return m
}

// aheadOf makes a branch that holds n commits HEAD does not, and leaves HEAD where it was.
func aheadOf(t *testing.T, r *gitrepo.Repo, branch string, n int) {
	t.Helper()
	current := rawGit(t, r, "symbolic-ref", "--short", "HEAD")
	rawGit(t, r, "switch", "-q", "-c", branch)
	for i := 1; i <= n; i++ {
		r.CommitFile(branch+".txt", strings.Repeat(branch, i)+"\n", branch+" "+strconv.Itoa(i))
	}
	rawGit(t, r, "switch", "-q", current)
}

func TestReadBranchMergeCountsTheCommitsNotInHead(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	rawGit(t, r, "branch", "at-head")
	aheadOf(t, r, "two-ahead", 2)
	aheadOf(t, r, "one-ahead", 1)
	// behind: main moves on after the branch left it
	rawGit(t, r, "branch", "behind")
	r.CommitFile("later.txt", "later\n", "main moves on")
	// merged: a branch with commits that a merge brought into main
	aheadOf(t, r, "merged-in", 2)
	rawGit(t, r, "merge", "-q", "--no-ff", "-m", "merge merged-in", "merged-in")

	for branch, want := range map[string]int{"at-head": 0, "behind": 0, "main": 0, "merged-in": 0, "one-ahead": 1, "two-ahead": 2} {
		m := mergeOf(t, r, branch)
		if !m.Found || m.NotInHead != want || m.NotInHeadCapped {
			t.Errorf("%s: %+v, want %d commits not in HEAD", branch, m, want)
		}
		if tip := rawGit(t, r, "rev-parse", "refs/heads/"+branch); m.Tip != tip {
			t.Errorf("%s: Tip = %s, want %s", branch, m.Tip, tip)
		}
		if m.Current != (branch == "main") {
			t.Errorf("%s: Current = %v", branch, m.Current)
		}
	}
	// the count is of the commits of the TIP, whichever way HEAD points: HEAD on another branch gives another count
	rawGit(t, r, "switch", "-q", "two-ahead")
	if m := mergeOf(t, r, "one-ahead"); m.NotInHead != 1 {
		t.Errorf("one-ahead seen from two-ahead: %+v", m)
	}
	if m := mergeOf(t, r, "main"); m.NotInHead == 0 || !m.Found || m.Current {
		t.Errorf("main seen from two-ahead holds commits it does not: %+v", m)
	}
}

func TestReadBranchMergeReadsTheUpstreamAndItsTrack(t *testing.T) {
	type want struct {
		upstream, full, remote string
		track                  Track
	}
	for name, tc := range map[string]struct {
		setup  func(t *testing.T, r *gitrepo.Repo)
		branch string
		want   want
	}{
		"no upstream": {
			setup:  func(t *testing.T, r *gitrepo.Repo) { rawGit(t, r, "branch", "lone") },
			branch: "lone",
		},
		"in step with its upstream": {
			branch: "main",
			want:   want{upstream: "origin/main", full: "refs/remotes/origin/main", remote: "origin"},
		},
		"two ahead of its upstream": {
			setup: func(t *testing.T, r *gitrepo.Repo) {
				r.CommitFile("a.txt", "a\n", "a")
				r.CommitFile("b.txt", "b\n", "b")
			},
			branch: "main",
			want:   want{upstream: "origin/main", full: "refs/remotes/origin/main", remote: "origin", track: Track{Ahead: 2}},
		},
		"behind its upstream": {
			setup: func(t *testing.T, r *gitrepo.Repo) {
				head := rawGit(t, r, "rev-parse", "HEAD")
				setRef(t, r, "refs/remotes/origin/main", commitOnTree(t, r, "upstream moved on", head))
			},
			branch: "main",
			want:   want{upstream: "origin/main", full: "refs/remotes/origin/main", remote: "origin", track: Track{Behind: 1}},
		},
		"its upstream is gone": {
			setup:  func(t *testing.T, r *gitrepo.Repo) { rawGit(t, r, "update-ref", "-d", "refs/remotes/origin/main") },
			branch: "main",
			want:   want{upstream: "origin/main", full: "refs/remotes/origin/main", remote: "origin", track: Track{Gone: true}},
		},
		"an upstream that is a local branch": {
			setup: func(t *testing.T, r *gitrepo.Repo) {
				rawGit(t, r, "branch", "local")
				rawGit(t, r, "config", "branch.local.remote", ".")
				rawGit(t, r, "config", "branch.local.merge", "refs/heads/main")
				rawGit(t, r, "switch", "-q", "local")
				r.CommitFile("l.txt", "l\n", "only local has it")
				rawGit(t, r, "switch", "-q", "main")
			},
			branch: "local",
			want:   want{upstream: "main", full: "refs/heads/main", remote: ".", track: Track{Ahead: 1}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.WithRemotes(t)
			if tc.setup != nil {
				tc.setup(t, r)
			}
			m := mergeOf(t, r, tc.branch)
			got := want{m.Upstream, m.UpstreamFull, m.UpstreamRemote, m.Track}
			if !m.Found || got != tc.want {
				t.Errorf("%+v, want found with %+v", m, tc.want)
			}
		})
	}
}

// A branch another work tree has checked out says where, and is not the current one; the branch of this work tree is
// the current one and says no place.
func TestReadBranchMergeSaysWhereABranchIsCheckedOut(t *testing.T) {
	w := gitrepo.Worktree(t)
	other := mergeOf(t, w, "main")
	if !other.Found || other.Current || !samePath(other.Worktree, w.Main.Root) {
		t.Errorf("main is checked out in the main work tree: %+v (%s)", other, w.Main.Root)
	}
	here := mergeOf(t, w, "feature")
	if !here.Found || !here.Current || here.Worktree != "" {
		t.Errorf("feature is the branch of this work tree: %+v", here)
	}
}

// A branch that is gone is a result and not an error, and `for-each-ref refs/heads/x` also lists refs/heads/x/y: the
// match is on the whole name, so a directory of a branch, a prefix of one and a longer name are not it.
func TestReadBranchMergeOfAGoneBranchIsNotFound(t *testing.T) {
	r := gitrepo.New(t)
	rawGit(t, r, "branch", "feat/sub")
	rawGit(t, r, "branch", "fe")
	head := rawGit(t, r, "rev-parse", "HEAD")
	for _, branch := range []string{"nosuch", "feat", "feat/sub/deeper", "f", "feat/su", "FEAT/SUB"} {
		rec := recordSpecs(t)
		m, err := ReadBranchMerge(t.Context(), r.Root, BranchMergeRequest{Branch: branch, Tip: head, Head: head})
		if err != nil || m != (BranchMerge{}) {
			t.Errorf("%s: (%+v, %v), want the zero BranchMerge and no error", branch, m, err)
		}
		for _, s := range rec.all() {
			if s.Sub == "rev-list" {
				t.Errorf("%s: a count was asked for a branch that is not there", branch)
			}
		}
	}
	// and a branch that exists is found by its whole name, whatever else is around it
	if m, err := ReadBranchMerge(t.Context(), r.Root, BranchMergeRequest{Branch: "feat/sub", Tip: head, Head: head}); err != nil || !m.Found {
		t.Errorf("feat/sub: %+v, %v", m, err)
	}
}

// A branch that moved since the view displayed it is found at its NEW tip with no count: the number would be of a
// commit the user never saw. The caller compares the tips.
func TestReadBranchMergeOfAMovedTipCountsNothing(t *testing.T) {
	r := gitrepo.New(t)
	aheadOf(t, r, "feat", 2)
	old := rawGit(t, r, "rev-parse", "feat~1")
	head := rawGit(t, r, "rev-parse", "HEAD")
	fresh := rawGit(t, r, "rev-parse", "feat")
	rec := recordSpecs(t)
	m, err := ReadBranchMerge(t.Context(), r.Root, BranchMergeRequest{Branch: "feat", Tip: old, Head: head})
	if err != nil {
		t.Fatal(err)
	}
	if !m.Found || m.Tip != fresh || m.NotInHead != 0 || m.NotInHeadCapped {
		t.Errorf("%+v, want Found with the fresh tip %s and no count", m, fresh)
	}
	for _, s := range rec.all() {
		if s.Sub == "rev-list" {
			t.Error("a count was asked for a tip that is not the one the user saw")
		}
	}
}

// The cap stops the count: git is asked for one more than the cap, and the answer says Capped with the cap.
func TestReadBranchMergeStopsAtTheCap(t *testing.T) {
	old := unmergedCap
	unmergedCap = 3
	t.Cleanup(func() { unmergedCap = old })
	if MaxUnmerged != 1000 {
		t.Errorf("MaxUnmerged = %d: the sentence says `more than 1000 commits`", MaxUnmerged)
	}
	for n, want := range map[int]BranchMerge{
		2: {NotInHead: 2},
		3: {NotInHead: 3},
		4: {NotInHead: 3, NotInHeadCapped: true},
		6: {NotInHead: 3, NotInHeadCapped: true},
	} {
		t.Run(strconv.Itoa(n)+" commits", func(t *testing.T) {
			r := gitrepo.New(t)
			aheadOf(t, r, "feat", n)
			rec := recordSpecs(t)
			m := mergeOf(t, r, "feat")
			if !m.Found || m.NotInHead != want.NotInHead || m.NotInHeadCapped != want.NotInHeadCapped {
				t.Errorf("%+v, want %d (capped %v)", m, want.NotInHead, want.NotInHeadCapped)
			}
			var count *gitexec.Spec
			for _, s := range rec.all() {
				if s.Sub == "rev-list" {
					count = &s
				}
			}
			if count == nil || !slices.Contains(count.Opts, "--max-count=4") {
				t.Errorf("git was not told to stop at the cap plus one: %+v", count)
			}
		})
	}
}

// What is asked of git, by structure: the Read profile, the one reference by its whole name, the count of the frozen
// tip against the frozen HEAD, never a name as an option, never `--all`, `--not`, a namespace toggle or a path.
func TestReadBranchMergeAsksGitTheRightQuestion(t *testing.T) {
	r := gitrepo.New(t)
	aheadOf(t, r, "feat", 2)
	tip := rawGit(t, r, "rev-parse", "feat")
	head := rawGit(t, r, "rev-parse", "HEAD")
	rec := recordSpecs(t)
	if m, err := ReadBranchMerge(t.Context(), r.Root, BranchMergeRequest{Branch: "feat", Tip: tip, Head: head}); err != nil || m.NotInHead != 2 {
		t.Fatalf("%+v, %v", m, err)
	}
	got := rec.all()
	if len(got) != 2 || got[0].Sub != "for-each-ref" || got[1].Sub != "rev-list" {
		t.Fatalf("the commands: %+v", got)
	}
	for _, s := range got {
		if s.Profile != gitexec.Read || s.Repo != r.Root || len(s.Paths) != 0 {
			t.Errorf("%s: %+v", s.Sub, s)
		}
		for _, o := range s.Opts {
			if o == "--all" || o == "--not" || o == "--branches" || o == "--tags" || o == "--remotes" || strings.Contains(o, "feat") {
				t.Errorf("%s asks for %s", s.Sub, o)
			}
		}
	}
	if !slices.Contains(got[0].Opts, refsFormat) || !slices.Equal(got[0].Revs, []string{"refs/heads/feat"}) {
		t.Errorf("for-each-ref: %v %v", got[0].Opts, got[0].Revs)
	}
	if !slices.Contains(got[1].Opts, "--count") || !slices.Contains(got[1].Opts, "--max-count=1001") || !slices.Equal(got[1].Revs, []string{tip, "^" + head}) {
		t.Errorf("rev-list: %v %v", got[1].Opts, got[1].Revs)
	}
}

// An unborn HEAD holds no commit: the branch's commits are all of its commits, and there is no `^` to name.
func TestReadBranchMergeFromAnUnbornHead(t *testing.T) {
	r := gitrepo.Unborn(t)
	tip := rawGit(t, r, "rev-parse", "refs/heads/main")
	rec := recordSpecs(t)
	m, err := ReadBranchMerge(t.Context(), r.Root, BranchMergeRequest{Branch: "main", Tip: tip, Head: ""})
	if err != nil || !m.Found || m.NotInHead != 3 || m.Current {
		t.Fatalf("%+v, %v, want the three commits of main", m, err)
	}
	for _, s := range rec.all() {
		if s.Sub == "rev-list" && !slices.Equal(s.Revs, []string{tip}) {
			t.Errorf("rev-list: %v, want the tip alone", s.Revs)
		}
	}
}

// A name that starts with a dash is a name and nothing else: it reaches git as part of a reference, never as an option,
// and a file of the work tree called like it changes nothing.
func TestReadBranchMergeOfADashNameIsLiteral(t *testing.T) {
	r := gitrepo.New(t)
	head := rawGit(t, r, "rev-parse", "HEAD")
	tip := commitOnTree(t, r, "on a dash branch", head)
	for _, name := range []string{"-x", "--force", "--output=x"} {
		setRef(t, r, "refs/heads/"+name, tip)
		r.WriteFile(name, "a file called like the branch\n")
		rec := recordSpecs(t)
		m, err := ReadBranchMerge(t.Context(), r.Root, BranchMergeRequest{Branch: name, Tip: tip, Head: head})
		if err != nil || !m.Found || m.NotInHead != 1 || m.Tip != tip {
			t.Errorf("%s: %+v, %v", name, m, err)
		}
		for _, s := range rec.all() {
			for _, o := range s.Opts {
				if strings.Contains(o, name) {
					t.Errorf("%s: %s has the option %q", name, s.Sub, o)
				}
			}
			if s.Sub == "for-each-ref" && !slices.Equal(s.Revs, []string{"refs/heads/" + name}) {
				t.Errorf("%s: for-each-ref names %v", name, s.Revs)
			}
		}
	}
}

// The cost, from what the commands report: two commands and four processes when the branch is there and still on the
// tip, one command and two processes when it is gone or moved. Both forms read no listing of the configuration.
func TestReadBranchMergeCostsTwoCommandsAndFourProcesses(t *testing.T) {
	cost := func(t *testing.T, r *gitrepo.Repo, req BranchMergeRequest) (subs []string, processes int) {
		t.Helper()
		var events []Event
		stop := Observe(func(e Event) { events = append(events, e) })
		defer stop()
		if _, err := ReadBranchMerge(t.Context(), r.Root, req); err != nil {
			t.Fatal(err)
		}
		stop()
		for _, e := range events {
			if e.Done {
				subs = append(subs, e.Sub)
			}
		}
		slices.Sort(subs)
		return subs, ProcessCount(events)
	}
	r := gitrepo.New(t)
	aheadOf(t, r, "feat", 2)
	tip := rawGit(t, r, "rev-parse", "feat")
	head := rawGit(t, r, "rev-parse", "HEAD")
	if subs, n := cost(t, r, BranchMergeRequest{Branch: "feat", Tip: tip, Head: head}); !slices.Equal(subs, []string{"for-each-ref", "rev-list"}) || n != 4 {
		t.Errorf("a branch to count: %q, %d processes, want for-each-ref and rev-list, 4", subs, n)
	}
	if subs, n := cost(t, r, BranchMergeRequest{Branch: "nosuch", Tip: tip, Head: head}); !slices.Equal(subs, []string{"for-each-ref"}) || n != 2 {
		t.Errorf("a gone branch: %q, %d processes, want for-each-ref, 2", subs, n)
	}
	if subs, n := cost(t, r, BranchMergeRequest{Branch: "feat", Tip: head, Head: head}); !slices.Equal(subs, []string{"for-each-ref"}) || n != 2 {
		t.Errorf("a moved tip: %q, %d processes, want for-each-ref, 2", subs, n)
	}
}

// Fail closed: a request no read can answer starts nothing, and an answer git could not give is an error with the zero
// BranchMerge, never a count of zero that would pass for "merged".
func TestReadBranchMergeFailsClosed(t *testing.T) {
	r := gitrepo.New(t)
	aheadOf(t, r, "feat", 1)
	tip := rawGit(t, r, "rev-parse", "feat")
	head := rawGit(t, r, "rev-parse", "HEAD")
	t.Run("a request that is refused starts nothing", func(t *testing.T) {
		rec := recordSpecs(t)
		for name, req := range map[string]BranchMergeRequest{
			"no branch":               {Branch: "", Tip: tip, Head: head},
			"a space":                 {Branch: "a b", Tip: tip, Head: head},
			"two dots":                {Branch: "a..b", Tip: tip, Head: head},
			"a NUL":                   {Branch: "a\x00b", Tip: tip, Head: head},
			"a control character":     {Branch: "a\x1bb", Tip: tip, Head: head},
			"a bidirectional mark":    {Branch: "a\u202eb", Tip: tip, Head: head},
			"a glob":                  {Branch: "fe*", Tip: tip, Head: head},
			"a trailing slash":        {Branch: "feat/", Tip: tip, Head: head},
			"no tip":                  {Branch: "feat", Tip: "", Head: head},
			"a branch name as a tip":  {Branch: "feat", Tip: "feat", Head: head},
			"HEAD as a tip":           {Branch: "feat", Tip: "HEAD", Head: head},
			"a short tip":             {Branch: "feat", Tip: tip[:7], Head: head},
			"an upper-case tip":       {Branch: "feat", Tip: strings.ToUpper(tip), Head: head},
			"a tip that is an option": {Branch: "feat", Tip: "--output=x", Head: head},
			"a tip and a line feed":   {Branch: "feat", Tip: tip + "\n", Head: head},
			"a negated tip":           {Branch: "feat", Tip: "^" + tip, Head: head},
			"a branch name as HEAD":   {Branch: "feat", Tip: tip, Head: "main"},
			"a short HEAD":            {Branch: "feat", Tip: tip, Head: head[:7]},
			"an upper-case HEAD":      {Branch: "feat", Tip: tip, Head: strings.ToUpper(head)},
			"HEAD as HEAD":            {Branch: "feat", Tip: tip, Head: "HEAD"},
			"a negated HEAD":          {Branch: "feat", Tip: tip, Head: "^" + head},
		} {
			m, err := ReadBranchMerge(t.Context(), r.Root, req)
			if !errors.Is(err, ErrInvalidRequest) || m != (BranchMerge{}) {
				t.Errorf("%s: (%+v, %v), want ErrInvalidRequest and the zero value", name, m, err)
			}
		}
		if n := len(rec.all()); n != 0 {
			t.Errorf("%d commands were started for requests that are refused", n)
		}
	})
	t.Run("a HEAD git does not have", func(t *testing.T) {
		m, err := ReadBranchMerge(t.Context(), r.Root, BranchMergeRequest{Branch: "feat", Tip: tip, Head: strings.Repeat("a", 40)})
		var re *ReadError
		if !errors.As(err, &re) || re.Op != "branch merge" || !errors.Is(err, ErrUnreadableRepository) || m != (BranchMerge{}) {
			t.Errorf("%+v, %v", m, err)
		}
		if err != nil && strings.Contains(err.Error(), strings.Repeat("a", 40)) {
			t.Errorf("the text of the error holds a word of git's: %q", err)
		}
	})
	t.Run("a context that is over", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		m, err := ReadBranchMerge(ctx, r.Root, BranchMergeRequest{Branch: "feat", Tip: tip, Head: head})
		if !errors.Is(err, context.Canceled) || m != (BranchMerge{}) {
			t.Errorf("%+v, %v", m, err)
		}
	})
	t.Run("not a repository", func(t *testing.T) {
		m, err := ReadBranchMerge(t.Context(), gitrepo.NotARepository(t), BranchMergeRequest{Branch: "feat", Tip: tip, Head: head})
		if err == nil || m != (BranchMerge{}) {
			t.Errorf("%+v, %v", m, err)
		}
	})
}

// An output that is not in the shape, on a read that succeeded, is ErrUnexpectedOutput and the zero value: the count
// of a number git would not print is not a count.
func TestReadBranchMergeRefusesAnOutputThatIsNotInTheShape(t *testing.T) {
	old := unmergedCap
	unmergedCap = 3
	t.Cleanup(func() { unmergedCap = old })
	r := gitrepo.New(t)
	aheadOf(t, r, "feat", 2)
	tip := rawGit(t, r, "rev-parse", "feat")
	head := rawGit(t, r, "rev-parse", "HEAD")
	real := run
	stub := func(forSub, out string) {
		run = func(ctx context.Context, sp gitexec.Spec) (gitexec.Result, error) {
			if sp.Sub == forSub {
				return gitexec.Result{Stdout: out}, nil
			}
			return real(ctx, sp)
		}
		t.Cleanup(func() { run = real })
	}
	for name, out := range map[string]string{
		"empty": "", "words": "banana\n", "a leading zero": "01\n", "no line feed": "2", "negative": "-1\n", "a sign": "+2\n",
		"two lines": "2\n3\n", "past the cap git was told": "5\n", "a space": " 2\n", "a carriage return": "2\r\n",
	} {
		stub("rev-list", out)
		m, err := ReadBranchMerge(t.Context(), r.Root, BranchMergeRequest{Branch: "feat", Tip: tip, Head: head})
		if !errors.Is(err, ErrUnexpectedOutput) || m != (BranchMerge{}) {
			t.Errorf("a count of %s (%q): (%+v, %v)", name, out, m, err)
		}
		run = real
	}
	for name, out := range map[string]string{"garbage": "not a record", "a record cut short": "refs/heads/feat\x00" + tip + "\x00"} {
		stub("for-each-ref", out)
		m, err := ReadBranchMerge(t.Context(), r.Root, BranchMergeRequest{Branch: "feat", Tip: tip, Head: head})
		if err == nil || errors.Is(err, context.Canceled) || m != (BranchMerge{}) {
			t.Errorf("a reference list that is %s: (%+v, %v)", name, m, err)
		}
		run = real
	}
}
