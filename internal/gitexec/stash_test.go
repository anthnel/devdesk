package gitexec

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-35 (DEVDESK-924, D246): `git stash push --include-untracked --message=...` through the WriteLocal profile, and
// `git reflog` of the Read profile, which reads back the SHA and the subject of the entry the push made. The two
// forms are the whole of what the story asks of the executor: every other form of `stash` (pop, apply, drop, clear,
// create, store, branch) is the business of GG-36a and GG-36b and is refused until their stories.

const stashMessage = "devdesk 2026-12-20 10:30 main"

// dirtyForStash leaves the three kinds of change a stash push of the view meets: a tracked file edited and not staged,
// a file staged, and a file git does not know. It returns the path of the untracked one.
func dirtyForStash(r *gitrepo.Repo) string {
	r.WriteFile("README.md", "edited\n")
	r.WriteFile("staged.txt", "staged\n")
	r.Git("add", "--", "staged.txt")
	r.WriteFile("untracked.txt", "untracked\n")
	return r.Path("untracked.txt")
}

// stashPushSpec is the one shape of a stash of the view: untracked files included, the message ours, nothing else.
func stashPushSpec(r *gitrepo.Repo) Spec {
	return Spec{Repo: r.Root, Profile: WriteLocal, Sub: "stash push",
		Opts: []string{"--include-untracked", "--message=" + stashMessage}}
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// A stash push is accepted by the closed list of WriteLocal and by that profile alone; the executor builds the argv
// from the Spec's own parts.
func TestStashPushIsAWriteLocalFormAndNothingElse(t *testing.T) {
	if !Allows(WriteLocal, "stash push") {
		t.Error("WriteLocal does not list `stash push`")
	}
	for _, p := range []Profile{Read, Network, Commit} {
		if Allows(p, "stash push") {
			t.Errorf("%s lists `stash push`: a stash writes the work tree and the index, it is a WriteLocal form", p)
		}
	}
	r := newRepo(t)
	argv := buildArgv(stashPushSpec(r))
	if !slices.Contains(argv, "stash") || !slices.Contains(argv, "push") || !slices.Contains(argv, "--include-untracked") {
		t.Errorf("argv = %q", argv)
	}
}

// The forms of `stash` that no story gives a rule stay out of the executor: no profile lists them, and Run refuses them
// before it starts anything, so a stash entry survives the attempt. `pop`, `apply` and `drop` are listed by WriteLocal
// for GG-36a and GG-36b, which own their rules and their tests.
func TestStashFormsNoStoryOwnsAreRefused(t *testing.T) {
	useGlobalConfig(t, committer)
	for _, sub := range []string{"stash clear", "stash create", "stash store", "stash branch", "stash show"} {
		t.Run(sub, func(t *testing.T) {
			for _, p := range []Profile{WriteLocal, Network, Commit} {
				if Allows(p, sub) {
					t.Errorf("%s lists `%s`", p, sub)
				}
			}
			r := newRepo(t)
			dirtyForStash(r)
			mustRun(t, stashPushSpec(r))
			before := r.Git("rev-parse", "refs/stash")

			res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: WriteLocal, Sub: sub})
			if !errors.Is(err, ErrInvalidSpec) {
				t.Fatalf("Run(%s) err = %v, want ErrInvalidSpec\n%s", sub, err, res.Stderr)
			}
			if after := r.Git("rev-parse", "--verify", "-q", "refs/stash"); after != before {
				t.Errorf("the refusal of `%s` left the stack changed: %q, was %q", sub, after, before)
			}
		})
	}
}

