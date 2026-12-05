//go:build windows

package kind

import (
	"errors"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/anthnel/devdesk/internal/cluster"
)

// The Windows file layer (OC-87c, DEVDESK-983): it fills the neutral facts of acl_judge.go from
// handles and hands them to the pure judges. It is thin on purpose, every rule lives in acl_judge.go
// where the Linux CI runs it, and it is NOT run by anything here: this file was written without a
// Windows machine and is checked by a cross-compilation only (the job `Test (Windows)` is the first
// that runs it). Three rules hold for everything below.
//
//   - A handle never carries a right to the data of an object (guard N-W1): READ_CONTROL and
//     FILE_READ_ATTRIBUTES to judge, DELETE to remove, nothing else, and FILE_FLAG_OPEN_REPARSE_POINT on
//     every open, so a link is a state and never a door. The content of the kubeconfig is never read.
//   - Every object that is opened (the profile, ~\.kube, the file, each parent) has its final path
//     read from the handle and compared with the path asked for, because opening without following a
//     link protects the last component only (a junction in the middle of the path would send the
//     judgement elsewhere).
//   - A failure is a classified error whose log holds the Win32 code and nothing else (no path, no
//     SID, no localized message), and never a success. The tool is not started on any of them.
//
// What makes things private is kubeconfig_private_windows.go (OC-87d): the creation of ~\.kube with its
// descriptor and the protected DACL of the created file. Windows is declared in the platforms of the
// backend since OC-87h, though none of this has been run on a Windows machine yet.

func init() {
	nativeFiles = &nativeLayer{
		prepareKubeDir:   prepareKubeDirACL,
		inspectDedicated: inspectDedicatedACL,
		removeDedicated:  removeDedicatedACL,
		release:          releaseKubeDirACL,
	}
}

// errHandleRights is a programming error: an access word that guard N-W1 and handleAccessIsSafe refuse.
var errHandleRights = errors.New("a handle of the file layer asked for a right it may not hold")

// winCode is the Win32 code of a failed call, 0 for an error that carries none.
func winCode(err error) uint32 {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return uint32(errno)
	}
	return 0
}

// winFailure is the classified failure of a failed call: the code alone is kept.
func winFailure(err error) error { return classifyWinFileError(winCode(err)) }

func closeHandle(h windows.Handle) { _ = windows.CloseHandle(h) }

// openObject is the ONE place a handle is opened (guard N-W1 reads it and every call of it): access
// is one of accessJudge, accessHold, accessSecure and accessRemove, which hold no right to data, a
// link is never followed (openFlagsFor), and the file is never created (OPEN_EXISTING).
func openObject(path string, access, share uint32, directory bool) (windows.Handle, error) {
	if !handleAccessIsSafe(access) {
		return windows.InvalidHandle, errHandleRights
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING, openFlagsFor(directory), 0)
}

// openDedicated opens the dedicated file. A directory refuses a handle that has no backup semantics
// flag (ERROR_ACCESS_DENIED): the open is tried once more as a directory, only to read that the path
// IS one, which the judge refuses; any other failure is the first one.
func openDedicated(path string, access, share uint32) (windows.Handle, error) {
	h, err := openObject(path, access, share, false)
	if winCode(err) != errorAccessDenied {
		return h, err
	}
	if again, errAgain := openObject(path, access, share, true); errAgain == nil {
		return again, nil
	}
	return h, err
}

// currentTrust reads who the user is from the token of the process, and refuses a process that runs as
// SYSTEM: the user's files are not its own to judge, and "the owner is the user" would then admit
// what SYSTEM owns.
func currentTrust() (trust, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return trust{}, winFailure(err)
	}
	id := user.User.Sid.String()
	switch sid(id) {
	case "":
		return trust{}, classifyWinFileError(0)
	case sidSystem:
		return trust{}, unsafeFile(reasonSystemAccount)
	}
	return newTrust(sid(id)), nil
}

