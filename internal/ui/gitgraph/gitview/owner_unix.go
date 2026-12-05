//go:build unix

package gitview

import (
	"os"
	"syscall"
)

// ownedByAnotherUser reports whether the folder belongs to a user other than the one DevDesk
// runs as: the test git's safe.directory check makes. It starts nothing and reads the folder's
// owner only; a folder that cannot be read is not said to be foreign.
func ownedByAnotherUser(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) != os.Geteuid()
}
