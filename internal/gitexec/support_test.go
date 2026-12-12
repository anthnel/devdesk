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
)

// The tests run Run on real repositories and leave the environment of the process as the
// harness isolates it (gitrepo.RunIsolated). Run drops the GIT_* variables the harness sets,
// so the user-level configuration a test needs is written to the home directory instead
// (useGlobalConfig).
func TestMain(m *testing.M) { os.Exit(gitrepo.RunIsolated(m)) }

// useGlobalConfig makes content the user's global git configuration for the test: a home
// directory of its own, which every spelling of the home variables points at.
func useGlobalConfig(t *testing.T, content string) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(content), 0o644); err != nil {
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
	if s.Sub == "check-ref-format" {
		// git takes the form of a branch name only as exactly three words: no delimiter (GG-28)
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

// runsTheHooksOfACommit lets the Commit profile run the hooks of the repository for the length of a test, the way GG-33a
// will: until then the profile turns them off (commitHooksOff), so a test of the process control that needs a commit
// that takes time, a hook that sleeps, asks for it. No test that proves what a hook may not do calls it. Global: no
// t.Parallel.
func runsTheHooksOfACommit(t *testing.T) {
	t.Helper()
	old := commitHooksOff
	commitHooksOff = false
	t.Cleanup(func() { commitHooksOff = old })
}
