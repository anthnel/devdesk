package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// Sync brings one repository up to date with its upstream (§3.17).
//
// It is the counterpart of Clone: the explorer creates what is missing, this
// reconciles what exists. Four rules shape it, and all but the third are a
// refusal rather than a cleverness.
//
//  1. **It fetches first, always, whatever the working tree looks like.** The
//     "unpulled" count DevDesk shows comes from `@{u}`, the *local*
//     remote-tracking ref, which nothing moved until now — so it read 0 on a
//     repository forty commits behind (D35). A sync that decided from that
//     number would be reconciling against an answer it had not checked.
//
//  2. **It only fast-forwards.** No merge commit, no rebase, no stash. A
//     divergence is a decision about someone's unpublished work, and a tool
//     that guesses at it can destroy hours in a keystroke the user cannot undo.
//
//  3. **Tags follow the remote, forced.** A tag rewritten upstream either
//     stays stale here without a word (a plain fetch never updates a tag it
//     already has) or fails the whole fetch with "would clobber existing tag"
//     when the repository asks for every tag (`tagOpt = --tags`). Both left the
//     branch unsynced or wrong, so the tags are fetched first, forced, and
//     every one that moved is named in MovedTags: a tag has no reflog, and its
//     old target is otherwise gone without a trace.
//
//  4. **It never pushes.** Sync is the pull direction. Publishing is a separate
//     intent with separate failure modes, and nothing about "reconcile what
//     exists" implies it.
//
// A repository it declines is still better off than before: the fetch happened,
// so its counts are true and the row finally says how far behind it really is.
func Sync(repoPath string, opts SyncOptions) (SyncResult, error) {
	// Tags before branches: once the tags agree with the remote, a
	// repository configured with `tagOpt = --tags` has nothing left for its
	// own fetch to refuse.
	moved, err := syncTags(repoPath, opts.Token)
	if err != nil {
		return SyncResult{}, err
	}
	// --prune drops remote-tracking branches the remote deleted; --no-prune-tags
	// keeps fetch.pruneTags from extending that to local tags (see syncTags).
	if _, err := run(repoPath, opts.Token, "fetch", "--quiet", "--prune", "--no-prune-tags"); err != nil {
		return SyncResult{}, err
	}
	result, err := reconcile(repoPath)
	result.MovedTags = moved
	return result, err
}

// reconcile decides, once everything is fetched, whether the branch can move.
func reconcile(repoPath string) (SyncResult, error) {

	// Order matters below: a repository can be several of these at once, and
	// the first answer is the one that explains why nothing moved.
	if _, err := run(repoPath, "", "symbolic-ref", "--quiet", "HEAD"); err != nil {
		return skipped("detached HEAD"), nil
	}
	upstream, err := run(repoPath, "", "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")
	if err != nil {
		return skipped("no upstream branch"), nil
	}

	behind, ahead, err := divergence(repoPath)
	if err != nil {
		return SyncResult{}, err
	}

	result := SyncResult{Behind: behind, Ahead: ahead, Upstream: strings.TrimSpace(upstream)}

	// Nothing to pull. Local commits waiting to be pushed do not change that:
	// sync is the pull direction, and rule 3 leaves them alone.
	if behind == 0 {
		result.Outcome = SyncUpToDate
		return result, nil
	}
	if ahead > 0 {
		result.Outcome = SyncSkipped
		result.Reason = fmt.Sprintf("diverged — %s ahead", plural(ahead, "commit"))
		return result, nil
	}
	if dirty, err := isDirty(repoPath); err != nil {
		return SyncResult{}, err
	} else if dirty {
		result.Outcome = SyncSkipped
		result.Reason = "uncommitted changes"
		return result, nil
	}

	if _, err := run(repoPath, "", "merge", "--ff-only", "--quiet", "@{u}"); err != nil {
		return SyncResult{}, err
	}
	result.Outcome = SyncUpdated
	return result, nil
}

