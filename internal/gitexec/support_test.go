package gitexec

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// The tests run Run on real repositories and leave the environment of the process as the
// harness isolates it (gitrepo.RunIsolated). Run drops the GIT_* variables the harness sets,
// so the user-level configuration a test needs is written to the home directory instead
// (useGlobalConfig).
func TestMain(m *testing.M) { os.Exit(gitrepo.RunIsolated(m)) }

// systemNeutral comes first in every global file useGlobalConfig writes. Run drops GIT_CONFIG_SYSTEM and
// GIT_CONFIG_NOSYSTEM with every GIT_* variable (env.go), so it reads the system file of the machine where the
// harness's own commands do not; the one of Git for Windows sets core.autocrlf=true, so a file Run checks out came
// back CRLF and the harness's status saw it modified (DEVDESK-1066). The global file beats the system one, and the
// content of the test comes after this line, so a test that sets the key still wins.
const systemNeutral = "[core]\n\tautocrlf = false\n"

// useGlobalConfig makes content the user's global git configuration for the test: a home
// directory of its own, which every spelling of the home variables points at.
func useGlobalConfig(t *testing.T, content string) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(systemNeutral+content), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME"} {
		t.Setenv(k, home)
	}
}

// unauthorizedServer answers every request with a 401 and returns its URL: git then asks
// for a credential, which is what starts a helper or an askpass program.
func unauthorizedServer(t *testing.T) string {
	t.Helper()
	t.Setenv("NO_PROXY", "127.0.0.1")
	t.Setenv("no_proxy", "127.0.0.1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="trap"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/repo.git"
}

// callerArgs is the raw git command a Spec stands for: what the code asked for, with
// nothing the executor adds.
func callerArgs(s Spec) []string {
	args := strings.Fields(s.Sub)
	args = append(args, s.Opts...)
	if s.Message != "" {
		// the raw control of a commit: the executor gives git the message by file, the raw command takes it as an
		// option, so that git does not stop at an editor before it takes the reference (GG-32)
		args = append(args, "--message="+s.Message)
	}
	if bareRevs[s.Sub] {
		// git takes the form of a branch name only as exactly three words (GG-28), and git before 2.43 takes no
		// `--end-of-options` in check-attr (DEVDESK-1057): no delimiter
		return append(args, s.Revs...)
	}
	if len(s.Revs) > 0 {
		args = append(args, "--end-of-options")
		args = append(args, s.Revs...)
	}
	if len(s.Paths) > 0 {
		args = append(args, "--")
		args = append(args, s.Paths...)
	}
	return args
}

func mustRun(t *testing.T, s Spec) Result {
	t.Helper()
	res, err := Run(context.Background(), s)
	if err != nil {
		t.Fatalf("Run(%s %s): %v\n%s", s.Profile, s.Sub, err, res.Stderr)
	}
	return res
}

// newRepo is a repository with history under the harness.
func newRepo(t *testing.T) *gitrepo.Repo {
	t.Helper()
	return gitrepo.New(t)
}

// rawGit runs git the way a user's shell would: with the environment of the test (the home
// useGlobalConfig made, so their configuration applies) and without the GIT_ variables the
// harness isolates the process with, which would name another global file. It is the control
// of a test that proves Run does not start what git started on its own.
func rawGit(t *testing.T, args ...string) error {
	t.Helper()
	cmd := exec.Command("git", args...)
	for _, e := range os.Environ() {
		if name, _, _ := strings.Cut(e, "="); !strings.HasPrefix(strings.ToUpper(name), "GIT_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	cmd.Dir = t.TempDir()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Logf("raw git %v: %v\n%s", args, err, out)
	}
	return err
}

// The system file of the machine does not decide the line endings of a test of Run: the value in force is the false of
// useGlobalConfig, a later scope than the system one of Git for Windows (core.autocrlf=true). On a machine with no system
// file the key would be unset without systemNeutral, so the test fails on Linux too when the line goes.
func TestRunOfATestSeesNoSystemLineEndingConversion(t *testing.T) {
	useGlobalConfig(t, committer)
	r := newRepo(t)
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "config", Opts: []string{"--list", "--show-scope", "-z"}})
	if err != nil {
		t.Fatal(err)
	}
	last := ""
	for _, entry := range strings.Split(res.Stdout, "\x00") {
		// -z with --show-scope: "<scope>\x00<key>\n<value>\x00"
		if key, value, ok := strings.Cut(entry, "\n"); ok && strings.EqualFold(key, "core.autocrlf") {
			last = value
		}
	}
	if last != "false" {
		t.Errorf("core.autocrlf in force under Run = %q, want false: the machine's system file reaches the tests of Run", last)
	}
}

// skipNoSentinel skips a test whose positive control is a sentinel hook: gitrepo.NewSentinel skips every subtest on
// Windows, so the control never fires and the parent would fail for want of it, not for anything the executor did.
func skipNoSentinel(t *testing.T) {
	t.Helper()
	skip.OnWindows(t, "no sentinel trap is armed on Windows: its scripts are POSIX shell and how each vector starts them through Git for Windows is not measured (gitrepo windowsReason)")
}
