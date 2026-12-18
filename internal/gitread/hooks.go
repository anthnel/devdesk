package gitread

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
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
	// NotExecutable says, per file hook and in the order of commitFileHooks, that the repository has a regular file of
	// that name with no execute bit: git skips it with a hint (GG-33a). It is not a hook (Any and Count leave it out).
	NotExecutable [6]bool
	// Print is a SHA-256 of what the probe saw (GG-33a): by hook, its state, resolved path and `lstat` data (device,
	// inode, mode, size, mtime and ctime), the raw core.hooksPath and its scope, and a hash of the values of the
	// `hook.<name>.command` and `.event` keys. It opens no hook and keeps no value. It is zero for a repository the
	// probe never ran on (a bare one).
	Print [32]byte
}

// stamp is the `lstat` data of a hook that goes into Print. The ctime is the one date a program cannot set.
type stamp struct {
	Dev, Ino, Mode         uint64
	Size, MtimeNs, CtimeNs int64
}

// hookStamp reads the stamp of a file: a seam, so a test changes one field. The platform file says how.
var hookStamp = statOf

// commitHookOrder are the names of the file hooks of a commit in the order git starts them, the order of
// commitFileHooks and of CommitHooks.NotExecutable.
var commitHookOrder = [6]string{HookPostIndexChange, HookPreCommit, HookPrepareCommitMsg, HookCommitMsg, HookReferenceTransaction, HookPostCommit}

// NotExecutableNames are the names of the file hooks that are present with no execute bit, in the order git starts
// them; nil when there is none.
func (h CommitHooks) NotExecutableNames() []string {
	var names []string
	for i, no := range h.NotExecutable {
		if no {
			names = append(names, commitHookOrder[i])
		}
	}
	return names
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
	// files is the part of the fingerprint the probe knows: what it saw of each of the six hooks. The settings part
	// (core.hooksPath and its scope, the hook.* keys) is added by the caller that read them (printOf).
	files [32]byte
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
	return probeHooksScoped(top, commonDir, hooksPath, setting, "")
}

