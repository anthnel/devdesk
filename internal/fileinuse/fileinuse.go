// Package fileinuse answers one question about one file: is another program holding it in a way that stops a
// program from deleting or replacing it (GG-26c, DEVDESK-928)?
//
// It exists because Git for Windows says `Invalid argument` for a file another handle holds open (measured, git
// 2.56.1.windows.1), the same words it can say for other failures, so the sentence "it is in use by another process"
// needs a proof of its own. The proof is the system's: the file is opened with the right to delete it and nothing
// else, sharing everything, and the system refuses with ERROR_SHARING_VIOLATION while another handle holds the file
// without FILE_SHARE_DELETE. Anything else (the open worked, another error, no Windows) proves nothing and is false.
//
// The package is a leaf of the module (it imports nothing of DevDesk) and never reads a file: the one handle it
// opens carries no right to the data and is closed at once (guard N-W1, docs/architecture/git-graph.md).
package fileinuse

import "strings"

// ErrorSharingViolation is the Win32 code ERROR_SHARING_VIOLATION: the process cannot access the file because it is
// being used by another process.
const ErrorSharingViolation uint32 = 32

// SharingViolation reports whether the Win32 code an open failed with is the proof of a file in use. It is pure and
// untagged, so that every platform holds the decision. Every other code proves nothing: ERROR_ACCESS_DENIED is a
// permission, a read-only file or a directory, ERROR_LOCK_VIOLATION is a byte-range lock and not the sharing of the
// file, and what git printed (EINVAL) is no code of the open at all.
func SharingViolation(code uint32) bool { return code == ErrorSharingViolation }

// InUse reports whether the file at path is proven to be held by another program. It is true only on Windows and only
// on a sharing violation of the open the probe makes; a path that is empty or holds a NUL byte, a file that is absent,
// a folder, a file DevDesk may not delete and every other failure say false, with no wait and no panic. A path longer
// than the system's limit for an unprefixed path fails to open and says false too: the caller then says the generic
// sentence.
func InUse(path string) bool {
	if path == "" || strings.IndexByte(path, 0) >= 0 {
		return false
	}
	return probe(path)
}
