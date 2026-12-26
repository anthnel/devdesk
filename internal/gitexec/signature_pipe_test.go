package gitexec

import (
	"context"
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

// A profile that is not Commit points the programs of the signature formats at a path that
// holds nothing (`noSignatureProgram`), so none runs. It used to be `false`, a program found on
// the PATH: in a repository that verifies SSH signatures (`gpg.format=ssh` and an allowed-signers
// file, a common setup) git started it for a format such as `%G?`, wrote the signed payload to
// its standard input and received SIGPIPE as `false` exited without reading it, so the read
// failed with "git log was ended by a signal (broken pipe)", every time with a payload larger
// than a pipe buffer and now and then with a small one. A program git cannot start is never
// written to: the signature has no verdict and the read answers.
func TestAReadOfAnSSHSignedCommitIsNeverEndedByBrokenPipe(t *testing.T) {
	skip.OnWindows(t, "the signal is a POSIX one")
	// the repository verifies SSH signatures (`gpg.format=ssh`): git 2.32 refuses the setting and every read with it
	// ("unsupported value for gpg.format: ssh"), so the read cannot meet the signature (DEVDESK-1057)
	skipBefore(t, sshSigningSince, "gpg.format=ssh")
	for _, size := range []int{1 << 20, 16} {
		for i := 0; i < 20; i++ {
			r := gitrepo.New(t)
			hash := sshSignedCommit(t, r, size)
			s := at(r, Read, "log", "-1", "--format=%G?")
			s.Revs = []string{hash}
			res, err := Run(context.Background(), s)
			if err != nil {
				t.Fatalf("a payload of %d bytes: Run = %v\n%s", size, err, res.Stderr)
			}
			// git grades a signature its program could not verify as bad (B) here; none (N) or an error (E)
			// are as honest. What it must never say is that it is good
			if got := strings.TrimSpace(res.Stdout); got != "B" && got != "N" && got != "E" {
				t.Fatalf("grade %q: a signature that no program verified must not read as a good one", got)
			}
		}
	}
}

// The same holds for the other two programs, in a repository that names them, and for the
// formats the executor does not set: none of them runs and none of them is written to.
func TestNoProgramOfASignatureFormatIsASearchedProgram(t *testing.T) {
	for p := Read; p <= Network; p++ {
		cfg, _ := profileConfig(p, "/hooks", nil)
		for _, key := range []string{"gpg.program", "gpg.openpgp.program", "gpg.x509.program", "gpg.ssh.program"} {
			got := lookup(cfg, key)
			if len(got) != 1 || !strings.HasPrefix(got[0], "/hooks/") || got[0] == "false" {
				t.Errorf("%s: %s = %q, want an absolute path nothing is at", p, key, got)
			}
			if _, err := os.Lstat(got[0]); err == nil {
				t.Errorf("%s: %s = %q exists: it must be a path no file is at", p, key, got[0])
			}
		}
	}
}