// finalPath is the path of the object a handle stands for, as the system spells it
// (VOLUME_NAME_DOS and FILE_NAME_NORMALIZED are the zero flags): `\\?\C:\Users\...`.
func finalPath(h windows.Handle) (string, error) {
	const maxUnits = 32768
	buf := make([]uint16, 1024)
	for range 2 {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			return windows.UTF16ToString(buf[:n]), nil
		}
		if n >= maxUnits { // the size the system asks for, terminator included
			break
		}
		buf = make([]uint16, n+1)
	}
	return "", syscall.ERROR_INSUFFICIENT_BUFFER
}

// readACEs reads the entries of a DACL. An entry of a type other than allow or deny, or whose SID
// cannot be read, is Known false, which the judges refuse.
func readACEs(acl *windows.ACL) ([]aceEntry, error) {
	aces := make([]aceEntry, 0, acl.AceCount)
	for i := range uint32(acl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return nil, err
		}
		var e aceEntry
		switch ace.Header.AceType {
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			e.Allow = true
		case windows.ACCESS_DENIED_ACE_TYPE:
		default:
			aces = append(aces, aceEntry{}) // an object, callback or compound entry: not judged
			continue
		}
		e.Known = true
		e.InheritOnly = ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0
		e.Inherits = ace.Header.AceFlags&(windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE) != 0
		e.Mask = uint32(ace.Mask)
		// The SID of an allow or deny entry starts at SidStart, in the same allocation as the entry.
		s := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !s.IsValid() || s.String() == "" {
			e.Known = false
		} else {
			e.SID = sid(s.String())
		}
		aces = append(aces, e)
	}
	return aces, nil
}

// readFacts reads what the judges need of the object a handle stands for, and its final path. It reads
// attributes and the security descriptor only; the handle has no right to anything else.
func readFacts(h windows.Handle) (f securityFacts, final string, err error) {
	fileType, err := windows.GetFileType(h)
	if err != nil {
		return f, "", err
	}
	f.DiskFile = fileType == windows.FILE_TYPE_DISK

	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		return f, "", err
	}
	f.Directory = info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	f.Reparse = info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
	f.Links = info.NumberOfLinks
	f.Size = int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow)

	var volume uint32
	if err = windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, &volume, nil, 0); err != nil {
		return f, "", err
	}
	f.PersistentACLs = volume&windows.FILE_PERSISTENT_ACLS != 0

	if final, err = finalPath(h); err != nil {
		return f, "", err
	}
	f.Remote = isNetworkPath(final)

	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return f, "", err
	}
	if owner, _, err := sd.Owner(); err == nil && owner != nil {
		f.Owner = sid(owner.String()) // "" when it could not be read: the judges refuse it
	}
	if control, _, err := sd.Control(); err == nil {
		f.Protected = control&windows.SE_DACL_PROTECTED != 0
	}
	// A DACL that is not there, or is there with no list (NULL), grants everyone; a present, empty list
	// grants nobody.
	dacl, _, err := sd.DACL()
	switch {
	case errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND), err == nil && dacl == nil:
		f.DACLPresent = false
	case err != nil:
		return f, "", err
	default:
		f.DACLPresent = true
		if f.ACEs, err = readACEs(dacl); err != nil {
			return f, "", err
		}
	}
	return f, final, nil
}

// judgeHandle reads the facts of an open object, checks that it is where its path says and applies a
// judge. The refusal is ClassKubeconfigUnsafe with the object, the fixed reason and, for a refused
// owner, its label in the log (refusalCause); a failed read is the code.
func judgeHandle(h windows.Handle, path, object string, t trust, judge func(securityFacts, trust) (bool, string)) error {
	f, final, err := readFacts(h)
	if err != nil {
		return winFailure(err)
	}
	if ok, reason := finalPathMatches(path, final); !ok {
		return unsafeObject(object, reason, f.Owner, t)
	}
	if ok, reason := judge(f, t); !ok {
		return unsafeObject(object, reason, f.Owner, t)
	}
	return nil
}

