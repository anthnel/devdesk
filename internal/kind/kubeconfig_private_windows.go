//go:build windows

package kind

import (
	"runtime"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/anthnel/devdesk/internal/cluster"
)

// The two functions that make what DevDesk creates private on Windows (OC-87d, DEVDESK-984). Like
// kubeconfig_windows.go this file was written without a Windows machine and is checked by a
// cross-compilation only: the job `Test (Windows)` is the first that runs it. The descriptors it applies
// are built by acl_private.go, where the Linux CI runs every rule.
//
//   - createPrivateDir makes ~\.kube with its descriptor in the one call that creates it
//     (windows.CreateDirectory), so the directory is never visible with the access list it would
//     inherit, then opens it again by handle and judges it.
//   - secureCreated sets a protected DACL on the file the tool wrote, through the handle that was
//     opened without following a link and judged (windows.SetSecurityInfo, never a path), and reads
//     it back through the same handle.
//
// Neither opens a handle with a right to the data of a file (guard N-W1) nor changes an access list
// through a path (guard N-W2). The log of a failure holds the Win32 code and nothing else.
// "Private" here is a DACL with three principals, NOT the unix 0600: Administrators and SYSTEM can read
// the key. Windows is declared in the platforms of the backend since OC-87h, though none of this has been
// run on a Windows machine yet.

func init() { windowsPrivateCreation = true }

// descriptorOf parses an SDDL string DevDesk built into a security descriptor that lives in memory
// the Go runtime owns.
func descriptorOf(sddl string) (*windows.SECURITY_DESCRIPTOR, error) {
	return windows.SecurityDescriptorFromString(sddl)
}

// createPrivateDir makes dir with the protected descriptor privateDirSDDL builds from the SID of the
// token, in ONE call. A directory that exists is fs.ErrExist (the Win32 ERROR_ALREADY_EXISTS) and is
// not changed. The directory made is then opened by handle, without following a link, and judged
// (judgeKubeDir): one that was replaced between the two calls is ClassKubeconfigUnsafe. The error of
// the system call is returned as it is (it holds a code and no path); the caller classifies it.
func createPrivateDir(dir string) error {
	t, err := currentTrust()
	if err != nil {
		return err
	}
	sddl, err := privateDirSDDL(t.User)
	if err != nil {
		return fileFailure(err)
	}
	sd, err := descriptorOf(sddl)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return fileFailure(err)
	}
	attributes := &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	err = windows.CreateDirectory(name, attributes)
	runtime.KeepAlive(sd)
	if err != nil {
		return err
	}
	h, err := openObject(dir, accessHold, shareHold, true)
	if err != nil {
		return winFailure(err)
	}
	defer closeHandle(h)
	return judgeHandle(h, dir, objectKubeDir, t, judgeKubeDir)
}

// protectFailure is the classified failure of a DACL that could not be set: the code alone is kept.
func protectFailure(err error) error {
	return cluster.NewError(cluster.ClassKubeconfigUnsafe, "", cluster.Name{},
		reasonNotProtectable+": windows error "+strconv.FormatUint(uint64(winCode(err)), 10), nil)
}

// secureCreated makes sure the dedicated kubeconfig the tool reported as written is private to the
// user, SYSTEM and Administrators (the contract of cluster.Backend). It is opened without following a
// link, with READ_CONTROL, FILE_READ_ATTRIBUTES and WRITE_DAC and no right to its data, and judged on
// that handle (a regular disk file with one name, owned by the user or Administrators, whose entries
// that apply name trusted principals only: what the tool leaves, the DACL it inherits, passes). A
// protected DACL is then set through the handle, in ONE call, and read back through it: the result
// must pass judgeSecuredFile. A file that is absent is ClassUnknown (the tool said done and wrote
// nothing); anything that is not such a file is ClassKubeconfigUnsafe and nothing is changed; a DACL
// that cannot be written is ClassKubeconfigUnsafe too, the cluster being left, as on unix. The
// caller sets the operation and the name.
func secureCreated(kubeconfig string) error {
	t, err := currentTrust()
	if err != nil {
		return err
	}
	h, err := openDedicated(kubeconfig, accessSecure, shareJudge)
	if err != nil {
		if isAbsentWinError(winCode(err)) {
			return cluster.NewError(cluster.ClassUnknown, "", cluster.Name{}, "no kubeconfig after a creation the tool reported as done", nil)
		}
		return winFailure(err)
	}
	defer closeHandle(h)
	f, final, err := readFacts(h)
	if err != nil {
		return winFailure(err)
	}
	if ok, reason := finalPathMatches(kubeconfig, final); !ok {
		return unsafeObject(objectFile, reason, f.Owner, t)
	}
	if state, reason := judgeDedicated(f, t); state == fileUnsafe {
		return unsafeObject(objectFile, reason, f.Owner, t)
	}
	sddl, err := privateFileSDDL(t.User)
	if err != nil {
		return fileFailure(err)
	}
	sd, err := descriptorOf(sddl)
	if err != nil {
		return protectFailure(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return protectFailure(err)
	}
	err = windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	runtime.KeepAlive(sd)
	if err != nil {
		return protectFailure(err)
	}
	return judgeHandle(h, kubeconfig, objectFile, t, judgeSecuredFile)
}
