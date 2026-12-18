package git

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitversion"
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
//     `git pull` is never run, so `pull.rebase`, `pull.ff`, `branch.<b>.rebase`
//     and `branch.<b>.mergeOptions` have no say in it.
//
//  3. **It writes its branches under `refs/remotes/<remote>/` and moves no reference elsewhere.** The fetch names
//     its own refspec, `+refs/heads/*:refs/remotes/<remote>/*`, and `--refmap=` with an
//     empty value switches off the refspecs the repository's configuration would add
//     (`remote.<name>.fetch`: a forced one could overwrite another local branch or a tag,
//     and git applies it even to a fetch that names its own refspec unless told not to).
//     A tag the remote moved keeps the value it has here (a tag has no reflog, and a tool
//     that rewrote it would lose the old target without a trace; the tags git follows by
//     itself, those that point into what it fetched, are brought as git brings them: it
//     creates new tags under `refs/tags/`, never moves one), and the remote-tracking branch of a branch the remote deleted stays
//     (`--no-prune` and `--no-prune-tags` are passed so that `fetch.prune`,
//     `fetch.pruneTags` and `remote.<name>.prune` cannot prune either). It used to
//     force the tags and prune (D209, revised by the user on 2026-12-07). An upstream that
//     lives under another name than `refs/remotes/<remote>/` is not refreshed by this
//     fetch, so the sync does not fast-forward to it (SkipUpstreamElsewhere). Known limits:
//     a remote that is hostile can create a tag named like a local branch (`git rev-parse
//     <name>` prefers the tag; the merge of F names `@{u}` and is not concerned), and two
//     remotes named `X/Y` and `X`, the second with a branch `Y/z`, write the same
//     `refs/remotes/X/Y/z` (git's own default: only remote-tracking references are lost, and
//     the next fetch rebuilds them).
//
//  4. **It never pushes.** Sync is the pull direction. Publishing is a separate
//     intent with separate failure modes, and nothing about "reconcile what
//     exists" implies it.
//
// A repository it declines is still better off than before: the fetch happened,
// so its counts are true and the row finally says how far behind it really is.
//
// **It runs no program of the repository** (GX-5, DEVDESK-906, D209). The fetch
// goes through the Network profile of the git executor and the fast-forward through
// WriteLocal: no hook runs (the post-merge of git-lfs and the reference-transaction
// of a repository included: this revises DEVDESK-753, which kept them), nor the file
// system monitor, nor a credential helper, ssh command, upload-pack or other program
// the repository's own configuration names; the user's own configuration still
// supplies the credential helpers and the ssh command. A local filter driver still runs
// when the fast-forward checks files out (git-lfs's smudge is one): emptying it would
// write a pointer where the content belongs.
//
// `F` of `ws` and `F` of the git view are this function (GG-22): the same remote, the same
// executor, the same refusals.
func Sync(repoPath string, opts SyncOptions) (SyncResult, error) {
	return SyncContext(context.Background(), repoPath, opts)
}

// SyncContext is Sync under a context, which ends the fetch and the fast-forward: the git view
// stops a sync with it. An error of a command that ran is a *SyncError, whose Error text is the
// reason git gave (what `ws` has always shown) and which carries the raw error and the output of the
// command for a caller that classifies it.
func SyncContext(ctx context.Context, repoPath string, opts SyncOptions) (SyncResult, error) {
	repoPath, err := filepath.Abs(repoPath)
	if err != nil {
		return SyncResult{}, err
	}
	// A plain `git fetch` names no remote, and the executor refuses a fetch that does not
	// (--all and the groups of remotes start a child process it cannot hand its options):
	// the remote is the one a plain fetch would use.
	remote, configured, err := branchRemote(ctx, repoPath)
	if err != nil {
		return SyncResult{}, err
	}
	if opts.Remote != "" {
		// the caller showed a remote before it asked: it is fetched only if it is still the one
		switch {
		case remote != opts.Remote:
			return SyncResult{}, ErrRemoteChanged
		case !configured:
			return SyncResult{}, ErrRemoteNotConfigured
		}
	}
	var withheld bool
	if configured {
		if !ValidRemoteName(remote) {
			return SyncResult{}, ErrInvalidRemoteName
		}
		// the refspec is built from the name that was just checked, by structure: a valid name holds no
		// colon, star, space or dash at its start, so it cannot add a destination or turn into an option
		refspec := "+refs/heads/*:refs/remotes/" + remote + "/*"
		res, err := fetch(ctx, repoPath, opts.Token, opts.TokenURL,
			[]string{"--quiet", "--no-prune", "--no-prune-tags", "--refmap="}, remote, refspec)
		withheld = res.TokenWithheld
		if err != nil {
			return SyncResult{TokenWithheld: withheld}, &SyncError{Step: StepFetch, Result: res, Err: err}
		}
		syncStep(stepFetched)
	}
	trackedUnder := ""
	if configured {
		trackedUnder = "refs/remotes/" + remote + "/"
	}
	result, err := reconcile(ctx, repoPath, trackedUnder)
	if configured {
		result.Remote = remote
	}
	result.TokenWithheld = withheld
	return result, err
}

