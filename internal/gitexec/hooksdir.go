package gitexec

import (
	"fmt"
	"os"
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

func emptyHooksDir() (string, error) {
	emptyHooks.mu.Lock()
	defer emptyHooks.mu.Unlock()
	if d := emptyHooks.dir; d != "" {
		if entries, err := os.ReadDir(d); err == nil && len(entries) == 0 {
			return d, nil
		}
	}
	d, err := os.MkdirTemp("", "devdesk-nohooks-")
	if err != nil {
		return "", fmt.Errorf("gitexec: creating the empty hooks directory: %w", err)
	}
	emptyHooks.dir = d
	return d, nil
}
