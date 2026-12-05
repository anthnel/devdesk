package git

import (
	"os"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// TestMain cuts every git subprocess of this package off from the machine's own
// git configuration. The code under test starts git through the executor, which
// builds its environment from the process's (minus the GIT_ variables) and so
// finds the home the harness gave the whole run (gitrepo.RunIsolated), which
// owns the isolation rules; the repositories of the tests carry their own.
//
// Without it the suite answered for the developer's ~/.gitconfig rather than
// for the code: a global `fetch.pruneTags = true` failed two tag tests locally
// while CI stayed green (DEVDESK-135). A behavior a configuration option
// changes gets its own test that sets the option on the repository.
//
// Nothing in this package writes under HOME, so sharing it across -count=N runs
// is harmless.
func TestMain(m *testing.M) {
	os.Exit(gitrepo.RunIsolated(m))
}