// judgeDirectory opens a directory to judge it, and lets go of it at once.
func judgeDirectory(path, object string, t trust, judge func(securityFacts, trust) (bool, string)) error {
	h, err := openObject(path, accessJudge, shareJudge, true)
	if err != nil {
		return winFailure(err)
	}
	defer closeHandle(h)
	return judgeHandle(h, path, object, t, judge)
}

// The handles held on ~\.kube, by dedicated path. One operation at a time holds one: the cluster
// operations share one lane.
var held = struct {
	sync.Mutex
	byPath map[string]windows.Handle
}{byPath: map[string]windows.Handle{}}

func hold(kubeconfig string, h windows.Handle) {
	held.Lock()
	defer held.Unlock()
	if old, ok := held.byPath[kubeconfig]; ok {
		closeHandle(old)
	}
	held.byPath[kubeconfig] = h
}

func releaseKubeDirACL(kubeconfig string) {
	held.Lock()
	defer held.Unlock()
	if h, ok := held.byPath[kubeconfig]; ok {
		closeHandle(h)
		delete(held.byPath, kubeconfig)
	}
}

// judgeParents judges the profile directory and every parent of it up to the root of the volume. A
// parent is named in the log by its rank from the root, never by its path.
func judgeParents(home string, t trust) error {
	if err := judgeDirectory(home, objectProfile, t, judgeHome); err != nil {
		return err
	}
	parents := ancestorPaths(home)
	for i, parent := range parents {
		if err := judgeDirectory(parent, objectAncestor(len(parents)-1-i), t, judgeAncestor); err != nil {
			return err
		}
	}
	return nil
}

// openKubeDir opens ~\.kube for the hold (no sharing of delete, so while it is held the directory cannot
// be renamed or removed; the file inside is not held, the tool rewrites it, and what this does to the
// tool is not verified). A missing directory is made first, with its own descriptor (createPrivateDir),
// but only once the profile and its parents have passed: whoever can create a folder in the profile
// could put their own .kube first. It is then opened again by handle, as any other. An error of
// createPrivateDir is classified, or is the code of the call that failed.
func openKubeDir(kube, home string, t trust) (windows.Handle, error) {
	h, err := openObject(kube, accessHold, shareHold, true)
	if err == nil || !isAbsentWinError(winCode(err)) {
		if err != nil {
			err = winFailure(err)
		}
		return h, err
	}
	if err := judgeParents(home, t); err != nil {
		return windows.InvalidHandle, err
	}
	if err := createPrivateDir(kube); err != nil {
		var classified *cluster.Error
		if errors.As(err, &classified) {
			return windows.InvalidHandle, err
		}
		return windows.InvalidHandle, winFailure(err)
	}
	if h, err = openObject(kube, accessHold, shareHold, true); err != nil {
		return windows.InvalidHandle, winFailure(err)
	}
	return h, nil
}

// prepareKubeDirACL judges the profile path, ~\.kube, the profile directory and every parent of it up
// to the root of the volume, and keeps a handle on ~\.kube until releaseKubeDir (opened first, so it
// is held when its parents are judged). A missing ~\.kube is made by createPrivateDir, after the
// parents have been judged: protected, with three entries, in the one call that creates it. Nothing
// else is created or changed, and the tool is not started.
func prepareKubeDirACL(kubeconfig string) error {
	kube := filepath.Dir(kubeconfig)
	home := filepath.Dir(kube)
	if ok, reason := checkProfilePath(home); !ok {
		return unsafeFile(refusalCause(objectProfile, reason, "", trust{}))
	}
	t, err := currentTrust()
	if err != nil {
		return err
	}
	h, err := openKubeDir(kube, home, t)
	if err != nil {
		return err
	}
	if err := judgeHandle(h, kube, objectKubeDir, t, judgeKubeDir); err != nil {
		closeHandle(h)
		return err
	}
	if err := judgeParents(home, t); err != nil {
		closeHandle(h)
		return err
	}
	hold(kubeconfig, h)
	return nil
}

