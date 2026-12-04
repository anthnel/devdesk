// Package skip is the one place a test says it cannot run on a platform.
//
// A skip names its reason, in words a person can act on, and goes through a
// function of this package, so `grep -rn 'skip.OnWindows('` lists every test the
// Windows job does not run and why. A test that only fails on Windows because
// the code is not finished there does not skip: the failure is the signal.
//
// It imports testing and is meant to be imported from _test.go files only, so
// it never reaches the production binary.
package skip

import (
	"runtime"
	"strings"
	"testing"
)

// OnWindows skips the calling test on Windows. The reason says what cannot work
// there ("an executable is recognised by its extension"), never "does not work
// on Windows"; an empty reason fails the test, because a skip nobody can read
// hides a gap.
func OnWindows(t testing.TB, reason string) {
	t.Helper()
	onGOOS(t, runtime.GOOS, reason)
}

// tester is the part of testing.TB the helper uses, so a test can observe it.
type tester interface {
	Helper()
	Skip(args ...any)
	Fatal(args ...any)
}

// onGOOS is OnWindows with the platform as a parameter. The reason is checked on
// every platform, so a bad call fails on the Linux run too.
func onGOOS(t tester, goos, reason string) {
	t.Helper()
	if strings.TrimSpace(reason) == "" {
		t.Fatal("skip.OnWindows needs a reason: say what cannot run on Windows")
		return
	}
	if goos == "windows" {
		t.Skip("skipped on Windows: " + reason)
	}
}