// A stash of the view takes the untracked files and never the ignored ones, and nothing forces anything: `--all`,
// `-a`, `--force` and `-f` are no option of the form, so neither the caller nor an abbreviation reaches git with them.
func TestStashPushNeverForcesNorTakesTheIgnoredFiles(t *testing.T) {
	for _, opt := range []string{"--all", "-a", "--force", "-f", "--forc", "--al", "-A", "--patch", "-p", "--staged", "-S", "--pathspec-from-file=x"} {
		t.Run(opt, func(t *testing.T) {
			s := Spec{Repo: "/x", Profile: WriteLocal, Sub: "stash push", Opts: []string{"--include-untracked", opt}}
			if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("`stash push %s` was accepted: %v", opt, err)
			}
		})
	}

	useGlobalConfig(t, committer)
	r := newRepo(t)
	r.CommitFile(".gitignore", "ignored.log\n", "ignore the logs")
	untracked := dirtyForStash(r)
	r.WriteFile("ignored.log", "an ignored file\n")
	mustRun(t, stashPushSpec(r))
	if exists(t, untracked) {
		t.Error("the untracked file was left in the work tree")
	}
	if !exists(t, r.Path("ignored.log")) {
		t.Error("the ignored file was taken by the stash")
	}
	if got := r.Git("ls-tree", "-r", "--name-only", "refs/stash^3"); strings.Contains(got, "ignored.log") || !strings.Contains(got, "untracked.txt") {
		t.Errorf("the untracked part of the entry holds %q", got)
	}
}

// `--include-untracked` is the point of the story: the entry the executor makes holds the untracked file and clears it
// from the work tree, exactly as the raw command on an identical repository does; without the option the file stays
// and the entry has no untracked part (the control that the option is what changes it).
func TestStashPushWithUntrackedIncludesThem(t *testing.T) {
	useGlobalConfig(t, committer)

	control := newRepo(t)
	dirtyForStash(control)
	control.Git("stash", "push", "--include-untracked", "--message="+stashMessage)

	r := newRepo(t)
	untracked := dirtyForStash(r)
	res := mustRun(t, stashPushSpec(r))

	if exists(t, untracked) {
		t.Errorf("the untracked file is still in the work tree\n%s", res.Stderr)
	}
	if got := r.Git("status", "--porcelain"); got != "" {
		t.Errorf("the work tree is not clean after the stash: %q", got)
	}
	want := control.Git("ls-tree", "-r", "--name-only", "refs/stash^3")
	if got := r.Git("ls-tree", "-r", "--name-only", "refs/stash^3"); got != want || got != "untracked.txt" {
		t.Errorf("untracked part of the entry = %q, raw command = %q", got, want)
	}
	if got, want := r.Git("reflog", "-1", "--format=%gs", "refs/stash"), "On main: "+stashMessage; got != want {
		t.Errorf("subject of the entry = %q, want %q", got, want)
	}
	if got := r.Git("stash", "list", "--format=%H"); got != r.Git("rev-parse", "refs/stash") {
		t.Errorf("one entry expected, the list is %q", got)
	}

	t.Run("without the option the file stays", func(t *testing.T) {
		r := newRepo(t)
		untracked := dirtyForStash(r)
		s := stashPushSpec(r)
		s.Opts = []string{"--message=" + stashMessage}
		mustRun(t, s)
		if !exists(t, untracked) {
			t.Error("a stash without --include-untracked took the untracked file")
		}
		if out := r.Try("rev-parse", "--verify", "-q", "refs/stash^3"); out.Err == nil {
			t.Error("the entry has an untracked part")
		}
	})

	t.Run("an untracked file alone is enough to make an entry", func(t *testing.T) {
		r := newRepo(t)
		r.WriteFile("only.txt", "only\n")
		mustRun(t, stashPushSpec(r))
		if exists(t, r.Path("only.txt")) {
			t.Error("the file was not stashed")
		}
		if got := r.Git("rev-parse", "--verify", "-q", "refs/stash"); got == "" {
			t.Error("no entry")
		}
	})
}

