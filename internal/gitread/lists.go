package gitread

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// StashEntry is one stash.
type StashEntry struct {
	// Index is the position, 0 for the newest (stash@{0}).
	Index int
	// Commit is the hash of the stash commit.
	Commit string
	// Time is when it was made.
	Time time.Time
	// Message is the reflog subject ("WIP on main: abc1234 first"), as written.
	Message string
}

// StashList is the stashes.
type StashList struct {
	Entries []StashEntry
	// Truncated says there are more than MaxStashes, or git was stopped at the cap.
	Truncated bool
}

// stashFormat is the record of a stash: three NUL-separated fields, the last ended by the NUL of -z.
const stashFormat = "--format=%H%x00%ct%x00%gs"

const stashFields = 3

// ReadStashes reads the stash list, newest first: `stash list -z`, which is a `log` of the
// stash reflog and so gets the options the executor puts on every diff command.
func ReadStashes(ctx context.Context, repo string) (StashList, error) {
	v, err := doStashes(ctx, repo)
	return v, fail("stashes", err)
}

func doStashes(ctx context.Context, repo string) (StashList, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "stash list",
		Opts:   []string{"-z", stashFormat, "--max-count=" + strconv.Itoa(MaxStashes+1)},
		MaxOut: maxStashOutput,
	})
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return StashList{}, err
	}
	entries, err := parseStashes(res.Stdout, cut)
	if err != nil {
		return StashList{}, err
	}
	list := StashList{Entries: entries, Truncated: cut}
	if len(entries) > MaxStashes {
		list.Entries, list.Truncated = entries[:MaxStashes], true
	}
	return list, nil
}

// parseStashes reads the output of `stash list -z` with stashFormat. truncated says the output
// was cut by a cap: a record that is not whole is dropped; otherwise it is ErrUnexpectedOutput.
func parseStashes(out string, truncated bool) ([]StashEntry, error) {
	tokens := strings.Split(out, "\x00")
	if tokens[len(tokens)-1] != "" && !truncated {
		return nil, ErrUnexpectedOutput
	}
	tokens = tokens[:len(tokens)-1]
	if len(tokens)%stashFields != 0 && !truncated {
		return nil, ErrUnexpectedOutput
	}
	var entries []StashEntry
	for i := 0; i+stashFields <= len(tokens); i += stashFields {
		f := tokens[i : i+stashFields]
		at, err := strconv.ParseInt(f[1], 10, 64)
		if !isHash(f[0]) || err != nil {
			return nil, ErrUnexpectedOutput
		}
		e := StashEntry{Index: len(entries), Commit: f[0], Message: f[2]}
		if at >= 0 && at < 1<<40 {
			e.Time = time.Unix(at, 0).UTC()
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// Worktree is one worktree of the repository.
type Worktree struct {
	// Path is the path of the worktree, as git prints it.
	Path string
	// Head is the commit checked out; empty for a bare entry.
	Head string
	// Branch is the whole name of the branch ("refs/heads/feature"); empty when detached.
	Branch   string
	Detached bool
	Bare     bool
	Locked   bool
	Prunable bool
}

// WorktreeList is the worktrees.
type WorktreeList struct {
	Entries []Worktree
	// Truncated says there are more worktrees than were kept, or that git was stopped.
	Truncated bool
}

// ReadWorktrees reads `worktree list --porcelain -z`: every attribute is NUL-terminated and a
// worktree ends with an empty one, so a path with a line feed is exact. The `-z` form needs
// git 2.36, and there is no fallback to the form without it (before 2.36 git quotes a dangerous
// byte of a path, which makes the list ambiguous): on an older git the read is NeedsNewerGit,
// and the view greys the list and says which version it needs.
func ReadWorktrees(ctx context.Context, repo string) (WorktreeList, error) {
	v, err := doWorktrees(ctx, repo)
	return v, fail("worktrees", err)
}

func doWorktrees(ctx context.Context, repo string) (WorktreeList, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "worktree list",
		Opts: []string{"--porcelain", "-z"}, MaxOut: maxWorktreeOutput,
	})
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return WorktreeList{}, err
	}
	entries, truncated := parseWorktrees(res.Stdout, MaxWorktrees, cut)
	return WorktreeList{Entries: entries, Truncated: truncated}, nil
}

// parseWorktrees reads the porcelain list. A worktree that the output ended in the middle of
// is not a worktree, and the list says it is not whole; so does one with more than max.
func parseWorktrees(out string, max int, cut bool) (entries []Worktree, truncated bool) {
	var cur *Worktree
	truncated = cut
	tokens := strings.Split(out, "\x00")
	// what follows the last NUL is empty on a whole output and half an attribute on a cut one
	for _, tok := range tokens[:len(tokens)-1] {
		if tok == "" {
			if cur != nil {
				if len(entries) >= max {
					truncated = true
				} else {
					entries = append(entries, *cur)
				}
				cur = nil
			}
			continue
		}
		key, value, _ := strings.Cut(tok, " ")
		switch {
		case key == "worktree" && cur == nil && value != "":
			cur = &Worktree{Path: value}
		case cur == nil:
		case key == "HEAD":
			cur.Head = value
		case key == "branch":
			cur.Branch = value
		case key == "bare":
			cur.Bare = true
		case key == "detached":
			cur.Detached = true
		case key == "locked":
			cur.Locked = true
		case key == "prunable":
			cur.Prunable = true
		}
	}
	// a block that never got its closing empty attribute was cut
	return entries, truncated || cur != nil
}
