package gitexec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// The executor's half of the commit of the git view (GG-32, DEVDESK-933; D242). The contract the tests hold, for the
// code to be written against (`internal/gitexec/commit.go`, called by validate and by run for the Commit profile):
//
//	Spec.Message string                  // the message of a commit, a datum and never an option; valid for `commit` only
//	const MaxCommitMessage = 64 << 10    // bytes
//	func checkCommit(s Spec) error       // Commit "commit"
//
// The form is closed:
//
//	git commit --cleanup=whitespace [--quiet] --file=<path>
//
//   - the options a caller may give are `--quiet` and `-q` and nothing else: `--message`, `--file`, `--allow-empty`,
//     `--allow-empty-message`, `--cleanup` and `--no-status` leave the rule, `--no-verify`, `--amend` and the other forms
//     that skip a hook, rewrite a commit or add files are refused, by name when a shorter spelling could be mistaken
//     for an option of another command (`--allow-empty` cannot join `refusedOpts`: `--all` of `check-attr` is a prefix of
//     it, and TestNoRefusedOptionIsAPrefixOfAnAllowedOption holds that);
//   - no revision, no path, no Stdin; a Message is required (non-empty, valid UTF-8, no NUL, at most MaxCommitMessage
//     bytes), and refused on any other form and any other profile;
//   - `--cleanup=whitespace` is the executor's (forcedOpts): it beats `commit.cleanup` of the repository and keeps a
//     message that starts with the comment character;
//   - the message is written by the executor to a file 0600 named MESSAGE in a private directory 0700 of its own, made
//     under the temporary directory, named absolutely and never inside the repository, and given as `--file=<path>`
//     after the options; the directory is removed when Run returns, whatever the outcome (success, a refusal of git,
//     a cancellation, a timeout), never put on the command line as a value, never on the standard input;
//   - the profile sets `user.useConfigOnly=true` (git never guesses an identity from EMAIL, the host name or the
//     gecos), `i18n.commitEncoding=UTF-8` (a repository that says latin1 would make git write a false header) and
//     `commit.verbose=false`.

// committing is a commit Spec with the message: the caller stages what it wants committed.
func committing(r *gitrepo.Repo, message string) Spec {
	return Spec{Repo: r.Root, Profile: Commit, Sub: "commit", Message: message}
}

// stagedCommitting stages a file and returns the commit Spec for it.
func stagedCommitting(r *gitrepo.Repo, message string) Spec {
	r.WriteFile("commit-staged.txt", "staged for "+message+"\n")
	r.Git("add", "--", "commit-staged.txt")
	return committing(r, message)
}

func withTimeout(s Spec, d time.Duration) Spec {
	s.Timeout = d
	return s
}

