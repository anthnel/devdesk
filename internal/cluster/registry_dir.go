package cluster

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// What is at the configuration directory of a registry (OC-90). DevDesk judges it by Lstat only:
// it never opens, lists or follows it (TestRegistryDirSourcesOnlyLstat).

// RegistryDirState is what ReadRegistryDir found.
type RegistryDirState int

const (
	RegistryDirFine      RegistryDirState = iota
	RegistryDirMissing                    // nothing at this path
	RegistryDirNotDir                     // a regular file, a socket...
	RegistryDirLink                       // a symbolic link or a junction: not followed
	RegistryDirNoAccess                   // unix: another user's directory, closed to others
	RegistryDirUnchecked                  // any other error (a closed parent, a name too long...)
)

// registryLstat is the only file call, replaced by tests.
var registryLstat = os.Lstat

// ReadRegistryDir judges path.
func ReadRegistryDir(path string) RegistryDirState {
	info, err := registryLstat(trimTrailingSeparators(path))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return RegistryDirMissing
	case errors.Is(err, syscall.ENOTDIR): // a path through a file
		return RegistryDirNotDir
	case err != nil:
		return RegistryDirUnchecked
	// A Windows junction is reported as irregular, not as a symbolic link.
	case info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
		return RegistryDirLink
	case !info.IsDir():
		return RegistryDirNotDir
	case registryDirClosed(info):
		return RegistryDirNoAccess
	}
	return RegistryDirFine
}

// trimTrailingSeparators removes the separators at the end of path: with one, Lstat follows a link
// and fails on a file. A root ("/", "C:\") is kept as written. Nothing else is cleaned, so ".." stays.
func trimTrailingSeparators(path string) string {
	trimmed := strings.TrimRightFunc(path, func(r rune) bool { return r < 0x80 && os.IsPathSeparator(uint8(r)) })
	if trimmed == filepath.VolumeName(path) {
		return path
	}
	return trimmed
}

// RegistryDirRefusal is why a creation is refused for a directory in that state, "" when it is not.
func RegistryDirRefusal(s RegistryDirState) string {
	switch s {
	case RegistryDirMissing:
		return ReasonRegistryDirMissing
	case RegistryDirNotDir:
		return ReasonRegistryDirNotDir
	}
	return ""
}

const warnRegistryImageUnchecked = "Registry directories were checked with the node images DevDesk lists; this node image was not checked"

// RegistryDirWarning is the sentence of a state, "" for RegistryDirFine. Missing and NotDir are
// also refused at creation.
func RegistryDirWarning(host string, s RegistryDirState) string {
	format := ""
	switch s {
	case RegistryDirMissing:
		format = "The configuration directory of registry '%s' does not exist — the creation will be refused"
	case RegistryDirNotDir:
		format = "The configuration directory of registry '%s' is not a directory — the creation will be refused"
	case RegistryDirLink:
		format = "The configuration directory of registry '%s' is a link — DevDesk did not check where it leads"
	case RegistryDirNoAccess:
		format = "The configuration directory of registry '%s' belongs to another user — with a rootless engine the nodes may not be able to read it"
	case RegistryDirUnchecked:
		format = "DevDesk cannot check the configuration directory of registry '%s'"
	default:
		return ""
	}
	return fmt.Sprintf(format, printable(host))
}
