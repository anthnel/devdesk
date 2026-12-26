//go:build !windows

package gitrepo

import (
	"errors"
	"syscall"
)

// nameRefused says the file system refused the name of a file itself, not the write: such a file cannot exist on it.
// APFS (macOS) refuses a name that is not valid UTF-8 with EILSEQ ("illegal byte sequence").
func nameRefused(err error) bool { return errors.Is(err, syscall.EILSEQ) }
