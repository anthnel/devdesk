//go:build !windows

package gitexec

import (
	"os"
	"syscall"
)

// openTrace opens the trace file of a commit for reading, and only when it is the regular file git made: a hook runs with
// the path in its environment and can replace the file with a FIFO (an open would wait for ever) or a link to something
// else. The open follows no link and does not block, and the descriptor is judged (a regular file of this user with one
// name) before anything is read from it.
func openTrace(path string) (*os.File, bool) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(fd), path)
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Getuid() || uint64(st.Nlink) != 1 { //nolint:unconvert // Nlink is a different width on each system
		_ = f.Close()
		return nil, false
	}
	return f, true
}
