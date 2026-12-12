package gitexec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// gitCalls is the journal of the git commands Run started: the arguments of each call to the
// one place that names the program (gitCommand), so a test shows what was started and what
// was not.
type gitCalls struct {
	mu   sync.Mutex
	argv [][]string
	cmds []*exec.Cmd
}

func (c *gitCalls) add(args []string, cmd *exec.Cmd) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.argv = append(c.argv, append([]string(nil), args...))
	c.cmds = append(c.cmds, cmd)
}

// all is the arguments of every command built: the probe builds one to find the binary, even
// when it then answers from memory, so a count of processes is started() below.
func (c *gitCalls) all() [][]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([][]string(nil), c.argv...)
}

// versionCalls counts the commands that asked git for its version and were started.
func (c *gitCalls) versionCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for i, a := range c.argv {
		if len(a) == 1 && a[0] == "--version" && c.cmds[i].Process != nil {
			n++
		}
	}
	return n
}

// started counts the commands that became a process.
func (c *gitCalls) started() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, cmd := range c.cmds {
		if cmd.Process != nil {
			n++
		}
	}
	return n
}

// recordGit records every command started through gitCommand. With as nil the real git runs;
// otherwise as builds the command that stands in for it.
func recordGit(t *testing.T, as func(ctx context.Context, args ...string) *exec.Cmd) *gitCalls {
	t.Helper()
	old := gitCommand
	c := &gitCalls{}
	gitCommand = func(ctx context.Context, args ...string) *exec.Cmd {
		var cmd *exec.Cmd
		if as != nil {
			cmd = as(ctx, args...)
		} else {
			cmd = old(ctx, args...)
		}
		c.add(args, cmd)
		return cmd
	}
	forgetVersions()
	t.Cleanup(func() {
		settleProbes(t) // a probe still running would write the cache the next test reads
		gitCommand = old
		forgetVersions()
	})
	return c
}

// saying makes the command say what `git --version` would: the test binary in its print mode.
func saying(t *testing.T, text string) func(context.Context, ...string) *exec.Cmd {
	t.Helper()
	t.Setenv(helperModeEnv, modePrint)
	t.Setenv(helperOutEnv, text)
	return func(ctx context.Context, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGitexecHelper$") //nolint:gosec // the test binary itself
	}
}

func v(major, minor, patch int) gitversion.Version {
	return gitversion.Version{Major: major, Minor: minor, Patch: patch}
}

// The executor does not run below the minimum: a git older than 2.32 ignores the settings the
// profiles hand over in GIT_CONFIG_COUNT (2.31) and the files GIT_CONFIG_GLOBAL and
// GIT_CONFIG_SYSTEM name (2.32), so the hardening would vanish and nothing would say so.
func TestRunRefusesAGitOlderThanTheMinimumBeforeStartingAnything(t *testing.T) {
	r := newRepo(t)
	for _, have := range []gitversion.Version{v(2, 31, 1), v(2, 30, 2), v(2, 17, 0), v(1, 9, 9), v(2, 31, 9)} {
		for _, p := range []Profile{Read, WriteLocal, Network, Commit} {
			t.Run(have.String()+"/"+p.String(), func(t *testing.T) {
				calls := recordGit(t, saying(t, "git version "+have.String()+"\n"))
				s := Spec{Repo: r.Root, Profile: p, Sub: map[Profile]string{Read: "log", WriteLocal: "add", Network: "ls-remote", Commit: "commit"}[p]}
				if p == WriteLocal {
					s.Paths = []string{"f"} // an add names what it stages (GG-31): the version is read after the Spec is judged
				}
				if p == Commit {
					s.Message = "m" // a commit carries its message (GG-32): the version is read after the Spec is judged
				}
				_, err := Run(t.Context(), s)
				var tooOld ErrGitTooOld
				if !errors.As(err, &tooOld) || tooOld.Have != have {
					t.Fatalf("err = %v, want ErrGitTooOld{%v}", err, have)
				}
				if n := calls.started(); n != 1 {
					t.Errorf("%d processes were started, want the probe alone", n)
				}
			})
		}
	}
}

