package cluster_test

import (
	"os"
	"path/filepath"
)

// absPath builds an absolute path on the volume the tests run on: "/home/u" on a POSIX system,
// `C:\home\u` on Windows, where a path that starts with a slash is not absolute.
func absPath(parts ...string) string {
	root := filepath.VolumeName(os.TempDir()) + string(filepath.Separator)
	return filepath.Join(append([]string{root}, parts...)...)
}
