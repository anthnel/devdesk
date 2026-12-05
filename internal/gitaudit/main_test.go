package gitaudit

import (
	"os"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The audit starts git through gitexec, so the process is isolated the way the harness
// isolates its own commands: no global file of the machine is read.
func TestMain(m *testing.M) { os.Exit(gitrepo.RunIsolated(m)) }
