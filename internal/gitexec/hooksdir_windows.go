//go:build windows

package gitexec

import "os"

// privateAndOurs has nothing to judge on Windows: the mode bits are not an access list and
// the directory is made under the user's own temporary directory. The check of its
// type and of its being empty is the whole of it.
func privateAndOurs(os.FileInfo) bool { return true }
