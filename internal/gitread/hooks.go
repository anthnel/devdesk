package gitread

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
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

// The names of the other hooks a commit starts (GG-32): `post-index-change` when the index is written, then
// `pre-commit`, `prepare-commit-msg` and `commit-msg` before the commit is made, `reference-transaction` around
// the update of the branch and `post-commit` after it. `reference-transaction` is the push's too.
const (
	HookPreCommit        = "pre-commit"
	HookPrepareCommitMsg = "prepare-commit-msg"
	HookCommitMsg        = "commit-msg"
	HookPostCommit       = "post-commit"
	HookPostIndexChange  = "post-index-change"
)

// CommitHooks says which of the hooks a commit starts the repository has, found as the hooks of a push are (a
// probe by name that opens nothing, reads nothing and starts nothing), and how many hooks the user's configuration
// declares for one of those events (git 2.54 or later: `hook.<name>.event`). The executor does not turn any of them
// off for a commit, so every one of them runs from DevDesk. GG-33a names them in a confirmation; until then the
// view refuses to commit in a repository that has one. The struct holds no slice, so a RepoState stays comparable.
type CommitHooks struct {
	PreCommit, PrepareCommitMsg, CommitMsg, PostCommit, ReferenceTransaction, PostIndexChange bool
	// Configured is the number of hooks the configuration declares for an event a commit starts, FirstConfigured
	// the name of the first of them in the order of the configuration, raw (the repository's own text).
	Configured      int
	FirstConfigured string
	// Unknown says the probe could not tell whether the repository has a hook a commit would start: absence is
	// only ever said when the directory git would use was resolved and probed in full (a core.hooksPath outside
	// the roots the probe trusts, a link that leaves them, a `..` after a link, a call that failed otherwise than
	// "not there", a probe that ran past its bound, a setting git cannot resolve). A commit runs the hooks, so the
	// view refuses it on Unknown as on a hook that is there. The probe of a push keeps no such state.
	Unknown bool
}

// commitFileHooks are the file hooks, in the order git starts them (measured on git 2.47.3).
func (h CommitHooks) commitFileHooks() []struct {
	name string
	has  bool
} {
	return []struct {
		name string
		has  bool
	}{
		{HookPostIndexChange, h.PostIndexChange}, {HookPreCommit, h.PreCommit}, {HookPrepareCommitMsg, h.PrepareCommitMsg},
		{HookCommitMsg, h.CommitMsg}, {HookReferenceTransaction, h.ReferenceTransaction}, {HookPostCommit, h.PostCommit},
	}
}

// Count is the number of hooks a commit would start: the files found and the hooks of the configuration.
func (h CommitHooks) Count() int {
	n := h.Configured
	for _, f := range h.commitFileHooks() {
		if f.has {
			n++
		}
	}
	return n
}

// Any reports whether a commit would start at least one hook.
func (h CommitHooks) Any() bool { return h.Count() > 0 }

// First is the name of the first hook git would start: a file hook in the order of a commit, then the first of the
// configuration. It is empty when there is none.
func (h CommitHooks) First() string {
	for _, f := range h.commitFileHooks() {
		if f.has {
			return f.name
		}
	}
	if h.Configured > 0 {
		return h.FirstConfigured
	}
	return ""
}

// otherHookEvents are the events git is known to run hooks for that a commit does not start (githooks(5); the events of a
// commit are pre-commit, prepare-commit-msg, commit-msg, post-commit, reference-transaction and post-index-change). A configured
// hook whose event is one of these is not counted for a commit; every other event, known or not, is.
var otherHookEvents = set("applypatch-msg", "pre-applypatch", "post-applypatch", "pre-rebase", "post-checkout", "post-merge",
	"pre-push", "pre-receive", "update", "proc-receive", "post-receive", "post-update", "push-to-checkout", "post-rewrite",
	"sendemail-validate", "p4-changelist", "p4-prepare-changelist", "p4-post-changelist", "p4-pre-submit")

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, it := range items {
		m[it] = true
	}
	return m
}

// hookProbe is what one probe of the hooks directory finds: the hooks of a push and those of a commit.
type hookProbe struct {
	push   PushHooks
	commit CommitHooks
}

// hooksGOOS is the system the probe runs on: a seam, so that a test stands on another one. The probe is made
// only where a push exists (Linux and WSL2, which is Linux for the process: the writes of the view are greyed
// everywhere else, D211), and nowhere else asks the file system about a path a repository chose.
var hooksGOOS = runtime.GOOS

// The file system calls of the probe, seams so that a test counts them: a path the repository's own
// configuration chose (core.hooksPath) is asked about only when it lies inside a root the probe trusts.
var (
	lstatHook    = os.Lstat
	readlinkHook = os.Readlink
)