// A clean tree makes no entry and says so: the view reads the answer to tell "nothing to stash" from a stash, and the
// stack head it read before the push still names the same entry.
func TestStashPushOfACleanTreeMakesNoEntry(t *testing.T) {
	useGlobalConfig(t, committer)
	r := newRepo(t)
	res, err := Run(t.Context(), stashPushSpec(r))
	if err != nil {
		t.Fatalf("a clean tree is not a failure: %v\n%s", err, res.Stderr)
	}
	if !strings.Contains(res.Stdout+res.Stderr, "No local changes to save") {
		t.Errorf("nothing says that nothing was stashed: stdout %q, stderr %q", res.Stdout, res.Stderr)
	}
	if out := r.Try("rev-parse", "--verify", "-q", "refs/stash"); out.Err == nil {
		t.Error("a stash entry exists")
	}
}

// A stash push runs none of the hooks of the repository, wherever they are armed, as the other WriteLocal forms. The
// raw command is the control for the two events a stash does cause (the reference it writes, the index it rewrites):
// they fire from git and stay silent from Run. The hooks of a commit are not events of a stash, so no control exists
// for them and the executor is shown to start none either.
func TestStashPushRunsNoHookOfTheRepository(t *testing.T) {
	useGlobalConfig(t, committer)
	hooks := []string{"pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "pre-push", "post-checkout",
		"post-merge", "reference-transaction", "post-index-change", "pre-auto-gc"}
	build := func(t *testing.T, name string) (*gitrepo.Repo, *gitrepo.Sentinel) {
		t.Helper()
		r := newRepo(t)
		s := gitrepo.NewSentinel(t)
		r.WriteHook(name, s.ScriptText())
		dirtyForStash(r)
		s.Reset()
		return r, s
	}
	controlFired := false
	for _, name := range hooks {
		t.Run(name, func(t *testing.T) {
			cr, cs := build(t, name)
			cr.Try("stash", "push", "--include-untracked", "--message="+stashMessage)
			fired := len(cs.Calls()) > 0
			controlFired = controlFired || fired

			r, s := build(t, name)
			mustRun(t, stashPushSpec(r))
			s.NoSentinel(t)
			if !fired {
				t.Logf("git itself does not start %s for a stash push: the silence is its own", name)
			}
		})
	}
	if !controlFired {
		t.Fatal("no hook fired on the raw command: the traps are dead, the silence above proves nothing")
	}
}

// Every execution vector the harness can arm stays silent through a stash push, but the filter drivers: WriteLocal
// keeps them on purpose, a stash converts the files it takes (the gate on LFS and the notice of the view are built on
// that), which TestReadSkipsTheUsersFilterDriversAndWriteLocalKeepsThem shows for `add`.
func TestNoVectorRunsDuringAStash(t *testing.T) {
	useGlobalConfig(t, committer)
	keeps := map[gitrepo.Vector]bool{gitrepo.FilterClean: true, gitrepo.FilterSmudge: true, gitrepo.FilterProcess: true}
	for _, v := range gitrepo.Vectors() {
		if keeps[v] {
			continue
		}
		t.Run(string(v), func(t *testing.T) {
			r := newRepo(t)
			tr := r.Arm(v)
			dirtyForStash(r)
			tr.Reset()
			mustRun(t, stashPushSpec(r))
			tr.NoSentinel(t)
		})
	}
}

// ---- reflog: the read that gives the SHA and the subject of the entry a push made ----

// reflogSpec is the one read of the view: the newest entry of the stash reference, its object and its subject.
func reflogSpec(r *gitrepo.Repo) Spec {
	return Spec{Repo: r.Root, Profile: Read, Sub: "reflog", Opts: []string{"--format=%H %gs", "-1"}, Revs: []string{"refs/stash"}}
}

// The display of a reflog is a Read form, and no other profile has it: a reflog is a read, and its other verbs write.
func TestReflogIsAReadFormOfTheReadProfileOnly(t *testing.T) {
	if !Allows(Read, "reflog") {
		t.Error("the Read profile does not list `reflog`")
	}
	for _, p := range []Profile{WriteLocal, Network, Commit} {
		if Allows(p, "reflog") {
			t.Errorf("%s lists `reflog`", p)
		}
	}
}

