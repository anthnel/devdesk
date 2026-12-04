//go:build !unix

package kind

import "io/fs"

// fileChecksSupported is false: this platform has no uid to read (and the backend is not
// declared for it, capabilities.go). Every operation on the dedicated file answers a classified
// failure of ClassUnknown and touches nothing, so a Delete never runs the tool without judging
// the file first. On Windows, which compiles this file too, the judgement of the file is the
// access-list layer of kubeconfig_windows.go, installed as nativeFiles, which the functions of
// kubeconfig.go consult before this constant; what stays here for Windows is secureCreated, which
// still answers ClassUnknown (making the created file private is not delivered).
const fileChecksSupported = false

// ownerOf has no owner to read here.
var ownerOf = func(fs.FileInfo) (uid uint32, ok bool) { return 0, false }

// currentUser is not known here.
func currentUser() (uint32, bool) { return 0, false }

// groupOf has no group to read here.
var groupOf = func(fs.FileInfo) (gid uint32, ok bool) { return 0, false }

// currentGroup is not known here.
func currentGroup() (uint32, bool) { return 0, false }

// groupIsPrivate is false here: no group is the user's own where groups cannot be read.
var groupIsPrivate = func(uint32) bool { return false }

// linkCount is not known here.
func linkCount(fs.FileInfo) (n uint64, ok bool) { return 0, false }

// createPrivateDir does nothing here: the file layer is not offered on this platform.
func createPrivateDir(string) error { return errUnsupportedFiles }

// secureCreated does nothing here: the file layer is not offered on this platform.
func secureCreated(string) error { return fileFailure(errUnsupportedFiles) }