func TestACommitIsTheOneShape(t *testing.T) {
	good := committing(&gitrepo.Repo{Root: absentRepo}, "a message")
	if err := good.validate(); err != nil {
		t.Fatal(err)
	}
	if got, want := buildArgv(good), []string{"commit", "--cleanup=whitespace"}; !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q (the file is added by Run, the message is never in the argv)", got, want)
	}
	for _, q := range []string{"--quiet", "-q"} {
		s := good
		s.Opts = []string{q}
		if err := s.validate(); err != nil {
			t.Errorf("%s: %v", q, err)
		}
		if got, want := buildArgv(s), []string{"commit", "--cleanup=whitespace", q}; !slices.Equal(got, want) {
			t.Errorf("argv = %q, want %q", got, want)
		}
	}
	if MaxCommitMessage != 64<<10 {
		t.Errorf("MaxCommitMessage = %d, want 65536", MaxCommitMessage)
	}
	atTheCap := good
	atTheCap.Message = strings.Repeat("x", MaxCommitMessage)
	if err := atTheCap.validate(); err != nil {
		t.Errorf("a message of exactly MaxCommitMessage bytes: %v", err)
	}

	bad := map[string]Spec{}
	with := func(name string, f func(s *Spec)) {
		s := good
		f(&s)
		bad[name] = s
	}
	with("no message", func(s *Spec) { s.Message = "" })
	with("a message with a NUL", func(s *Spec) { s.Message = "a\x00b" })
	with("a message past the cap", func(s *Spec) { s.Message = strings.Repeat("x", MaxCommitMessage+1) })
	with("a message that is not UTF-8", func(s *Spec) { s.Message = "a\xffb" })
	with("a revision", func(s *Spec) { s.Revs = []string{"HEAD"} })
	with("a path", func(s *Spec) { s.Paths = []string{"f"} })
	with("a path and a revision", func(s *Spec) { s.Revs, s.Paths = []string{"HEAD"}, []string{"f"} })
	with("a standard input", func(s *Spec) { s.Stdin = strings.NewReader("the message") })
	// every option the rule had and must no longer have, every one it never had and must never get, and the
	// spellings git resolves to them: a commit takes --quiet and nothing else
	for _, opt := range []string{
		"--message=x", "--message", "-m", "-mx", "--file=x", "--file", "-F", "-Fx",
		"--allow-empty", "--allow-empty-message", "--cleanup=strip", "--cleanup=default", "--cleanup=verbatim", "--cleanup=whitespace",
		"--cleanup", "--no-status", "--status",
		"--no-verify", "-n", "--verify", "--amend", "--fixup=HEAD", "--squash=HEAD", "--reuse-message=HEAD", "-C", "-c",
		"--reedit-message=HEAD", "--template=x", "-t", "--trailer=a:b", "--signoff", "-s", "--no-signoff", "--reset-author",
		"--author=a <a@b>", "--date=now", "--all", "-a", "--include", "-i", "--only", "-o", "--interactive", "--patch", "-p",
		"--pathspec-from-file=x", "--pathspec-file-nul", "--dry-run", "--short", "--long", "--porcelain", "--verbose", "-v",
		"--edit", "-e", "--no-edit", "--gpg-sign", "--gpg-sign=x", "-S", "-Sx", "--no-gpg-sign", "--untracked-files=all", "-u",
		"--branch", "--null", "-z", "--end-of-options", "--",
		// abbreviations and bundles: git resolves `--am` to `--amend` and `--no-ver` to `--no-verify`
		"--am", "--ame", "--no-ver", "--no-verif", "--allow", "--allow-e", "--mess", "--fil", "--clean", "--temp", "--sign", "--reset",
		"-am", "-qa", "-qn", "-nq", "-qm", "-aq", "-qq",
	} {
		s := good
		s.Opts = []string{opt}
		bad["the option "+opt] = s
	}
	two := good
	two.Opts = []string{"--quiet", "--amend"}
	bad["--quiet and --amend"] = two
	for name, s := range bad {
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want ErrInvalidSpec", name, err)
		}
	}

	// a message belongs to a commit and to nothing else: no other form and no other profile carries one
	for name, s := range map[string]Spec{
		"a write-local add":    {Repo: absentRepo, Profile: WriteLocal, Sub: "add", Paths: []string{"f"}, Message: "m"},
		"a write-local branch": {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--list"}, Message: "m"},
		"a read log":           {Repo: absentRepo, Profile: Read, Sub: "log", Message: "m"},
		"a network fetch":      {Repo: absentRepo, Profile: Network, Sub: "fetch", Revs: []string{"origin"}, Message: "m"},
	} {
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s with a Message: err = %v, want ErrInvalidSpec", name, err)
		}
	}
	for _, p := range []Profile{Read, WriteLocal, Network} {
		if Allows(p, "commit") {
			t.Errorf("the %s profile lists commit: only Commit commits", p)
		}
	}
	if !Allows(Commit, "commit") {
		t.Error("the Commit profile does not list commit")
	}
}

func TestTheCommitRuleListsQuietAndNothingElse(t *testing.T) {
	var names []string
	for name := range rules[Commit]["commit"].opts {
		names = append(names, name)
	}
	slices.Sort(names)
	if want := []string{"--quiet", "-q"}; !slices.Equal(names, want) {
		t.Errorf("the commit rule lists %q, want %q (the message is the Spec's, not an option)", names, want)
	}
}

