package kind

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/anthnel/devdesk/internal/cluster"
)

// The dedicated kubeconfig of a cluster is <home>/.kube/devdesk-<name>.yaml (cluster.CheckKubeconfig
// accepts that path and no other). The tool writes it on a creation and, measured by OC-58
// (section 5), keeps a 28-byte file of mode 0600 behind after a deletion. This file does three
// things around the tool and nothing else: it prepares the directory the tool would otherwise
// create 0755, it judges the file before the tool is handed its path, and it removes what the
// tool left. A path is never followed: every judgement is an lstat, so a link is a state, not a
// door to another file.
//
// The model: the directory is not writable by another uid (a directory others can write in is
// refused, so no one else can swap the file or its directory), neither is any parent of it up to
// the root (checkAncestors: the rule of OpenSSH's StrictModes, on the resolved path), and no mode
// is changed through a path. What remains open, and is accepted (plan D29): the same uid replacing the file between the
// judgement and the tool, or between the tool and the removal. The removal re-reads the type with
// an lstat and unlinks a name (a link is never removed, a directory is refused), so such a swap
// costs a residue file left behind. An unlinkat on a held directory descriptor would close the
// window; it was not retained, for the platform-specific code it needs.

// fileState is the judgement of the dedicated file before the tool runs.
type fileState int

const (
	// fileAbsent: nothing at the path (a cluster that was never created, or already deleted).
	fileAbsent fileState = iota
	// fileResidue: a regular file of the user, of mode exactly 0600 with one name, no larger than
	// residueMaxBytes: what the tool leaves.
	fileResidue
	// fileCredentials: the same, larger than residueMaxBytes. A kubeconfig that holds a cluster
	// carries a certificate in base64, over 1 KiB, so the size tells it from the residue without
	// reading the file. It is the kubeconfig of a cluster that is alive (on the other engine) or
	// was deleted outside DevDesk: a deletion removes it like the residue, a creation never
	// replaces it.
	fileCredentials
	// fileUnsafe: anything else (a link, a directory, a special file, another mode, another
	// owner, an owner that cannot be read). It is a state, not an error: the caller refuses.
	fileUnsafe
)

// residueMaxBytes is the largest file taken for the residue of the tool: the emptied file it keeps
// after a deletion is 28 bytes (OC-58 section 5). The rule is DevDesk's and the creation form
// applies it too, so the constant is the one of the cluster package.
const residueMaxBytes = cluster.ResidueMaxBytes

// createGOOS is the platform whose file layer a creation relies on: a seam on runtime.GOOS, like
// envGOOS, so the Linux CI tests the Windows refusal.
var createGOOS = runtime.GOOS

// windowsPrivateCreation says the Windows file layer can make what a creation writes private
// (createPrivateDir and secureCreated of kubeconfig_private_windows.go). It is false everywhere but
// in a Windows build, whose layer sets it; a var so the Linux CI tests both states. It says nothing
// about Windows being supported: that file layer was never run on a Windows machine.
var windowsPrivateCreation = false

// privateCreationDelivered reports whether this platform can make the kubeconfig a creation
// writes private (secureCreated). Where it cannot, a creation would start the tool, make a real
// cluster, then fail to secure its file, so Create refuses before the tool starts. Only Windows
// ever answered no, and the Windows file layer declares it can.
func privateCreationDelivered() bool { return createGOOS != "windows" || windowsPrivateCreation }

// nativeLayer is the file layer of a platform that judges the dedicated kubeconfig by its access
// list rather than by a mode and an owner (OC-87c): kubeconfig_windows.go installs one, it is nil
// everywhere else. The three functions below hand over to it before they look at anything, and
// release gives back what prepareKubeDir keeps hold of (a handle on ~\.kube, kept from the judgement
// to the end of the operation so the directory cannot be renamed or removed in between).
type nativeLayer struct {
	prepareKubeDir   func(kubeconfig string) error
	inspectDedicated func(kubeconfig string) (fileState, error)
	removeDedicated  func(kubeconfig string) error
	release          func(kubeconfig string)
}

var nativeFiles *nativeLayer

// releaseKubeDir ends the hold prepareKubeDir kept on ~/.kube for this kubeconfig, if it kept one.
// Delete and Create defer it, so every way out lets go.
func releaseKubeDir(kubeconfig string) {
	if nativeFiles != nil {
		nativeFiles.release(kubeconfig)
	}
}

// errUnsupportedFiles is the answer of the file layer on a platform that has no owner to read
// (kubeconfig_other.go); it is never returned where fileChecksSupported is true.
var errUnsupportedFiles = errors.New("the dedicated kubeconfig cannot be checked on this platform")

// unsafeFile is a refusal of the file layer. The operation and the name are set by the caller;
// the reason is a fixed phrase of this file (never a path, an owner or a name), and goes to the log
// only.
func unsafeFile(reason string) error {
	return cluster.NewError(cluster.ClassKubeconfigUnsafe, "", cluster.Name{}, reason, nil)
}

