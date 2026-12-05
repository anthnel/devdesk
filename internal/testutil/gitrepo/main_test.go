package gitrepo

import (
	"os"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// The test binary doubles as the fake `git` of TestTheSuiteSkipsWhenGitCannotBeUsed
// (fakecli, never a copy of the binary or a script).
func TestMain(m *testing.M) { os.Exit(fakecli.Main(m)) }