// The options that skip a hook, rewrite a commit, sign or add files are named in the refusals where that cannot break
// another command's option, so the refusal says why and a shorter spelling of one is refused too.
func TestTheOptionsThatWidenACommitAreRefusedByName(t *testing.T) {
	for _, name := range []string{"--no-verify", "--no-ver", "--amend", "--am", "--fixup", "--reuse-message", "--reedit-message",
		"--trailer", "--signoff", "--pathspec-from-file", "--reset-author", "--template"} {
		if !refusedOpt(name) {
			t.Errorf("%s is not refused by name", name)
		}
	}
	// --allow-empty is NOT one of them: `--all` (check-attr, branch) is a prefix of it and would be refused, which
	// TestNoRefusedOptionIsAPrefixOfAnAllowedOption holds. The closed rule refuses it, which the shape test proves.
	if refusedOpt("--all") {
		t.Error("--all is refused: check-attr and branch take it")
	}
}

func TestTheCommitProfileSettings(t *testing.T) {
	cfg := mustProfile(t, Commit)
	for key, want := range map[string]string{
		"user.useConfigOnly":  "true",
		"i18n.commitEncoding": "UTF-8",
		"commit.verbose":      "false",
	} {
		if got := lookup(cfg, key); !slices.Equal(got, []string{want}) {
			t.Errorf("the Commit profile sets %s to %v, want %s", key, got, want)
		}
	}
	// GG-34: a commit signs when the user's configuration says so, with the user's own program, so the profile no longer
	// switches the signature off nor points the programs at a path nothing is at (every other profile still does,
	// TestOnlyTheCommitProfileSigns). It sets nothing that asks for a signature and it resets the programs to git's
	// defaults before the user's own are put back. The hooks are not touched either: a commit runs them (GG-33a), so
	// no setting moves the hooks directory
	if got := lookup(cfg, "commit.gpgSign"); len(got) != 0 {
		t.Errorf("the Commit profile sets commit.gpgSign to %v: the configuration decides whether a commit is signed", got)
	}
	if got, ok := effective(cfg, "gpg.program"); !ok || got != "gpg" {
		t.Errorf("the Commit profile sets gpg.program to %q (set %v), want git's own default, gpg", got, ok)
	}
	if got := lookup(cfg, "core.hooksPath"); len(got) != 0 {
		t.Errorf("the Commit profile sets core.hooksPath to %v: the hooks of the repository run", got)
	}
	if got := forcedOpts(Commit, "commit"); !slices.Equal(got, []string{"--cleanup=whitespace"}) {
		t.Errorf("forcedOpts(Commit, commit) = %q, want --cleanup=whitespace", got)
	}
}

// What git is started with: the argv is fixed, the message is in a file and in no other place.
func TestTheArgvOfACommitIsFixed(t *testing.T) {
	skip.OnWindows(t, "the modes of the message file are checked")
	useGlobalConfig(t, committer)
	r := newRepo(t)
	calls := recordGit(t, nil)
	const message = "unique-message-7f3a9c"
	s := stagedCommitting(r, message)
	s.Opts = []string{"--quiet"}
	mustRun(t, s)

	var commit [][]string
	for _, a := range calls.all() {
		if len(a) > 0 && a[0] == "commit" {
			commit = append(commit, a)
		}
	}
	if len(commit) != 1 {
		t.Fatalf("%d commit commands were started: %q", len(commit), calls.all())
	}
	got := commit[0]
	if len(got) != 4 || got[0] != "commit" || got[1] != "--cleanup=whitespace" || got[2] != "--quiet" || !strings.HasPrefix(got[3], "--file=") {
		t.Fatalf("argv = %q, want commit --cleanup=whitespace --quiet --file=<path>", got)
	}
	path := strings.TrimPrefix(got[3], "--file=")
	if !filepath.IsAbs(path) {
		t.Errorf("the message file %q is not named absolutely", path)
	}
	for _, a := range got {
		if strings.Contains(a, message) {
			t.Errorf("the message is in the argument %q", a)
		}
	}
	if head := r.Git("log", "-1", "--format=%B"); strings.TrimSpace(head) != message {
		t.Errorf("the commit message = %q, want %q", head, message)
	}
}

