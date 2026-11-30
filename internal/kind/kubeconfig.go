package kind

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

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
// What remains open, and is accepted (plan D29): a file that becomes a link between the judgement
// and the tool, or between the tool and the removal. The removal re-reads the type with an lstat
// and unlinks a name (a link is never removed, a directory is refused), so a link planted in
// that window costs the user nothing but a residue file left behind.

// fileState is the judgement of the dedicated file before the tool runs.
type fileState int

const (
	// fileAbsent: nothing at the path (a cluster that was never created, or already deleted).
	fileAbsent fileState = iota
	// fileResidue: a regular file of the user, of mode exactly 0600: what the tool leaves.
	fileResidue
	// fileUnsafe: anything else (a link, a directory, a special file, another mode, another
	// owner, an owner that cannot be read). It is a state, not an error: the caller refuses.
	fileUnsafe
)

// errUnsupportedFiles is the answer of the file layer on a platform that has no owner to read
// (kubeconfig_other.go); it is never returned where fileChecksSupported is true.
var errUnsupportedFiles = errors.New("the dedicated kubeconfig cannot be checked on this platform")

// unsafeFile is a refusal of the file layer. The operation and the name are set by the caller;
// the reason goes to the log only, never a path.
func unsafeFile(reason string) error {
	return cluster.NewError(cluster.ClassKubeconfigUnsafe, "", cluster.Name{}, reason, nil)
}

// fileFailure wraps an error of the file system, which is none of the user's doing and is not a
// statement about the file (permission denied on ~/.kube, a full disk).
func fileFailure(err error) error {
	if err == nil {
		return nil
	}
	return cluster.NewError(cluster.ClassUnknown, "", cluster.Name{}, err.Error(), err)
}

// ownedByUser reports an owner that is known and is the current user.
func ownedByUser(info fs.FileInfo) bool {
	owner, known := ownerOf(info)
	user, ok := currentUser()
	return known && ok && owner == user
}

// prepareKubeDir makes sure the directory of the dedicated file exists and is the user's. A
// missing one is created 0700, whatever the umask (the chmod is explicit), because the tool would
// create it 0755 and it holds kubeconfigs. An existing one is left exactly as it is (no chmod,
// its other files untouched), when it is a directory of the user or a link that resolves to one
// (~/.kube is often a link into dotfiles); anything else is refused and never replaced.
func prepareKubeDir(kubeconfig string) error {
	if !fileChecksSupported {
		return fileFailure(errUnsupportedFiles)
	}
	dir := filepath.Dir(kubeconfig)
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// A concurrent creation makes Mkdir fail with ErrExist: refuse rather than judge a directory
		// that was not read. The chmod that follows acts on the directory just made.
		if err := os.Mkdir(dir, 0o700); err != nil {
			return fileFailure(err)
		}
		return fileFailure(os.Chmod(dir, 0o700))
	case err != nil:
		return fileFailure(err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		// The one place a link is followed, on purpose and for a directory only: what it reaches is
		// judged below, and nothing is written through it.
		if info, err = os.Stat(dir); err != nil {
			return unsafeFile("the directory of the kubeconfig is a link that does not reach a directory")
		}
	}
	if !info.IsDir() {
		return unsafeFile("the directory of the kubeconfig is not a directory")
	}
	if !ownedByUser(info) {
		return unsafeFile("the directory of the kubeconfig does not belong to the user")
	}
	return nil
}

// inspectDedicated judges the dedicated file with an lstat. An absent file is fileAbsent; a
// regular file of the user with the mode 0600 exactly is fileResidue; everything else, a link
// (even to a perfect file, even to nothing) included, is fileUnsafe with a nil error. The error
// is for a file system that cannot be read.
func inspectDedicated(kubeconfig string) (fileState, error) {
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
	return fileResidue, nil
}

// removeDedicated removes the dedicated file when it is a regular file, whatever it holds. The
// type is read by an lstat first: a link is never followed nor removed, and a directory never
// removed; both are refused. An absent file is a success.
func removeDedicated(kubeconfig string) error {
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

// withOperation sets the operation and the name on a *cluster.Error the file layer built without
// them. Any other error is returned as it is.
func withOperation(err error, op cluster.Operation, name cluster.Name) error {
	var classified *cluster.Error
	if errors.As(err, &classified) {
		classified.Op, classified.Name = op, name
	}
	return err
}
