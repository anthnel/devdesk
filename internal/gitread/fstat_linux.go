//go:build linux

package gitread

import (
	"os"
	"syscall"
)

// statOf is the stamp of a file from the data its `lstat` gave: device, inode, mode, size and the two dates. The ctime is
// the one date a program cannot set, so a file rewritten under an old mtime still changes it.
func statOf(fi os.FileInfo) stamp {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return degradedStat(fi)
	}
	return stamp{
		Dev: uint64(st.Dev), Ino: uint64(st.Ino), Mode: uint64(st.Mode), //nolint:unconvert // the field types differ between architectures
		Size: st.Size, MtimeNs: st.Mtim.Nano(), CtimeNs: st.Ctim.Nano(),
	}
}
