//go:build !unix

package cluster

import "io/fs"

// registryDirClosed judges nothing off unix: the mode bits there say nothing of the access list.
func registryDirClosed(fs.FileInfo) bool { return false }
