//go:build !linux && !darwin

package gitread

import (
	"os"
	"testing"
)

// lstatStamp has no answer outside Linux and macOS: `statOf` (the stamp of a hook, from FileInfo alone) keeps the mode, the
// size and the mtime only there (`fstat_other.go`, `fstat_windows.go`; the full stamp of Windows needs the path, statPath),
// so a comparison with the full `lstat` data has nothing to compare.
func lstatStamp(t testing.TB, _ os.FileInfo) stamp {
	t.Helper()
	t.Skip("the stamp with the device, the inode and the ctime is read on Linux and macOS only")
	return stamp{}
}
