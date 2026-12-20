package gitexec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// GG-34 (DEVDESK-936): the TestMain of this package is gitrepo.RunIsolated, so the process has the isolated gpg home and not the
// user's: a signing test that forgot to make its own would still never reach ~/.gnupg.
func TestTheProcessOfTheExecutorTestsNeverHasTheUsersGpgHome(t *testing.T) {
	home := os.Getenv("GNUPGHOME")
	if home == "" {
		t.Fatal("GNUPGHOME is not set in the test process")
	}
	tmp, _ := filepath.EvalSymlinks(os.TempDir())
	real, _ := filepath.EvalSymlinks(home)
	if !strings.HasPrefix(real, tmp+string(filepath.Separator)) {
		t.Errorf("GNUPGHOME = %q is not under the temporary directory %q", real, tmp)
	}
	if _, ok := os.LookupEnv("DBUS_SESSION_BUS_ADDRESS"); ok {
		t.Error("the session bus of the machine reached the test process")
	}
}
