//go:build unix

package kind

import (
	"errors"
	"io/fs"
	"os"
	"syscall"

	"github.com/anthnel/devdesk/internal/cluster"
)

// fileChecksSupported: the owner of a file can be read, so the file layer can judge.
const fileChecksSupported = true

// ownerOf reads the owner out of a file's information. It is a variable only so a test can
// stand in for a file of another user, which cannot be made without root.
var ownerOf = func(info fs.FileInfo) (uid uint32, ok bool) {
	st, isStat := info.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, false
	}
	return st.Uid, true
}

// groupOf reads the group out of a file's information, like ownerOf (and a variable for the same
// reason: a test stands in for a directory of another group).
var groupOf = func(info fs.FileInfo) (gid uint32, ok bool) {
	st, isStat := info.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, false
	}
	return st.Gid, true
}

// linkCount is the number of names a file has; ok is false when the platform does not say.
func linkCount(info fs.FileInfo) (n uint64, ok bool) {
	st, isStat := info.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, false
	}
	return uint64(st.Nlink), true //nolint:gosec // a link count is never negative; the width differs by platform
}

// createPrivateDir makes dir with the mode 0700, whatever the umask. The mode is set through a
// descriptor of the directory just made, opened without following a link, never through the
// path: a path that became a link between the two calls would send a chmod elsewhere. The
// directory opened must be a directory of the user, so a swap for another one is refused.
func createPrivateDir(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // read-only descriptor
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.IsDir() || !ownedByUser(info) {
		return unsafeFile("the directory of the kubeconfig was replaced while it was made")
	}
	return f.Chmod(0o700)
}

// currentGroup is the primary group of the user DevDesk runs as.
func currentGroup() (uint32, bool) {
	return uint32(os.Getgid()), true //nolint:gosec // a gid is never negative on unix
}

// currentUser is the user DevDesk runs as.
func currentUser() (uint32, bool) {
	return uint32(os.Getuid()), true //nolint:gosec // a uid is never negative on unix
}

// secureCreated makes sure the dedicated kubeconfig the tool reported as written is a private
// file of the user (the contract of cluster.Backend: after a nil error from Create, 0600). It is
// opened without following a link and without waiting for a writer (O_NOFOLLOW, O_NONBLOCK: a
// named pipe would block an open for reading), judged on the descriptor it holds (a regular file
// of the user with one name) and, when its mode is not 0600, changed through that descriptor,
// never through the path. A file that is absent is ClassUnknown (the tool said done and wrote
// nothing: "not private to you" would be false); anything that is not a private regular file of
// the user is ClassKubeconfigUnsafe and nothing is changed. The caller sets the operation and the
// name.
func secureCreated(kubeconfig string) error {
	f, err := os.OpenFile(kubeconfig, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return cluster.NewError(cluster.ClassUnknown, "", cluster.Name{}, "no kubeconfig after a creation the tool reported as done", nil)
	case errors.Is(err, syscall.ELOOP):
		return unsafeFile("the dedicated kubeconfig is a link")
	case err != nil:
		return fileFailure(err)
	}
	defer f.Close() //nolint:errcheck // read-only descriptor
	info, err := f.Stat()
	if err != nil {
		return fileFailure(err)
	}
	if !info.Mode().IsRegular() {
		return unsafeFile("the dedicated kubeconfig is not a regular file")
	}
	if !ownedByUser(info) {
		return unsafeFile("the dedicated kubeconfig does not belong to the user")
	}
	if links, known := linkCount(info); !known || links != 1 {
		return unsafeFile("the dedicated kubeconfig has another name")
	}
	if info.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky) != 0o600 {
		return fileFailure(f.Chmod(0o600))
	}
	return nil
}
