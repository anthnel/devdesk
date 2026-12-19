package gitview

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/wslenv"
)

// The two doors the tests of the router need. Only F of the key table starts a write so far, so a
// test that wants a write to go through the router (admission, the registry, the end of the run
// after the view was dropped) starts one the way a story's key handler will. Both panic outside a
// test binary, as SwapStatusSlowAfterForTest does, and the guard of the one call site fails on a use
// of either in non-test code (TestAGitWriteIsStartedFromOneCallSite).

// StartWriteForTest is startWrite for a test of another package: it returns what a key handler of a
// story returns. It panics outside a test binary.
func StartWriteForTest(m Model, w Write) (tea.Model, tea.Cmd) {
	if !testing.Testing() {
		panic("gitview: StartWriteForTest is reserved for tests")
	}
	return m.startWrite(w)
}

// SwapPlatformForTest makes the views built from now on read the platform writes are allowed on
// (Linux, not WSL), whatever the machine is, and returns the function that restores the real one:
// a test of the machinery must not depend on D211's greying on the machine it runs on. It panics
// outside a test binary.
func SwapPlatformForTest() (restore func()) {
	if !testing.Testing() {
		panic("gitview: SwapPlatformForTest is reserved for tests")
	}
	previous := gitReads.platform
	gitReads.platform = func() (string, wslenv.Kind) { return "linux", wslenv.KindNone }
	return func() { gitReads.platform = previous }
}

// SwapOpClockForTest makes the elapsed time of a write (Write.Progress) read the given clock instead of the real one and
// returns the function that restores it, for the tests of the router, which repaint the line from its animation chain. It
// panics outside a test binary. The clock is global: no t.Parallel.
func SwapOpClockForTest(now func() time.Time) (restore func()) {
	if !testing.Testing() {
		panic("gitview: SwapOpClockForTest is reserved for tests")
	}
	previous := opNow
	opNow = now
	return func() { opNow = previous }
}