// What git says about itself is the only source of the version: no field of a Spec carries one,
// so a caller that is wrong, stale or lying cannot disarm the floor or the dating of the forms
// (a git of 2.20 on the PATH and a Spec that says 2.45 was a bypass of the first version of this
// check). A field of the type gitversion.Version on either is what this test refuses.
func TestNoSpecCarriesAVersionOfGit(t *testing.T) {
	version := reflect.TypeOf(gitversion.Version{})
	for _, typ := range []reflect.Type{reflect.TypeOf(Spec{}), reflect.TypeOf(CloneSpec{})} {
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			if f.Type == version || f.Type == reflect.PointerTo(version) || strings.EqualFold(f.Name, "Git") {
				t.Errorf("%s.%s lets the caller say which git runs: the version is the probe's alone", typ.Name(), f.Name)
			}
		}
	}
}

// Version is the probe's answer, for the callers that want to show or use it (the availability of
// the view, gitread.LazyFetchRisk): the same one the executor judges on, asked once per binary.
func TestVersionIsWhatTheProbeRead(t *testing.T) {
	calls := recordGit(t, saying(t, "git version 2.39.5 (Apple Git-154)\n"))
	for range 2 {
		got, err := Version(t.Context())
		if err != nil || got != v(2, 39, 5) {
			t.Fatalf("Version = %v, %v", got, err)
		}
	}
	if n := calls.versionCalls(); n != 1 {
		t.Errorf("%d probes, want one", n)
	}
	recordGit(t, saying(t, "git version banana"))
	if _, err := Version(t.Context()); !errors.Is(err, ErrGitVersionUnreadable) {
		t.Errorf("Version of an unreadable answer: %v", err)
	}
	// a version below the minimum is still a version: the floor is the executor's to enforce
	recordGit(t, saying(t, "git version 2.20.0\n"))
	if got, err := Version(t.Context()); err != nil || got != v(2, 20, 0) {
		t.Errorf("Version = %v, %v", got, err)
	}
}

func TestTheFloorIsTheMinimumOfTheVersionPackageAndTheSentenceIsFixed(t *testing.T) {
	r := newRepo(t)
	recordGit(t, saying(t, "git version 2.30.2\n"))
	_, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "log"})
	want := "gitexec: git 2.30.2 is too old: git " + gitversion.Minimum.MajorMinor() + " or later is needed"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if strings.Contains(err.Error(), r.Root) {
		t.Errorf("the refusal names the repository: %v", err)
	}
	// the floor is the minimum and not a number of this file: a git of exactly the minimum passes it
	recordGit(t, saying(t, "git version "+gitversion.Minimum.String()+"\n"))
	if have, err := checkFloor(t.Context()); err != nil || have != gitversion.Minimum {
		t.Errorf("the minimum itself is refused: %v, %v", have, err)
	}
}

// A form git added after the minimum is refused, before anything starts, when the git is
// older than it: git would answer "unknown option" itself, but a form a git only knows by
// an abbreviation of another could be read as that one.
func TestAFormNewerThanTheGitIsRefusedBeforeStarting(t *testing.T) {
	r := newRepo(t)
	calls := recordGit(t, saying(t, "git version 2.34.1\n"))
	s := Spec{Repo: r.Root, Profile: Read, Sub: "worktree list", Opts: []string{"--porcelain", "-z"}}
	_, err := Run(t.Context(), s)
	var unsupported ErrUnsupportedByGit
	if !errors.As(err, &unsupported) {
		t.Fatalf("err = %v, want ErrUnsupportedByGit", err)
	}
	if unsupported.Needs != v(2, 36, 0) || unsupported.Have != v(2, 34, 1) || unsupported.Form != "worktree list -z" {
		t.Errorf("error = %+v", unsupported)
	}
	if n := calls.started(); n != 1 {
		t.Errorf("%d processes were started, want the probe alone", n)
	}
	want := "gitexec: worktree list -z needs git 2.36 or later (this git is 2.34.1)"
	if err.Error() != want {
		t.Errorf("text = %q, want %q", err.Error(), want)
	}
	if errors.Is(err, ErrInvalidSpec) {
		t.Error("a form that is too new for this git is not an invalid Spec: the view greys it")
	}
}

