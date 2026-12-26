//go:build darwin

package gitread

import (
	"os"
	"syscall"
	"testing"
)

// lstatStamp is the stamp the `lstat` data of a file give, as `statOf` reads them on macOS (`fstat_darwin.go`), written
// out here on purpose as on Linux.
func lstatStamp(t testing.TB, fi os.FileInfo) stamp {
	t.Helper()
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("no stat data behind %T", fi.Sys())
	}
	return stamp{Dev: uint64(st.Dev), Ino: st.Ino, Mode: uint64(st.Mode), Size: st.Size, MtimeNs: st.Mtimespec.Nano(), CtimeNs: st.Ctimespec.Nano()} //nolint:gosec // a device number is never negative
}
