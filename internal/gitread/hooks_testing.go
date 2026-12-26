package gitread

import "testing"

// SwapHooksPlatformForTest makes the probe of the hooks (hooksGOOS) run as it does where a push exists (Linux),
// whatever the machine is, and returns the function that puts the real platform back. It is the other half of
// standing the view on Linux (gitview's linux(m) and SwapPlatformForTest), called by the tests themselves (the
// TestMain of gitview) and never by production code (engineguard, TestAGitWriteIsStartedFromOneCallSite): a test
// that drives a commit must have the hooks of that commit probed as on Linux too, or N is greyed with "Cannot tell which hooks a commit would
// run" on macOS and Windows (DEVDESK-1057). It panics outside a test binary. The seam is global: a test that
// uses it does not call t.Parallel.
func SwapHooksPlatformForTest() (restore func()) {
	if !testing.Testing() {
		panic("gitread: SwapHooksPlatformForTest outside a test")
	}
	previous := hooksGOOS
	hooksGOOS = "linux"
	return func() { hooksGOOS = previous }
}
