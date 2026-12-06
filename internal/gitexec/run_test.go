package gitexec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

func TestRunReturnsWhatGitWrote(t *testing.T) {
	r := newRepo(t)
	res := mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "rev-parse", Opts: []string{"--verify"}, Revs: []string{"HEAD"}})
	if strings.TrimSpace(res.Stdout) != r.Head() {
		t.Errorf("stdout = %q, want %s", res.Stdout, r.Head())
	}
	if res.Elapsed <= 0 {
		t.Errorf("Elapsed = %v", res.Elapsed)
	}
}

func TestAFailureIsAnExitErrorWithTheLastLine(t *testing.T) {
	r := newRepo(t)
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "rev-parse", Opts: []string{"--verify"}, Revs: []string{"no-such-ref"}})
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Code == 0 || ee.Sub != "rev-parse" {
		t.Fatalf("err = %v", err)
	}
	if res.ExitCode != ee.Code {
		t.Errorf("ExitCode = %d, error says %d", res.ExitCode, ee.Code)
	}
	if !strings.Contains(err.Error(), "rev-parse") {
		t.Errorf("the error does not name the command: %v", err)
	}
}

// The directory must be the top of the repository: a subdirectory, a neighbour that is no
// repository and the repository's own git directory are all refused, and the repository
// above them is never the one acted on (criterion 2).
func TestRunRefusesADirectoryThatIsNotTheTopOfARepository(t *testing.T) {
	r := newRepo(t)
	sub := r.Path("src")
	// not a neighbour of the checkout: a directory the harness did not make is refused by the
	// run-time guard before git sees it (guard_test.go)
	neighbour := filepath.Join(r.Root, "neighbour")
	if err := os.Mkdir(neighbour, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{
		"a subdirectory":                            sub,
		"the git directory":                         r.GitDir,
		"a directory with no repository of its own": neighbour,
		"a missing directory":                       filepath.Join(r.Root, "missing"),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Run(t.Context(), Spec{Repo: dir, Profile: Read, Sub: "status"})
			if !errors.Is(err, ErrWrongRepository) {
				t.Errorf("err = %v, want ErrWrongRepository", err)
			}
		})
	}
	if _, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "status"}); err != nil {
		t.Errorf("the top of the repository: %v", err)
	}
}

// A path that is a link to the repository, or spelled with a "..", is the repository.
func TestRunComparesTheDirectoryByIdentity(t *testing.T) {
	r := newRepo(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(r.Root, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	for _, dir := range []string{link, filepath.Join(r.Root, "src", "..")} {
		if _, err := Run(t.Context(), Spec{Repo: dir, Profile: Read, Sub: "status"}); err != nil {
			t.Errorf("%s: %v", dir, err)
		}
	}
}

// The repositories of the atypical kinds are repositories.
func TestRunAcceptsBareWorktreeSubmoduleAndEmptyRepositories(t *testing.T) {
	sup := gitrepo.WithSubmodule(t)
	for name, r := range map[string]*gitrepo.Repo{
		"bare":      gitrepo.Bare(t),
		"worktree":  gitrepo.Worktree(t),
		"submodule": sup.Submodules["libs/sub"],
		"empty":     gitrepo.Empty(t),
		"detached":  gitrepo.Detached(t),
		"shallow":   gitrepo.Shallow(t),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "rev-parse", Opts: []string{"--git-dir"}}); err != nil {
				t.Errorf("%v", err)
			}
		})
	}
}

