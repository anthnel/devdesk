package gitlock

import (
	"os"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The tests read real repositories the harness makes, with the environment of the process as the
// harness isolates it.
func TestMain(m *testing.M) { os.Exit(gitrepo.RunIsolated(m)) }
