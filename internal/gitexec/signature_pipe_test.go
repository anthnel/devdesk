package gitexec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// sshSignedCommit writes a commit whose signature header is an SSH one and whose message is
// `size` bytes long, in a repository that asks for SSH signatures to be checked against an
// (empty) allowed-signers file, and returns its hash. The size is what makes the signed payload
// bigger than a pipe buffer: git writes it to the program of the format and blocks until the
// program has read it or gone away.
func sshSignedCommit(t *testing.T, r *gitrepo.Repo, size int) string {
	t.Helper()
	allowed := filepath.Join(t.TempDir(), "allowed_signers")
	if err := os.WriteFile(allowed, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r.SetConfig("gpg.format", "ssh")
	r.SetConfig("gpg.ssh.allowedSignersFile", allowed)
	git := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...) //nolint:gosec // the harness's own object writing, isolated by r.Env()
		cmd.Dir = r.Root
		cmd.Env = r.Env()
		if stdin != "" {
			cmd.Stdin = strings.NewReader(stdin)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	tree, parent := git("", "rev-parse", "HEAD^{tree}"), git("", "rev-parse", "HEAD")
	body := fmt.Sprintf("tree %s\nparent %s\nauthor A <a@example.invalid> 1600000000 +0000\n"+
		"committer A <a@example.invalid> 1600000000 +0000\n"+
		"gpgsig -----BEGIN SSH SIGNATURE-----\n \n AAAA\n -----END SSH SIGNATURE-----\n\n%s\n",
		tree, parent, strings.Repeat("x", size))
	return git(body, "hash-object", "-t", "commit", "-w", "--stdin")
}

// KNOWN DEFECT, kept as a test so it is not forgotten: a profile that is not Commit sets
// `gpg.ssh.program` to `false` so that no program of the repository runs. In a repository that
// verifies SSH signatures (`gpg.format=ssh` and an allowed-signers file, a common setup), git
// does start that program for a signature format such as `%G?`, writes the signed payload to
// its standard input and, when the payload is larger than a pipe buffer, receives SIGPIPE as
// `false` exits without reading: the read fails with "git log was ended by a signal (broken
// pipe)" instead of answering that the signature cannot be verified. With a small payload the
// same happens now and then, depending on which process is scheduled first. When the profile
// is fixed this test must be turned around to expect the answer, not removed.
func TestKnownDefectAReadOfAnSSHSignedCommitIsEndedByBrokenPipe(t *testing.T) {
	skip.OnWindows(t, "the neutralizing program is the POSIX false and the signal is a POSIX one")
	r := gitrepo.New(t)
	hash := sshSignedCommit(t, r, 1<<20)
	s := at(r, Read, "log", "-1", "--format=%G?")
	s.Revs = []string{hash}
	_, err := Run(context.Background(), s)
	var exit *ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("Run = %v, want the defect: an ExitError ended by a signal (if the defect is fixed, expect a nil error and the grade, and rename this test)", err)
	}
	if exit.Signal != "broken pipe" {
		t.Fatalf("ExitError = %+v, want the signal %q", exit, "broken pipe")
	}
}
