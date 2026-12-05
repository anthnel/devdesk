//go:build windows

package gitexec

import (
	"testing"

	"golang.org/x/sys/windows"
)

func lowerTermGrace(*testing.T) {}

// processGone reports whether pid no longer runs: it cannot be opened, or it has an exit code.
func processGone(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)) //nolint:gosec // a pid
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h) //nolint:errcheck // a handle opened by the test
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code != 259 // STILL_ACTIVE
}

// killForTest ends a helper a failed test left behind.
func killForTest(pid int) {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid)) //nolint:gosec // a pid
	if err != nil {
		return
	}
	_ = windows.TerminateProcess(h, 1)
	_ = windows.CloseHandle(h)
}