// The newest entry of the stash reference, read through the executor, is the SHA `refs/stash` names and the subject
// git wrote (`On <branch>: <message>`): what the view compares with the message it sent and records as its own.
func TestReflogReadsTheNewestStashEntry(t *testing.T) {
	useGlobalConfig(t, committer)
	r := newRepo(t)
	dirtyForStash(r)
	mustRun(t, stashPushSpec(r))
	first := r.Git("rev-parse", "refs/stash")
	r.WriteFile("README.md", "edited again\n")
	second := Spec{Repo: r.Root, Profile: WriteLocal, Sub: "stash push", Opts: []string{"--message=another"}}
	mustRun(t, second)
	newest := r.Git("rev-parse", "refs/stash")
	if newest == first {
		t.Fatal("the second push made no entry")
	}

	res := mustRun(t, reflogSpec(r))
	if got, want := strings.TrimSpace(res.Stdout), newest+" On main: another"; got != want {
		t.Errorf("reflog = %q, want %q", got, want)
	}
}

// The reflog of a stack that was never made is an error git says, never an empty success: the view reads it as "the
// stack is empty" through the failure of `rev-parse`, so a read that quietly succeeded would hide the difference.
func TestReflogOfAnAbsentStashIsAFailure(t *testing.T) {
	r := newRepo(t)
	res, err := Run(t.Context(), reflogSpec(r))
	if errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("the form is refused instead of run: %v", err)
	}
	var exit *ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("err = %v, stdout %q, want the exit of git", err, res.Stdout)
	}
}

// Only the display is allowed. The verbs that write (expire, delete) and the check of existence are no Sub of any
// profile, and none of the options that rewrite a reflog is an option of the display, whatever their spelling.
func TestReflogAllowsTheDisplayAndNothingThatWrites(t *testing.T) {
	r := newRepo(t)
	// the form the story reads must be accepted first, or every refusal below would hold for the wrong reason
	if err := reflogSpec(r).validate(); err != nil {
		t.Fatalf("the display form is refused: %v", err)
	}

	for _, sub := range []string{"reflog expire", "reflog delete", "reflog exists", "reflog show", "reflog drop"} {
		for _, p := range []Profile{Read, WriteLocal, Network, Commit} {
			if Allows(p, sub) {
				t.Errorf("%s lists `%s`", p, sub)
			}
		}
	}
	for _, opt := range []string{"--expire", "--expire=now", "--expire-unreachable=now", "--expire-unre", "--rewrite", "--updateref",
		"--stale-fix", "--dry-run", "--all", "--single-worktree", "--verbose", "-p", "--patch", "--output=x", "--follow"} {
		s := reflogSpec(r)
		s.Opts = append(s.Opts, opt)
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("`reflog %s` was accepted: %v", opt, err)
		}
	}
	for _, sub := range []string{"reflog expire", "reflog delete"} {
		s := reflogSpec(r)
		s.Sub = sub
		if _, err := Run(t.Context(), s); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("Run(%s) err = %v, want ErrInvalidSpec", sub, err)
		}
	}
}