// fileFailure wraps an error of the file system, which is none of the user's doing and is not a
// statement about the file (permission denied on ~/.kube, a full disk). What is logged and wrapped
// is the errno alone (errnoOf): the text of a *fs.PathError holds the path, so the home of the
// user and their name, in a log that gets pasted into an issue.
func fileFailure(err error) error {
	if err == nil {
		return nil
	}
	err = errnoOf(err)
	return cluster.NewError(cluster.ClassUnknown, "", cluster.Name{}, err.Error(), err)
}

// errnoOf strips the operation and the path of an error of the file system and keeps the errno
// (`permission denied`), which still matches fs.ErrPermission and the like through errors.Is. An
// error that carries no path is returned as it is.
func errnoOf(err error) error {
	var pathErr *fs.PathError
	var syscallErr *os.SyscallError
	var linkErr *os.LinkError
	switch {
	case errors.As(err, &pathErr):
		return pathErr.Err
	case errors.As(err, &syscallErr):
		return syscallErr.Err
	case errors.As(err, &linkErr):
		return linkErr.Err
	}
	return err
}

// ownedByUser reports an owner that is known and is the current user.
func ownedByUser(info fs.FileInfo) bool {
	owner, known := ownerOf(info)
	user, ok := currentUser()
	return known && ok && owner == user
}

// othersCanWrite reports a directory that someone but the user may write in: a write bit for
// others (the sticky bit does not excuse it here: a name in a sticky directory can still be
// created, and it is the directory the tool writes its file into; checkAncestors lets a sticky
// parent through, never ~/.kube), or a write bit for a group that is not the user's own. A group
// is the user's own when it is the primary group of the user AND it is private (groupIsPrivate:
// named like the user, the convention of the private groups). On a machine where every user shares
// one primary group (`users`, `domain users`) that group is not private and its write bit lets
// every other user in. A group that cannot be read counts as foreign when the group may write.
// Limit: the convention does not see the extra members someone added to a private group, nor a
// named ACL.
func othersCanWrite(info fs.FileInfo) bool {
	perm := info.Mode().Perm()
	if perm&0o002 != 0 {
		return true
	}
	if perm&0o020 == 0 {
		return false
	}
	group, known := groupOf(info)
	mine, ok := currentGroup()
	return !known || !ok || group != mine || !groupIsPrivate(group)
}

// ownedByUserOrRoot reports an owner that is known and is the current user or root: root owns
// /, /home and /tmp, and the user owns what is under the home.
func ownedByUserOrRoot(info fs.FileInfo) bool {
	owner, known := ownerOf(info)
	user, ok := currentUser()
	return known && (owner == 0 || (ok && owner == user))
}

// checkAncestors judges every parent of p, from its own parent up to the root, as OpenSSH's
// StrictModes does: a parent that is a link is refused (p is a resolved path, so a link there
// appeared after it was resolved), a parent that belongs to neither root nor the user is refused,
// and a parent that someone else may write in (othersCanWrite) must carry the sticky bit, so that
// /tmp stays acceptable and /home with a loose mode does not. Anyone who can rename a parent can
// put a directory of their own in place of ~/.kube between the check and the write of the tool.
// The reasons go to the log only. Nothing is created, changed or started.
func checkAncestors(p string) error {
	for a := filepath.Dir(p); ; a = filepath.Dir(a) {
		info, err := os.Lstat(a)
		switch {
		case err != nil:
			return fileFailure(err)
		case info.Mode()&fs.ModeSymlink != 0:
			return unsafeFile("a parent of the kubeconfig directory changed while it was checked")
		case !ownedByUserOrRoot(info):
			return unsafeFile("a parent of the kubeconfig directory belongs to another user")
		case othersCanWrite(info) && info.Mode()&fs.ModeSticky == 0:
			return unsafeFile("a parent of the kubeconfig directory can be changed by another user")
		}
		if filepath.Dir(a) == a {
			return nil
		}
	}
}