// DevDesk started from a hook or an alias of git inherits GIT_DIR, GIT_WORK_TREE and the
// rest: the command acts on the repository it was given, not on the one that started
// DevDesk (finding C4).
func TestAnInheritedGitDirDoesNotRedirectTheCommand(t *testing.T) {
	r := newRepo(t)
	other := gitrepo.WithRemotes(t)
	other.CommitFile("only-in-the-other.txt", "x\n", "the other repository")
	t.Setenv("GIT_DIR", other.GitDir)
	t.Setenv("GIT_WORK_TREE", other.Root)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other.GitDir, "index"))
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(other.GitDir, "objects"))
	t.Setenv("GIT_COMMON_DIR", other.GitDir)

	res := mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "rev-parse", Opts: []string{"--absolute-git-dir"}})
	if got, want := strings.TrimSpace(res.Stdout), r.GitDir; !sameFileText(t, got, want) {
		t.Errorf("git-dir = %s, want %s", got, want)
	}
	res = mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "rev-parse", Opts: []string{"--verify"}, Revs: []string{"HEAD"}})
	if strings.TrimSpace(res.Stdout) != r.Head() {
		t.Errorf("HEAD = %s, want %s: the command read the other repository", res.Stdout, r.Head())
	}
}

func sameFileText(t *testing.T, a, b string) bool {
	t.Helper()
	ai, err1 := os.Stat(a)
	bi, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(ai, bi)
}

// A configuration the process inherited through GIT_CONFIG_COUNT or GIT_CONFIG_PARAMETERS,
// the way `git -c` hands it to a child, is gone: it names a program as readily as a file.
func TestAnInheritedGitConfigurationIsIgnored(t *testing.T) {
	r := newRepo(t)
	tr := r.Arm(gitrepo.FSMonitor)
	r.UnsetConfig("core.fsmonitor") // the repository itself names nothing; the environment does
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.fsmonitor")
	t.Setenv("GIT_CONFIG_VALUE_0", tr.Script())
	t.Setenv("GIT_CONFIG_PARAMETERS", "'core.fsmonitor="+tr.Script()+"'")
	mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "status", Opts: []string{"--porcelain"}})
	tr.NoSentinel(t)

	// the control: git does read them when asked without the executor
	res := r.TryWith(append(r.Env(), "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.fsmonitor", "GIT_CONFIG_VALUE_0="+tr.Script()), "status", "--porcelain")
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	tr.SentinelExists(t)
}

func TestAnInheritedExternalDiffAndPagerAreIgnored(t *testing.T) {
	r := newRepo(t)
	tr := r.Arm(gitrepo.DiffExternal)
	r.UnsetConfig("diff.external")
	t.Setenv("GIT_EXTERNAL_DIFF", tr.Script())
	t.Setenv("GIT_PAGER", tr.Script())
	t.Setenv("PAGER", tr.Script())
	mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "diff"})
	tr.NoSentinel(t)
	r.TryWith(append(r.EnvWithout("GIT_PAGER"), "GIT_EXTERNAL_DIFF="+tr.Script()), "diff")
	tr.SentinelExists(t)
}

// A value that came from a repository is a revision or a path, never an option: the hostile
// ones create nothing and act literally (criterion 1).
func TestHostileRevisionsAndPathsAreLiteral(t *testing.T) {
	r := newRepo(t)
	out := filepath.Join(t.TempDir(), "x")
	hostile := []string{"--output=" + out, "-p", "--upload-pack=" + out, ":(top)x", "*", ":/", "-", "--help"}
	subs := []Spec{
		{Profile: Read, Sub: "log"},
		{Profile: Read, Sub: "diff"},
		{Profile: Read, Sub: "show"},
		{Profile: Read, Sub: "rev-list"},
		{Profile: Read, Sub: "rev-parse"},
		{Profile: Read, Sub: "for-each-ref"},
		{Profile: Read, Sub: "cat-file", Opts: []string{"-t"}},
		{Profile: Read, Sub: "archive", Opts: []string{"--format=tar"}},
		{Profile: Read, Sub: "ls-tree"},
		{Profile: Read, Sub: "show-ref"},
		{Profile: Read, Sub: "describe"},
		{Profile: WriteLocal, Sub: "switch"},
		{Profile: WriteLocal, Sub: "branch"},
		{Profile: WriteLocal, Sub: "merge"},
		{Profile: WriteLocal, Sub: "tag"},
		{Profile: WriteLocal, Sub: "update-ref"},
		{Profile: WriteLocal, Sub: "restore"},
		{Profile: Network, Sub: "fetch"},
		{Profile: Network, Sub: "ls-remote"},
		{Profile: Network, Sub: "push"},
	}
	for _, base := range subs {
		for _, h := range hostile {
			s := base
			s.Repo, s.Revs = r.Root, []string{h}
			_, err := Run(t.Context(), s)
			if errors.Is(err, ErrInvalidSpec) && h == "--" {
				continue
			}
			if _, statErr := os.Stat(out); statErr == nil {
				t.Fatalf("%s %s with the revision %q created %s", base.Profile, base.Sub, h, out)
			}
		}
	}
	// the branches and tags the hostile names would make are not made either
	for _, name := range []string{"-p", "--output=" + out} {
		if r.Try("rev-parse", "--verify", "--quiet", "refs/heads/"+name).Err == nil {
			t.Errorf("a branch %q exists", name)
		}
	}
}