func TestAFormIsAdmittedFromTheVersionThatHasIt(t *testing.T) {
	zList := Spec{Profile: Read, Sub: "worktree list", Opts: []string{"--porcelain", "-z"}}
	for _, have := range []gitversion.Version{v(2, 36, 0), v(2, 36, 1), v(2, 47, 3)} {
		if err := zList.judge(have); err != nil {
			t.Errorf("git %v: refused: %v", have, err)
		}
	}
	for _, have := range []gitversion.Version{v(2, 32, 0), v(2, 35, 9)} {
		var unsupported ErrUnsupportedByGit
		if err := zList.judge(have); !errors.As(err, &unsupported) {
			t.Errorf("git %v: err = %v, want ErrUnsupportedByGit", have, err)
		}
	}
	// the plain form is older and runs on the minimum
	plain := Spec{Profile: Read, Sub: "worktree list", Opts: []string{"--porcelain"}}
	if err := plain.judge(gitversion.Minimum); err != nil {
		t.Errorf("the form without -z is refused on the minimum: %v", err)
	}
	// and on the real git of the machine, which is what the probe says
	r := newRepo(t)
	if have := gitrepo.GitVersion(t); have.AtLeast(v(2, 36, 0)) {
		if _, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "worktree list", Opts: []string{"--porcelain", "-z"}}); err != nil {
			t.Errorf("git %v: %v", have, err)
		}
	}
}

// With no version the executor asks git once and remembers the answer for the binary.
func TestTheVersionIsProbedOnceForTheBinary(t *testing.T) {
	r := newRepo(t)
	calls := recordGit(t, nil)
	for range 3 {
		mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "log", Opts: []string{"-n1"}})
	}
	if n := calls.versionCalls(); n != 1 {
		t.Errorf("git was asked for its version %d times over 3 runs, want once", n)
	}
	forgetVersions()
	mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "log", Opts: []string{"-n1"}})
	if n := calls.versionCalls(); n != 2 {
		t.Errorf("after the cache is forgotten the probe ran %d times in all, want 2", n)
	}
}

func TestTheProbeIsAskedBeforeAnyOtherCommand(t *testing.T) {
	r := newRepo(t)
	calls := recordGit(t, nil)
	mustRun(t, Spec{Repo: r.Root, Profile: Read, Sub: "log", Opts: []string{"-n1"}})
	all := calls.all()
	if len(all) == 0 || len(all[0]) != 1 || all[0][0] != "--version" {
		t.Fatalf("the first command is %q, want --version", all)
	}
}

// The version is the one the probe read, and what it read is judged like a caller's.
func TestAProbedVersionBelowTheMinimumIsRefused(t *testing.T) {
	r := newRepo(t)
	calls := recordGit(t, saying(t, "git version 2.30.2\n"))
	_, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "log"})
	var tooOld ErrGitTooOld
	if !errors.As(err, &tooOld) || tooOld.Have != v(2, 30, 2) {
		t.Fatalf("err = %v, want ErrGitTooOld{2.30.2}", err)
	}
	if n := calls.started(); n != 1 {
		t.Errorf("%d processes started, want the probe alone", n)
	}
}

func TestAProbedVersionIsJudgedForTheFormsToo(t *testing.T) {
	r := newRepo(t)
	recordGit(t, saying(t, "git version 2.34.1\n"))
	_, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "worktree list", Opts: []string{"-z"}})
	var unsupported ErrUnsupportedByGit
	if !errors.As(err, &unsupported) || unsupported.Have != v(2, 34, 1) {
		t.Fatalf("err = %v, want ErrUnsupportedByGit{have 2.34.1}", err)
	}
}

// Fail closed (decision D216): a version that cannot be read is not taken for the minimum, for any
// profile. The settings of the profile are what keeps a hook, a filter or a file system
// monitor of the repository from running, on a read as on a write, and only a git that is
// known to honour them may be given a command.
func TestAVersionThatCannotBeReadIsRefusedWhateverTheProfile(t *testing.T) {
	r := newRepo(t)
	for _, text := range []string{"", "git version banana", "git version", "2.x", "nothing to see\n", "git version 2.50.GIT"} {
		for _, p := range []Profile{Read, WriteLocal, Network, Commit} {
			t.Run(p.String()+"/"+text, func(t *testing.T) {
				calls := recordGit(t, saying(t, text))
				sub := map[Profile]string{Read: "log", WriteLocal: "add", Network: "ls-remote", Commit: "commit"}[p]
				spec := Spec{Repo: r.Root, Profile: p, Sub: sub}
				if p == WriteLocal {
					spec.Paths = []string{"f"} // an add names what it stages (GG-31): the version is read after the Spec is judged
				}
				if p == Commit {
					spec.Message = "m" // a commit carries its message (GG-32): the version is read after the Spec is judged
				}
				_, err := Run(t.Context(), spec)
				if !errors.Is(err, ErrGitVersionUnreadable) {
					t.Fatalf("err = %v, want ErrGitVersionUnreadable", err)
				}
				if errors.Is(err, ErrInvalidSpec) || errors.Is(err, ErrWrongRepository) {
					t.Errorf("an unreadable version is neither an invalid Spec nor a wrong repository: %v", err)
				}
				if n := calls.started(); n != 1 {
					t.Errorf("%d processes started, want the probe alone", n)
				}
				if strings.Contains(err.Error(), text) && text != "" {
					t.Errorf("the refusal quotes what git said: %v", err)
				}
			})
		}
	}
}

