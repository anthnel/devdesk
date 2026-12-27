//go:build windows

package gitread

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DEVDESK-1059: the stamp of a path of the work tree on Windows. What `lstat` gives there (GetFileAttributesEx) is the
// attributes, the size and the dates of writing, no file identifier and no change time, so a file rewritten under its old
// size and mtime, or replaced by another, kept its stamp. statPath opens the path for its attributes and asks the handle.

const (
	// stampAccess is the whole access mask of the open: FILE_READ_ATTRIBUTES (0x0080), no right to the data, so a file
	// DevDesk may not read is stamped all the same and nothing of its content is reachable. A literal, so that guard N-W1
	// can fold it.
	stampAccess uint32 = 0x0080
	// stampShare shares everything: a stamp must never be the reason git, an editor or a hook fails to open, rename or
	// delete the file. The handle is closed before statPath returns.
	stampShare = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	// stampFlags are flags, not rights. FILE_FLAG_OPEN_REPARSE_POINT stamps a link or a junction as itself and never
	// follows it, as `lstat` does on unix, so no share a repository's link names is reached; SECURITY_SQOS_PRESENT with
	// SECURITY_IDENTIFICATION keeps a server reached anyway from impersonating the user; FILE_FLAG_OPEN_NO_RECALL (the same
	// bit as SECURITY_SQOS_PRESENT) keeps a cloud placeholder from being downloaded; FILE_FLAG_BACKUP_SEMANTICS lets a
	// folder be opened, since a status lists one (an untracked folder, a submodule).
	stampFlags uint32 = windows.FILE_FLAG_OPEN_REPARSE_POINT | windows.FILE_FLAG_BACKUP_SEMANTICS |
		windows.SECURITY_SQOS_PRESENT | windows.SECURITY_IDENTIFICATION | windows.FILE_FLAG_OPEN_NO_RECALL
)

// fileBasicInfo is FILE_BASIC_INFO, which x/sys/windows does not declare: the four dates in 100 ns since 1601 and the
// attributes, padded to the 40 bytes of the system's layout. A struct of int64 fields, so the buffer the system writes is
// 8-byte aligned on amd64 and arm64, the Windows targets DevDesk ships (a byte array on the stack is not, and the call may
// then fail with ERROR_NOACCESS; Go aligns an int64 to 4 bytes on 386 only); it is passed through unsafe.Pointer, the one
// use of unsafe in the package.
type fileBasicInfo struct {
	CreationTime, LastAccessTime, LastWriteTime, ChangeTime int64
	FileAttributes                                          uint32
	_                                                       uint32
}

// errNoIdentity is the answer for a volume that gives no file index or no change time (FAT and exFAT have no change time,
// some SMB servers answer zero for both): a stamp without them would miss a rewrite under the same size and mtime, so the
// path gets no stamp and the stamps are incomplete, rather than a weaker stamp that compares equal.
var errNoIdentity = errors.New("the volume gives no file index or no change time")

// statOf is the stamp FileInfo alone gives on Windows: the mode, the size and the mtime. It serves the probe of the hooks
// (hookStamp), which runs on Linux only in production (hooksGOOS, D211).
func statOf(fi os.FileInfo) stamp { return degradedStat(fi) }

// statPath is the stamp of one path from a handle opened for its attributes: the volume serial number and the file index
// (Dev, Ino: a replacement by a rename is another file), the size and the last write from the same handle, and the change
// time (CtimeNs), which moves on any write, rename or change of attributes and which a program cannot set back through
// os.Chtimes. The mode is the attributes `lstat` gave. Any failure is an error, never a stamp that would compare equal: the
// caller (StampPaths) then has no entry for the path and says the stamps are incomplete, and so is a volume that gives no
// file index or no change time (errNoIdentity). A path gone since the `lstat` is an error missingErr matches.
func statPath(path string, fi os.FileInfo) (stamp, error) {
	h, err := openForStamp(path, stampAccess)
	if err != nil {
		return stamp{}, &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return stamp{}, &os.PathError{Op: "GetFileInformationByHandle", Path: path, Err: err}
	}
	var basic fileBasicInfo
	if err := windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))); err != nil {
		return stamp{}, &os.PathError{Op: "GetFileInformationByHandleEx", Path: path, Err: err}
	}
	ino := uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)
	if ino == 0 || basic.ChangeTime == 0 {
		return stamp{}, &os.PathError{Op: "stamp", Path: path, Err: errNoIdentity}
	}
	return stamp{
		Dev:     uint64(info.VolumeSerialNumber),
		Ino:     ino,
		Mode:    uint64(fi.Mode()),
		Size:    int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow),
		MtimeNs: info.LastWriteTime.Nanoseconds(),
		CtimeNs: filetimeNs(basic.ChangeTime),
	}, nil
}

// filetimeNs is a date of FILE_BASIC_INFO in nanoseconds since 1970, as Filetime.Nanoseconds gives the others.
func filetimeNs(t int64) int64 {
	ft := windows.Filetime{LowDateTime: uint32(t), HighDateTime: uint32(t >> 32)} //nolint:gosec // the two halves of a 64-bit date
	return ft.Nanoseconds()
}

// missingErr says an error proves the path is not there: ERROR_FILE_NOT_FOUND or ERROR_PATH_NOT_FOUND, and nothing else.
// os.ErrNotExist also matches ERROR_BAD_NETPATH and the other answers of a share that went away, which would make two
// equal "missing" stamps of a file nobody touched, and hide one a hook did touch, while the share is down.
func missingErr(err error) bool {
	var code windows.Errno
	return errors.As(err, &code) && (code == windows.ERROR_FILE_NOT_FOUND || code == windows.ERROR_PATH_NOT_FOUND)
}

// fsPath is the form of an absolute path the stamp hands to the system: the extended one (`\\?\C:\...`,
// `\\?\UNC\server\share\...`), which os.Lstat also uses for a long path. It is not cut at 260 characters, and a
// component called CON, NUL or COM1 is a file of the work tree, never the device. The path is cleaned first, since the
// system does not resolve `.`, `..` or `/` in that form. A path already in a `\\?\` or `\\.\` form, or that is not
// absolute, is given back as it is.
func fsPath(path string) string {
	path = filepath.FromSlash(path) // `//?/C:/...` is the extended form too, never a share called `?`
	if strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) || !filepath.IsAbs(path) {
		return path
	}
	clean := filepath.Clean(path)
	if strings.HasPrefix(clean, `\\`) {
		return `\\?\UNC\` + clean[2:]
	}
	return `\\?\` + clean
}

// openForStamp is the one open of the package (guard N-W1: its one caller passes stampAccess, which the guard folds). The
// path is in the extended form (fsPath).
func openForStamp(path string, access uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(fsPath(path))
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(name, access, stampShare, nil, windows.OPEN_EXISTING, stampFlags, 0)
}