// A file of the work tree that is named like a revision must not make git refuse the
// revision as ambiguous: a repository that holds a file called HEAD or main would otherwise
// make every log, show and diff of the view fail.
func TestAFileNamedLikeARevisionDoesNotMakeItAmbiguous(t *testing.T) {
	r := newRepo(t)
	r.CommitFile("HEAD", "a file\n", "a file called HEAD")
	r.CommitFile("main", "a file\n", "a file called main")
	for _, sub := range []string{"log", "show", "diff", "rev-list"} {
		for _, rev := range []string{"HEAD", "main"} {
			s := Spec{Repo: r.Root, Profile: Read, Sub: sub, Revs: []string{rev}}
			if sub == "log" || sub == "show" {
				s.Opts = []string{"--format=%H", "-1"}
				if sub == "show" {
					s.Opts = []string{"--format=%H"}
				}
			}
			if sub == "diff" {
				s.Revs = []string{rev + "~1", rev}
			}
			if _, err := Run(t.Context(), s); err != nil {
				t.Errorf("%s %q: %v", sub, s.Revs, err)
			}
		}
	}
	// a path given with the revision is still a path
	res := mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "log", Opts: []string{"--format=%H"}, Revs: []string{"HEAD"}, Paths: []string{"README.md"}})
	if strings.Count(res.Stdout, "\n") != 1 {
		t.Errorf("log of README.md = %q, want one commit", res.Stdout)
	}
}

// The paths a hostile repository names are file names: no glob, no magic.
func TestPathsAreLiteral(t *testing.T) {
	r := newRepo(t)
	list := func(p string) string {
		return mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "ls-files", Paths: []string{p}}).Stdout
	}
	if got := list("README.md"); strings.TrimSpace(got) != "README.md" {
		t.Fatalf("control: %q", got)
	}
	for _, p := range []string{"*", "*.md", ":(top)README.md", ":/README.md", ":(glob)**", "src/*", "-p", "--stat"} {
		if got := list(p); got != "" {
			t.Errorf("the path %q matched %q: it must be a file name", p, got)
		}
	}
}

// a file whose name is an option or a pathspec is found by that name
func TestAFileNamedLikeAnOptionOrAPathspecIsFoundByItsName(t *testing.T) {
	skip.OnWindows(t, "a file name cannot hold a *")
	r := newRepo(t)
	list := func(p string) string {
		return mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "ls-files", Paths: []string{p}}).Stdout
	}
	r.CommitFile("-p", "dash\n", "a file called -p")
	r.CommitFile("*", "star\n", "a file called *")
	for _, p := range []string{"-p", "*"} {
		if got := strings.TrimSpace(list(p)); got != p {
			t.Errorf("the file %q was listed as %q", p, got)
		}
	}
}

func TestStdinReachesTheCommand(t *testing.T) {
	r := newRepo(t)
	res := mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "cat-file", Opts: []string{"--batch-check=%(objecttype)"},
		Stdin: strings.NewReader("HEAD\nHEAD^{tree}\n")})
	if res.Stdout != "commit\ntree\n" {
		t.Errorf("stdout = %q", res.Stdout)
	}
}