// SyncStep says which command of a sync failed.
type SyncStep int

const (
	// StepFetch is the fetch of the remote: a failure of it is the network's, or the remote's.
	StepFetch SyncStep = iota + 1
	// StepMerge is the fast-forward: a failure of it is the work tree's, whatever the network did.
	StepMerge
)

// SyncError is the failure of a command a sync ran. Error is the reason git gave (the last line of
// its standard error, as `ws` has always shown), Err is the executor's own error (an
// *gitexec.ExitError, ErrTimeout, a cancellation) and Result is what the command printed, so that a
// caller can say more than the one line.
type SyncError struct {
	Step   SyncStep
	Result gitexec.Result
	Err    error
}

func (e *SyncError) Error() string { return reason(e.Result, e.Err).Error() }
func (e *SyncError) Unwrap() error { return e.Err }

// The refusals of a sync before it starts a command. Each one starts nothing.
var (
	// ErrInvalidRemoteName is a remote whose name cannot be a reference name: it could be read as an
	// option or hide a control character, and it never reaches a command.
	ErrInvalidRemoteName = errors.New("the remote name is not valid")
	// ErrRemoteChanged is SyncOptions.Remote naming another remote than the one the branch pulls from
	// now: the configuration changed between the display and the sync.
	ErrRemoteChanged = errors.New("the remote of the branch changed")
	// ErrRemoteNotConfigured is SyncOptions.Remote naming a remote the repository does not hold.
	ErrRemoteNotConfigured = errors.New("the remote is not configured")
)

// SyncRefusal says, in a fixed sentence, that the executor would not start the sync because of
// the git itself: older than gitversion.Minimum, or a version that cannot be read (D216). It is
// false for any other failure, which keeps its own handling. The sentence holds a version and the
// minimum, never a path or a word git said.
func SyncRefusal(err error) (string, bool) {
	var old gitexec.ErrGitTooOld
	switch {
	case errors.As(err, &old):
		return fmt.Sprintf("Git %s is too old to sync: DevDesk needs %s or later", old.Have, gitversion.Minimum.MajorMinor()), true
	case errors.Is(err, gitexec.ErrGitVersionUnreadable):
		return fmt.Sprintf("Cannot read the git version — DevDesk needs %s or later to sync", gitversion.Minimum.MajorMinor()), true
	}
	return "", false
}

// isHTTP says a URL is an http or https one: the only kind a token is for.
func isHTTP(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && u.Host != "" && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https"))
}

// fetch is one command of the Network profile; its error is the executor's own. A token without the origin it was chosen for,
// or for a remote the caller did not name, is no token.
func fetch(ctx context.Context, repoPath, token, tokenURL string, opts []string, revs ...string) (gitexec.Result, error) {
	if !isHTTP(tokenURL) {
		token = ""
	}
	return gitexec.Run(ctx, gitexec.Spec{
		Repo: repoPath, Profile: gitexec.Network, Sub: "fetch", Opts: opts, Revs: revs,
		Token: token, TokenOrigin: tokenURL,
	})
}

