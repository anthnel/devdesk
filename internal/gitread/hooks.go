package gitread

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The hooks a push would start (GG-24b). The executor switches every hook of the repository off for a
// push (the hooks directory is replaced by an empty one, and the hooks the configuration declares are
// turned off), so none of them runs from DevDesk. The view says so in the confirmation when the repository
// has one, and for that it only has to know the files are there: a probe by name, which opens nothing,
// reads nothing and starts nothing.

// The names of the hooks a push starts: `pre-push` before it sends anything, and `reference-transaction`
// around each update of a reference (the local remote-tracking one the push makes included).
const (
	HookPrePush              = "pre-push"
	HookReferenceTransaction = "reference-transaction"
)

// PushHooks says which of the hooks a push starts the repository has: a regular file that git would run
// (it has an execute bit, a link followed as git follows it). A file that is not executable, a folder and
// a missing path are none, as they are for git (a `pre-push.sample` is none too).
type PushHooks struct {
	PrePush              bool
	ReferenceTransaction bool
}

// Any reports whether at least one of the hooks is there.
func (h PushHooks) Any() bool { return h.PrePush || h.ReferenceTransaction }

// hooksGOOS is the system the probe judges an executable for: a seam, so that a test stands on Windows,
// where no file has an execute bit and git runs a hook by its name.
var hooksGOOS = runtime.GOOS

// probePushHooks looks for the two hooks in the directory git would take them from: the value of
// core.hooksPath when one is set (a relative path is relative to the top of the work tree, where git runs
// hooks; `~/` is the user's home), else the `hooks` folder of the common git directory. A value that
// cannot be resolved (`~user/`, an empty one) means no hook is known. Nothing is opened: each name costs
// one `stat`.
func probePushHooks(top, commonDir, hooksPath string, hasHooksPath bool) PushHooks {
	dir, ok := hooksDirectory(top, commonDir, hooksPath, hasHooksPath)
	if !ok {
		return PushHooks{}
	}
	return PushHooks{PrePush: hookExists(dir, HookPrePush), ReferenceTransaction: hookExists(dir, HookReferenceTransaction)}
}

func hooksDirectory(top, commonDir, hooksPath string, hasHooksPath bool) (string, bool) {
	if !hasHooksPath {
		if commonDir == "" {
			return "", false
		}
		if !filepath.IsAbs(commonDir) {
			commonDir = filepath.Join(top, commonDir)
		}
		return filepath.Join(commonDir, "hooks"), true
	}
	p := hooksPath
	switch {
	case p == "":
		return "", false
	case p == "~" || strings.HasPrefix(p, "~/"):
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", false
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	case strings.HasPrefix(p, "~"):
		return "", false
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(top, p)
	}
	return p, true
}

// hookExists reports whether dir holds a hook called name that git would run. `stat` follows a link, as
// git does when it runs the hook; a dangling link, a folder and a file with no execute bit are none.
func hookExists(dir, name string) bool {
	info, err := os.Stat(filepath.Join(dir, name))
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return hooksGOOS == "windows" || info.Mode().Perm()&0o111 != 0
}