// The probe is bounded in time: an `lstat` on a dead hard NFS mount or an automount under a root never
// returns, and a read that waited for it would never answer. The probe runs in a goroutine ReadState waits
// for hooksProbeTimeout at most; past it the hooks are unknown (none is said) and the goroutine, which no
// system call can be taken back from, ends when its call does. At most maxStuckProbes calls are in flight
// at once, so a mount that never answers holds a few goroutines and no more: later reads say "unknown"
// at once. Both are variables so that a test does not wait.
var (
	hooksProbeTimeout = 300 * time.Millisecond
	maxStuckProbes    = int32(8)
	probesInFlight    atomic.Int32
)

// maxHookLinks bounds the links the probe follows to a hook.
const maxHookLinks = 16

// hooksSetting is what the configuration says of core.hooksPath.
type hooksSetting uint8

const (
	// hooksDefault: no value in any scope but the command line's, so the hooks folder of the common git
	// directory.
	hooksDefault hooksSetting = iota
	// hooksSet: a value.
	hooksSet
	// hooksUnknown: a key with no value (git reads it as an error), which says nothing of where the hooks are.
	hooksUnknown
)

// probePushHooks looks for the two hooks in the directory git would take them from: the value of
// core.hooksPath when one is set (a relative path is relative to the top of the work tree, where git runs
// hooks; `~/` is the user's home), else the `hooks` folder of the common git directory. A value that
// cannot be resolved (`~user/`, an empty one, a key with no value) or that lies outside what the probe
// trusts means no hook is known and nothing is asked of the file system.
//
// core.hooksPath is the repository's own text and is read with no audit, so the probe never follows it to
// a place the repository does not own: not a network or device path (`\\host\share`, `//host/share`,
// `\\?\`, `\\.\`: a connection, a hash), and not a path outside the work tree, the common git directory
// and the user's home (an automounted `/net/...` would mount a share, a stale mount would block the
// opening). Each link on the way is held to the same rule. Nothing is opened: one `lstat` for each
// component of the path.
func probePushHooks(top, commonDir, hooksPath string, setting hooksSetting) PushHooks {
	return probeHooks(top, commonDir, hooksPath, setting).push
}

// probeHooks is probePushHooks for the hooks of a push and of a commit together: one bounded probe, so a mount that
// never answers holds the same few goroutines whatever is looked for. The hooks of a push answer "none" for what the
// probe cannot see; the hooks of a commit say so (CommitHooks.Unknown), since a commit runs them.
func probeHooks(top, commonDir, hooksPath string, setting hooksSetting) hookProbe {
	unseen := hookProbe{commit: CommitHooks{Unknown: true}}
	if hooksGOOS != "linux" || setting == hooksUnknown {
		return unseen
	}
	roots := trustedRoots(top, commonDir)
	dir, ok := hooksDirectory(top, commonDir, hooksPath, setting == hooksSet)
	if !ok || !under(dir, roots) {
		return unseen
	}
	// a `..` that follows a name is resolved on the text by the probe and through the link by the system: the
	// folder git uses cannot be told, so a commit says unknown (a push keeps the textual answer)
	dotdot := setting == hooksSet && dotDotAfterName(hooksPath)
	got, ran := boundedProbe(func() hookProbe {
		state := probeFound
		has := func(name string) bool {
			found, st := hookState(dir, name, roots)
			state = max(state, st)
			return found
		}
		h := hookProbe{
			push: PushHooks{PrePush: has(HookPrePush), ReferenceTransaction: has(HookReferenceTransaction)},
			commit: CommitHooks{
				PreCommit: has(HookPreCommit), PrepareCommitMsg: has(HookPrepareCommitMsg), CommitMsg: has(HookCommitMsg),
				PostCommit: has(HookPostCommit), ReferenceTransaction: has(HookReferenceTransaction), PostIndexChange: has(HookPostIndexChange),
			},
		}
		h.commit.Unknown = state == probeUnknown
		return h
	})
	if !ran {
		return unseen
	}
	got.commit.Unknown = got.commit.Unknown || dotdot
	return got
}

// boundedProbe runs the probe for at most hooksProbeTimeout; past it, or when too many calls are stuck
// already, it did not run (false) and no hook is known.
func boundedProbe(probe func() hookProbe) (hookProbe, bool) {
	if probesInFlight.Add(1) > maxStuckProbes {
		probesInFlight.Add(-1)
		return hookProbe{}, false
	}
	done := make(chan hookProbe, 1) // buffered: a probe that ends after the wait does not block on it
	go func() {
		defer probesInFlight.Add(-1)
		done <- probe()
	}()
	timer := time.NewTimer(hooksProbeTimeout)
	defer timer.Stop()
	select {
	case h := <-done:
		return h, true
	case <-timer.C:
		return hookProbe{}, false
	}
}

