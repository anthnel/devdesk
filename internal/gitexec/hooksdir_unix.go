//go:build !windows

package gitexec

import (
	"os"
	"syscall"
)

// privateAndOurs reports whether a directory is mode 0700 and owned by this user.
func privateAndOurs(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && fi.Mode().Perm() == 0o700 && int(st.Uid) == os.Getuid()
}
