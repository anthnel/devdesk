//go:build unix

package cluster

import (
	"io/fs"
	"os"
	"syscall"
)

// registryEUID is replaced by tests.
var registryEUID = os.Geteuid

// registryDirClosed reports a directory of another user that others cannot list and traverse: the
// case measured to fail, under a rootless engine. The user's own directory is read whatever its
// mode. The group is ignored, so it may warn falsely.
func registryDirClosed(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) != registryEUID() && info.Mode().Perm()&0o005 != 0o005
}
