package gitgraph

import (
	"os"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The agreement test of the tracking decision (track_agree_test.go) runs the reads of gitread and the real git on
// repositories of the harness, so the process environment is the harness's.
func TestMain(m *testing.M) { os.Exit(gitrepo.RunIsolated(m)) }
