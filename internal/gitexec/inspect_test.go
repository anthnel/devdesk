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

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// Inspect is the check every Run makes before its command, with the facts of the repository added:
// it must refuse exactly what Run refuses, and answer in ONE process.

// refusals are the directories and the repositories no check accepts as the one asked for: every
// one is refused by Run (the check before the command) and by Inspect (the same check, with the
// facts), whatever the command.
func refusals(t *testing.T) map[string]string {
	t.Helper()
	r := newRepo(t)
	neighbour := filepath.Join(r.Root, "neighbour")
	if err := os.Mkdir(neighbour, 0o755); err != nil {
		t.Fatal(err)
	}
	// a work tree that core.worktree moves elsewhere: git answers another top than the directory
	redirected := newRepo(t)
	redirected.SetConfig("core.worktree", filepath.Join(redirected.Root, "src"))
	return map[string]string{
		"a subdirectory":                            r.Path("src"),
		"the git directory of a work tree":          r.GitDir,
		"a directory with no repository of its own": neighbour,
		"a missing directory":                       filepath.Join(r.Root, "missing"),
		"a folder in no repository":                 gitrepo.NotARepository(t),
		"a work tree that core.worktree redirects":  redirected.Root,
	}
}

func TestInspectRefusesWhatRunRefuses(t *testing.T) {
	for name, dir := range refusals(t) {
		t.Run(name, func(t *testing.T) {
			_, err := Run(t.Context(), Spec{Repo: dir, Profile: Read, Sub: "status"})
			if !errors.Is(err, ErrWrongRepository) {
				t.Fatalf("control: Run err = %v, want ErrWrongRepository", err)
			}
			got, err := Inspect(t.Context(), dir)
			if !errors.Is(err, ErrWrongRepository) {
				t.Errorf("Inspect err = %v, want ErrWrongRepository", err)
			}
			if got != (Inspection{Elapsed: got.Elapsed, Processes: got.Processes}) {
				t.Errorf("a repository that was refused answered facts: %+v", got)
			}
			// the text is fixed: nothing git said, no path
			if err != nil && (strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "fatal")) {
				t.Errorf("the refusal says more than the sentence: %v", err)
			}
		})
	}
}

// The directory is compared by identity, as Run does: a link and a "..", the same directory.
func TestInspectComparesTheDirectoryByIdentity(t *testing.T) {
	r := newRepo(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(r.Root, link); err != nil {
		t.Skip("no symbolic links here:", err)
	}
	for _, dir := range []string{link, filepath.Join(r.Root, "src", "..")} {
		if _, err := Inspect(t.Context(), dir); err != nil {
			t.Errorf("%s: %v", dir, err)
		}
	}
}

// The kinds of repository are what the one command says of them, and each is one process.
func TestInspectAnswersWhatTheRepositoryIs(t *testing.T) {
	sup := gitrepo.WithSubmodule(t)
	wt := gitrepo.Worktree(t)
	tests := []struct {
		name      string
		root      string
		bare      bool
		shallow   bool
		linked    bool
		gitDirEnd string // the git directory ends with it, "" for none to check
	}{
		{"an ordinary repository", newRepo(t).Root, false, false, false, ".git"},
		{"an empty repository", gitrepo.Empty(t).Root, false, false, false, ".git"},
		{"an unborn branch", gitrepo.Unborn(t).Root, false, false, false, ".git"},
		{"a bare repository", gitrepo.Bare(t).Root, true, false, false, ""},
		{"a shallow clone", gitrepo.Shallow(t).Root, false, true, false, ".git"},
		{"a linked worktree", wt.Root, false, false, true, ""},
		{"the main work tree of linked ones", wt.Main.Root, false, false, false, ".git"},
		{"a submodule", sup.Submodules["libs/sub"].Root, false, false, false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := recordGit(t, nil)
			got, err := Inspect(t.Context(), tc.root)
			if err != nil {
				t.Fatal(err)
			}
			if got.Bare != tc.bare || got.Shallow != tc.shallow {
				t.Errorf("bare %v shallow %v, want %v %v", got.Bare, got.Shallow, tc.bare, tc.shallow)
			}
			if !filepath.IsAbs(got.GitDir) || got.CommonDir == "" {
				t.Errorf("git dir %q, common dir %q", got.GitDir, got.CommonDir)
			}
			if tc.gitDirEnd != "" && !strings.HasSuffix(filepath.ToSlash(got.GitDir), tc.gitDirEnd) {
				t.Errorf("git dir %q does not end with %q", got.GitDir, tc.gitDirEnd)
			}
			// the common directory is the git directory itself unless the work tree is a linked one
			common := got.CommonDir
			if !filepath.IsAbs(common) {
				common = filepath.Join(tc.root, common)
			}
			if same := sameDir(got.GitDir, common); same == tc.linked {
				t.Errorf("git dir %q and common dir %q: same = %v, linked = %v", got.GitDir, got.CommonDir, same, tc.linked)
			}
			if want := []string{"rev-parse"}; !slices.Equal(subsStarted(calls), want) {
				t.Errorf("started %v, want %v: one process", subsStarted(calls), want)
			}
			if got.Processes != 1 || got.Elapsed <= 0 {
				t.Errorf("Processes = %d, Elapsed = %v", got.Processes, got.Elapsed)
			}
		})
	}
}