// inspectDedicatedACL judges the dedicated file by a handle that can read its attributes and its security
// descriptor and nothing else: absent, a residue, a file that may hold credentials, or unsafe (the
// error is then ClassKubeconfigUnsafe with the reason, or the code of a call that failed). The file is
// never read: the size alone tells the residue from the credentials.
func inspectDedicatedACL(kubeconfig string) (fileState, error) {
	t, err := currentTrust()
	if err != nil {
		return fileUnsafe, err
	}
	h, err := openDedicated(kubeconfig, accessJudge, shareJudge)
	if err != nil {
		if isAbsentWinError(winCode(err)) {
			return fileAbsent, nil
		}
		return fileUnsafe, winFailure(err)
	}
	defer closeHandle(h)
	f, final, err := readFacts(h)
	if err != nil {
		return fileUnsafe, winFailure(err)
	}
	if ok, reason := finalPathMatches(kubeconfig, final); !ok {
		return fileUnsafe, unsafeObject(objectFile, reason, f.Owner, t)
	}
	state, reason := judgeDedicated(f, t)
	if state == fileUnsafe {
		return fileUnsafe, unsafeObject(objectFile, reason, f.Owner, t)
	}
	return state, nil
}

// The two ways to set the disposition of a file by handle: with flags (FILE_DISPOSITION_INFO_EX), and the
// plain one (FILE_DISPOSITION_INFO, a BOOLEAN) for a file system that refuses the first.
type (
	fileDispositionInfoEx struct{ Flags uint32 }
	fileDispositionInfo   struct{ DeleteFile byte }
)

const (
	errorInvalidFunction  uint32 = 1
	errorNotSupported     uint32 = 50
	errorInvalidParameter uint32 = 87
)

// removeDedicatedACL removes the dedicated file through the handle it judged: a disk file that is not a
// directory and not a reparse point, at the path asked for. The disposition is set on the handle with
// POSIX semantics (the name goes at once even if another program holds the file open with sharing of
// delete); a file system that refuses the flag gets the plain disposition. The flag that ignores a
// read-only attribute is deliberately not set: a read-only file is refused at the open with DELETE
// access (ERROR_ACCESS_DENIED, so ClassUnknown and the file stays), which is before the disposition
// is reached, and changing the attribute needs a right to write attributes that this layer never
// holds. os.Remove is not used: it judges by path and clears the read-only attribute by path.
// Another program that holds the file open without sharing delete is ERROR_SHARING_VIOLATION, which is
// cluster.ClassKubeconfigInUse; access denied and a deletion already pending are ClassUnknown, never a
// success. An absent file is a success.
func removeDedicatedACL(kubeconfig string) error {
	h, err := openDedicated(kubeconfig, accessRemove, shareJudge)
	if err != nil {
		if isAbsentWinError(winCode(err)) {
			return nil
		}
		return winFailure(err)
	}
	defer closeHandle(h)
	f, final, err := readFacts(h)
	if err != nil {
		return winFailure(err)
	}
	switch ok, reason := finalPathMatches(kubeconfig, final); {
	case !ok:
		return unsafeFile(refusalCause(objectFile, reason, "", trust{}))
	case f.Reparse:
		return unsafeFile(refusalCause(objectFile, reasonReparse, "", trust{}))
	case f.Directory || !f.DiskFile:
		return unsafeFile(refusalCause(objectFile, reasonNotRegular, "", trust{}))
	}
	ex := fileDispositionInfoEx{Flags: windows.FILE_DISPOSITION_DELETE | windows.FILE_DISPOSITION_POSIX_SEMANTICS}
	err = windows.SetFileInformationByHandle(h, windows.FileDispositionInfoEx, (*byte)(unsafe.Pointer(&ex)), uint32(unsafe.Sizeof(ex)))
	switch winCode(err) {
	case errorInvalidFunction, errorNotSupported, errorInvalidParameter:
		plain := fileDispositionInfo{DeleteFile: 1}
		err = windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, (*byte)(unsafe.Pointer(&plain)), uint32(unsafe.Sizeof(plain)))
	}
	if err != nil {
		return winFailure(err)
	}
	return nil
}
