//go:build !unix

package gitread

import (
	"errors"
	"os"
	"testing"
)

// inodeOf has no answer where the file system data carry no inode: the tests that need one skip on Windows first.
func inodeOf(t testing.TB, _ os.FileInfo) uint64 {
	t.Helper()
	t.Skip("this platform gives no inode")
	return 0
}

// makeFIFO cannot make a named pipe here; the callers skip on the error.
func makeFIFO(string, uint32) error { return errors.ErrUnsupported }
