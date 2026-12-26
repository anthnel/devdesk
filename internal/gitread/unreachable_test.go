package gitread

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-27: ReadUnreachable says how many commits, reachable from one commit (the detached HEAD), no
// local branch, tag, remote branch or stash carries: the commits a switch would leave in the reflog
// alone. The contract the tests hold, for the code to be written against:
//
//	const MaxUnreachable = 1000                     // the count past which the read stops
//	var unreachableCap = MaxUnreachable             // a test lowers it instead of filling it
//	type Unreachable struct {
//		Count   int    // commits on no reference; MaxUnreachable (or the cap) when Capped
//		Capped  bool   // more than the cap: Count is the cap, a lower bound
//		Subject string // the subject of the commit asked about, as git prints it (raw); "" when Count is 0
//	}
//	func ReadUnreachable(ctx context.Context, repo, commit string) (Unreachable, error)
//	func parseCount(out string, limit int) (count int, capped bool, err error)
//
// It is `stash list` (the stash entries are read FRESH, here, never taken from the list the view
// shows), then `rev-list --count --max-count=<cap+1> --not --branches --tags --remotes --not
// --end-of-options <commit> ^<stash commit>... --`, then, only when the count is not zero, a
// `log --max-count=1 --format=%s -z` of the commit: four commands of the Read profile, eight processes
// (two each, `noFilterForms` skips the listing), six when nothing is left behind. The fourth is a
// `for-each-ref` over the three namespaces that lists the symbolic references only: git follows one when
// it walks `--branches`, `--tags` or `--remotes`, so a `ref: HEAD` would carry the commits being asked
// about. `--all` is never
// asked for: it names HEAD and the HEAD of every work tree, so nothing would ever be left behind.

// detachedWith is a repository whose HEAD is detached with n commits no reference carries; it returns
// them, oldest first.
func detachedWith(t *testing.T, r *gitrepo.Repo, n int) []string {
	t.Helper()
	rawGit(t, r, "checkout", "-q", "--detach", "HEAD")
	var commits []string
	for i := 0; i < n; i++ {
		commits = append(commits, r.CommitFile("orphan.txt", strings.Repeat("o", i+1)+"\n", "orphan "+strconv.Itoa(i+1)))
	}
	return commits
}

func unreachable(t *testing.T, r *gitrepo.Repo, commit string) Unreachable {
	t.Helper()
	u, err := ReadUnreachable(t.Context(), r.Root, commit)
	if err != nil {
		t.Fatalf("ReadUnreachable: %v", err)
	}
	return u
}

func TestReadUnreachableCountsTheCommitsNoReferenceCarries(t *testing.T) {
	stash := func(t *testing.T, r *gitrepo.Repo, file string) {
		t.Helper()
		r.WriteFile(file, "changed in the work tree\n")
		rawGit(t, r, "stash", "push")
	}
	for name, tc := range map[string]struct {
		orphans int
		carry   func(t *testing.T, r *gitrepo.Repo, orphans []string)
		want    int
	}{
		"nothing carries them":      {orphans: 2, want: 2},
		"one commit":                {orphans: 1, want: 1},
		"the tip of a branch":       {orphans: 2, carry: func(t *testing.T, r *gitrepo.Repo, o []string) { rawGit(t, r, "branch", "keep", o[1]) }},
		"a tag":                     {orphans: 2, carry: func(t *testing.T, r *gitrepo.Repo, o []string) { rawGit(t, r, "tag", "keep", o[1]) }},
		"an annotated tag":          {orphans: 2, carry: func(t *testing.T, r *gitrepo.Repo, o []string) { rawGit(t, r, "tag", "-a", "-m", "keep", "keep", o[1]) }},
		"a remote branch":           {orphans: 2, carry: func(t *testing.T, r *gitrepo.Repo, o []string) { setRef(t, r, "refs/remotes/origin/keep", o[1]) }},
		"only the first of them":    {orphans: 3, want: 2, carry: func(t *testing.T, r *gitrepo.Repo, o []string) { rawGit(t, r, "branch", "keep", o[0]) }},
		"only the last one is lost": {orphans: 3, want: 1, carry: func(t *testing.T, r *gitrepo.Repo, o []string) { rawGit(t, r, "branch", "keep", o[1]) }},
		// a stash made right now, after anything the view could have read: its parent is HEAD
		"a fresh stash": {orphans: 2, carry: func(t *testing.T, r *gitrepo.Repo, o []string) { stash(t, r, "README.md") }},
		"the older of two stashes": {orphans: 2, carry: func(t *testing.T, r *gitrepo.Repo, o []string) {
			stash(t, r, "README.md")
			rawGit(t, r, "checkout", "-q", "--detach", o[1]) // already there; keeps the shape explicit
			r.WriteFile("README.md", "a second change\n")
			rawGit(t, r, "stash", "push")
		}},
		"a branch the stash is not the only carrier of": {orphans: 2, want: 0, carry: func(t *testing.T, r *gitrepo.Repo, o []string) {
			stash(t, r, "README.md")
			rawGit(t, r, "branch", "keep", o[1])
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.WithRemotes(t)
			orphans := detachedWith(t, r, tc.orphans)
			if tc.carry != nil {
				tc.carry(t, r, orphans)
			}
			u := unreachable(t, r, orphans[len(orphans)-1])
			if u.Count != tc.want || u.Capped {
				t.Errorf("Count = %d, Capped = %v, want %d", u.Count, u.Capped, tc.want)
			}
		})
	}
}

