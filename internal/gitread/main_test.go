package gitread

import (
	"os"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The tests run the reads on real repositories and leave the environment of the process as
// the harness isolates it.
func TestMain(m *testing.M) { os.Exit(gitrepo.RunIsolated(m)) }
