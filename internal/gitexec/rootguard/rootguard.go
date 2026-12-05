// Package rootguard is the run-time half of guard GX-2 (DEVDESK-900): in a test binary, a
// git command may only be aimed at a repository the test harness made. gitexec.Run calls
// Check first, and a path no factory of internal/testutil/gitrepo created (the DevDesk
// checkout, a real repository of the developer, a directory that merely exists) panics with
// the identifier DEVDESK-GG before any process is started, as engineguard.Check does for the
// engines (DEVDESK-799) and the signal guard of internal/ports does (DEVDESK-708).
//
// The package exists because the two sides cannot import each other: gitexec is production
// code and cannot import the harness, and the harness cannot import gitexec, since the tests
// of gitexec import the harness (an import cycle). Both import this leaf, which holds one
// function and the standard library only: the harness installs its registry from an init
// (gitrepo.Allowed), gitexec asks.
package rootguard

import (
	"fmt"
	"sync/atomic"
	"testing"
)

// underTest is a seam of the tests of this package.
var underTest = testing.Testing

// source says whether an absolute path is a repository root the harness made, or lies under
// one. It is nil until a harness installs it.
var current atomic.Pointer[func(path string) bool]

// SetSource installs the registry Check reads and returns the function that puts the previous
// one back. It is reserved to test binaries: anywhere else it panics, so no production path
// can widen what a test is allowed to touch. It is global state and does not combine with
// t.Parallel across tests that swap it (the harness installs it once, from an init).
func SetSource(allowed func(path string) bool) (restore func()) {
	if !underTest() {
		panic("rootguard: DEVDESK-GG: SetSource is reserved to test binaries")
	}
	if allowed == nil {
		panic("rootguard: DEVDESK-GG: SetSource needs a registry: a nil one would disarm the guard")
	}
	previous := current.Swap(&allowed)
	return func() { current.Store(previous) }
}

// Check refuses, in a test binary, a repository the harness did not make. Outside a test
// binary it does nothing. It panics rather than return an error: an error would be shown as
// an ordinary failed command and a test that expects a failure could pass, leaving the guard
// silent. With no registry installed (a test binary that does not import the harness) every
// path is refused: the guard fails closed.
func Check(repo string) {
	if !underTest() {
		return
	}
	if allowed := current.Load(); allowed != nil && (*allowed)(repo) {
		return
	}
	panic(refusal(repo, current.Load() != nil))
}

func refusal(repo string, haveRegistry bool) string {
	why := "no registry of the harness is installed in this test binary"
	if haveRegistry {
		why = "no factory of the harness created it"
	}
	return fmt.Sprintf("gitexec: DEVDESK-GG (GX-2): a test ran git on %q, but %s: "+
		"create the repository with internal/testutil/gitrepo (New, Empty, Clone...), never aim git at an "+
		"existing directory; see docs/architecture/git-graph.md, \"Guards\"", repo, why)
}
