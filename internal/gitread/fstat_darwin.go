//go:build darwin

package gitread

import (
	"os"
	"syscall"
)

// statOf is the stamp of a file from the data its `lstat` gave, as on Linux (fstat_linux.go): device, inode, mode, size
// and the two dates, under the names macOS gives them. The probe of the hooks answers unknown on macOS in production
// (hooksGOOS, D211), but the tests that stand the view on Linux run the probe there, and a stamp of the mode, the size
// and the mtime alone did not see a hook rewritten under the same size and mtime (DEVDESK-1057). It is what the writes
// of the view will need on macOS once D211 ungreys them.
func statOf(fi os.FileInfo) stamp {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return degradedStat(fi)
	}
	return stamp{
		Dev: uint64(st.Dev), Ino: st.Ino, Mode: uint64(st.Mode), //nolint:gosec // a device number is never negative
		Size: st.Size, MtimeNs: st.Mtimespec.Nano(), CtimeNs: st.Ctimespec.Nano(),
	}
}
