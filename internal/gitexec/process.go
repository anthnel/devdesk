package gitexec

import (
	"os/exec"
	"time"
)

// GX-3 (DEVDESK-901): what happens to the processes git starts. exec.CommandContext ends git
// and nothing it started, so a hook, an ssh or a credential helper outlives a timeout or an
// esc, and a process with a terminal can write on the screen of the TUI. A command therefore
// runs in a group of its own, with no controlling terminal and no window, and the end of its
// context ends the whole group:
//
//   - Unix (Linux, macOS, WSL): a new session (Setsid), so the group is the command's own and a
//     hook that opens /dev/tty gets no terminal. The end of the context sends SIGTERM to the
//     group, so git can remove its lock files, waits termGrace for the group to leave, then
//     sends SIGKILL (process_unix.go).
//   - Windows: a job object whose termination ends every process in it, created before the
//     command runs, and CREATE_NO_WINDOW (process_windows.go).
//
// A command that ended by itself is not followed: what a hook left running after git exited is
// not stopped on Unix (the group may be gone and its number reused), and is on Windows (the
// job is closed with the command).

// startCommand starts cmd in a group of its own and returns what stops the group. The caller
// waits for the command, calls interrupt when its context ends and release when it ended.
func startCommand(cmd *exec.Cmd) (*procGroup, error) { return start(cmd) }

// DefaultTimeout is what Run gives a command whose Spec set none. They are the starting
// values of GX-1, confirmed with the process control (GX-3) and kept:
//
//   - Read, 30 s: a read of a repository that is not on a slow share takes a fraction of a
//     second, and the view shows its own load; 30 s is a ceiling for a pathological history
//     or a network file system, not a budget. The graph stories (GG-2b) measure the real
//     figures and pass their own Timeout where one read legitimately needs more.
//   - WriteLocal, 1 min: a switch, a merge or a restore on a large work tree writes many
//     files; no network is involved, so the wait is bounded by the disk.
//   - Network, 5 min: a fetch or a push of a large repository on a slow link. A transfer that
//     stalls does not wait this long: http.lowSpeedTime=60 ends it after a minute of silence,
//     and ssh runs with BatchMode, so nothing waits for a passphrase.
//   - Commit, none: its hooks are the user's own and may take minutes (a test suite, a
//     linter); an automatic stop would leave a half-run hook. The caller cancels the context
//     (esc) and the view warns after WarnAfter.
func DefaultTimeout(p Profile) time.Duration {
	switch p {
	case Read:
		return 30 * time.Second
	case WriteLocal:
		return time.Minute
	case Network:
		return 5 * time.Minute
	}
	return 0
}

// WarnAfter is how long a command of the profile may run before the view says it is still
// working and that esc stops it: one minute for a commit, whose hooks have no automatic stop,
// and zero (no warning) for the profiles that have a timeout. It is a threshold for the view
// to read, never a stop: Run itself never acts on it.
func WarnAfter(p Profile) time.Duration {
	if p == Commit {
		return time.Minute
	}
	return 0
}