// probeHooksScoped is probeHooks for a core.hooksPath whose value in force came from a scope. A value of the user's own
// files (system, global) is the user's choice, not the repository's text: the folder it names is a root the probe trusts
// for the hooks, wherever it is (a company folder outside the home), except what hooksDirectory refuses (a network or
// device path, `~user/`, an empty value) and the root of the file system. A value of the repository (local, worktree)
// keeps the limits of the three roots.
func probeHooksScoped(top, commonDir, hooksPath string, setting hooksSetting, scope string) hookProbe {
	unseen := hookProbe{commit: CommitHooks{Unknown: true}}
	if hooksGOOS != "linux" || setting == hooksUnknown {
		return unseen
	}
	roots := trustedRoots(top, commonDir)
	dir, ok := hooksDirectory(top, commonDir, hooksPath, setting == hooksSet)
	if !ok {
		return unseen
	}
	userScope := setting == hooksSet && (scope == "system" || scope == "global")
	if !userScope && !under(dir, roots) {
		return unseen
	}
	// a `..` that follows a name is resolved on the text by the probe and through the link by the system: the
	// folder git uses cannot be told, so a commit says unknown (a push keeps the textual answer)
	dotdot := setting == hooksSet && dotDotAfterName(hooksPath)
	got, ran := boundedProbe(func() hookProbe {
		dir, roots := dir, roots
		if userScope {
			// the folder the user's own file names is a root, but the one the system reaches: a link to a mounted share or to
			// `/` is judged by where it leads. The resolution asks the file system, so it runs here, under the bound.
			real, ok := resolveHooksDir(dir)
			if !ok || filepath.Dir(real) == real {
				return unseen
			}
			dir, roots = real, addRoot(slices.Clone(roots), real)
		}
		state := probeFound
		seen := func(name string) hookSeen {
			s := seeHook(dir, name, roots)
			state = max(state, s.state)
			return s
		}
		prePush, refTx := seen(HookPrePush), seen(HookReferenceTransaction)
		var six [6]hookSeen
		for i, name := range commitHookOrder {
			if name == HookReferenceTransaction {
				six[i] = refTx
			} else {
				six[i] = seen(name)
			}
		}
		h := hookProbe{
			push: PushHooks{PrePush: prePush.exec, ReferenceTransaction: refTx.exec},
			commit: CommitHooks{
				PostIndexChange: six[0].exec, PreCommit: six[1].exec, PrepareCommitMsg: six[2].exec,
				CommitMsg: six[3].exec, ReferenceTransaction: six[4].exec, PostCommit: six[5].exec,
			},
			files: filesPrint(six),
		}
		for i, s := range six {
			h.commit.NotExecutable[i] = s.notExec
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

// evalHooksPath resolves the links of a path: a seam, so a test can make a folder resolve to a place a real file system
// cannot be made to show.
var evalHooksPath = filepath.EvalSymlinks

// resolveHooksDir returns the folder the system reaches for a hooks path of the user's own files, links resolved as far as
// the path exists (a folder that is not there holds no hook, and the part beyond what exists is appended as written). It
// refuses what the probe never follows: a network or device path, and anything it cannot resolve.
func resolveHooksDir(dir string) (string, bool) {
	rest := ""
	for p := dir; ; {
		real, err := evalHooksPath(p)
		if err == nil {
			if networkPath(real) {
				return "", false
			}
			return filepath.Join(real, rest), true
		}
		parent := filepath.Dir(p)
		if !errors.Is(err, os.ErrNotExist) || parent == p {
			return "", false
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

// filesPrint hashes what the probe saw of the six hooks, in the order of git: the state, the resolved path of the
// final file and its stamp. Nothing is opened to make it.
func filesPrint(six [6]hookSeen) [32]byte {
	h := sha256.New()
	for i, s := range six {
		writeFields(h, commitHookOrder[i], s.kind(), strconv.Itoa(int(s.state)), strconv.Quote(s.path),
			u(s.stamp.Dev), u(s.stamp.Ino), u(s.stamp.Mode), strconv.FormatInt(s.stamp.Size, 10),
			strconv.FormatInt(s.stamp.MtimeNs, 10), strconv.FormatInt(s.stamp.CtimeNs, 10))
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func u(v uint64) string { return strconv.FormatUint(v, 10) }

// writeFields writes one line of '|'-separated fields to the hash.
func writeFields(h interface{ Write([]byte) (int, error) }, fields ...string) {
	_, _ = h.Write([]byte(strings.Join(fields, "|") + "\n"))
}

// fingerprint is the fingerprint of the hooks a commit would start: what the probe saw of the six files, the raw
// core.hooksPath with its scope, and a hash of the values of the hook.<name>.command and .event keys (kept nowhere).
func fingerprint(files [32]byte, c stateConfig) [32]byte {
	h := sha256.New()
	h.Write(files[:])
	writeFields(h, "hooksPath", strconv.Itoa(int(c.hooks)), strconv.Quote(c.hooksPath), strconv.Quote(c.hooksScope))
	values := append([]string(nil), c.hookValues...)
	slices.Sort(values)
	for _, v := range values {
		writeFields(h, strconv.Quote(v))
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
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
	add := func(r string) { roots = addRoot(roots, r) }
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

// addRoot adds r to the roots, unless it is the root of the file system (a root equal to its own parent).
func addRoot(roots []string, r string) []string {
	if r = filepath.Clean(r); filepath.Dir(r) != r {
		return append(roots, r)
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
	s := seeHook(dir, name, roots)
	return s.exec, s.state
}

// hookSeen is what the walk to one hook found: whether git would run it (exec), whether it is a regular file with no
// execute bit that git skips (notExec), what the walk proved, and for a regular file the path it ended at (every
// link resolved) and its stamp.
type hookSeen struct {
	exec, notExec bool
	state         probeState
	path          string
	stamp         stamp
}

// kind is the word of the fingerprint for what was found.
func (s hookSeen) kind() string {
	switch {
	case s.exec:
		return "exec"
	case s.notExec:
		return "plain"
	case s.state == probeUnknown:
		return "unknown"
	}
	return "absent"
}

// seeHook walks to the hook called name in dir. Only `lstat` and `readlink` are called, on a path inside the roots:
// the file is never opened or read, so a FIFO or a file nobody can read costs nothing.
func seeHook(dir, name string, roots []string) hookSeen {
	info, path, st := statWithin(filepath.Join(dir, name), roots)
	if st != probeFound {
		return hookSeen{state: st}
	}
	if !info.Mode().IsRegular() {
		return hookSeen{state: probeAbsent}
	}
	seen := hookSeen{path: path, stamp: hookStamp(info)}
	if info.Mode().Perm()&0o111 != 0 {
		seen.exec, seen.state = true, probeFound
		return seen
	}
	seen.notExec, seen.state = true, probeAbsent
	return seen
}

// statWithin is a `stat` that never leaves the roots: it walks the path below the root that holds it, `lstat`
// for each component, and a link is resolved by text and the target held to the roots again, at most
// maxHookLinks times. Where it would leave them, or cannot be sure (a call that fails otherwise than "not there",
// too many links, a `..` in a link's target after a name), it answers probeUnknown; a component that is not there
// is probeAbsent. The path it ended at, every link resolved, comes with the answer.
func statWithin(path string, roots []string) (os.FileInfo, string, probeState) {
	cur := filepath.Clean(path)
	for hops := 0; hops <= maxHookLinks; hops++ {
		root, ok := rootOf(cur, roots)
		if !ok {
			return nil, "", probeUnknown
		}
		rel, err := filepath.Rel(root, cur)
		if err != nil {
			return nil, "", probeUnknown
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
					return nil, "", probeAbsent
				}
				return nil, "", probeUnknown
			}
			if info.Mode()&os.ModeSymlink == 0 {
				if i < len(parts)-1 && !info.IsDir() {
					return nil, "", probeAbsent // a file with something below it: nothing can be there
				}
				continue
			}
			target, err := readlinkHook(at)
			if err != nil || networkPath(target) || dotDotAfterName(target) {
				return nil, "", probeUnknown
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
				return nil, "", probeUnknown
			}
			return info, at, probeFound
		}
	}
	return nil, "", probeUnknown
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
