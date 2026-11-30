//go:build unix

package kind

import (
	"io/fs"
	"os"
	"syscall"
)

// fileChecksSupported: the owner of a file can be read, so the file layer can judge.
const fileChecksSupported = true

// ownerOf reads the owner out of a file's information. It is a variable only so a test can
// stand in for a file of another user, which cannot be made without root.
var ownerOf = func(info fs.FileInfo) (uid uint32, ok bool) {
	st, isStat := info.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, false
	}
	return st.Uid, true
}

// currentUser is the user DevDesk runs as.
func currentUser() (uint32, bool) {
	return uint32(os.Getuid()), true //nolint:gosec // a uid is never negative on unix
}
