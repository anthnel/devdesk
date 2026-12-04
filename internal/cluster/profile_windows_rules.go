package cluster

import "runtime"

// OC-87g (DEVDESK-986): the host side of a profile mount on Windows. The rules are pure, so they
// run and are tested on every platform; profileGOOS is the seam that selects them (a package
// variable a test replaces, no t.Parallel), as hostGOOS of internal/docker is for the S4
// classification.

// ReasonHostPathNotLocal is the fixed sentence for a host path that is absolute but not on a
// local drive: a \\?\ path, a UNC path or a device path. The measurement shows the engine refuses
// them after the tool has started, so DevDesk refuses them before it.
const ReasonHostPathNotLocal = "Host path must be a path on a local drive"

// profileGOOS is the platform whose path rules validateContent applies to a host path.
var profileGOOS = runtime.GOOS

// windowsAbs reports whether s is an absolute path on a drive letter: "C:\x" or "C:/x" (the
// engine takes both as written, measurement section on mounts). "C:" and "C:x" (relative to the
// current directory of a drive), "\x", UNC, \\?\ and \\.\ forms are not.
func windowsAbs(s string) bool {
	if len(s) < 3 || s[1] != ':' || !isASCIILetter(s[0]) {
		return false
	}
	return isSeparator(s[2])
}

// notLocalWindowsPath reports whether s is a \\?\ path, a \\.\ path or a UNC path, written with
// backslashes or with slashes.
func notLocalWindowsPath(s string) bool {
	return len(s) >= 2 && isSeparator(s[0]) && isSeparator(s[1])
}

func isSeparator(c byte) bool { return c == '\\' || c == '/' }

func isASCIILetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
