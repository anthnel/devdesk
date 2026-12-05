package git

import (
	"os"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// TestMain cuts every git subprocess of this package off from the machine's own
// git configuration. Both sides inherit os.Environ — the test helpers through
// cLocaleEnv, the code under test through nonInteractiveEnv — so it is set once
// for the whole run, by the harness (gitrepo.RunIsolated), which owns the
// isolation rules.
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
