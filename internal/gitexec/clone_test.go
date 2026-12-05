package gitexec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// cloneTarget is a path that does not exist, under a directory the harness registered.
func cloneTarget(t *testing.T) string {
	t.Helper()
	return filepath.Join(gitrepo.NotARepository(t), "clone")
}

func TestCloneMakesTheRepository(t *testing.T) {
	src := newRepo(t)
	dir := cloneTarget(t)

	res, err := Clone(t.Context(), CloneSpec{URL: src.Root, Dir: dir})
	if err != nil {
		t.Fatalf("Clone: %v\n%s", err, res.Stderr)
	}
	loc, err := Locate(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	sameFile(t, loc.Top, dir)
	if got, err := Run(t.Context(), Spec{Repo: dir, Profile: Read, Sub: "rev-parse", Opts: []string{"--verify"}, Revs: []string{"HEAD"}}); err != nil || strings.TrimSpace(got.Stdout) != src.Head() {
		t.Errorf("HEAD = %q, %v; want the source's %s", got.Stdout, err, src.Head())
	}
	if res.Elapsed <= 0 {
		t.Errorf("Elapsed = %v", res.Elapsed)
	}
}

func TestCloneRefusesWhatItCannotBuild(t *testing.T) {
	dir := cloneTarget(t)
	for name, c := range map[string]CloneSpec{
		"no URL":             {Dir: dir},
		"a relative target":  {URL: "x", Dir: "clone"},
		"a NUL in the URL":   {URL: "a\x00b", Dir: dir},
		"a negative timeout": {URL: "x", Dir: dir, Timeout: -1},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Clone(t.Context(), c); !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("err = %v, want ErrInvalidSpec", err)
			}
		})
	}
}

// A failure is an *ExitError with git's last line.
func TestAFailedCloneNamesGitsReason(t *testing.T) {
	missing := filepath.Join(gitrepo.NotARepository(t), "no-such-source")
	res, err := Clone(t.Context(), CloneSpec{URL: missing, Dir: cloneTarget(t)})
	var ee *ExitError
	if !errors.As(err, &ee) || ee.Sub != "clone" || !strings.Contains(strings.ToLower(ee.Detail), "repository") {
		t.Fatalf("err = %v (stderr %q), want an ExitError of clone that names the repository", err, res.Stderr)
	}
}

// What a clone is given as the source is what it clones, never an option: no program starts
// and nothing is written.
func TestCloneTakesTheURLAsAnOperandWhateverItStartsWith(t *testing.T) {
	skip.OnWindows(t, "the program is a POSIX shell script")
	prog := gitrepo.NewSentinel(t)
	out := filepath.Join(t.TempDir(), "written")
	for _, url := range []string{"--upload-pack=" + prog.Script(), "--output=" + out, "-c core.fsmonitor=" + prog.Script()} {
		if _, err := Clone(t.Context(), CloneSpec{URL: url, Dir: cloneTarget(t)}); err == nil {
			t.Errorf("a clone of %q succeeded", url)
		}
	}
	prog.NoSentinel(t)
	if _, err := os.Stat(out); err == nil {
		t.Error("an option wrote a file")
	}
}

// The control: git started raw with the option the URL spells starts the program.
func TestTheUploadPackOptionStartsAProgramWhenGitReadsItAsAnOption(t *testing.T) {
	skip.OnWindows(t, "the program is a POSIX shell script")
	src := newRepo(t)
	prog := gitrepo.NewSentinel(t)
	src.Try("clone", "--upload-pack="+prog.Script(), "--", src.Root, filepath.Join(t.TempDir(), "x"))
	prog.SentinelExists(t)
}

