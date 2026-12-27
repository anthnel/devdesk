//go:build !windows

package gitread

import (
	"errors"
	"os"
)

// statPath is the stamp of one path of the work tree from its `lstat` data: where FileInfo carries the device, the inode
// and the ctime (Linux, macOS) statOf reads them there, and nothing is opened. The path is for Windows (fstat_windows.go).
func statPath(_ string, fi os.FileInfo) (stamp, error) { return statOf(fi), nil }

// missingErr says an error proves the path is not there (ENOENT).
func missingErr(err error) bool { return errors.Is(err, os.ErrNotExist) }

// fsPath is the path as the system takes it: as it is outside Windows (fstat_windows.go has the extended form).
func fsPath(path string) string { return path }