// dotDotAfterName says a path has a `..` component after a component that is a name: `a/../b`, `/x/lnk/..`.
// Leading `..` components only climb out of where the path starts and are not in doubt.
func dotDotAfterName(p string) bool {
	named := false
	for _, part := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == filepath.Separator }) {
		switch part {
		case "", ".":
		case "..":
			if named {
				return true
			}
		default:
			named = true
		}
	}
	return false
}

// trustedRoots are the places a hooks directory may lie in: the work tree, the common git directory and the
// user's home. The root of the file system is never one (a `HOME=/`, or a repository at `/`, would make every
// path trusted, an automounted `/net/...` included): a root equal to its own parent is left out.
func trustedRoots(top, commonDir string) []string {
	var roots []string
	add := func(r string) {
		if r = filepath.Clean(r); filepath.Dir(r) != r {
			roots = append(roots, r)
		}
	}
	add(top)
	if commonDir != "" {
		if !filepath.IsAbs(commonDir) {
			commonDir = filepath.Join(top, commonDir)
		}
		add(commonDir)
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		add(home)
	}
	return roots
}

// networkPath says a path names a machine or a device and not a place of this one: a UNC path, a
// `\\?\` or `\\.\` path, or two slashes. It is judged on the text as written, whatever the system.
func networkPath(p string) bool {
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//")
}

// under reports whether the path lies in one of the roots, as text (no file system call).
func under(path string, roots []string) bool {
	path = filepath.Clean(path)
	for _, r := range roots {
		rel, err := filepath.Rel(r, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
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
	case p == "" || networkPath(p):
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

// probeState is what the probe of one path proved: found, absent (the walk of the path ended at a component that is
// not there, or at a file git would not run) or unknown (the walk could not be made in full).
type probeState uint8

const (
	probeFound probeState = iota
	probeAbsent
	probeUnknown
)

// hookExists reports whether dir holds a hook called name that git would run. A link is followed as git
// follows it, one component at a time and each target held to the trusted roots (statWithin); a dangling
// link, a folder and a file with no execute bit are none.
func hookExists(dir, name string, roots []string) bool {
	found, _ := hookState(dir, name, roots)
	return found
}

// hookState is hookExists with what the walk proved: a hook is found, or it is absent for a reason the walk
// reached the end of (a component that is not there, a file that is not a hook), or the walk could not tell.
func hookState(dir, name string, roots []string) (bool, probeState) {
	info, st := statWithin(filepath.Join(dir, name), roots)
	if st != probeFound {
		return false, st
	}
	if info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
		return true, probeFound
	}
	return false, probeAbsent
}

// statWithin is a `stat` that never leaves the roots: it walks the path below the root that holds it, `lstat`
// for each component, and a link is resolved by text and the target held to the roots again, at most
// maxHookLinks times. Where it would leave them, or cannot be sure (a call that fails otherwise than "not there",
// too many links, a `..` in a link's target after a name), it answers probeUnknown; a component that is not there
// is probeAbsent.
func statWithin(path string, roots []string) (os.FileInfo, probeState) {
	cur := filepath.Clean(path)
	for hops := 0; hops <= maxHookLinks; hops++ {
		root, ok := rootOf(cur, roots)
		if !ok {
			return nil, probeUnknown
		}
		rel, err := filepath.Rel(root, cur)
		if err != nil {
			return nil, probeUnknown
		}
		at := root
		parts := strings.Split(rel, string(filepath.Separator))
		if rel == "." {
			parts = nil
		}
		var info os.FileInfo
		followed := false
		for i, part := range parts {
			at = filepath.Join(at, part)
			if info, err = lstatHook(at); err != nil {
				if os.IsNotExist(err) {
					return nil, probeAbsent
				}
				return nil, probeUnknown
			}
			if info.Mode()&os.ModeSymlink == 0 {
				if i < len(parts)-1 && !info.IsDir() {
					return nil, probeAbsent // a file with something below it: nothing can be there
				}
				continue
			}
			target, err := readlinkHook(at)
			if err != nil || networkPath(target) || dotDotAfterName(target) {
				return nil, probeUnknown
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(at), target)
			}
			cur = filepath.Join(append([]string{filepath.Clean(target)}, parts[i+1:]...)...)
			followed = true
			break
		}
		if !followed {
			if info == nil {
				return nil, probeUnknown
			}
			return info, probeFound
		}
	}
	return nil, probeUnknown
}

// rootOf is the root that holds path.
func rootOf(path string, roots []string) (string, bool) {
	for _, r := range roots {
		if under(path, []string{r}) {
			return r, true
		}
	}
	return "", false
}