// The message is a secret like any text typed by a user can be: it is in a file for the length of the command and
// in no argument, no variable of the environment and no standard input (a hook inherits the last two).
func TestTheMessageNeverReachesTheArgvOrTheStdin(t *testing.T) {
	skip.OnWindows(t, "the modes of the message file are checked")
	useGlobalConfig(t, committer)
	r := newRepo(t)
	calls := recordGit(t, nil)
	var seenFile string
	realGit := gitCommand
	// keep the commit's message file while it exists: the proof that the test can see the value somewhere
	gitCommand = func(ctx context.Context, args ...string) *exec.Cmd {
		for _, a := range args {
			if p, ok := strings.CutPrefix(a, "--file="); ok {
				if b, err := os.ReadFile(p); err == nil {
					seenFile = string(b)
				}
			}
		}
		return realGit(ctx, args...)
	}
	mustRun(t, stagedCommitting(r, canary.Entry))

	var argv, env []string
	for i, a := range calls.all() {
		argv = append(argv, strings.Join(a, " "))
		if cmd := calls.cmds[i]; cmd.Process != nil {
			env = append(env, cmd.Env...)
			if cmd.Stdin != nil {
				t.Errorf("git %q has a standard input (%T)", a, cmd.Stdin)
			}
		}
	}
	canary.AssertPresent(t, canary.Static("the message file", seenFile))
	canary.AssertAbsent(t,
		canary.Lines("the argv of every command", func() []string { return argv }),
		canary.Lines("the environment of every command", func() []string { return env }),
	)
}

// observed is what the executor made for the message of one Run.
type observed struct {
	path, dir, content string
	fileMode           os.FileMode
	dirOurs            bool
	entries            int
	seen               bool
}

// observeMessage runs the spec with a seam that looks at the message file at the moment the command is built, which
// is the last moment before git starts, and returns what it saw.
func observeMessage(t *testing.T, spec Spec) (observed, error) {
	t.Helper()
	return observeMessageCtx(t, t.Context(), spec)
}

// observeMessageCtx is observeMessage for a context the test cancels.
func observeMessageCtx(t *testing.T, ctx context.Context, spec Spec) (observed, error) {
	t.Helper()
	var o observed
	realGit := gitCommand
	recordGit(t, func(ctx context.Context, args ...string) *exec.Cmd {
		if len(args) > 0 && args[0] == "commit" {
			for _, a := range args {
				p, ok := strings.CutPrefix(a, "--file=")
				if !ok {
					continue
				}
				o.seen, o.path, o.dir = true, p, filepath.Dir(p)
				if fi, err := os.Lstat(p); err == nil {
					o.fileMode = fi.Mode()
				}
				if b, err := os.ReadFile(p); err == nil {
					o.content = string(b)
				}
				if fi, err := os.Lstat(o.dir); err == nil {
					o.dirOurs = fi.IsDir() && privateAndOurs(fi)
				}
				if es, err := os.ReadDir(o.dir); err == nil {
					o.entries = len(es)
				}
			}
		}
		return realGit(ctx, args...)
	})
	_, err := Run(ctx, spec)
	return o, err
}

