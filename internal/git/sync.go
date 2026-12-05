package git

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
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
//
// **It runs no program of the repository** (GX-5, DEVDESK-906, D209). The fetches
// go through the Network profile of the git executor and the fast-forward through
// WriteLocal: no hook runs (the post-merge of git-lfs and the reference-transaction
// of a repository included: this revises DEVDESK-753, which kept them), nor the file
// system monitor, nor a credential helper, ssh command, upload-pack or other program
// the repository's own configuration names; the user's own configuration still
// supplies the credential helpers and the ssh command. What stays is what runs no
// program: the tags it forces (rule 3) and the pruning of the remote-tracking
// branches the remote deleted. A local filter driver still runs when the
// fast-forward checks files out (git-lfs's smudge is one): emptying it would write a
// pointer where the content belongs.
func Sync(repoPath string, opts SyncOptions) (SyncResult, error) {
	ctx := context.Background()
	repoPath, err := filepath.Abs(repoPath)
	if err != nil {
		return SyncResult{}, err
	}
	// A plain `git fetch` names no remote, and the executor refuses a fetch that does not
	// (--all and the groups of remotes start a child process it cannot hand its options):
	// the remote is the one a plain fetch would use, which is also the one the tags follow.
	remote, err := tagRemote(ctx, repoPath)
	if err != nil {
		return SyncResult{}, err
	}
	var (
		moved    []string
		withheld bool
	)
	if remote != "" {
		// Tags before branches: once the tags agree with the remote, a
		// repository configured with `tagOpt = --tags` has nothing left for its
		// own fetch to refuse.
		if moved, withheld, err = syncTags(ctx, repoPath, remote, opts); err != nil {
			return SyncResult{TokenWithheld: withheld}, err
		}
		// --prune drops remote-tracking branches the remote deleted; --no-prune-tags
		// keeps fetch.pruneTags from extending that to local tags (see syncTags).
		res, err := fetch(ctx, repoPath, opts.Token, opts.TokenURL, []string{"--quiet", "--prune", "--no-prune-tags"}, remote)
		withheld = withheld || res.TokenWithheld
		if err != nil {
			return SyncResult{TokenWithheld: withheld}, err
		}
	}
	result, err := reconcile(ctx, repoPath)
	result.MovedTags = moved
	result.TokenWithheld = withheld
	return result, err
}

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

// fetch is one command of the Network profile. A token without the origin it was chosen for,
// or for a remote the caller did not name, is no token.
func fetch(ctx context.Context, repoPath, token, tokenURL string, opts []string, revs ...string) (gitexec.Result, error) {
	if !isHTTP(tokenURL) {
		token = ""
	}
	res, err := gitexec.Run(ctx, gitexec.Spec{
		Repo: repoPath, Profile: gitexec.Network, Sub: "fetch", Opts: opts, Revs: revs,
		Token: token, TokenOrigin: tokenURL,
	})
	if err != nil {
		return res, reason(res, err)
	}
	return res, nil
}

// reconcile decides, once everything is fetched, whether the branch can move.
func reconcile(ctx context.Context, repoPath string) (SyncResult, error) {

	// Order matters below: a repository can be several of these at once, and
	// the first answer is the one that explains why nothing moved.
	if _, err := read(ctx, repoPath, "symbolic-ref", []string{"--quiet"}, "HEAD"); err != nil {
		return skipped("detached HEAD"), nil
	}
	upstream, err := read(ctx, repoPath, "rev-parse", []string{"--verify", "--abbrev-ref", "--symbolic-full-name"}, "@{u}")
	if err != nil {
		return skipped("no upstream branch"), nil
	}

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
		result.Outcome = SyncSkipped
		result.Reason = fmt.Sprintf("diverged — %s ahead", plural(ahead, "commit"))
		return result, nil
	}
	if dirty, err := isDirty(ctx, repoPath); err != nil {
		return SyncResult{}, err
	} else if dirty {
		result.Outcome = SyncSkipped
		result.Reason = "uncommitted changes"
		return result, nil
	}

	if _, err := run(ctx, call{repo: repoPath, profile: gitexec.WriteLocal, sub: "merge",
		opts: []string{"--ff-only", "--quiet"}, revs: []string{"@{u}"}}); err != nil {
		return SyncResult{}, err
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

// remoteURL is RemoteURL for the top of a repository.
func remoteURL(ctx context.Context, top string) (string, error) {
	out, err := read(ctx, top, "remote get-url", nil, "origin")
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
	// TokenWithheld says a token was given and none was sent, because the repository's own
	// configuration rewrites the URL of its remote (url.<base>.insteadOf or pushInsteadOf):
	// the request would have gone to a host the caller did not choose. The fetch ran
	// without it, and a repository that needs it fails with git's authentication error.
	TokenWithheld bool
}

func skipped(why string) SyncResult {
	return SyncResult{Outcome: SyncSkipped, Reason: why}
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
// remote is the one tagRemote found. A repository with no such remote — a
// local-only one, or a branch tracking "." — has no tags to follow, and Sync
// does not call this: it has nothing to fetch either.
func syncTags(ctx context.Context, repoPath, remote string, opts SyncOptions) (moved []string, withheld bool, err error) {
	before, err := tagTargets(ctx, repoPath)
	if err != nil {
		return nil, false, err
	}
	res, err := fetch(ctx, repoPath, opts.Token, opts.TokenURL, []string{"--quiet", "--no-tags", "--no-prune"}, remote, "+refs/tags/*:refs/tags/*")
	if err != nil {
		return nil, res.TokenWithheld, err
	}
	after, err := tagTargets(ctx, repoPath)
	if err != nil {
		return nil, res.TokenWithheld, err
	}
	for name, old := range before {
		if target, ok := after[name]; ok && target != old {
			moved = append(moved, name)
		}
	}
	sort.Strings(moved)
	return moved, res.TokenWithheld, nil
}

// tagRemote is the remote a plain `git fetch` would use: the current branch's
// own, or `origin`. Empty when that remote does not exist. An error is a
// repository git cannot be asked about, which a sync must say and not take for
// a repository with nothing to fetch.
func tagRemote(ctx context.Context, repoPath string) (string, error) {
	remote := "origin"
	if branch, err := read(ctx, repoPath, "symbolic-ref", []string{"--quiet", "--short"}, "HEAD"); err == nil {
		if name, err := read(ctx, repoPath, "config", []string{"--get"}, "branch."+strings.TrimSpace(branch)+".remote"); err == nil {
			remote = strings.TrimSpace(name)
		}
	}
	out, err := read(ctx, repoPath, "remote", nil)
	if err != nil {
		return "", err
	}
	for _, name := range strings.Fields(out) {
		if name == remote {
			return remote, nil
		}
	}
	return "", nil
}

// tagTargets maps each local tag to the object it names — the tag object for
// an annotated tag, so re-annotating one on the same commit counts as a move.
func tagTargets(ctx context.Context, repoPath string) (map[string]string, error) {
	out, err := read(ctx, repoPath, "for-each-ref", []string{"--format=%(refname:strip=2) %(objectname)"}, "refs/tags")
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
