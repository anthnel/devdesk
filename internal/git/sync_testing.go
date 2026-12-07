package git

import "testing"

// SwapSyncStepForTest makes the sync call fn at each of its steps ("fetched", "ready", "merging") and
// returns the function that restores the real one. It panics outside a test binary. The step is global:
// a test that uses it does not call t.Parallel.
func SwapSyncStepForTest(fn func(step string)) (restore func()) {
	if !testing.Testing() {
		panic("git: SwapSyncStepForTest is reserved for tests")
	}
	previous := syncStep
	syncStep = fn
	return func() { syncStep = previous }
}
