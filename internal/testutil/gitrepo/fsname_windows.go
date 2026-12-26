//go:build windows

package gitrepo

import (
	"errors"
	"syscall"
)

// errInvalidName is ERROR_INVALID_NAME: NTFS refuses a name that holds a line feed, a tab, `*`, `?`, `:`, `<`, `>`,
// `|` or `"`.
const errInvalidName = syscall.Errno(123)

// nameRefused says the file system refused the name of a file itself, not the write: such a file cannot exist on it.
// On Windows that is ERROR_INVALID_NAME (and an EILSEQ, never met there, for symmetry with the other platforms).
func nameRefused(err error) bool {
	return errors.Is(err, errInvalidName) || errors.Is(err, syscall.EILSEQ)
}