// What Run asks first (the three-line check) and what Inspect asks are one command each: the only
// difference is the two facts the second adds, put before the top so that a bare repository, which
// fails on the top, has still answered them.
func TestInspectAsksOneRevParseUnderTheReadSwitches(t *testing.T) {
	r := newRepo(t)
	calls := recordGit(t, nil)
	if _, err := Inspect(t.Context(), r.Root); err != nil {
		t.Fatal(err)
	}
	var probes [][]string
	for _, a := range calls.all() {
		if len(a) != 1 || a[0] != "--version" {
			probes = append(probes, a)
		}
	}
	want := []string{"rev-parse", "--is-bare-repository", "--is-shallow-repository", "--absolute-git-dir", "--git-common-dir", "--show-toplevel"}
	if len(probes) != 1 || !slices.Equal(probes[0], want) {
		t.Errorf("started %v, want the one command %v", probes, want)
	}
}

// What the command says that is not the shape is refused with the sentence of a refusal, never a
// reading of it: a count of lines that is not the shape, a flag that is neither word, an empty path
// and a top that is not the directory.
func TestInspectRefusesAnAnswerThatIsNotTheShape(t *testing.T) {
	r := newRepo(t)
	for name, answer := range map[string]string{
		"a flag that is no boolean":    "false\nmaybe\n" + r.GitDir + "\n.git\n" + r.Root + "\n",
		"an empty git directory":       "false\nfalse\n\n.git\n" + r.Root + "\n",
		"an empty common directory":    "false\nfalse\n" + r.GitDir + "\n\n" + r.Root + "\n",
		"too few lines":                "false\nfalse\n" + r.GitDir + "\n",
		"too many lines":               "false\nfalse\n" + r.GitDir + "\n.git\n" + r.Root + "\nextra\n",
		"a bare answer of a work tree": "true\nfalse\n" + r.GitDir + "\n.git\n" + r.Root + "\n",
		"another top":                  "false\nfalse\n" + r.GitDir + "\n.git\n" + r.GitDir + "\n",
		"nothing":                      "",
	} {
		t.Run(name, func(t *testing.T) {
			recordGit(t, sayingForRevParse(t, answer))
			if _, err := Inspect(t.Context(), r.Root); !errors.Is(err, ErrWrongRepository) {
				t.Errorf("err = %v, want ErrWrongRepository", err)
			}
		})
	}
	// the control: the same helper with a whole answer is accepted, so the refusals above are the
	// shape and not the helper
	recordGit(t, sayingForRevParse(t, "false\ntrue\n"+r.GitDir+"\n.git\n"+r.Root+"\n"))
	got, err := Inspect(t.Context(), r.Root)
	if err != nil || got.Bare || !got.Shallow || got.CommonDir != ".git" || got.GitDir != r.GitDir {
		t.Errorf("a whole answer: %+v, %v", got, err)
	}
	// a bare answer stops before the top, which a bare repository cannot give
	bare := gitrepo.Bare(t)
	recordGit(t, sayingForRevParse(t, "true\nfalse\n"+bare.Root+"\n.\n"))
	if got, err := Inspect(t.Context(), bare.Root); err != nil || !got.Bare {
		t.Errorf("a bare answer: %+v, %v", got, err)
	}
}

