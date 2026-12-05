//go:build !windows

package gitexec

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func lowerTermGrace(t *testing.T) {
	t.Helper()
	old := termGrace
	termGrace = 200 * time.Millisecond
	t.Cleanup(func() { termGrace = old })
}

// processGone reports whether pid no longer runs. A zombie that nobody reaped (a container
// without an init) is gone: it executes nothing.
func processGone(pid int) bool {
	if b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
		// the state is the field after the parenthesised name, which may hold spaces
		s := string(b)
		if i := strings.LastIndexByte(s, ')'); i >= 0 && i+2 < len(s) {
			return s[i+2] == 'Z' || s[i+2] == 'X'
		}
		return false
	} else if os.IsNotExist(err) {
		return true
	}
	return syscall.Kill(pid, 0) == syscall.ESRCH
}

// killForTest ends a helper a failed test left behind: a test that fails must not leave a
// process that sleeps for a minute.
func killForTest(pid int) { _ = syscall.Kill(pid, syscall.SIGKILL) }
