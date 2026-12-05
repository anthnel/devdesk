package gitrepo

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec/rootguard"
)

// GX-2: importing the harness installs its registry in the run-time guard of the git executor
// (rootguard), so a test that makes a repository can run git on it and on nothing else.
func TestTheRegistryFeedsTheGuardOfTheExecutor(t *testing.T) {
	r := New(t)
	check := func(path string) (text string) {
		defer func() {
			if v := recover(); v != nil {
				text, _ = v.(string)
			}
		}()
		rootguard.Check(path)
		return ""
	}
	if got := check(r.Root); got != "" {
		t.Errorf("a repository of the harness was refused: %s", got)
	}
	if got := check(r.Path("src")); got != "" {
		t.Errorf("a directory inside it was refused: %s", got)
	}
	if got := check(t.TempDir()); !strings.Contains(got, "DEVDESK-GG") {
		t.Errorf("a directory the harness did not make: %q, want a panic naming DEVDESK-GG", got)
	}
}