// The name of a verb given as a revision is a revision: the executor puts the revisions after `--end-of-options`, so
// `git reflog expire` is never what runs, and the reflogs it would have cut are all still there.
func TestAReflogRevisionNamedLikeAVerbExpiresNothing(t *testing.T) {
	useGlobalConfig(t, committer)
	r := newRepo(t)
	r.WriteFile("README.md", "edited\n")
	mustRun(t, stashPushSpec(r))
	before := r.Git("reflog", "show", "--format=%H", "refs/stash")
	headBefore := r.Git("reflog", "show", "--format=%H", "HEAD")

	for _, verb := range []string{"expire", "delete", "exists"} {
		s := reflogSpec(r)
		s.Opts = []string{"--format=%H"}
		s.Revs = []string{verb}
		_, err := Run(t.Context(), s)
		if errors.Is(err, ErrInvalidSpec) {
			t.Fatalf("a revision named %q is refused instead of read: %v", verb, err)
		}
		if err == nil {
			t.Errorf("a revision named %q resolved to something", verb)
		}
	}
	if got := r.Git("reflog", "show", "--format=%H", "refs/stash"); got != before || before == "" {
		t.Errorf("the reflog of the stash changed: %q, was %q", got, before)
	}
	if got := r.Git("reflog", "show", "--format=%H", "HEAD"); got != headBefore {
		t.Errorf("the reflog of HEAD changed: %q, was %q", got, headBefore)
	}
}

// ---- review round: the reflog revision is closed, the stash push checks and its environment, hostile messages ----

// git reads `refs/stash` as a revision AND as a path when the work tree holds a file of that name, and ends 128 on
// "ambiguous argument: both revision and filename" unless a `--` closes the revisions (measured, git 2.47.3). A work tree
// is the repository's, so a reflog that is not closed would fail for any repository that carries such a file, tracked or
// not. The reflog form closes its revisions like log, show and diff.
func TestReflogClosesItsRevisionsSoAFileNamedLikeTheReferenceIsNoPath(t *testing.T) {
	if !closesRevs["reflog"] {
		t.Error("reflog is not in closesRevs: a file named refs/stash makes git refuse the revision as ambiguous")
	}
	argv := buildArgv(reflogSpec(newRepo(t)))
	if n := len(argv); n < 2 || argv[n-1] != "--" || argv[n-2] != "refs/stash" {
		t.Errorf("argv = %q, want the revision then `--` last", argv)
	}

	useGlobalConfig(t, committer)
	for name, tracked := range map[string]bool{"a tracked file": true, "an untracked file": false} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			if tracked {
				r.CommitFile("refs/stash", "a file, not a reference\n", "a file named like the stash")
			}
			dirtyForStash(r)
			mustRun(t, stashPushSpec(r))
			want := r.Git("rev-parse", "--verify", "refs/stash")
			if !tracked {
				r.WriteFile("refs/stash", "a file, not a reference\n")
			}
			if !exists(t, r.Path("refs", "stash")) {
				t.Fatal("the file named refs/stash is not in the work tree: the case is not set up")
			}

			res, err := Run(t.Context(), reflogSpec(r))
			if err != nil {
				t.Fatalf("reflog of refs/stash next to a file of that name: %v\n%s", err, res.Stderr)
			}
			if got, want := strings.TrimSpace(res.Stdout), want+" On main: "+stashMessage; got != want {
				t.Errorf("reflog = %q, want %q", got, want)
			}
		})
	}
}

