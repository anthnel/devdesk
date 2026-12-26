package gitview

import (
	"io"
	"log"
	"os"
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The tests read real repositories the harness makes, with the environment of the process as
// the harness isolates it. The hooks of a commit are probed as on Linux whatever the machine is:
// the tests stand the view on the platform of the writes (linux, SwapPlatformForTest), and the
// probe is the other half of that platform (DEVDESK-1057: on macOS every commit test found N
// greyed with "Cannot tell which hooks a commit would run"). A test of the platform's greying sets
// m.reads.platform itself, which the probe does not decide.
func TestMain(m *testing.M) {
	log.SetOutput(io.Discard)
	restore := gitread.SwapHooksPlatformForTest()
	code := gitrepo.RunIsolated(m)
	restore()
	os.Exit(code)
}
