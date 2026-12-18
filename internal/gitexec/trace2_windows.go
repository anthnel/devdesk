//go:build windows

package gitexec

import "os"

// openTrace opens the trace file of a commit for reading when it is a regular file and not a link. The mode bits and the
// owner say nothing on Windows (the file is in a directory of the user's own temporary directory), so the check is the type.
func openTrace(path string) (*os.File, bool) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	f, err := os.Open(path) //nolint:gosec // the file is in the private directory Run made for this command
	if err != nil {
		return nil, false
	}
	return f, true
}