// The one shape of a stash push takes no revision, no path and no standard input: the executor refuses each, with its
// typed refusal and before anything runs, so the stack keeps its entry and the work tree keeps its changes.
func TestStashPushRefusesAnyRevAnyPathAndAnyStdin(t *testing.T) {
	useGlobalConfig(t, committer)
	cases := map[string]func(*Spec){
		"a revision":               func(s *Spec) { s.Revs = []string{"HEAD"} },
		"a revision like a path":   func(s *Spec) { s.Revs = []string{"README.md"} },
		"a path":                   func(s *Spec) { s.Paths = []string{"README.md"} },
		"a path with a glob":       func(s *Spec) { s.Paths = []string{"*"} },
		"a path with magic":        func(s *Spec) { s.Paths = []string{":(top)README.md"} },
		"a path that is an option": func(s *Spec) { s.Paths = []string{"--all"} },
		"standard input":           func(s *Spec) { s.Stdin = strings.NewReader("README.md\n") },
		"empty standard input":     func(s *Spec) { s.Stdin = strings.NewReader("") },
		"a revision and a path":    func(s *Spec) { s.Revs = []string{"HEAD"}; s.Paths = []string{"README.md"} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			dirtyForStash(r)
			mustRun(t, stashPushSpec(r)) // one entry exists: it must survive, and the next change must stay in the tree
			before := r.Git("rev-parse", "refs/stash")
			r.WriteFile("README.md", "edited again\n")
			calls := recordGit(t, nil)

			s := stashPushSpec(r)
			mutate(&s)
			if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("validate = %v, want ErrInvalidSpec", err)
			}
			res, err := Run(t.Context(), s)
			if !errors.Is(err, ErrInvalidSpec) {
				t.Fatalf("Run err = %v, want ErrInvalidSpec\n%s", err, res.Stderr)
			}
			for _, a := range calls.all() {
				if len(a) > 0 && a[0] == "stash" {
					t.Errorf("git was started with %q: the refusal came too late", a)
				}
			}
			if after := r.Git("rev-parse", "refs/stash"); after != before {
				t.Errorf("the stack changed: %q, was %q", after, before)
			}
			if got := r.Git("status", "--porcelain"); got == "" {
				t.Error("the work tree was stashed by a refused spec")
			}
		})
	}

	t.Run("the control: the same Spec with none of them runs", func(t *testing.T) {
		r := newRepo(t)
		dirtyForStash(r)
		s := stashPushSpec(r)
		s.Revs, s.Paths, s.Stdin = nil, nil, nil
		mustRun(t, s)
	})
}

// The executor drops GIT_LITERAL_PATHSPECS for the one form that takes no pathspec (git 2.47 leaves the untracked files
// behind with it). It drops it for that form ONLY: every other stash form, the read of the stack and any other write keep
// the variable, so a name of a repository is still a file name there. The child's environment is read on the command the
// executor built.
func TestOnlyStashPushRunsWithoutLiteralPathspecs(t *testing.T) {
	useGlobalConfig(t, committer)
	literal := func(cmd *exec.Cmd) (string, bool) { return envValue(cmd.Env, "GIT_LITERAL_PATHSPECS") }
	// the command Run started for a form: the first one that names it
	childOf := func(t *testing.T, calls *gitCalls, first string) *exec.Cmd {
		t.Helper()
		calls.mu.Lock()
		defer calls.mu.Unlock()
		for i, a := range calls.argv {
			if len(a) > 0 && a[0] == first && calls.cmds[i].Env != nil {
				return calls.cmds[i]
			}
		}
		t.Fatalf("no command %q was started: %q", first, calls.argv)
		return nil
	}
	withEntry := func(t *testing.T) *gitrepo.Repo {
		r := newRepo(t)
		dirtyForStash(r)
		mustRun(t, stashPushSpec(r))
		r.WriteFile("other.txt", "another change\n")
		return r
	}

	t.Run("stash push has none, the control that the check below can see its absence", func(t *testing.T) {
		r := newRepo(t)
		dirtyForStash(r)
		calls := recordGit(t, nil)
		mustRun(t, stashPushSpec(r))
		if v, ok := literal(childOf(t, calls, "stash")); ok {
			t.Errorf("the stash push has GIT_LITERAL_PATHSPECS=%q", v)
		}
	})

	forms := map[string]func(r *gitrepo.Repo) (Spec, string){
		"stash pop": func(r *gitrepo.Repo) (Spec, string) {
			return Spec{Repo: r.Root, Profile: WriteLocal, Sub: "stash pop"}, "stash"
		},
		"stash apply": func(r *gitrepo.Repo) (Spec, string) {
			return Spec{Repo: r.Root, Profile: WriteLocal, Sub: "stash apply"}, "stash"
		},
		"stash drop": func(r *gitrepo.Repo) (Spec, string) {
			// GG-36a: a drop names exactly one entry, refs/stash@{n} (stash_drop_test.go)
			return Spec{Repo: r.Root, Profile: WriteLocal, Sub: "stash drop", Revs: []string{"refs/stash@{0}"}}, "stash"
		},
		"stash list": func(r *gitrepo.Repo) (Spec, string) {
			return Spec{Repo: r.Root, Profile: Read, Sub: "stash list"}, "stash"
		},
		"a write-local form that is no stash": func(r *gitrepo.Repo) (Spec, string) {
			return Spec{Repo: r.Root, Profile: WriteLocal, Sub: "add", Paths: []string{"other.txt"}}, "add"
		},
		"reflog": func(r *gitrepo.Repo) (Spec, string) { return reflogSpec(r), "reflog" },
	}
	for name, build := range forms {
		t.Run(name, func(t *testing.T) {
			r := withEntry(t)
			spec, first := build(r)
			calls := recordGit(t, nil)
			mustRun(t, spec)
			if v, ok := literal(childOf(t, calls, first)); !ok || v != "1" {
				t.Errorf("GIT_LITERAL_PATHSPECS = %q (set %v), want 1: the removal for the stash push leaked", v, ok)
			}
		})
	}
}

