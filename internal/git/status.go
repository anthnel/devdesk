package git

import (
	"context"
	"strings"
)

// RepoStatus is what a working copy says about itself without touching the
// network.
//
// It was read in two places that did not quite agree: the workspaces view
// counted modified and untracked files and both divergence directions with its
// own `execGit`, while this package counted the divergence again in
// `divergence` for the sync. A second consumer — the MCP server (§3.38) — is
// what made a third copy the obvious mistake to avoid.
type RepoStatus struct {
	// Branch is the checked-out branch, or "HEAD" when it is detached.
	Branch string

	// Remote is `origin` exactly as it is stored, SCP-like syntax included.
	// Turning it into something a user reads, or a browser opens, is the
	// caller's business.
	Remote string

	Modified  int
	Untracked int

	// HasUpstream says whether the branch tracks anything. Without it, Ahead
	// and Behind at zero mean both "in step with the remote" and "there is no
	// remote to be in step with", which is exactly the pair a caller has to
	// tell apart before reporting either.
	HasUpstream bool

	// Ahead is the number of local commits the upstream does not have.
	Ahead int

	// Behind is the number of upstream commits the working copy does not have —
	// and it is **only as fresh as the last fetch** (D35). It is read from
	// `@{u}`, the local remote-tracking ref, which nothing in this function
	// moves: a repository forty commits behind reads 0 until something fetches.
	// Sync is what makes it true, because it fetches first and always.
	Behind int

	// LastTags are the tags on the commit of the nearest tag reachable from
	// HEAD, lightweight or annotated — several when one commit carries 2, 2.4
	// and 2.4.2 — highest version first. Empty means what it says for a
	// repository — no tag reachable from here — and not an error: most
	// repositories are never tagged at all, so this is the ordinary case
	// rather than the exception.
	LastTags []string
}

// ReadStatus reads a working copy. It runs no network operation, so what it
// reports about the upstream is as old as the last fetch — see RepoStatus.Behind.
//
// A field that cannot be read is left at its zero value rather than failing the
// whole read: a repository with no upstream, or a fresh one with no commits, is
// an ordinary repository and not an error. Only a path that is not a repository
// comes back as one.
func ReadStatus(repoPath string) (RepoStatus, error) {
	var status RepoStatus
	ctx := context.Background()

	// The existence check is a question about the location rather than about HEAD,
	// because a repository that has just been initialised has no commit yet and
	// every question about HEAD fails on it. Gating on one of those questions is
	// what made a fresh repository report no untracked files — it has nothing
	// but untracked files.
	//
	// The directory may lie below the top of its repository (a scan target is a
	// folder of one): git answers for the whole repository from there, and so
	// does this.
	top, err := topOf(ctx, repoPath)
	if err != nil {
		return status, err
	}

	status.Branch = branchOf(ctx, top)

	if remote, err := remoteURL(ctx, top); err == nil {
		status.Remote = remote
	}

	// A listed repository is not a trusted one: the status runs under the Read profile,
	// which switches off the file system monitor, the hooks and the filter drivers of its
	// configuration (GX-0, DEVDESK-890; GX-5, DEVDESK-906).
	if out, err := read(ctx, top, "status", []string{"--porcelain"}); err == nil {
		status.Modified, status.Untracked = countPorcelain(out)
	}

	// A branch with no upstream makes rev-list fail rather than answer zero,
	// which is what distinguishes the two.
	if behind, ahead, err := divergence(ctx, top); err == nil {
		status.HasUpstream = true
		status.Behind, status.Ahead = behind, ahead
	}

	status.LastTags = lastTagsOf(ctx, top)

	return status, nil
}

// branchOf names the checked-out branch, including one that has no commit yet.
//
// symbolic-ref answers for an unborn HEAD, which rev-parse does not; rev-parse
// answers for a detached HEAD, which symbolic-ref does not. Both are ordinary
// states of a working copy, so both are asked.
func branchOf(ctx context.Context, repoPath string) string {
	if out, err := read(ctx, repoPath, "symbolic-ref", []string{"--short"}, "HEAD"); err == nil {
		return strings.TrimSpace(out)
	}
	if out, err := read(ctx, repoPath, "rev-parse", []string{"--verify", "--abbrev-ref"}, "HEAD"); err == nil {
		return strings.TrimSpace(out)
	}
	return ""
}

// lastTagsOf names every tag on the commit of the nearest tag reachable from
// HEAD, highest version first, or nil when the repository has none — that is
// the common case, not a failure, so the error `git describe` returns for it
// is discarded rather than propagated.
//
// describe picks one tag when several share a commit, and which one is not
// something to rely on; listing the commit's tags is what makes the answer
// whole. `^{commit}` peels an annotated tag to the commit it names, and
// --points-at matches annotated tags through the same peeling.
func lastTagsOf(ctx context.Context, repoPath string) []string {
	out, err := read(ctx, repoPath, "describe", []string{"--tags", "--abbrev=0"})
	if err != nil {
		return nil
	}
	nearest := strings.TrimSpace(out)
	// for-each-ref filters like `git tag --list` (the same code) and is on the Read profile,
	// which the porcelain `tag` is not. The tag's name is the glued value of an option whose
	// name is fixed here: it cannot become an option.
	out, err = read(ctx, repoPath, "for-each-ref",
		[]string{"--points-at=" + nearest + "^{commit}", "--sort=-v:refname", "--format=%(refname:strip=2)"}, "refs/tags")
	if tags := strings.Fields(out); err == nil && len(tags) > 0 {
		return tags
	}
	return []string{nearest}
}

// countPorcelain splits `git status --porcelain` into what is tracked and
// changed, and what git has never seen.
func countPorcelain(out string) (modified, untracked int) {
	for _, line := range strings.Split(out, "\n") {
		if len(line) < 2 {
			continue
		}
		if line[:2] == "??" {
			untracked++
			continue
		}
		modified++
	}
	return modified, untracked
}