// A hook a template of the user's copies into the new repository does not run during the
// checkout (post-checkout is the one a clone reaches), and a file system monitor or a
// submodule recursion the user's configuration asks for neither. The raw clone is the control.
func TestCloneRunsNoHookOfATemplate(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	prog := gitrepo.NewSentinel(t)
	templates := filepath.Join(t.TempDir(), "templates")
	mkdirs(t, filepath.Join(templates, "hooks"))
	if err := os.WriteFile(filepath.Join(templates, "hooks", "post-checkout"), []byte(prog.ScriptText()), 0o755); err != nil {
		t.Fatal(err)
	}
	useGlobalConfig(t, "[init]\n\ttemplateDir = "+filepath.ToSlash(templates)+"\n")
	src := newRepo(t)

	// control: the same clone, run raw with the same home
	raw := rawGit(t, "clone", "--quiet", "--", src.Root, filepath.Join(t.TempDir(), "raw"))
	if raw != nil {
		t.Fatalf("the control clone failed: %v", raw)
	}
	prog.SentinelExists(t)
	prog.Reset()

	if _, err := Clone(t.Context(), CloneSpec{URL: src.Root, Dir: cloneTarget(t)}); err != nil {
		t.Fatal(err)
	}
	prog.NoSentinel(t)
}

// The user's own credential helpers are kept (that is the point of the Network switches), and
// the askpass of their configuration is not: an empty GIT_ASKPASS beats core.askPass.
func TestCloneKeepsTheUsersHelperAndNeverStartsAnAskpass(t *testing.T) {
	skip.OnWindows(t, "the programs are POSIX shell scripts")
	helper, askpass := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
	useGlobalConfig(t, "[credential]\n\thelper = "+helper.Script()+"\n[core]\n\taskPass = "+askpass.Script()+"\n")
	url := unauthorizedServer(t)

	if err := rawGit(t, "clone", "--quiet", "--", url, filepath.Join(t.TempDir(), "raw")); err == nil {
		t.Fatal("the control clone of a server that refuses everything succeeded")
	}
	helper.SentinelExists(t)
	askpass.SentinelExists(t)
	helper.Reset()
	askpass.Reset()

	if _, err := Clone(t.Context(), CloneSpec{URL: url, Dir: cloneTarget(t)}); err == nil {
		t.Fatal("a clone of a server that refuses everything succeeded")
	}
	helper.SentinelExists(t)
	askpass.NoSentinel(t)
}

// The token goes as a header of the environment, never in the argument list; a clone has no
// repository configuration to rewrite the URL.
func TestACloneOffersTheTokenAsAHeader(t *testing.T) {
	f := newForge(t)
	sp := spyOnGit(t)

	_, _ = Clone(t.Context(), CloneSpec{URL: f.url + "/repo.git", Dir: cloneTarget(t), Token: testToken})

	if !slices.Contains(f.requests(), basic(testToken)) {
		t.Errorf("the forge saw %q, want the header", f.requests())
	}
	if argv, env := sp.holds(testToken); argv || env {
		t.Errorf("the raw token is in what was started: argv %v, environment %v", argv, env)
	}
	if argv, _ := sp.holds(basic(testToken)); argv {
		t.Error("the header is in an argument list")
	}
}

// A clone is not aimed by the environment of the process that started DevDesk, nor by the
// repository the target lies in.
func TestCloneIgnoresGitDirAndTheEnclosingRepository(t *testing.T) {
	src, outer, other := newRepo(t), newRepo(t), newRepo(t)
	t.Setenv("GIT_DIR", other.GitDir)
	t.Setenv("GIT_WORK_TREE", other.Root)
	dir := filepath.Join(outer.Root, "vendored", "clone")

	if res, err := Clone(t.Context(), CloneSpec{URL: src.Root, Dir: dir}); err != nil {
		t.Fatalf("Clone: %v\n%s", err, res.Stderr)
	}
	loc, err := Locate(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	sameFile(t, loc.Top, dir)
}

func TestACancelledCloneEndsWithTheContext(t *testing.T) {
	src := newRepo(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Clone(ctx, CloneSpec{URL: src.Root, Dir: cloneTarget(t)}); err == nil {
		t.Error("a clone under a cancelled context succeeded")
	}
}