// What the option list of a stash push refuses, by name, by abbreviation and bundled: nothing that keeps the index, takes
// the ignored files, asks questions, reads names from a file or forces. Each spelling is refused by the Spec before
// anything runs, and the control above (the one shape) is accepted, so the refusals do not hold for the wrong reason.
func TestStashPushOptionsTheViewNeverSends(t *testing.T) {
	ok := Spec{Repo: "/x", Profile: WriteLocal, Sub: "stash push", Opts: []string{"--include-untracked", "--message=" + stashMessage}}
	if err := ok.validate(); err != nil {
		t.Fatalf("the one shape is refused: %v", err)
	}
	refused := []string{
		"--keep-index", "-k", "--no-keep-index", "--keep-ind", "--keep", "--no-keep",
		"--all", "-a", "--al", "-A", "--patch", "-p", "--pat", "--staged", "-S", "--stage",
		"--pathspec-from-file=x", "--pathspec-from-file", "--pathspec-file-nul", "--pathspec-from", "--only-staged",
		"--force", "-f", "--forc", "--include-untr", "--include-untracke", "--includ", "--no-include-untracked",
		"--mess=x", "--messag=x", "-m", "-m=x", "-uq", "-qu", "-ua", "-uk", "-ukq", "-pu", "-Su",
		"--include-untracked=all", "--quiet=1", "--no-quiet", "--help", "-h", "--", "-", "",
	}
	for _, opt := range refused {
		t.Run(opt, func(t *testing.T) {
			s := ok
			s.Opts = append(slices.Clone(ok.Opts), opt)
			if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("`stash push %s` was accepted: %v", opt, err)
			}
			alone := ok
			alone.Opts = []string{opt}
			if err := alone.validate(); !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("`stash push %s` alone was accepted: %v", opt, err)
			}
		})
	}
}

