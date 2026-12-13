//go:build unix

package gitread

import (
	"os"
	"syscall"
	"testing"
)

// inodeOf is the inode of a file from its `lstat` or `stat` data. Only the tests that compare inodes call it.
func inodeOf(t testing.TB, fi os.FileInfo) uint64 {
	t.Helper()
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("no stat data behind %T", fi.Sys())
	}
	return uint64(st.Ino) //nolint:unconvert // the field type differs between platforms
}

// makeFIFO makes a named pipe, which a read of a file would block on.
func makeFIFO(path string, mode uint32) error { return syscall.Mkfifo(path, mode) }