func TestOutputPastTheCapStopsTheCommand(t *testing.T) {
	r := newRepo(t)
	start := time.Now()
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "cat-file", Opts: []string{"--batch"},
		Stdin: strings.NewReader(strings.Repeat("HEAD\n", 50)), MaxOut: 64})
	if !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("err = %v", err)
	}
	if len(res.Stdout) > 64 {
		t.Errorf("kept %d bytes, the cap is 64", len(res.Stdout))
	}
	if time.Since(start) > 10*time.Second {
		t.Error("the command was waited for")
	}
	// under the cap the same command answers
	res = mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "cat-file", Opts: []string{"--batch"}, Stdin: strings.NewReader("HEAD\n"), MaxOut: 1 << 20})
	if res.Stdout == "" {
		t.Error("no output under the cap")
	}
}

func TestTheTimeoutOfTheSpecEndsTheCommand(t *testing.T) {
	r := newRepo(t)
	_, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "status", Timeout: time.Nanosecond})
	if !errors.Is(err, ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want ErrTimeout", err)
	}
}

func TestACancelledContextIsTheCallersCancellation(t *testing.T) {
	r := newRepo(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Run(ctx, Spec{Repo: r.Root, Profile: Read, Sub: "status"})
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

// A remote URL with credentials is masked wherever it comes back: the stderr of the result
// and the text of the error. The userinfo is replaced whole, name included.
func TestCredentialsOfAURLAreMaskedInErrors(t *testing.T) {
	r := newRepo(t)
	for _, url := range []string{
		"http://tok3n-user:s3cret-pass@127.0.0.1:1/repo.git",
		"http://s3cret-only@127.0.0.1:1/repo.git",
	} {
		res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Network, Sub: "ls-remote", Revs: []string{url}})
		if err == nil {
			t.Fatal("no remote answers on port 1")
		}
		for _, text := range []string{res.Stderr, err.Error()} {
			if strings.Contains(text, "s3cret") || strings.Contains(text, "tok3n") {
				t.Errorf("a credential came back for %s:\n%s", url, text)
			}
		}
		if !strings.Contains(res.Stderr, "127.0.0.1") {
			t.Errorf("the host must stay readable: %q", res.Stderr)
		}
	}
}

func TestConcurrentRunsAreSafe(t *testing.T) {
	r := newRepo(t)
	errs := make(chan error, 8)
	for i := 0; i < cap(errs); i++ {
		go func() {
			_, err := Run(context.Background(), Spec{Repo: r.Root, Profile: Read, Sub: "status", Opts: []string{"--porcelain"}})
			errs <- err
		}()
	}
	for i := 0; i < cap(errs); i++ {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}

// git echoes a URL's credentials in shapes that are not a URL: of a git:// remote it says
// `unable to look up user:pass@host`. The secrets of the URLs the caller gave are masked
// wherever they appear.
func TestCredentialsGitEchoesOutsideAURLAreMasked(t *testing.T) {
	r := newRepo(t)
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Network, Sub: "ls-remote",
		Revs: []string{"git://tok3n-user:s3cret-pass@127.0.0.1:1/repo.git"}})
	if err == nil {
		t.Fatal("no remote answers on port 1")
	}
	for _, text := range []string{res.Stderr, err.Error()} {
		if strings.Contains(text, "s3cret") || strings.Contains(text, "tok3n") {
			t.Errorf("a credential came back:\n%s", text)
		}
	}
	// the control: without the masking git does print it
	raw := r.Try("ls-remote", "git://tok3n-user:s3cret-pass@127.0.0.1:1/repo.git")
	if !strings.Contains(raw.Stderr, "s3cret-pass") {
		t.Skipf("this git does not print the credentials of a git:// URL, so the test shows nothing: %q", raw.Stderr)
	}
}