// RemoteURL returns a repository's `origin` URL, in whatever form it is stored.
//
// The caller needs it to decide which credential, if any, may be offered to
// this repository — a question this package deliberately does not answer.
func RemoteURL(repoPath string) (string, error) {
	out, err := run(repoPath, "", "remote", "get-url", "origin")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// SyncOptions is what a sync needs beyond the path.
type SyncOptions struct {
	// Token authenticates the fetch over HTTPS. It must be a credential for the
	// repository's own remote host: the caller decides, because this package
	// cannot know which forge a working copy on disk came from. Empty means the
	// fetch is expected to succeed without one.
	Token string
}

// SyncOutcome is what a sync did to one repository.
type SyncOutcome int

const (
	// SyncUpToDate: the fetch found nothing to pull.
	SyncUpToDate SyncOutcome = iota
	// SyncUpdated: the branch was fast-forwarded.
	SyncUpdated
	// SyncSkipped: fetched, but not merged. Reason says why, and it is never a
	// failure — the repository is in the state its owner left it in.
	SyncSkipped
)

// SyncResult is what one repository's sync established.
type SyncResult struct {
	Outcome SyncOutcome
	// Behind and Ahead are counted after the fetch, so unlike the workspaces
	// listing's own columns they are current.
	Behind   int
	Ahead    int
	Upstream string
	Reason   string
	// MovedTags names the local tags the remote rewrote and the sync moved to
	// follow it, sorted. It is filled whatever the outcome — a skipped or
	// up-to-date repository has had its tags fetched all the same.
	MovedTags []string
}

func skipped(reason string) SyncResult {
	return SyncResult{Outcome: SyncSkipped, Reason: reason}
}

// syncTags force-fetches every tag from the remote the current branch pulls
// from, and returns the local tags that now point somewhere else.
//
// It never prunes: `--prune` with a tag refspec deletes every tag the remote
// does not have, which is a tag someone made here and never pushed. That is
// also what a global `fetch.prune = true` does to this refspec, so the flag is
// passed explicitly rather than assumed absent.
//
// The branch fetch in Sync prunes, and `fetch.pruneTags = true` (or
// `remote.<name>.pruneTags`) would make that prune cover refs/tags/* too,
// deleting the same local-only tags this function keeps. Sync therefore passes
// `--no-prune-tags` there (git 2.17+, DEVDESK-135).
//
// A repository with no such remote — a local-only one, or a branch tracking
// "." — has no tags to follow, and that is not an error: the branch fetch
// after it decides what the repository's remotes allow.
func syncTags(repoPath, token string) ([]string, error) {
	remote := tagRemote(repoPath)
	if remote == "" {
		return nil, nil
	}
	before, err := tagTargets(repoPath)
	if err != nil {
		return nil, err
	}
	if _, err := run(repoPath, token, "fetch", "--quiet", "--no-tags", "--no-prune", remote, "+refs/tags/*:refs/tags/*"); err != nil {
		return nil, err
	}
	after, err := tagTargets(repoPath)
	if err != nil {
		return nil, err
	}
	var moved []string
	for name, old := range before {
		if target, ok := after[name]; ok && target != old {
			moved = append(moved, name)
		}
	}
	sort.Strings(moved)
	return moved, nil
}

// tagRemote is the remote a plain `git fetch` would use: the current branch's
// own, or `origin`. Empty when that remote does not exist.
func tagRemote(repoPath string) string {
	remote := "origin"
	if branch, err := run(repoPath, "", "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		if name, err := run(repoPath, "", "config", "--get", "branch."+strings.TrimSpace(branch)+".remote"); err == nil {
			remote = strings.TrimSpace(name)
		}
	}
	out, err := run(repoPath, "", "remote")
	if err != nil {
		return ""
	}
	for _, name := range strings.Fields(out) {
		if name == remote {
			return remote
		}
	}
	return ""
}

// tagTargets maps each local tag to the object it names — the tag object for
// an annotated tag, so re-annotating one on the same commit counts as a move.
func tagTargets(repoPath string) (map[string]string, error) {
	out, err := run(repoPath, "", "for-each-ref", "--format=%(refname:strip=2) %(objectname)", "refs/tags")
	if err != nil {
		return nil, err
	}
	targets := make(map[string]string)
	for _, line := range strings.Split(out, "\n") {
		if name, target, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			targets[name] = target
		}
	}
	return targets, nil
}

