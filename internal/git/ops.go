// Package git is what DevDesk asks git about a working copy and what it does to one: the
// status of a listed repository, its state, the sync (`F` of the workspaces view), the
// clone and the archive of a template. It starts git only through internal/gitexec.
//
// It lives outside internal/gitlab on purpose. Cloning was a GitLab operation
// and could take the configured token for granted; syncing is not — the
// workspaces view reconciles whatever is on disk, and a repository there may
// have any remote at all. A package named after one forge is the wrong place to
// decide which host a credential may be sent to, and the wrong place to tempt
// anyone into deciding it by default.
package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// CloneOptions is what a clone needs beyond the URL.
type CloneOptions struct {
	// Token authenticates over HTTPS. Empty means the clone is expected to
	// succeed without one — SSH, or a public repository.
	Token string
}

// Clone clones a Git repository to the target path.
//
// repoURL is the full URL to clone (HTTPS or SSH) or an absolute path;
// targetPath is the absolute path where the repo should be cloned. The clone
// runs in a directory of its own, so a relative source path is not read from the
// working directory of DevDesk.
//
// **Nothing here may prompt.** DevDesk owns the terminal, and a `git` that
// wants credentials does not simply fail: stdin is the null device, so git's
// own prompt is skipped and the *credential helper* takes over. A helper is a
// separate process — Git Credential Manager on Windows — which writes its
// `info: please complete authentication in your browser` to the console
// directly, over the top of the rendered frame, and then waits. The frame is
// corrupted, the row spins for ever, and nothing on screen says why.
//
// So the executor forbids every interactive path (gitexec.Clone, the Network
// switches), and the token DevDesk already holds is passed in instead. A clone
// that still cannot authenticate fails immediately, with git's own reason. What
// it brings in runs nothing either: no hook of a template, no file system
// monitor, no submodule.
func Clone(repoURL, targetPath string, opts CloneOptions) error {
	// An absolute path: the clone runs in a directory of its own, and a relative target
	// would be read from there.
	dir, err := filepath.Abs(targetPath)
	if err != nil {
		return err
	}
	res, err := gitexec.Clone(context.Background(), gitexec.CloneSpec{URL: repoURL, Dir: dir, Token: opts.Token})
	if err != nil {
		return reason(res, err)
	}
	return nil
}

// remoteReadFailure is the line git prints when the transport — ssh, most
// often — could not reach the repository. It is always followed by the same
// two-line advice, and preceded by the transport's own reason.
const remoteReadFailure = "fatal: Could not read from remote repository."

// lastLine returns the line of git's stderr that says why it failed.
//
// Usually that is the final non-empty line; the lines above it are progress.
// The exception is a transport failure, where git ends with a generic footer
// ("Please make sure you have the correct access rights / and the repository
// exists.") and the actual reason — "Host key verification failed.",
// "Permission denied (publickey)." — is the line ssh wrote just before it.
// Reporting the footer's last line told the user nothing at all.
func lastLine(output string) string {
	lines := nonEmptyLines(output)
	for i, line := range lines {
		if line != remoteReadFailure {
			continue
		}
		if i > 0 && !strings.HasPrefix(lines[i-1], "Cloning into ") {
			return lines[i-1]
		}
		return line
	}
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}

// nonEmptyLines splits git's stderr into trimmed, non-empty lines. A carriage
// return separates lines too: progress rewrites itself with one.
func nonEmptyLines(output string) []string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// DirExists checks if a directory exists at the given path
func DirExists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.IsDir()
}