// git prints a password as it was written, and sometimes as it decoded it: both come out.
func TestEncodedSecretsAreMaskedInBothForms(t *testing.T) {
	revs := []string{"git://us%40er:p%40ss%2Fw0rd@host.example:1/r.git"}
	got := maskStderr("fatal: unable to look up us%40er:p%40ss%2Fw0rd@host.example:1\nand us@er:p@ss/w0rd@host.example:1 again", revs)
	for _, leaked := range []string{"p%40ss", "p@ss", "w0rd", "us%40er", "us@er"} {
		if strings.Contains(got, leaked) {
			t.Errorf("%q still holds %q", got, leaked)
		}
	}
	if !strings.Contains(got, "host.example") {
		t.Errorf("the host must stay readable: %q", got)
	}
}

func TestMaskStderr(t *testing.T) {
	tests := []struct {
		name, in string
		revs     []string
		hidden   []string
		shown    []string
	}{
		{"a URL of the text", "fatal: unable to access 'https://user:pw0rd@host.example/r.git/': timeout", nil,
			[]string{"user", "pw0rd"}, []string{"host.example", "timeout"}},
		{"an escape sequence in the user information", "fatal: unable to access 'https://us\x1b[31mer:pw0rd\x1b]8;;http://e\a@host.example/r.git/': timeout", nil,
			[]string{"user", "pw0rd", "us\x1b"}, []string{"host.example", "timeout"}},
		{"a secret in the shape of a host", "fatal: unable to look up tok3n:s3cret@127.0.0.1:1 (port 9418)",
			[]string{"git://tok3n:s3cret@127.0.0.1:1/r"}, []string{"tok3n", "s3cret"}, []string{"127.0.0.1"}},
		{"a token as the user of an https URL", "error: tkn_abc failed", []string{"https://tkn_abc@h.example/r"},
			[]string{"tkn_abc"}, []string{"failed"}},
		{"the account of an ssh URL is not a secret", "git: permission denied", []string{"ssh://git@h.example/r"},
			nil, []string{"git: permission denied"}},
		{"revisions that are not URLs", "bad revision 'main'", []string{"main", "a@b://c"}, nil, []string{"main"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := maskStderr(tt.in, tt.revs)
			for _, h := range tt.hidden {
				if strings.Contains(got, h) {
					t.Errorf("%q still holds %q", got, h)
				}
			}
			for _, s := range tt.shown {
				if !strings.Contains(got, s) {
					t.Errorf("%q lost %q", got, s)
				}
			}
		})
	}
}

func TestTheDetailOfAFailureHasNoControlCharacter(t *testing.T) {
	got := lastLine("progress\r\nfatal: \x1b]0;pwned\x07bad \x1b[31mthing\x1b[0m\n\n")
	if strings.ContainsAny(got, "\x1b\x07") || !strings.Contains(got, "bad") {
		t.Errorf("detail = %q", got)
	}
}

// A hook that leaves a child holding the output pipes would hold Run for as long as the
// child lives; WaitDelay lets go of them after two seconds. (Ending the child is the
// process-control story's, and a child left after a normal exit is not stopped.)
func TestAGrandchildHoldingThePipesDoesNotHoldRun(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	useGlobalConfig(t, "[user]\n\tname = DevDesk Test\n\temail = devdesk-test@example.invalid\n")
	r := newRepo(t)
	r.WriteHook("pre-commit", "#!/bin/sh\nsleep 6 &\nexit 0\n")
	r.WriteFile("staged.txt", "staged\n")
	r.Git("add", "--", "staged.txt")
	start := time.Now()
	_, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Commit, Sub: "commit", Opts: []string{"--message=held"}})
	if err != nil {
		t.Logf("run: %v", err) // the pipes were cut: a failure is acceptable, a wait is not
	}
	if d := time.Since(start); d > 4500*time.Millisecond {
		t.Errorf("Run waited %v for a child that holds the pipes", d)
	}
}