// A text git prints about the repository is returned raw: the caller makes it drawable.
func TestInspectKeepsThePathsAsGitPrintedThem(t *testing.T) {
	r := newRepo(t)
	hostile := ".git\x1b[31m"
	recordGit(t, sayingForRevParse(t, "false\nfalse\n"+r.GitDir+"\n"+hostile+"\n"+r.Root+"\n"))
	got, err := Inspect(t.Context(), r.Root)
	if err != nil || got.CommonDir != hostile {
		t.Errorf("common dir %q (%v), want it as printed", got.CommonDir, err)
	}
}

func TestInspectIsRefusedBeforeAnythingStartsForASpecThatIsNotOne(t *testing.T) {
	for name, repo := range map[string]string{"relative": "repo", "empty": "", "a NUL": "/tmp/a\x00b"} {
		t.Run(name, func(t *testing.T) {
			calls := recordGit(t, nil)
			if _, err := Inspect(t.Context(), repo); !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("err = %v, want ErrInvalidSpec", err)
			}
			if n := calls.started(); n != 0 {
				t.Errorf("%d processes started", n)
			}
		})
	}
}

func TestInspectStopsWithItsContext(t *testing.T) {
	r := newRepo(t)
	calls := recordGit(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Inspect(ctx, r.Root); !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if n := calls.started(); n != 0 {
		t.Errorf("%d processes started for a context that had ended", n)
	}
}

// Inspect works on a git it knows the version of, like every command.
func TestInspectIsRefusedOnAGitBelowTheMinimum(t *testing.T) {
	r := newRepo(t)
	calls := recordGit(t, saying(t, "git version 2.30.2\n"))
	var tooOld ErrGitTooOld
	if _, err := Inspect(t.Context(), r.Root); !errors.As(err, &tooOld) {
		t.Fatalf("err = %v, want ErrGitTooOld", err)
	}
	if n := calls.started(); n != 1 {
		t.Errorf("%d processes were started, want the probe alone", n)
	}
}

// The check runs under the switches of the Read profile: a repository that names a program
// where git reads it (a file system monitor here) starts none from an Inspect.
func TestInspectStartsNoProgramOfTheRepository(t *testing.T) {
	r := newRepo(t)
	tr := r.Arm(gitrepo.FSMonitor)
	if _, err := Inspect(t.Context(), r.Root); err != nil {
		t.Fatal(err)
	}
	tr.NoSentinel(t)
}

// sayingForRevParse answers the `rev-parse` of the check with the text and leaves `git --version`
// to the real git, so the floor is judged on the machine's git.
func sayingForRevParse(t *testing.T, text string) func(context.Context, ...string) *exec.Cmd {
	t.Helper()
	t.Setenv(helperModeEnv, modePrintExit)
	t.Setenv(helperOutEnv, text)
	return func(ctx context.Context, args ...string) *exec.Cmd {
		if len(args) == 1 && args[0] == "--version" {
			return exec.CommandContext(ctx, "git", args...) //nolint:gosec // the probe of the real git, in a test
		}
		return exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGitexecHelper$") //nolint:gosec // the test binary itself
	}
}