// A message is a message: whatever it looks like, git is given it as the value of `--message=` and nothing else, so the
// entry's subject is `On <branch>: <message>`, the stash takes what a stash of the view takes (tracked changes and
// untracked files, never the ignored one) and no file is picked by a name that came out of the message. The raw command
// on an identical repository is the control for what git makes of a message with a newline.
func TestStashPushMessageIsAMessageWhateverItLooksLike(t *testing.T) {
	useGlobalConfig(t, committer)
	long := strings.TrimSpace(strings.Repeat("a long subject ", 600)) // about 9 KB, no trailing space (git trims it)
	messages := map[string]string{
		"an option name":         "--patch",
		"a short option":         "-a",
		"an option with a value": "--include-untracked=all",
		"a pathspec":             ":(glob)*",
		"a magic pathspec":       ":(top,glob)**/*.txt",
		"a glob":                 "*",
		"a file name":            "README.md",
		"a path":                 "../../etc/passwd",
		"a revision":             "HEAD~1",
		"a stash reference":      "stash@{0}",
		"a git config look":      "-c core.fsmonitor=x",
		"a shell look":           "$(touch pwned); `touch pwned`",
		"quotes":                 `"it's" 'a "message"'`,
		"a dash":                 "-",
		"a double dash":          "--",
		"a very long one":        long,
	}
	setup := func(t *testing.T) *gitrepo.Repo {
		r := newRepo(t)
		r.CommitFile(".gitignore", "ignored.log\n", "ignore the logs")
		r.CommitFile("keep.txt", "unchanged\n", "a file nobody edits")
		dirtyForStash(r)
		r.WriteFile("ignored.log", "an ignored file\n")
		return r
	}
	for name, msg := range messages {
		t.Run(name, func(t *testing.T) {
			r := setup(t)
			s := stashPushSpec(r)
			s.Opts = []string{"--include-untracked", "--message=" + msg}
			res, err := Run(t.Context(), s)
			if err != nil {
				t.Fatalf("Run: %v\n%s", err, res.Stderr)
			}
			if got, want := r.Git("reflog", "-1", "--format=%gs", "refs/stash"), "On main: "+msg; got != want {
				t.Errorf("subject = %q, want %q", clip(got), clip(want))
			}
			assertWholeTreeStashed(t, r)
			if exists(t, r.Path("pwned")) {
				t.Error("the message was run by a shell")
			}
		})
	}

	t.Run("a message with a newline", func(t *testing.T) {
		const msg = "first line\nsecond line"
		raw := setup(t)
		raw.Git("stash", "push", "--include-untracked", "--message="+msg)
		control := raw.Git("reflog", "-1", "--format=%gs", "refs/stash")

		r := setup(t)
		s := stashPushSpec(r)
		s.Opts = []string{"--include-untracked", "--message=" + msg}
		res, err := Run(t.Context(), s)
		if err != nil {
			t.Fatalf("Run: %v\n%s", err, res.Stderr)
		}
		got := r.Git("reflog", "-1", "--format=%gs", "refs/stash")
		if got != control || strings.Contains(got, "\n") || !strings.Contains(got, "first line") || !strings.Contains(got, "second line") {
			t.Errorf("subject = %q, the raw command makes %q out of both lines", got, control)
		}
		assertWholeTreeStashed(t, r)
	})

	t.Run("a message with a NUL is refused before git", func(t *testing.T) {
		r := setup(t)
		s := stashPushSpec(r)
		s.Opts = []string{"--include-untracked", "--message=a\x00b"}
		if _, err := Run(t.Context(), s); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("err = %v, want ErrInvalidSpec", err)
		}
		if out := r.Try("rev-parse", "--verify", "-q", "refs/stash"); out.Err == nil {
			t.Error("an entry was made")
		}
	})
}

func clip(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}

// assertWholeTreeStashed holds what a stash of the view takes: the edit of the tracked file and the staged file in the
// entry, the untracked file in its third parent, nothing else, the ignored file and the committed ones left where they are.
func assertWholeTreeStashed(t *testing.T, r *gitrepo.Repo) {
	t.Helper()
	if got, want := r.Git("diff", "--name-only", "refs/stash^1", "refs/stash"), "README.md\nstaged.txt"; got != want {
		t.Errorf("tracked files of the entry = %q, want %q", got, want)
	}
	if got := r.Git("ls-tree", "-r", "--name-only", "refs/stash^3"); got != "untracked.txt" {
		t.Errorf("untracked part of the entry = %q, want only untracked.txt", got)
	}
	if got := r.Git("status", "--porcelain", "--ignored"); got != "!! ignored.log" {
		t.Errorf("the work tree after the stash = %q, want only the ignored file", got)
	}
	if !exists(t, r.Path("keep.txt")) || !exists(t, r.Path("ignored.log")) {
		t.Error("a file that was not to be stashed is gone")
	}
}
