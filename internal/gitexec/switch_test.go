package gitexec

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The executor's half of the switch of the git view (GG-26a): what a switch may be, whatever a caller asks.
// The view builds one shape, `switch --no-recurse-submodules --no-guess --no-overwrite-ignore
// --end-of-options <branch>`, and a Spec of any other is refused before a process starts.

func switchSpec(name string, opts ...string) Spec {
	return Spec{Repo: absentRepo, Profile: WriteLocal, Sub: "switch", Opts: opts, Revs: []string{name}}
}

var switchOpts = []string{"--no-guess", "--no-overwrite-ignore"}

func TestTheSwitchOfTheViewIsOneExactCommand(t *testing.T) {
	s := switchSpec("main", switchOpts...)
	if err := s.validate(); err != nil {
		t.Fatal(err)
	}
	want := []string{"switch", "--no-recurse-submodules", "--no-guess", "--no-overwrite-ignore", "--end-of-options", "main"}
	if got := buildArgv(s); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	// no closing `--`: git refuses it after a switch's reference
	if slices.Contains(buildArgv(s), "--") {
		t.Error("a switch is closed with --, which git refuses")
	}
	if closesRevs["switch"] {
		t.Error("switch is in closesRevs")
	}
}

func TestASwitchCannotForceDiscardMergeOrDetach(t *testing.T) {
	for _, opt := range []string{
		"--force", "-f", "--discard-changes", "--orphan", "--detach", "-d", "--merge", "-m", "--conflict=merge", "--conflict",
		"--create", "--create=x", "-c", "-C", "--force-create=x",
		"--guess", "--overwrite-ignore", "--ignore-other-worktrees", "--autostash", "--force-create", "-C", "-c",
		"--recurse-submodules", "--no-recurse-submodules", "--recurse-submodules=on-demand",
		// shorter spellings git resolves
		"--disc", "--discard", "--orph", "--forc", "--mer", "--confl", "--auto", "--gue", "--overwrite", "--ignore-other",
		"--detac", "--det",
		// a bundle of short options, and a value glued to a flag
		"-fq", "-qf", "--quiet=x",
	} {
		s := switchSpec("main", append([]string{opt}, switchOpts...)...)
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("switch with %q: err = %v, want ErrInvalidSpec", opt, err)
		}
	}
}

func TestASwitchIsOneBranchAndTheTwoOptionsThatMakeItSafe(t *testing.T) {
	bad := map[string]Spec{
		"no revision":               {Repo: absentRepo, Profile: WriteLocal, Sub: "switch", Opts: switchOpts},
		"two revisions":             {Repo: absentRepo, Profile: WriteLocal, Sub: "switch", Opts: switchOpts, Revs: []string{"a", "b"}},
		"a path":                    {Repo: absentRepo, Profile: WriteLocal, Sub: "switch", Opts: switchOpts, Revs: []string{"a"}, Paths: []string{"README"}},
		"HEAD":                      switchSpec("HEAD", switchOpts...),
		"the previous branch":       switchSpec("-", switchOpts...),
		"a range":                   switchSpec("a..b", switchOpts...),
		"the reflog":                switchSpec("main@{1}", switchOpts...),
		"HEAD again":                switchSpec("@", switchOpts...),
		"a name with a space":       switchSpec("a b", switchOpts...),
		"a name ending in .lock":    switchSpec("a.lock", switchOpts...),
		"a name with a control":     switchSpec("a\x1bb", switchOpts...),
		"a name with a bidi mark":   switchSpec("a\u202eb", switchOpts...),
		"no --no-guess":             switchSpec("main", "--no-overwrite-ignore"),
		"no --no-overwrite-ignore":  switchSpec("main", "--no-guess"),
		"neither option":            switchSpec("main"),
		"a name that is not UTF-8":  switchSpec("a\xffb", switchOpts...),
		"a name of 300 bytes":       switchSpec(strings.Repeat("x", 300), switchOpts...),
		"a leading slash":           switchSpec("/main", switchOpts...),
		"a ref name with a colon":   switchSpec("a:b", switchOpts...),
		"a ref name with a pattern": switchSpec("a*", switchOpts...),
	}
	for name, s := range bad {
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want ErrInvalidSpec", name, err)
		}
	}
	good := map[string]string{
		"a plain name":     "main",
		"a slash":          "feature/x",
		"a leading dash":   "-x",
		"a pathspec-ish":   "README",
		"a directory name": "src",
		"a dotted name":    "v1.2",
		"non-ASCII":        "fonctionnalité",
	}
	for name, branch := range good {
		if err := switchSpec(branch, switchOpts...).validate(); err != nil {
			t.Errorf("%s (%q): %v", name, branch, err)
		}
		if !SwitchableBranch(branch) {
			t.Errorf("%s (%q) is not a switchable branch", name, branch)
		}
	}
}

// A name that starts with a dash is carried after --end-of-options, so git reads it as the name.
func TestASwitchNameWithALeadingDashIsLiteral(t *testing.T) {
	r := gitrepo.New(t)
	r.Git("update-ref", "refs/heads/-x", "HEAD")
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: WriteLocal, Sub: "switch", Opts: switchOpts, Revs: []string{"-x"}})
	if err != nil {
		t.Fatalf("switch -x: %v\n%s", err, res.Stderr)
	}
	if head := r.Git("symbolic-ref", "HEAD"); head != "refs/heads/-x" {
		t.Errorf("HEAD = %q, want refs/heads/-x", head)
	}
}

