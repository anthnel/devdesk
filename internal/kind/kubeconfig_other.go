//go:build !unix

package kind

import "io/fs"

// fileChecksSupported is false: this platform has no owner to read (and the backend is not
// declared for it, capabilities.go). Every operation on the dedicated file answers a classified
// failure of ClassUnknown and touches nothing, so a Delete never runs the tool without judging
// the file first.
const fileChecksSupported = false

// ownerOf has no owner to read here.
var ownerOf = func(fs.FileInfo) (uid uint32, ok bool) { return 0, false }

// currentUser is not known here.
func currentUser() (uint32, bool) { return 0, false }
