//go:build linux

package gitread

import (
	"os"
	"syscall"
	"testing"
)

// lstatStamp is the stamp the `lstat` data of a file give, as `statOf` reads them on Linux (`fstat_linux.go`): the test
// compares what the probe took with what the system says, written out here on purpose.
func lstatStamp(t testing.TB, fi os.FileInfo) stamp {
	t.Helper()
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("no stat data behind %T", fi.Sys())
	}
	return stamp{Dev: uint64(st.Dev), Ino: st.Ino, Mode: uint64(st.Mode), Size: st.Size, MtimeNs: st.Mtim.Nano(), CtimeNs: st.Ctim.Nano()} //nolint:unconvert // the field types differ between architectures
}