// A branch named like a file never restores the file: `git switch` reads no pathspec.
func TestASwitchToABranchNamedLikeAModifiedFileLeavesTheFileAlone(t *testing.T) {
	r := gitrepo.New(t)
	r.Git("branch", "README")
	r.WriteFile("README.md", "# repo\nlocal edit\n")
	r.Git("branch", "README.md")
	before := r.Git("show", ":README.md")
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: WriteLocal, Sub: "switch", Opts: switchOpts, Revs: []string{"README.md"}})
	if err != nil {
		t.Fatalf("switch README.md: %v\n%s", err, res.Stderr)
	}
	if head := r.Git("symbolic-ref", "HEAD"); head != "refs/heads/README.md" {
		t.Errorf("HEAD = %q", head)
	}
	if got := r.Git("show", ":README.md"); got != before {
		t.Error("the index changed")
	}
	if got := readFile(t, r.Path("README.md")); got != "# repo\nlocal edit\n" {
		t.Errorf("the file was restored or changed: %q", got)
	}
}

// With only a remote branch of that name, --no-guess makes git refuse and create nothing; without it git
// creates a tracking branch by guessing (the control).
func TestASwitchNeverGuessesARemoteBranch(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	control := gitrepo.WithRemotes(t)
	for _, repo := range []*gitrepo.Repo{r, control} {
		repo.Remotes["origin"].Git("branch", "newbranch", "main")
		repo.Git("fetch", "-q", "origin")
	}
	_, err := Run(t.Context(), Spec{Repo: r.Root, Profile: WriteLocal, Sub: "switch", Opts: switchOpts, Revs: []string{"newbranch"}})
	if err == nil {
		t.Fatal("a switch to a name that is only a remote branch succeeded")
	}
	if got := r.Try("rev-parse", "--verify", "--quiet", "refs/heads/newbranch"); got.Err == nil {
		t.Error("a local branch was created by guessing")
	}
	// the control: plain git guesses
	if out := control.Try("switch", "newbranch"); out.Err != nil {
		t.Fatalf("control: %v\n%s", out.Err, out.Stderr)
	}
	if got := control.Try("rev-parse", "--verify", "--quiet", "refs/heads/newbranch"); got.Err != nil {
		t.Error("control: plain git created no branch, so the test proves nothing")
	}
}

// An ignored file the target tracks is never replaced: git refuses. Plain git replaces it (the control).
func TestASwitchNeverOverwritesAnIgnoredFile(t *testing.T) {
	build := func() *gitrepo.Repo {
		r := gitrepo.New(t)
		r.Git("switch", "-q", "--create", "feat")
		r.CommitFile("ign", "tracked on feat\n", "track ign")
		r.Git("switch", "-q", "main")
		r.WriteFile(".git/info/exclude", "ign\n")
		r.WriteFile("ign", "mine, ignored\n")
		return r
	}
	r, control := build(), build()
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: WriteLocal, Sub: "switch", Opts: switchOpts, Revs: []string{"feat"}})
	if err == nil {
		t.Fatalf("the switch replaced an ignored file\n%s", res.Stdout)
	}
	if got := readFile(t, r.Path("ign")); got != "mine, ignored\n" {
		t.Errorf("the ignored file changed: %q", got)
	}
	if head := r.Git("symbolic-ref", "HEAD"); head != "refs/heads/main" {
		t.Errorf("HEAD moved to %q", head)
	}
	// the control
	if out := control.Try("switch", "feat"); out.Err != nil {
		t.Fatalf("control: %v\n%s", out.Err, out.Stderr)
	}
	if got := readFile(t, control.Path("ign")); got != "tracked on feat\n" {
		t.Errorf("control: plain git did not replace the ignored file (%q), so the test proves nothing", got)
	}
}

// The machine's own git takes --no-guess and --no-overwrite-ignore for a switch (they exist since 2.23). It is
// proved by running them, not by reading `switch -h`: git 2.32.7 lists them as `--guess` and `--overwrite-ignore`
// (the `--[no-]` form of the help came later), and the test failed on the minimum git for that alone (DEVDESK-1057).
// The control is a misspelled option, which the same git refuses.
func TestGitSwitchKnowsTheTwoOptionsTheViewPasses(t *testing.T) {
	r := gitrepo.New(t)
	r.Git("branch", "feat")
	if out := r.Try("switch", "--no-guess", "--no-overwrite-ignore", "feat"); out.Err != nil {
		t.Errorf("`git switch --no-guess --no-overwrite-ignore` is refused: %v\n%s", out.Err, out.Stderr)
	}
	if out := r.Try("switch", "--no-guss", "main"); out.Err == nil {
		t.Error("control: git took a misspelled option, so the run above proves nothing")
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// checkSwitch refuses a creation by name on its own, whatever the closed list of options says: the list may one
// day take the form for another story, and this check has to be changed with it.
func TestCheckSwitchRefusesEveryFormThatCreatesABranch(t *testing.T) {
	for _, opt := range []string{"--create=x", "-c", "-C", "--force-create=x"} {
		s := switchSpec("main", append([]string{opt}, switchOpts...)...)
		if err := checkSwitch(s); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v", opt, err)
		}
	}
	if err := checkSwitch(switchSpec("main", switchOpts...)); err != nil {
		t.Errorf("the switch of the view: %v", err)
	}
}
