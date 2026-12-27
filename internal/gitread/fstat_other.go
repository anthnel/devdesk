//go:build !linux && !darwin && !windows

package gitread

import "os"

// statOf is the stamp of a file on a platform that has none of fstat_linux.go, fstat_darwin.go and fstat_windows.go (the
// BSDs, plan9...), where neither the probe of the hooks nor the writes of the view run (D211): the mode, the size and the
// mtime only, no device, inode or ctime.
func statOf(fi os.FileInfo) stamp { return degradedStat(fi) }
