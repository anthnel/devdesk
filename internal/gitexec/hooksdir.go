package gitexec

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// The directory every profile but Commit gives core.hooksPath: a real, empty directory
// DevDesk made, so no hook is found. Not the null device, which is NUL on Windows and no
// directory at all. It is private (mode 0700) and its name is random, so nobody can make
// one with hooks under a name this process will use; it is checked at each use and made
// again if it is gone or holds anything. One empty directory per process is left in the
// temporary directory.
var emptyHooks struct {
	mu  sync.Mutex
	dir string
}

// usableHooksDir says the directory is still what was made: a real directory (not a link
// that was put in its place: Lstat does not follow it, so IsDir is false for one), private, ours and empty.
func usableHooksDir(d string) bool {
	fi, err := os.Lstat(d)
	if err != nil || !fi.IsDir() || !privateAndOurs(fi) {
		return false
	}
	entries, err := os.ReadDir(d)
	return err == nil && len(entries) == 0
}

func emptyHooksDir() (string, error) {
	emptyHooks.mu.Lock()
	defer emptyHooks.mu.Unlock()
	if d := emptyHooks.dir; d != "" {
		if usableHooksDir(d) {
			return d, nil
		}
	}
	d, err := os.MkdirTemp("", "devdesk-nohooks-")
	if err != nil {
		return "", fmt.Errorf("gitexec: creating the empty hooks directory: %w", err)
	}
	// a relative TMPDIR makes a relative name, which git resolves from the root of the work tree
	// (core.hooksPath, and the path of a program nothing is at): the directory is named absolutely
	abs, err := filepath.Abs(d)
	if err != nil {
		_ = os.Remove(d)
		return "", fmt.Errorf("gitexec: naming the empty hooks directory: %w", err)
	}
	emptyHooks.dir = abs
	return abs, nil
}