// An unreadable answer is not remembered: the next run asks again.
func TestAnUnreadableAnswerIsNotRemembered(t *testing.T) {
	r := newRepo(t)
	calls := recordGit(t, saying(t, "git version banana"))
	for range 2 {
		_, _ = Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "log"})
	}
	if n := calls.versionCalls(); n != 2 {
		t.Errorf("%d probes over 2 runs, want 2: a failure must not be cached", n)
	}
}

// A git that cannot be started at all is the same refusal, not "not a repository".
func TestAGitThatCannotBeStartedIsAnUnreadableVersion(t *testing.T) {
	r := newRepo(t)
	recordGit(t, func(ctx context.Context, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0]+".does-not-exist") //nolint:gosec // a path that is not there
	})
	_, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "log"})
	if !errors.Is(err, ErrGitVersionUnreadable) {
		t.Fatalf("err = %v, want ErrGitVersionUnreadable", err)
	}
}

// A Spec that is refused for its own sake is refused before the probe: the version is read
// for a command that is worth starting.
func TestAnInvalidSpecStartsNoProbe(t *testing.T) {
	calls := recordGit(t, nil)
	_, err := Run(t.Context(), Spec{Repo: absentRepo, Profile: Read, Sub: "difftool"})
	if !errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("err = %v", err)
	}
	if n := calls.started(); n != 0 {
		t.Errorf("%d processes were started", n)
	}
}

// The three entry points that are not a Run (Locate, Init and Clone) stand on the same floor:
// they set the same switches up, so a git that ignores them is refused the same way.
func TestLocateInitAndCloneAreRefusedOnAGitBelowTheMinimum(t *testing.T) {
	r := newRepo(t)
	empty := gitrepo.NotARepository(t)
	for name, call := range map[string]func() error{
		"Locate": func() error { _, err := Locate(t.Context(), r.Root); return err },
		"Init":   func() error { return Init(t.Context(), empty) },
		"Clone": func() error {
			_, err := Clone(t.Context(), CloneSpec{URL: r.Root, Dir: cloneTarget(t)})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			calls := recordGit(t, saying(t, "git version 2.30.2\n"))
			var tooOld ErrGitTooOld
			if err := call(); !errors.As(err, &tooOld) || tooOld.Have != v(2, 30, 2) {
				t.Fatalf("err = %v, want ErrGitTooOld{2.30.2}", err)
			}
			if n := calls.started(); n != 1 {
				t.Errorf("%d processes started, want the probe alone", n)
			}
		})
	}
	t.Run("an unreadable version", func(t *testing.T) {
		recordGit(t, saying(t, "git version banana"))
		if _, err := Locate(t.Context(), r.Root); !errors.Is(err, ErrGitVersionUnreadable) {
			t.Errorf("Locate: %v", err)
		}
		if err := Init(t.Context(), gitrepo.NotARepository(t)); !errors.Is(err, ErrGitVersionUnreadable) {
			t.Errorf("Init: %v", err)
		}
	})
}

// A context that has ended answers its own error, before the version of git is asked or judged.
func TestAnEndedContextIsAnsweredBeforeTheVersionIsJudged(t *testing.T) {
	r := newRepo(t)
	calls := recordGit(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Run(ctx, Spec{Repo: r.Root, Profile: Read, Sub: "worktree list", Opts: []string{"-z"}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if n := calls.started(); n != 0 {
		t.Errorf("%d processes started", n)
	}
}