// divergence counts what separates HEAD from its upstream, in both directions.
func divergence(repoPath string) (behind, ahead int, err error) {
	out, err := run(repoPath, "", "rev-list", "--count", "--left-right", "@{u}...HEAD")
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("unreadable rev-list output: %q", strings.TrimSpace(out))
	}
	if behind, err = strconv.Atoi(fields[0]); err != nil {
		return 0, 0, fmt.Errorf("unreadable behind count: %w", err)
	}
	if ahead, err = strconv.Atoi(fields[1]); err != nil {
		return 0, 0, fmt.Errorf("unreadable ahead count: %w", err)
	}
	return behind, ahead, nil
}

// isDirty reports whether the working tree has anything uncommitted, untracked
// files included: a fast-forward can refuse to overwrite one, and a refusal is
// better reported before the merge than as git's error after it.
//
// A status consults the repository's own core.fsmonitor, so it runs hardened
// (GX-0, DEVDESK-890): the fetch before it is the user's request, this read is not.
func isDirty(repoPath string) (bool, error) {
	out, err := runReadOnly(context.Background(), repoPath, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// run executes one git command in a repository and returns its stdout.
//
// It carries the same non-interactive environment as Clone. A `git fetch` is a
// network call like any other, and left to itself it reaches the credential
// helper — which on Windows writes to the console over the rendered frame and
// then waits on a browser. That was §3.16's observed failure, and nothing about
// it was specific to cloning.
func run(repoPath, token string, args ...string) (string, error) {
	return runContext(context.Background(), repoPath, token, args...)
}

// runContext is run with a context, so a long fetch can be abandoned.
func runContext(ctx context.Context, repoPath, token string, args ...string) (string, error) {
	return runContextMax(ctx, repoPath, token, 0, args...)
}

// ErrOutputTooLarge is returned when a command wrote more than it was allowed.
var ErrOutputTooLarge = errors.New("output is larger than allowed")

// capWriter collects output up to max bytes (no limit when max is 0) and fails
// the write past it, which makes the child's stdout copy fail and stops the
// process instead of buffering whatever it wants to say.
type capWriter struct {
	buf      strings.Builder
	max      int64
	exceeded bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	if w.max > 0 && int64(w.buf.Len()+len(p)) > w.max {
		w.exceeded = true
		return 0, ErrOutputTooLarge
	}
	return w.buf.Write(p)
}

// hardening is the configuration a read-only command runs with, ahead of its
// own arguments: the repository is not trusted, and its .git/config or hooks
// must not make a read run a program of its choosing (DEVDESK-753). A -c option
// wins over every configuration file. /dev/null also works for git on Windows,
// which maps it itself.
//
// It stops the two hooks a status reaches without any user action, the file
// system monitor and the repository's hooks. Other settings that name a program
// (a filter driver, an external diff) are not covered.
//
// Only runReadOnly applies it. Sync, clone, fetch and pull go through
// runContextMax, which leaves the repository's hooks alone: a post-merge hook
// such as git-lfs's is part of what the user asked for when syncing.
func hardening() []string {
	return []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull}
}

// runContextMax is runContext with a ceiling on what stdout may hold.
func runContextMax(ctx context.Context, repoPath, token string, max int64, args ...string) (string, error) {
	return runGit(ctx, false, repoPath, token, max, args...)
}

// runReadOnly runs a command that only reads a repository, with the hardening
// above and without taking the index lock: a status must not make a concurrent
// git of the user fail for no reason.
func runReadOnly(ctx context.Context, repoPath string, args ...string) (string, error) {
	return runGit(ctx, true, repoPath, "", 0, args...)
}

func runGit(ctx context.Context, readOnly bool, repoPath, token string, max int64, args ...string) (string, error) {
	env := nonInteractiveEnv(token)
	if readOnly {
		args = append(hardening(), args...)
		env = append(env, "GIT_OPTIONAL_LOCKS=0")
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repoPath
	cmd.Env = env

	stdout := &capWriter{max: max}
	var stderr strings.Builder
	cmd.Stdin = nil
	cmd.Stdout = stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		// The process may die of the broken pipe before Run reports the write
		// error, so the flag is the reliable signal.
		if stdout.exceeded {
			return "", ErrOutputTooLarge
		}
		if reason := lastLine(stderr.String()); reason != "" {
			return "", fmt.Errorf("%s", reason)
		}
		return "", err
	}
	return stdout.buf.String(), nil
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}