// reconcile decides, once everything is fetched, whether the branch can move.
//
// trackedUnder is the namespace the fetch refreshed ("refs/remotes/<remote>/"), "" when nothing was
// fetched: an upstream outside it was not refreshed, so what `@{u}` says is as old as the last
// fetch someone else made and the branch is not moved to it.
func reconcile(ctx context.Context, repoPath, trackedUnder string) (SyncResult, error) {

	// Order matters below: a repository can be several of these at once, and
	// the first answer is the one that explains why nothing moved.
	if _, err := read(ctx, repoPath, "symbolic-ref", []string{"--quiet"}, "HEAD"); err != nil {
		// a command that the context ended says nothing about HEAD
		if cerr := ctx.Err(); cerr != nil {
			return SyncResult{}, cerr
		}
		return skipped(SkipDetached, "detached HEAD"), nil
	}
	full, err := read(ctx, repoPath, "rev-parse", []string{"--verify", "--symbolic-full-name"}, "@{u}")
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return SyncResult{}, cerr
		}
		return skipped(SkipNoUpstream, "no upstream branch"), nil
	}
	full = strings.TrimSpace(full)
	if trackedUnder != "" && !strings.HasPrefix(full, trackedUnder) {
		return skipped(SkipUpstreamElsewhere, "upstream is not refreshed by the fetch"), nil
	}
	upstream := strings.TrimPrefix(strings.TrimPrefix(full, "refs/remotes/"), "refs/heads/")

	behind, ahead, err := divergence(ctx, repoPath)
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
		result.Outcome, result.Skip = SyncSkipped, SkipDiverged
		result.Reason = fmt.Sprintf("diverged — %s ahead", plural(ahead, "commit"))
		return result, nil
	}
	if dirty, err := isDirty(ctx, repoPath); err != nil {
		return SyncResult{}, err
	} else if dirty {
		result.Outcome, result.Skip = SyncSkipped, SkipDirty
		result.Reason = "uncommitted changes"
		return result, nil
	}

	// A stop asked for before the merge starts is honored: nothing is moved. Once it starts it is not
	// interrupted: ending the process group in the middle of the writing of the work tree would leave
	// it half updated, and F refused afterwards for a tree that has changes. The merge ends by itself,
	// and the executor bounds it with the time limit of its profile (a minute: a Git LFS smudge that
	// downloads files can run past it, and then fails with git's own error).
	syncStep(stepReady)
	if err := ctx.Err(); err != nil {
		return SyncResult{}, err
	}
	syncStep(stepMerging)
	// only `merge --ff-only`: never `git pull`, so no setting of the user's makes it a merge or a rebase
	res, err := gitexec.Run(context.WithoutCancel(ctx), gitexec.Spec{Repo: repoPath, Profile: gitexec.WriteLocal, Sub: "merge",
		Opts: []string{"--ff-only", "--quiet"}, Revs: []string{"@{u}"}})
	if err != nil {
		return SyncResult{}, &SyncError{Step: StepMerge, Result: res, Err: err}
	}
	result.Outcome = SyncUpdated
	return result, nil
}

// RemoteURL returns a repository's `origin` URL, in whatever form it is stored.
//
// The caller needs it to decide which credential, if any, may be offered to
// this repository — a question this package deliberately does not answer.
//
// The directory may lie below the top of the repository: the remote is the repository's.
func RemoteURL(repoPath string) (string, error) {
	ctx := context.Background()
	top, err := topOf(ctx, repoPath)
	if err != nil {
		return "", err
	}
	return remoteURL(ctx, top)
}

// RemoteURLOf returns the URL of the named remote, in whatever form it is stored, under a
// context. It is RemoteURL for a remote that is not always `origin`: the git view fetches the
// remote of the upstream, and asks for that one's URL before it decides whether the forge token
// may be read at all. A name ValidRemoteName refuses is ErrInvalidRemoteName, nothing started.
func RemoteURLOf(ctx context.Context, repoPath, remote string) (string, error) {
	if !ValidRemoteName(remote) {
		return "", ErrInvalidRemoteName
	}
	top, err := topOf(ctx, repoPath)
	if err != nil {
		return "", err
	}
	return namedRemoteURL(ctx, top, remote)
}

// remoteURL is RemoteURL for the top of a repository.
func remoteURL(ctx context.Context, top string) (string, error) {
	return namedRemoteURL(ctx, top, "origin")
}

// namedRemoteURL is the URL of one remote of the repository at its top.
func namedRemoteURL(ctx context.Context, top, remote string) (string, error) {
	out, err := read(ctx, top, "remote get-url", nil, remote)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// topOf finds the top of the repository a directory belongs to, which is where the executor
// runs a command (it acts on the top of a repository and nothing else). A directory that is
// in no repository is ErrNotARepository.
func topOf(ctx context.Context, dir string) (string, error) {
	loc, err := locate(ctx, dir)
	if err != nil {
		return "", err
	}
	return loc.Top, nil
}

// locate is gitexec.Locate for a path as a caller wrote it: the executor takes absolute
// paths only, and a scan target typed by the user may be relative to the working directory.
func locate(ctx context.Context, dir string) (gitexec.Location, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return gitexec.Location{}, err
	}
	return gitexec.Locate(ctx, abs)
}

// ErrNotARepository is returned for a directory that is in no git repository.
var ErrNotARepository = gitexec.ErrNotARepository