// A commit on a branch asked about is carried by that very branch: nothing is left behind, which is how a
// caller that asks about HEAD while attached gets zero.
func TestReadUnreachableOfACommitABranchHoldsIsZero(t *testing.T) {
	r := gitrepo.New(t)
	if u := unreachable(t, r, r.Head()); u.Count != 0 || u.Capped || u.Subject != "" {
		t.Errorf("%+v", u)
	}
}

func TestReadUnreachableWhenTheBranchThatCarriedThemIsDeleted(t *testing.T) {
	r := gitrepo.New(t)
	rawGit(t, r, "switch", "-q", "-c", "work")
	r.CommitFile("w.txt", "w\n", "on work")
	tip := r.CommitFile("w.txt", "ww\n", "on work again")
	rawGit(t, r, "checkout", "-q", "--detach", "HEAD")
	if u := unreachable(t, r, tip); u.Count != 0 {
		t.Fatalf("carried by work: %+v", u)
	}
	rawGit(t, r, "branch", "-D", "work")
	if u := unreachable(t, r, tip); u.Count != 2 || u.Subject != "on work again" {
		t.Errorf("once work is deleted: %+v", u)
	}
}

// The cap stops the count: the read asks git for one more than the cap, says Capped and reports the cap.
func TestReadUnreachableStopsAtTheCap(t *testing.T) {
	old := unreachableCap
	unreachableCap = 3
	t.Cleanup(func() { unreachableCap = old })
	if MaxUnreachable != 1000 {
		t.Errorf("MaxUnreachable = %d: the sentence of the question says `More than 1000 commits`", MaxUnreachable)
	}
	for n, want := range map[int]Unreachable{
		2: {Count: 2, Subject: "orphan 2"},
		3: {Count: 3, Subject: "orphan 3"},
		4: {Count: 3, Capped: true, Subject: "orphan 4"},
		6: {Count: 3, Capped: true, Subject: "orphan 6"},
	} {
		t.Run(strconv.Itoa(n)+" commits", func(t *testing.T) {
			r := gitrepo.New(t)
			orphans := detachedWith(t, r, n)
			rec := recordSpecs(t)
			if got := unreachable(t, r, orphans[n-1]); got != want {
				t.Errorf("got %+v, want %+v", got, want)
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

// What is asked of git, by structure: the Read profile, the toggles around the three namespaces, the
// stash commits as negated revisions after the commit, `--count` and a cap, never `--all`, never a
// reference name that could be an option.
func TestReadUnreachableAsksGitTheRightQuestionAndNeverForAll(t *testing.T) {
	r := gitrepo.New(t)
	orphans := detachedWith(t, r, 2)
	r.WriteFile("README.md", "stashed\n")
	rawGit(t, r, "stash", "push")
	stashed := rawGit(t, r, "rev-parse", "refs/stash")
	rec := recordSpecs(t)
	unreachable(t, r, orphans[1])

	var countSpec *gitexec.Spec
	for _, s := range rec.all() {
		s := s
		if s.Profile != gitexec.Read {
			t.Errorf("%s runs under %v", s.Sub, s.Profile)
		}
		for _, o := range s.Opts {
			if o == "--all" || strings.HasPrefix(o, "--glob") || o == "--reflog" || o == "--exclude" {
				t.Errorf("%s was given %q: it names HEAD or the work trees' HEADs, and nothing would be left behind", s.Sub, o)
			}
		}
		if s.Sub == "rev-list" {
			countSpec = &s
		}
	}
	if countSpec == nil {
		t.Fatalf("no rev-list was run: %+v", rec.all())
	}
	opts := countSpec.Opts
	first, last := slices.Index(opts, "--not"), slices.Index(opts[slices.Index(opts, "--not")+1:], "--not")+slices.Index(opts, "--not")+1
	if first < 0 || last <= first {
		t.Fatalf("the toggles are not both there around the namespaces: %q", opts)
	}
	for _, ns := range []string{"--branches", "--tags", "--remotes"} {
		if i := slices.Index(opts, ns); i <= first || i >= last {
			t.Errorf("%s is not between the two --not: %q", ns, opts)
		}
	}
	if !slices.Contains(opts, "--count") {
		t.Errorf("no --count: %q", opts)
	}
	if want := []string{orphans[1], "^" + stashed}; !slices.Equal(countSpec.Revs, want) {
		t.Errorf("Revs = %q, want %q", countSpec.Revs, want)
	}
}

// What git printed is kept as git printed it, the view makes it drawable.
func TestReadUnreachableKeepsAHostileSubjectRaw(t *testing.T) {
	r := gitrepo.New(t)
	rawGit(t, r, "checkout", "-q", "--detach", "HEAD")
	subject := "evil \x1b[31mred\x1b[0m \u202e https://user:hunter2@example.com/x \u200b end"
	tip := commitOnTree(t, r, subject, r.Head())
	setRef(t, r, "HEAD", tip)
	u := unreachable(t, r, tip)
	if u.Count != 1 || u.Subject != subject {
		t.Errorf("Count = %d, Subject = %q, want the raw %q", u.Count, u.Subject, subject)
	}
}

// A subject is its first line: a message of several lines gives the subject git calls so.
func TestReadUnreachableSubjectIsTheSubjectLineOnly(t *testing.T) {
	r := gitrepo.New(t)
	rawGit(t, r, "checkout", "-q", "--detach", "HEAD")
	tip := commitOnTree(t, r, "the subject\n\nthe body\nand more\n", r.Head())
	setRef(t, r, "HEAD", tip)
	if u := unreachable(t, r, tip); u.Subject != "the subject" {
		t.Errorf("Subject = %q", u.Subject)
	}
}

// Fail closed: a request no read can answer starts nothing, and an answer git could not give is an
// error with no number at all, never a zero that would pass for "nothing is left behind".
func TestReadUnreachableFailsClosed(t *testing.T) {
	r := gitrepo.New(t)
	orphans := detachedWith(t, r, 2)
	t.Run("a commit that is not a full hash starts nothing", func(t *testing.T) {
		rec := recordSpecs(t)
		for _, bad := range []string{"", "HEAD", "abc1234", "--output=x", strings.ToUpper(orphans[1]), orphans[1] + "\n", "^" + orphans[1], "main"} {
			u, err := ReadUnreachable(t.Context(), r.Root, bad)
			if !errors.Is(err, ErrInvalidRequest) || u != (Unreachable{}) {
				t.Errorf("%q: %+v, %v", bad, u, err)
			}
		}
		if n := len(rec.all()); n != 0 {
			t.Errorf("%d commands were started for requests that are refused", n)
		}
	})
	t.Run("a commit git does not have", func(t *testing.T) {
		u, err := ReadUnreachable(t.Context(), r.Root, strings.Repeat("a", 40))
		var re *ReadError
		if !errors.As(err, &re) || re.Op != "unreachable" || !errors.Is(err, ErrUnreadableRepository) || u != (Unreachable{}) {
			t.Errorf("%+v, %v", u, err)
		}
		if strings.Contains(err.Error(), strings.Repeat("a", 40)) {
			t.Errorf("the text of the error holds a word of git's: %q", err)
		}
	})
	t.Run("a context that is over", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		u, err := ReadUnreachable(ctx, r.Root, orphans[1])
		if !errors.Is(err, context.Canceled) || u != (Unreachable{}) {
			t.Errorf("%+v, %v", u, err)
		}
	})
	t.Run("a list of stashes that was cut is no answer", func(t *testing.T) {
		// a stash that was left out could be what carries the commits: counting without it would overstate
		// in the safe direction, but a cut list proves nothing either way
		r := gitrepo.New(t)
		o := detachedWith(t, r, 1)
		r.WriteFile("README.md", "stashed\n")
		rawGit(t, r, "stash", "push")
		old := maxStashOutput
		maxStashOutput = 8
		t.Cleanup(func() { maxStashOutput = old })
		u, err := ReadUnreachable(t.Context(), r.Root, o[0])
		if err == nil || u != (Unreachable{}) {
			t.Errorf("%+v, %v", u, err)
		}
	})
	t.Run("not a repository", func(t *testing.T) {
		u, err := ReadUnreachable(t.Context(), gitrepo.NotARepository(t), orphans[1])
		if err == nil || u != (Unreachable{}) {
			t.Errorf("%+v, %v", u, err)
		}
	})
}

// Work trees share the branches, the tags and the remote branches and have a HEAD each: another work
// tree's detached HEAD carries nothing, since it is not a branch (it is what `--all` would have counted).
func TestReadUnreachableInALinkedWorkTree(t *testing.T) {
	w := gitrepo.Worktree(t)
	rawGit(t, w, "checkout", "-q", "--detach", "HEAD")
	tip := w.CommitFile("linked.txt", "x\n", "only in the linked tree")
	if u := unreachable(t, w, tip); u.Count != 1 || u.Subject != "only in the linked tree" {
		t.Errorf("in the linked tree: %+v", u)
	}
	// the main work tree detached at the same commit does not carry it either
	rawGit(t, w.Main, "checkout", "-q", "--detach", tip)
	if u := unreachable(t, w, tip); u.Count != 1 {
		t.Errorf("another work tree's detached HEAD carried the commit: %+v", u)
	}
	// a branch of the shared namespace does, whichever tree it is made from
	rawGit(t, w.Main, "branch", "keep", tip)
	if u := unreachable(t, w, tip); u.Count != 0 {
		t.Errorf("a branch made from the other tree did not carry it: %+v", u)
	}
	// and the read from the main tree sees the same references
	if u := unreachable(t, w.Main, tip); u.Count != 0 {
		t.Errorf("from the main tree: %+v", u)
	}
}

// The cost, from what the commands report: stash list, the symbolic references, rev-list, and a log only
// when something is left behind. Every one is a form that reads no listing of the configuration
// (noFilterForms).
func TestReadUnreachableCostsFourCommandsAndEightProcessesAtMost(t *testing.T) {
	run := func(t *testing.T, r *gitrepo.Repo, commit string) (subs []string, processes int) {
		t.Helper()
		var events []Event
		stop := Observe(func(e Event) { events = append(events, e) })
		defer stop()
		unreachable(t, r, commit)
		stop()
		for _, e := range events {
			if e.Done {
				subs = append(subs, e.Sub)
			}
		}
		slices.Sort(subs)
		return subs, ProcessCount(events)
	}
	t.Run("something is left behind", func(t *testing.T) {
		r := gitrepo.New(t)
		o := detachedWith(t, r, 2)
		subs, n := run(t, r, o[1])
		if want := []string{"for-each-ref", "log", "rev-list", "stash list"}; !slices.Equal(subs, want) || n != 8 {
			t.Errorf("commands %q, %d processes, want %q and 8", subs, n, want)
		}
	})
	t.Run("nothing is left behind", func(t *testing.T) {
		r := gitrepo.New(t)
		subs, n := run(t, r, r.Head())
		if want := []string{"for-each-ref", "rev-list", "stash list"}; !slices.Equal(subs, want) || n != 6 {
			t.Errorf("commands %q, %d processes, want %q and 6", subs, n, want)
		}
	})
}

func TestParseCount(t *testing.T) {
	for name, tc := range map[string]struct {
		out        string
		limit      int
		count      int
		capped, ok bool
	}{
		"zero":                {"0\n", 1000, 0, false, true},
		"some":                {"42\n", 1000, 42, false, true},
		"exactly the cap":     {"1000\n", 1000, 1000, false, true},
		"one past the cap":    {"1001\n", 1000, 1000, true, true},
		"a small cap":         {"4\n", 3, 3, true, true},
		"git never prints it": {"1002\n", 1000, 0, false, false},
		"empty":               {"", 1000, 0, false, false},
		"no line feed":        {"5", 1000, 0, false, false},
		"two lines":           {"5\n6\n", 1000, 0, false, false},
		"a sign":              {"+5\n", 1000, 0, false, false},
		"negative":            {"-1\n", 1000, 0, false, false},
		"a leading zero":      {"05\n", 1000, 0, false, false},
		"a space":             {" 5\n", 1000, 0, false, false},
		"words":               {"five\n", 1000, 0, false, false},
		"a carriage return":   {"5\r\n", 1000, 0, false, false},
		"does not fit an int": {"99999999999999999999999\n", 1000, 0, false, false},
		"a NUL":               {"5\x00\n", 1000, 0, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			count, capped, err := parseCount(tc.out, tc.limit)
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v", err)
			}
			if !tc.ok {
				if !errors.Is(err, ErrUnexpectedOutput) || count != 0 || capped {
					t.Errorf("an error returns nothing: %d %v %v", count, capped, err)
				}
				return
			}
			if count != tc.count || capped != tc.capped {
				t.Errorf("got %d, %v want %d, %v", count, capped, tc.count, tc.capped)
			}
		})
	}
}

func FuzzParseCount(f *testing.F) {
	for _, s := range []string{"0\n", "1000\n", "1001\n", "", "5", "-1\n", "05\n", "1e3\n", "9223372036854775808\n", "5\n5\n"} {
		f.Add(s, 1000)
	}
	f.Fuzz(func(t *testing.T, out string, limit int) {
		if limit < 1 || limit > 1<<20 {
			limit = 1000
		}
		count, capped, err := parseCount(out, limit)
		if err != nil {
			if !errors.Is(err, ErrUnexpectedOutput) || count != 0 || capped {
				t.Fatalf("an error with a number: %d %v %v", count, capped, err)
			}
			return
		}
		if count < 0 || count > limit || (capped && count != limit) {
			t.Fatalf("count %d capped %v for a limit of %d", count, capped, limit)
		}
		if !strings.HasSuffix(out, "\n") || strings.Count(out, "\n") != 1 {
			t.Fatalf("accepted %q", out)
		}
	})
}

// writeGitFile writes a file under the git directory, the way a repository that was handed over, or a
// tool of the machine, can leave a reference (a loose symbolic one is a one-line file).
func writeGitFile(t *testing.T, r *gitrepo.Repo, rel, content string) {
	t.Helper()
	path := filepath.Join(r.Root, ".git", filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// controlCount is what a plain `rev-list --count` of the same namespaces answers, the control of the tests of
// the symbolic references: git follows the link, and the commits the detached HEAD makes later are "carried".
func controlCount(t *testing.T, r *gitrepo.Repo, commit string) string {
	t.Helper()
	return rawGit(t, r, "rev-list", "--count", commit, "--not", "--branches", "--tags", "--remotes")
}

// A symbolic reference under refs/heads, refs/tags or refs/remotes that names something other than a
// reference of those namespaces (HEAD, the HEAD of a work tree, ORIG_HEAD, refs/worktree/...) is followed by
// git, so the commits made on a detached HEAD are "carried" by it and nothing is said to be left behind
// while only the reflog holds them. ReadUnreachable never answers for such a repository: it is an error,
// and the view asks the generic question.
func TestReadUnreachableNeverAnswersZeroWhenASymbolicReferenceLeadsOutOfTheNamespaces(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(t *testing.T, r *gitrepo.Repo, tip string)
		// control: a plain rev-list is fooled (answers 0), which is what the case proves
		control bool
	}{
		"HEAD under refs/heads": {control: true, setup: func(t *testing.T, r *gitrepo.Repo, _ string) {
			writeGitFile(t, r, "refs/heads/y", "ref: HEAD\n")
		}},
		"HEAD under refs/remotes": {control: true, setup: func(t *testing.T, r *gitrepo.Repo, _ string) {
			writeGitFile(t, r, "refs/remotes/o/x", "ref: HEAD\n")
		}},
		"HEAD under refs/tags": {control: true, setup: func(t *testing.T, r *gitrepo.Repo, _ string) {
			writeGitFile(t, r, "refs/tags/t", "ref: HEAD\n")
		}},
		"a chain that ends at HEAD": {control: true, setup: func(t *testing.T, r *gitrepo.Repo, _ string) {
			writeGitFile(t, r, "refs/remotes/o/x", "ref: HEAD\n")
			writeGitFile(t, r, "refs/heads/y", "ref: refs/remotes/o/x\n")
		}},
		"ORIG_HEAD": {control: true, setup: func(t *testing.T, r *gitrepo.Repo, tip string) {
			setRef(t, r, "ORIG_HEAD", tip)
			writeGitFile(t, r, "refs/heads/y", "ref: ORIG_HEAD\n")
		}},
		"a reference of refs/worktree": {control: true, setup: func(t *testing.T, r *gitrepo.Repo, tip string) {
			setRef(t, r, "refs/worktree/w", tip)
			writeGitFile(t, r, "refs/heads/y", "ref: refs/worktree/w\n")
		}},
		"refs/stash": {setup: func(t *testing.T, r *gitrepo.Repo, _ string) {
			r.WriteFile("README.md", "stashed\n")
			rawGit(t, r, "stash", "push")
			writeGitFile(t, r, "refs/tags/s", "ref: refs/stash\n")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			orphans := detachedWith(t, r, 2)
			tip := orphans[1]
			tc.setup(t, r, tip)
			if tc.control {
				if got := controlCount(t, r, tip); got != "0" {
					t.Fatalf("the control is not fooled: git counts %s commits on no reference", got)
				}
			}
			u, err := ReadUnreachable(t.Context(), r.Root, tip)
			if err == nil || u != (Unreachable{}) {
				t.Fatalf("answered %+v with no error: a count that git computed through a link out of the namespaces is not an answer", u)
			}
			if !errors.Is(err, ErrUnexpectedOutput) {
				t.Errorf("the error is %v, want ErrUnexpectedOutput", err)
			}
		})
	}
}

// The same in a linked work tree: the HEAD of another work tree is a reference git can be made to follow.
func TestReadUnreachableRefusesASymbolicReferenceToTheHeadOfAWorkTree(t *testing.T) {
	for _, target := range []string{"main-worktree/HEAD", "worktrees/linked/HEAD"} {
		t.Run(target, func(t *testing.T) {
			w := gitrepo.Worktree(t)
			rawGit(t, w, "checkout", "-q", "--detach", "HEAD")
			tip := w.CommitFile("linked.txt", "x\n", "only in the linked tree")
			writeGitFile(t, w.Main, "refs/heads/y", "ref: "+target+"\n")
			u, err := ReadUnreachable(t.Context(), w.Root, tip)
			if controlCount(t, w, tip) == "0" {
				// git follows the link: the answer must not be a number
				if err == nil || u != (Unreachable{}) {
					t.Errorf("git follows the link, yet answered %+v, %v", u, err)
				}
				return
			}
			// git does not follow it (a name it cannot resolve from a reference), so nothing is carried and the
			// commit is counted as the control counts it
			if err != nil || u.Count != 1 {
				t.Errorf("git does not follow the link, yet answered %+v, %v", u, err)
			}
		})
	}
}

// `origin/HEAD -> origin/main` is what a clone makes: normal, and it must not turn the question into the
// generic one. A link to another branch, a tag or a remote branch of the namespaces is accepted whatever the
// namespace it sits in.
func TestReadUnreachableAcceptsASymbolicReferenceToAnotherReference(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, r *gitrepo.Repo){
		"origin/HEAD to origin/main": func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
		},
		"a local branch to a tag": func(t *testing.T, r *gitrepo.Repo) {
			writeGitFile(t, r, "refs/heads/alias", "ref: refs/tags/v1\n")
		},
		"a tag to a local branch": func(t *testing.T, r *gitrepo.Repo) {
			writeGitFile(t, r, "refs/tags/alias", "ref: refs/heads/main\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.WithRemotes(t)
			rawGit(t, r, "tag", "v1")
			orphans := detachedWith(t, r, 2)
			setup(t, r)
			u := unreachable(t, r, orphans[1])
			if u.Count != 2 || u.Subject != "orphan 2" {
				t.Errorf("%+v", u)
			}
		})
	}
}

// The symbolic references are asked for by structure: a for-each-ref of the three namespaces, one format
// that prints the name and the target of a symbolic reference only, never HEAD or --all.
func TestReadUnreachableReadsTheSymbolicReferencesOfTheThreeNamespaces(t *testing.T) {
	r := gitrepo.New(t)
	orphans := detachedWith(t, r, 1)
	rec := recordSpecs(t)
	unreachable(t, r, orphans[0])
	var found *gitexec.Spec
	for _, s := range rec.all() {
		if s.Sub == "for-each-ref" {
			s := s
			found = &s
		}
	}
	if found == nil {
		t.Fatalf("no for-each-ref: %+v", rec.all())
	}
	if want := []string{"refs/heads/", "refs/tags/", "refs/remotes/"}; !slices.Equal(found.Revs, want) {
		t.Errorf("Revs = %q, want %q", found.Revs, want)
	}
	if !slices.ContainsFunc(found.Opts, func(o string) bool { return strings.HasPrefix(o, "--format=") && strings.Contains(o, "%(symref)") }) {
		t.Errorf("the format does not read %%(symref): %q", found.Opts)
	}
}

func TestParseSymrefs(t *testing.T) {
	for name, tc := range map[string]struct {
		out  string
		want []symref
		ok   bool
	}{
		"nothing":       {"", nil, true},
		"only newlines": {"\n\n\n", nil, true},
		"one":           {"refs/remotes/origin/HEAD refs/remotes/origin/main\n", []symref{{"refs/remotes/origin/HEAD", "refs/remotes/origin/main"}}, true},
		"between plain refs": {"\n\nrefs/heads/y HEAD\n\nrefs/tags/s refs/heads/x\n\n",
			[]symref{{"refs/heads/y", "HEAD"}, {"refs/tags/s", "refs/heads/x"}}, true},
		// a record has exactly one space: a target that holds one is no reference name
		"a space in the target": {"refs/heads/y refs/heads/a b\n", nil, false},
		"two spaces":            {"refs/heads/y  HEAD\n", nil, false},
		// what git 2.32.7 printed for the NUL format: a name and no target
		"a name only":     {"refs/heads/y\n", nil, false},
		"an empty target": {"refs/heads/y \n", nil, false},
		"an empty name":   {" HEAD\n", nil, false},
		"a NUL":           {"refs/heads/y\x00HEAD\x00\n", nil, false},
		"text at the end": {"refs/heads/y HEAD\nrest", nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseSymrefs(tc.out)
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v", err)
			}
			if !tc.ok {
				if !errors.Is(err, ErrUnexpectedOutput) || got != nil {
					t.Errorf("an error returns nothing: %v %v", got, err)
				}
				return
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %v want %v", got, tc.want)
			}
		})
	}
}

func TestSymrefTargetIsOnlyAReferenceOfTheThreeNamespaces(t *testing.T) {
	for target, want := range map[string]bool{
		"refs/heads/main":           true,
		"refs/tags/v1":              true,
		"refs/remotes/origin/main":  true,
		"HEAD":                      false,
		"ORIG_HEAD":                 false,
		"FETCH_HEAD":                false,
		"refs/stash":                false,
		"refs/worktree/x":           false,
		"main-worktree/HEAD":        false,
		"worktrees/w/HEAD":          false,
		"refs/heads":                false,
		"refs/heads/":               false,
		"refs/heads/../HEAD":        false,
		"refs/heads/./main":         false,
		"refs/heads//main":          false,
		"refs/headsx/main":          false,
		"refs/remotes/o/../../HEAD": false,
		"":                          false,
		"refs/heads/a\x00b":         false,
	} {
		if got := symrefTargetIsAllowed(target); got != want {
			t.Errorf("%q: %v, want %v", target, got, want)
		}
	}
}
