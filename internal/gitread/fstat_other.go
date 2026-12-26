//go:build !linux && !darwin

package gitread

import "os"

// statOf is the stamp of a file on a platform that has neither fstat_linux.go nor fstat_darwin.go (Windows), where the
// probe of the hooks does not run (it answers unknown outside Linux, so the stamp is never read there): the mode, the
// size and the mtime only, no device, inode or ctime.
func statOf(fi os.FileInfo) stamp { return degradedStat(fi) }