// SyncOptions is what a sync needs beyond the path.
type SyncOptions struct {
	// Token authenticates the fetch over HTTPS. It must be a credential for the forge
	// named by TokenURL: the caller decides, because this package cannot know which forge
	// a working copy on disk came from. Empty means the fetch is expected to succeed
	// without one.
	Token string
	// TokenURL is the forge the token was chosen for (its configured URL; the scheme, host
	// and port count). The token is offered only to a remote whose URL, every rewrite applied,
	// is of that origin, and never when the repository's own configuration rewrites that URL
	// or shapes the connection (url.<base>.insteadOf, a proxy, a name resolved elsewhere, a
	// certificate store, a verification off...): the remote a sync fetches is the branch's, which
	// is not always the `origin` the caller looked at. SyncResult.TokenWithheld says so.
	TokenURL string
	// Remote, when set, is the remote the caller showed before it asked for the sync: the sync
	// fetches it only if it is still the one the current branch pulls from and the repository still
	// holds it (ErrRemoteChanged and ErrRemoteNotConfigured otherwise, with nothing started). Empty is
	// whatever the branch pulls from, which is what `ws` asks.
	Remote string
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

// SkipReason is why a sync fetched and did not merge.
type SkipReason int

const (
	// SkipNone: the sync was not skipped.
	SkipNone SkipReason = iota
	// SkipDetached: HEAD is on no branch.
	SkipDetached
	// SkipNoUpstream: the branch has no upstream that exists.
	SkipNoUpstream
	// SkipDiverged: the branch and its upstream each have commits the other lacks.
	SkipDiverged
	// SkipDirty: the work tree has changes, untracked files included.
	SkipDirty
	// SkipUpstreamElsewhere: the upstream is not under refs/remotes/<remote>/, which is the only place the
	// fetch writes, so it was not refreshed.
	SkipUpstreamElsewhere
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
	// Skip says why a skipped sync was, as a value a caller can act on; Reason is the same in words.
	Skip SkipReason
	// Remote is the remote that was fetched; empty when the repository holds none the branch pulls
	// from (nothing was fetched).
	Remote string
	// TokenWithheld says a token was given and none was sent, because the repository's own
	// configuration rewrites the URL of its remote (url.<base>.insteadOf or pushInsteadOf):
	// the request would have gone to a host the caller did not choose. The fetch ran
	// without it, and a repository that needs it fails with git's authentication error.
	TokenWithheld bool
}

func skipped(skip SkipReason, why string) SyncResult {
	return SyncResult{Outcome: SyncSkipped, Skip: skip, Reason: why}
}

// branchRemote is the remote a plain `git fetch` would use: the current branch's own, or `origin`,
// as the configuration spells it, and whether the repository holds a remote of that name (a local
// branch as upstream, "." , is none, and neither is a name nothing configures). An error is a
// repository git cannot be asked about, which a sync must say and not take for a repository with
// nothing to fetch.
func branchRemote(ctx context.Context, repoPath string) (remote string, configured bool, err error) {
	remote = "origin"
	branch, err := read(ctx, repoPath, "symbolic-ref", []string{"--quiet", "--short"}, "HEAD")
	if err == nil {
		name, err := read(ctx, repoPath, "config", []string{"--get"}, "branch."+strings.TrimSpace(branch)+".remote")
		if err == nil {
			remote = strings.TrimSpace(name)
		} else if cerr := ctx.Err(); cerr != nil {
			return "", false, cerr
		}
	} else if cerr := ctx.Err(); cerr != nil {
		return "", false, cerr
	}
	out, err := read(ctx, repoPath, "remote", nil)
	if err != nil {
		return "", false, err
	}
	// `git remote` prints one name a line: a name with a space in it is a name, not two
	for _, name := range strings.Split(out, "\n") {
		if strings.TrimSuffix(name, "\r") == remote {
			return remote, true, nil
		}
	}
	return remote, false, nil
}

// divergence counts what separates HEAD from its upstream, in both directions.
func divergence(ctx context.Context, repoPath string) (behind, ahead int, err error) {
	out, err := read(ctx, repoPath, "rev-list", []string{"--count", "--left-right"}, "@{u}...HEAD")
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
// A status consults the repository's own core.fsmonitor and its filter drivers, so it
// runs under the Read profile, which switches both off.
//
// A submodule is compared by the commit it points at and not by its content
// (`--ignore-submodules=dirty`, forced by the executor): the content of one is read
// by a git started in it, with a configuration nobody read.
func isDirty(ctx context.Context, repoPath string) (bool, error) {
	out, err := read(ctx, repoPath, "status", []string{"--porcelain"})
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

// The steps a sync tells syncStep it is at, between its commands: after the fetch, before the check
// that honors a stop, and right before the fast-forward starts.
const (
	stepFetched = "fetched"
	stepReady   = "ready"
	stepMerging = "merging"
)

// syncStep is called at each step of a sync. It does nothing; a test replaces it
// (SwapSyncStepForTest) to stop the sync at a place no real timing could reach.
var syncStep = func(string) {}