// prepareKubeDir makes sure the directory of the dedicated file exists and that it, and every
// parent of it, is the user's alone to write in. The home is resolved with filepath.EvalSymlinks
// and judged with the parents of ~/.kube first (checkAncestors), whether ~/.kube exists, is a link
// or is missing: a home another uid can write in lets it rename ~/.kube, or the link, and put its
// own in place between the check and the write of the tool. A missing ~/.kube is then created 0700
// whatever the umask (createPrivateDir: the tool would create it 0755, and the directory holds
// kubeconfigs). An existing one is left exactly as it is (no chmod, its other files untouched) when
// its resolved path is a directory of the current user, or a link that resolves to one (~/.kube
// into dotfiles is common; the link is kept, nothing is written through it), no one else can write
// in it (othersCanWrite), and, for a link, the parents of what it reaches pass checkAncestors too.
// A regular file, a link to a file or to nothing, a directory of another user, one others can write
// in or under a parent that does not pass is ClassKubeconfigUnsafe, never replaced and never
// changed.
func prepareKubeDir(kubeconfig string) error {
	if nativeFiles != nil {
		return nativeFiles.prepareKubeDir(kubeconfig)
	}
	if !fileChecksSupported {
		return fileFailure(errUnsupportedFiles)
	}
	dir := filepath.Dir(kubeconfig)
	home, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil {
		return unsafeFile("the directory of the kubeconfig cannot be resolved")
	}
	kube := filepath.Join(home, filepath.Base(dir))
	if err := checkAncestors(kube); err != nil {
		return err
	}
	info, err := os.Lstat(kube)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// A concurrent creation makes Mkdir fail with ErrExist: refuse rather than judge a directory
		// that was not read.
		err := createPrivateDir(kube)
		var classified *cluster.Error
		if errors.As(err, &classified) {
			return err
		}
		return fileFailure(err)
	case err != nil:
		return fileFailure(err)
	}
	// The one place a link is followed, on purpose and for a directory only: what it reaches is
	// judged below, and nothing is written through it.
	resolved, err := filepath.EvalSymlinks(kube)
	if err != nil {
		return unsafeFile("the directory of the kubeconfig cannot be resolved")
	}
	if resolved != kube {
		if info, err = os.Lstat(resolved); err != nil {
			return unsafeFile("the directory of the kubeconfig cannot be resolved")
		}
	}
	if !info.IsDir() {
		return unsafeFile("the directory of the kubeconfig is not a directory")
	}
	if !ownedByUser(info) {
		return unsafeFile("the directory of the kubeconfig does not belong to the user")
	}
	if othersCanWrite(info) {
		return unsafeFile("the directory of the kubeconfig can be written to by others")
	}
	if resolved == kube {
		return nil // its parents were judged above
	}
	return checkAncestors(resolved)
}

// inspectDedicated judges the dedicated file with an lstat. An absent file is fileAbsent; a
// regular file of the user with the mode 0600 exactly and one name is fileResidue, or
// fileCredentials when it is larger than residueMaxBytes (judged by its size, never by reading it);
// everything else, a link
// (even to a perfect file, even to nothing) included, is fileUnsafe with a nil error. The error
// is for a file system that cannot be read.
func inspectDedicated(kubeconfig string) (fileState, error) {
	if nativeFiles != nil {
		return nativeFiles.inspectDedicated(kubeconfig)
	}
	if !fileChecksSupported {
		return fileUnsafe, fileFailure(errUnsupportedFiles)
	}
	info, err := os.Lstat(kubeconfig)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fileAbsent, nil
	case err != nil:
		return fileUnsafe, fileFailure(err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || !ownedByUser(info) {
		return fileUnsafe, nil
	}
	// A file with another name is not the dedicated one: the tool rewrites it in place, and what it
	// writes through this name it writes through the other. An unreadable count is no proof.
	if links, known := linkCount(info); !known || links != 1 {
		return fileUnsafe, nil
	}
	if info.Size() > residueMaxBytes {
		return fileCredentials, nil
	}
	return fileResidue, nil
}

// removeDedicated removes the dedicated file when it is a regular file, whatever it holds. The
// type is read by an lstat first: a link is never followed nor removed, and a directory never
// removed; both are refused. An absent file is a success.
func removeDedicated(kubeconfig string) error {
	if nativeFiles != nil {
		return nativeFiles.removeDedicated(kubeconfig)
	}
	if !fileChecksSupported {
		return fileFailure(errUnsupportedFiles)
	}
	info, err := os.Lstat(kubeconfig)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fileFailure(err)
	}
	if !info.Mode().IsRegular() {
		return unsafeFile("the dedicated kubeconfig is not a regular file")
	}
	if err := os.Remove(kubeconfig); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fileFailure(err)
	}
	return nil
}

// checkDedicatedPath is the input check of Delete that needs the machine: the path must be exactly
// the dedicated path of the cluster under the home of the user, recomputed here from
// os.UserHomeDir() and the name (cluster.CheckKubeconfig only reads the shape of a path, which
// another directory called .kube satisfies). A home that is empty or not absolute leaves nothing
// to compare with, and is refused the same way, before any input or output. The error is the one
// of the input, not a classified failure.
func checkDedicatedPath(name cluster.Name, kubeconfig string) error {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return cluster.ErrKubeconfigPath
	}
	if want, err := cluster.KubeconfigPath(home, name); err != nil || want != kubeconfig {
		return cluster.ErrKubeconfigPath
	}
	return nil
}

// withOperation sets the operation and the name on a *cluster.Error the file layer built without
// them. Any other error is returned as it is.
func withOperation(err error, op cluster.Operation, name cluster.Name) error {
	var classified *cluster.Error
	if errors.As(err, &classified) {
		classified.Op, classified.Name = op, name
	}
	return err
}
