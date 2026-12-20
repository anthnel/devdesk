package gitrepo

import (
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// The test binary doubles as the fake `git` of TestTheSuiteSkipsWhenGitCannotBeUsed
// (fakecli, never a copy of the binary or a script). It does not isolate the process like RunIsolated (the tests of the
// isolation read the real environment), but a gpg a test starts without a GPGHome of its own must never find the user's
// keyring or start an agent there: the process gets a gpg home of its own, ended with the run.
func TestMain(m *testing.M) {
	if home, err := os.MkdirTemp("", "dd-gnupg-"); err == nil {
		_ = os.Chmod(home, 0o700)
		_ = os.Setenv("GNUPGHOME", home)
		_ = os.Unsetenv("DBUS_SESSION_BUS_ADDRESS")
		code := fakecli.Main(m)
		if p, err := exec.LookPath("gpgconf"); err == nil {
			_ = exec.Command(p, "--homedir", home, "--kill", "gpg-agent").Run() //nolint:gosec // gpgconf, ending an agent this run may have started
		}
		_ = os.RemoveAll(home)
		os.Exit(code)
	}
	fmt.Fprintln(os.Stderr, "gitrepo: no temporary gpg home")
	os.Exit(1)
}
