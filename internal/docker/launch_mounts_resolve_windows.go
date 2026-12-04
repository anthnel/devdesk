//go:build windows

package docker

import (
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// OC-87g (DEVDESK-986, S4): the reading of a bind source on Windows, the thin layer under the
// pure rules of launch_mounts_windows_rules.go. It opens the path asking for no data right (only
// FILE_READ_ATTRIBUTES, so a file DevDesk has no right to read is still resolved, and nothing of
// its content is ever reachable through the handle; guard N-W1 reads the mask of bindFinalPath's one
// caller), asks the system for the final path (links, junctions, 8.3 names and the case of the
// disk resolved), and asks whether the drive is a network one before it opens anything on it. It
// also reads the profile of the user and the system directory from the system rather than from
// the environment. It was only cross-compiled, never run on a Windows machine.

func init() {
	resolveWindowsPath = readWindowsPath
	profileDirectory = func() (string, error) { return windows.GetCurrentProcessToken().GetUserProfileDirectory() }
	windowsDirectory = windows.GetSystemWindowsDirectory
}

const (
	// attributesOnly is the whole access mask of an open here: FILE_READ_ATTRIBUTES (0x80), no
	// data right, no write right. A literal, so that guard N-W1 can fold it.
	attributesOnly uint32 = 0x0080
	shareAll              = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	// finalDOSName is VOLUME_NAME_DOS | FILE_NAME_NORMALIZED, both 0: a drive-letter path.
	finalDOSName = 0
)

// readWindowsPath reads one normalized drive path. On a network drive nothing is opened (a
// disconnected share would block the form for as long as the system waits): the path is Remote and
// unresolved. When the path does not exist the deepest ancestor that does is resolved and the
// missing part is appended, with Missing set; a path that exists but cannot be opened or resolved
// (access denied, a sharing violation, a failed final-path call) is Unreadable and gives no
// resolved path, never Missing.
func readWindowsPath(written string) windowsMountPath {
	p := windowsMountPath{Written: written}
	if root, err := windows.UTF16PtrFromString(written[:3]); err == nil && windows.GetDriveType(root) == windows.DRIVE_REMOTE {
		p.Remote = true
		return p
	}
	cur := written
	var rest []string
	for {
		final, opened, err := bindFinalPath(cur, attributesOnly)
		switch {
		case err == nil:
			p.Resolved = final
			if len(rest) > 0 {
				p.Resolved = strings.TrimRight(final, `\`) + `\` + strings.Join(rest, `\`)
				p.Missing = true
			}
			return p
		case !opened && isNotFound(err):
			i := strings.LastIndexByte(cur, '\\')
			if i <= 2 { // the root of the drive is missing too: nothing exists, compared as written
				p.Missing = true
				return p
			}
			rest = append([]string{cur[i+1:]}, rest...)
			cur = cur[:i]
		default:
			p.Unreadable = true
			return p
		}
	}
}

func isNotFound(err error) bool {
	return err == windows.ERROR_FILE_NOT_FOUND || err == windows.ERROR_PATH_NOT_FOUND
}

// bindFinalPath returns the final path of an existing object, "\\?\C:\..." as the system gives it.
// opened says the open itself succeeded, so a failure after it is never read as "not found".
func bindFinalPath(path string, access uint32) (final string, opened bool, err error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", false, err
	}
	// FILE_FLAG_BACKUP_SEMANTICS lets a directory be opened; the reparse points are followed.
	h, err := windows.CreateFile(name, access, shareAll, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	buf := make([]uint16, windows.MAX_PATH+1)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), finalDOSName)
		if err != nil {
			return "", true, err
		}
		if int(n) <= len(buf) {
			return string(utf16.Decode(buf[:n])), true, nil
		}
		buf = make([]uint16, n+1)
	}
}
