//go:build windows

package fileinuse

import (
	"errors"

	"golang.org/x/sys/windows"
)

// GG-26c (DEVDESK-928): the probe on Windows. It was only cross-compiled where it was written; its tests run in the
// job `Git (windows-latest)`.

const (
	// probeAccess is the whole access mask of the open: DELETE (0x00010000), the right whose request the system refuses
	// while another handle shares no FILE_SHARE_DELETE, and FILE_READ_ATTRIBUTES (0x0080). No right to the data of the
	// file, so a file DevDesk may not read can be asked about and nothing of its content is reachable through the
	// handle. A literal, so that guard N-W1 can fold it.
	probeAccess uint32 = 0x00010000 | 0x0080
	// probeShare shares everything: the probe must never be the reason another open fails.
	probeShare = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	// probeFlags are flags, not rights. The path comes from the repository, so what is at it may be a link to a share
	// of another machine or a pipe: FILE_FLAG_OPEN_REPARSE_POINT opens the link itself and never follows it, so no
	// connection is made and no credential sent (NTLM) to a server the repository chose; SECURITY_SQOS_PRESENT with
	// SECURITY_IDENTIFICATION says that if a server is reached anyway it may only identify the user, never impersonate
	// them; and FILE_FLAG_OPEN_NO_RECALL (the same bit as SECURITY_SQOS_PRESENT, 0x00100000: it is the pipe flag on a
	// pipe and the placeholder flag on a file) keeps the probe from making a cloud provider download a file. No
	// FILE_FLAG_BACKUP_SEMANTICS: a folder is still refused.
	probeFlags uint32 = windows.FILE_ATTRIBUTE_NORMAL | windows.FILE_FLAG_OPEN_REPARSE_POINT | windows.SECURITY_SQOS_PRESENT |
		windows.SECURITY_IDENTIFICATION | windows.FILE_FLAG_OPEN_NO_RECALL
)

// probe opens the file for its deletion and says whether the system refused with a sharing violation. The handle of a
// successful open is closed at once. The code is read from the error, never from a text.
func probe(path string) bool {
	h, err := openForProbe(path, probeAccess)
	if err == nil {
		_ = windows.CloseHandle(h)
		return false
	}
	var code windows.Errno
	return errors.As(err, &code) && SharingViolation(uint32(code))
}

// openForProbe is the one open of the package (guard N-W1: its one caller passes probeAccess, which the guard folds).
// It asks for no FILE_FLAG_BACKUP_SEMANTICS, so a folder cannot be opened and is refused with ERROR_ACCESS_DENIED, a
// code that proves nothing, and it opens a link itself and never follows it (probeFlags).
func openForProbe(path string, access uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(name, access, probeShare, nil, windows.OPEN_EXISTING, probeFlags, 0)
}