func (o observed) check(t *testing.T, r *gitrepo.Repo, message string) {
	t.Helper()
	if !o.seen {
		t.Fatal("the commit command was never built")
	}
	if !filepath.IsAbs(o.path) {
		t.Errorf("the message file %q is not named absolutely", o.path)
	}
	for _, inside := range []string{r.Root, r.GitDir} {
		if o.path == inside || strings.HasPrefix(o.path, inside+string(filepath.Separator)) {
			t.Errorf("the message file %q is inside the repository (%s)", o.path, inside)
		}
	}
	if o.fileMode.Perm() != 0o600 || !o.fileMode.IsRegular() {
		t.Errorf("the message file has the mode %v, want a regular file 0600", o.fileMode)
	}
	if !o.dirOurs {
		t.Errorf("the directory of the message file %q is not a directory of ours with the mode 0700", o.dir)
	}
	if o.entries != 1 {
		t.Errorf("the directory of the message file holds %d entries, want the one file", o.entries)
	}
	if strings.TrimRight(o.content, "\n") != message {
		t.Errorf("the message file holds %q, want %q", o.content, message)
	}
	if _, err := os.Lstat(o.dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the directory of the message file is still there after Run: %v", err)
	}
}

func TestTheMessageFileIsPrivateOutsideTheRepositoryAndRemoved(t *testing.T) {
	skip.OnWindows(t, "the modes of a file and a directory are a POSIX notion")
	hook := func(r *gitrepo.Repo, pidFile string) {
		r.WriteHook("pre-commit", "#!/bin/sh\nsleep 300 &\necho $! > "+pidFile+".tmp\nmv "+pidFile+".tmp "+pidFile+"\nwait\n")
	}

	t.Run("after a commit that succeeded", func(t *testing.T) {
		useGlobalConfig(t, committer)
		r := newRepo(t)
		o, err := observeMessage(t, stagedCommitting(r, "made"))
		if err != nil {
			t.Fatal(err)
		}
		o.check(t, r, "made")
	})

	t.Run("after a commit git refused", func(t *testing.T) {
		useGlobalConfig(t, committer)
		r := newRepo(t) // nothing is staged: git says there is nothing to commit
		o, err := observeMessage(t, committing(r, "refused"))
		var ee *ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("err = %v, want an *ExitError (nothing was staged)", err)
		}
		o.check(t, r, "refused")
	})

	t.Run("after a cancellation", func(t *testing.T) {
		skip.OnWindows(t, "the hook is a POSIX shell script")
		lowerWaits(t)
		useGlobalConfig(t, committer)
		r := newRepo(t)
		pidFile := filepath.Join(t.TempDir(), "hook-child.pid")
		hook(r, pidFile)
		s := stagedCommitting(r, "cancelled")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			readPID(t, pidFile)
			cancel()
		}()
		o, err := observeMessageCtx(t, ctx, s)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		o.check(t, r, "cancelled")
	})

	t.Run("after a timeout", func(t *testing.T) {
		skip.OnWindows(t, "the hook is a POSIX shell script")
		lowerWaits(t)
		useGlobalConfig(t, committer)
		r := newRepo(t)
		pidFile := filepath.Join(t.TempDir(), "hook-child.pid")
		hook(r, pidFile)
		o, err := observeMessage(t, withTimeout(stagedCommitting(r, "too slow"), 3*time.Second))
		if !errors.Is(err, ErrTimeout) {
			t.Fatalf("err = %v, want ErrTimeout", err)
		}
		o.check(t, r, "too slow")
	})

	t.Run("with a relative temporary directory", func(t *testing.T) {
		useGlobalConfig(t, committer)
		r := newRepo(t)
		t.Chdir(t.TempDir())
		if err := os.Mkdir("relative-tmp", 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TMPDIR", "relative-tmp")
		o, err := observeMessage(t, stagedCommitting(r, "relative"))
		if err != nil {
			t.Fatal(err)
		}
		// git runs in the top of the work tree: a relative name would be read from there, not from here
		o.check(t, r, "relative")
	})

	t.Run("with a temporary directory inside the repository", func(t *testing.T) {
		useGlobalConfig(t, committer)
		r := newRepo(t)
		inside := r.Path("tmp-inside")
		if err := os.Mkdir(inside, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TMPDIR", inside)
		o, err := observeMessage(t, stagedCommitting(r, "inside"))
		if err != nil {
			// refusing to commit is as good as putting the file elsewhere: what must not happen is a message file
			// the repository (its work tree, its hooks, a `git add -A`) can reach
			if o.seen {
				t.Errorf("git was started although the temporary directory is inside the repository: %v", err)
			}
			return
		}
		o.check(t, r, "inside")
	})
}

// The message is a datum: whatever it spells, it is the text of the commit and nothing is read as an option, a
// path or a command.
func TestAMessageThatLooksLikeAnOptionIsCommittedLiterally(t *testing.T) {
	useGlobalConfig(t, committer)
	for _, message := range []string{"--amend", "-m x", "--no-verify", "-F /etc/passwd", "--", "-", "--allow-empty", "--file=/etc/passwd",
		"-a", "--cleanup=strip", "HEAD", "--end-of-options"} {
		t.Run(message, func(t *testing.T) {
			r := newRepo(t)
			before := r.Head()
			mustRun(t, stagedCommitting(r, message))
			if got := strings.TrimSpace(r.Git("log", "-1", "--format=%B")); got != message {
				t.Errorf("the message = %q, want %q", got, message)
			}
			if parent := r.Git("rev-parse", "HEAD^"); parent != before {
				t.Errorf("the commit's parent is %s, want the old HEAD %s: a commit was amended or two were made", parent, before)
			}
		})
	}
}

// `--cleanup=whitespace` is the executor's, so the repository's own cleanup mode (which would take a line that
// starts with the comment character for a comment and, with nothing else, abort) does not apply. The raw command
// is the control.
func TestAMessageStartingWithTheCommentCharIsKept(t *testing.T) {
	useGlobalConfig(t, committer)
	arm := func(r *gitrepo.Repo) {
		r.SetConfig("commit.cleanup", "strip")
		r.SetConfig("core.commentChar", "#")
	}

	control := newRepo(t)
	arm(control)
	control.WriteFile("c.txt", "c\n")
	control.Git("add", "--", "c.txt")
	file := filepath.Join(t.TempDir(), "m")
	if err := os.WriteFile(file, []byte("#123 fix"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := control.Try("commit", "--quiet", "--file="+file); res.Err == nil {
		t.Fatal("the raw commit kept the message: without the control a kept message proves nothing")
	}

	r := newRepo(t)
	arm(r)
	mustRun(t, stagedCommitting(r, "#123 fix"))
	if got := strings.TrimSpace(r.Git("log", "-1", "--format=%B")); got != "#123 fix" {
		t.Errorf("the message = %q, want %q", got, "#123 fix")
	}
}

// Identity: the configuration of the user and of the repository, and nothing else. The executor drops every GIT_*
// variable, and `user.useConfigOnly` stops git from making one up from EMAIL, the host name or the gecos field.
func TestACommitNeverGuessesAnIdentityNorTakesOneFromTheEnvironment(t *testing.T) {
	useGlobalConfig(t, "")
	t.Setenv("EMAIL", "from-the-environment@example.invalid")
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "Env Author", "GIT_AUTHOR_EMAIL": "env-author@example.invalid",
		"GIT_COMMITTER_NAME": "Env Committer", "GIT_COMMITTER_EMAIL": "env-committer@example.invalid",
	} {
		t.Setenv(k, v)
	}
	r := newRepo(t)
	if res := r.Try("config", "--get", "user.email"); res.Err == nil {
		t.Skip("the harness gives the repository an identity of its own: there is nothing to prove")
	}
	home := os.Getenv("HOME")
	readAll := func() (string, string) {
		local, _ := os.ReadFile(filepath.Join(r.GitDir, "config"))
		global, _ := os.ReadFile(filepath.Join(home, ".gitconfig"))
		return string(local), string(global)
	}
	localBefore, globalBefore := readAll()
	before := r.Head()

	res, err := Run(t.Context(), stagedCommitting(r, "no identity"))
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code != 128 {
		t.Fatalf("err = %v, want an *ExitError with the code 128 (git refuses without an identity)\n%s", err, res.Stderr)
	}
	if after := r.Head(); after != before {
		t.Errorf("HEAD moved from %s to %s: a commit was made with an identity nobody configured", before, after)
	}
	if local, global := readAll(); local != localBefore || global != globalBefore {
		t.Errorf("the configuration of the repository or of the user was written (a refusal writes none)")
	}
}

// A repository that says its commits are in another encoding would make git write a header that is false for the
// message the view gives it (UTF-8); the executor says UTF-8, and the raw command is the control.
func TestACommitWritesNoEncodingHeaderWhateverTheRepositorySays(t *testing.T) {
	useGlobalConfig(t, committer)

	control := newRepo(t)
	control.SetConfig("i18n.commitEncoding", "latin1")
	control.WriteFile("c.txt", "c\n")
	control.Git("add", "--", "c.txt")
	control.Git("commit", "--quiet", "--message=control")
	if !strings.Contains(control.Git("cat-file", "commit", "HEAD"), "\nencoding latin1\n") {
		t.Fatal("the raw commit wrote no encoding header: without the control an absent header proves nothing")
	}

	r := newRepo(t)
	r.SetConfig("i18n.commitEncoding", "latin1")
	mustRun(t, stagedCommitting(r, "café"))
	if obj := r.Git("cat-file", "commit", "HEAD"); strings.Contains(obj, "\nencoding ") {
		t.Errorf("the commit has an encoding header:\n%s", obj)
	}
	// read back as UTF-8: the repository's latin1 would also re-encode what `git log` prints
	if got := strings.TrimSpace(r.Git("-c", "i18n.logOutputEncoding=UTF-8", "log", "-1", "--format=%B")); got != "café" {
		t.Errorf("the message = %q, want café", got)
	}
}

// Whatever a caller gives, a Spec that is accepted has the shape of the form and a message that conforms.
func FuzzACommitSpec(f *testing.F) {
	f.Add("m", "--quiet", "", "")
	f.Add("m", "-q", "", "")
	f.Add("m", "--message=x", "", "")
	f.Add("m", "--amend", "", "")
	f.Add("m", "--no-ver", "", "")
	f.Add("m", "-am", "", "")
	f.Add("m", "", "HEAD", "")
	f.Add("m", "", "", "f")
	f.Add("", "--quiet", "", "")
	f.Add("a\x00b", "", "", "")
	f.Add("a\xffb", "", "", "")
	f.Add("--amend", "", "", "")
	f.Fuzz(func(t *testing.T, message, opt, rev, path string) {
		s := Spec{Repo: absentRepo, Profile: Commit, Sub: "commit", Message: message}
		if opt != "" {
			s.Opts = []string{opt}
		}
		if rev != "" {
			s.Revs = []string{rev}
		}
		if path != "" {
			s.Paths = []string{path}
		}
		if err := s.validate(); err != nil {
			if !errors.Is(err, ErrInvalidSpec) {
				t.Fatalf("a refusal that is not ErrInvalidSpec: %v", err)
			}
			return
		}
		if len(s.Opts) > 1 || (len(s.Opts) == 1 && s.Opts[0] != "--quiet" && s.Opts[0] != "-q") {
			t.Errorf("accepted the options %q", s.Opts)
		}
		if len(s.Revs) != 0 || len(s.Paths) != 0 || s.Stdin != nil {
			t.Errorf("accepted a revision, a path or an input: %+v", s)
		}
		if s.Message == "" || len(s.Message) > MaxCommitMessage || !utf8.ValidString(s.Message) || strings.ContainsRune(s.Message, 0) {
			t.Errorf("accepted the message %q", s.Message)
		}
		argv := buildArgv(s)
		if strings.Contains(strings.Join(argv, "\x00"), "\x00"+s.Message+"\x00") && s.Message != "commit" && s.Message != "--quiet" && s.Message != "-q" {
			t.Errorf("the message %q is an element of the argv %q", s.Message, argv)
		}
	})
}
