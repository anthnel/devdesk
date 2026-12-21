package gitview

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-35 (DEVDESK-924, D246): `N` at the Stash level stashes the staged, unstaged and untracked files (the ignored ones never)
// as an entry the view recognizes by its SHA. These tests drive the write through the function the confirmation of the story
// will call, `startWrite(m.stashWrite())` (the modal is step 5 and is not tested here), the way the router does (the flow and
// the rig of branch_helpers_test.go and write_helpers_test.go), on real repositories of the harness and the real git, and read
// the result from the repository, the memory file, the registry, the footer and the screen.
//
// The contract of production they hold (package gitview unless said otherwise; red until the story's code exists):
//
//	(Model).stashWrite() Write            // the Write of N at Stash: Op keymap.ActStash, Touched RereadEverything, a Precheck
//	                                      // that refuses a tree with nothing to stash, and ONE Run that starts, in this order and
//	                                      // all through stashRun, three git commands in the one goroutine:
//	                                      //   1. Read profile  `rev-parse` of refs/stash, quiet: absent means no stack yet
//	                                      //   2. WriteLocal    `stash push` with `--include-untracked` (or -u) and
//	                                      //                    `--message=devdesk <UTC YYYY-MM-DD HH:MM> <branch>`, no revision, no path, no input
//	                                      //   3. Read profile  `reflog` of refs/stash: the newest entry's SHA and subject
//	var stashRun = gitexec.Run            // the ONE start of git by a stash (a test counts it, keeps its Specs or wraps it)
//	var stashClock = time.Now             // the clock of the message; the view writes the date in UTC
//	gitread.RepoState.CommonDir string    // the absolute common git directory (tested in internal/gitread)
//
// The branch of the message is components.Printable(head branch), a detached HEAD says the 7 digit commit; the memory
// (internal/stashmem) is given the branch RAW and empty for a detached HEAD, and the work tree root of the view (never the
// common directory). The entry is recorded ONLY when the SHA the reflog gives differs from the head of refs/stash read before
// the push AND its subject ends with the exact message (git prefixes `On <branch>: `). Sentences, at the level the story says:
//
//	recorded          Info   `Stashed <n> file(s) — <7 digit sha>`, filesCount's grammar (`1 file`, `3 files`), n = the files
//	                         of the Changes level at the start (staged + unstaged + untracked, never the ignored)
//	not recorded      Warn   `Stashed, but the entry is not recorded as DevDesk's` (registry code stash-not-recorded): the
//	                         push made an entry the checks cannot call ours (a foreign entry took its place, the message is
//	                         not ours, the reflog or the memory could not be read or written); the entry exists, untracked
//	                         files inside, and the outcome is Done
//	no entry made     Info   a sentence that says nothing was stashed (`Nothing to stash`): git exited 0 with no new entry
//	push failed       Error  the registry's stash-failed-unchanged when the work tree was read again as it was, else
//	                         stash-failed-changed (never "unchanged"); the Outcome is Failed

// stashAt is the instant the clock gives: ten thirty in a zone two hours ahead of UTC, so a message that forgot the
// conversion says 10:30 and not 08:30.
var stashAt = time.Date(2026, 12, 20, 10, 30, 45, 0, time.FixedZone("UTC+2", 2*3600))

const stashStamp = "2026-12-20 08:30"

// notRecordedSentence is what the footer says when the entry exists and is not the view's.
const notRecordedSentence = "Stashed, but the entry is not recorded as DevDesk's"

// pinStashClock makes the view's clock say stashAt. Global, so no t.Parallel.
func pinStashClock(t *testing.T) {
	t.Helper()
	old := stashClock
	stashClock = func() time.Time { return stashAt }
	t.Cleanup(func() { stashClock = old })
}

// stashBase is a repository a stash can be made in: an identity, a committed .gitignore (`*.log`) and a.txt, and a clean
// work tree.
func stashBase(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := withIdentity(gitrepo.New(t))
	commitFileAs(r, ".gitignore", "*.log\n")
	commitFileAs(r, "a.txt", "base a\n")
	return r
}

// dirtyStash leaves the three kinds of change a stash takes, one file each (3 files), and an ignored file it never takes:
// b.txt staged, a.txt changed and not staged, u.txt untracked, debug.log ignored.
func dirtyStash(t *testing.T, r *gitrepo.Repo) {
	t.Helper()
	r.WriteFile("b.txt", "staged b\n")
	literalAdd(t, r, "b.txt")
	r.WriteFile("a.txt", "changed a\n")
	r.WriteFile("u.txt", "untracked\n")
	r.WriteFile("debug.log", "ignored\n")
}

// stashable is stashBase with the three kinds of change.
func stashable(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := stashBase(t)
	dirtyStash(t, r)
	return r
}

// onStash opens the repository writable on the Stash level, with the clock pinned.
func onStash(t *testing.T, r *gitrepo.Repo) *flow {
	t.Helper()
	pinStashClock(t)
	return newFlow(t, onLevel(t, openedWritable(t, r.Root), keymap.GitStash))
}

// stash starts the write the way the confirmation's Yes will, and lets the registry admit it. The write, if one started, is
// in f.run.
func (f *flow) stash() *flow {
	f.t.Helper()
	next, cmd := f.m.startWrite(f.m.stashWrite())
	f.m = next.(Model)
	f.settle(cmd)
	return f
}

// stashed opens the repository, stashes and returns the flow with the write ended.
func stashed(t *testing.T, r *gitrepo.Repo) (*flow, GitOpResultMsg) {
	t.Helper()
	f := onStash(t, r).stash()
	if !f.started() {
		text, level := f.said()
		t.Fatalf("the stash started no write (footer %q at %v)", text, level)
	}
	return f, f.result()
}

// stashIntercept replaces the seam through which a stash starts git: every start is recorded and handed to fn with the real
// start; a nil fn lets git run as it is. Global, so no t.Parallel.
func stashIntercept(t *testing.T, fn func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error)) *commitSpies {
	t.Helper()
	spies := &commitSpies{}
	old := stashRun
	stashRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		spies.mu.Lock()
		spies.specs = append(spies.specs, s)
		spies.mu.Unlock()
		if fn == nil {
			return old(ctx, s)
		}
		return fn(old, ctx, s)
	}
	t.Cleanup(func() { stashRun = old })
	return spies
}

// countStash counts the starts and keeps the Specs; git still runs.
func countStash(t *testing.T) *commitSpies { return stashIntercept(t, nil) }

// mentions says the Spec names the reference in its revisions, options or paths.
func mentions(s gitexec.Spec, ref string) bool {
	return slices.Contains(s.Revs, ref) || slices.Contains(s.Opts, ref) || slices.Contains(s.Paths, ref)
}

// messageOf is the `--message=` option of a push Spec, "" when there is none.
func messageOf(s gitexec.Spec) string {
	for _, o := range s.Opts {
		if m, ok := strings.CutPrefix(o, "--message="); ok {
			return m
		}
	}
	return ""
}

// stackOf are the commits of the entries of the stash stack, newest first.
func stackOf(r *gitrepo.Repo) []string {
	res := r.Try("stash", "list", "--format=%H")
	if res.Err != nil {
		return nil
	}
	return strings.Fields(res.Stdout)
}

// stackHead is the commit refs/stash names, "" when there is no stack.
func stackHead(r *gitrepo.Repo) string {
	res := r.Try("rev-parse", "-q", "--verify", "refs/stash")
	if res.Err != nil {
		return ""
	}
	return strings.TrimSpace(res.Stdout)
}

// stackSubject is the subject git gave the newest entry (`On main: devdesk ...`).
func stackSubject(r *gitrepo.Repo) string {
	return strings.TrimSpace(r.Git("log", "-g", "-1", "--format=%gs", "refs/stash"))
}

// untrackedOfHead are the paths the newest entry holds as untracked files (the third parent of a stash that took them).
func untrackedOfHead(r *gitrepo.Repo) []string {
	res := r.Try("ls-tree", "-r", "--name-only", "refs/stash^3")
	if res.Err != nil {
		return nil
	}
	return strings.Fields(res.Stdout)
}

// commonDirOf is the absolute common git directory git says, which the memory is keyed by.
func commonDirOf(r *gitrepo.Repo) string {
	return strings.TrimSpace(r.Git("rev-parse", "--path-format=absolute", "--git-common-dir"))
}

// ownedOf are the entries the memory holds for the repository, read the way a later story reads them.
func ownedOf(t *testing.T, r *gitrepo.Repo) []stashmem.Entry {
	t.Helper()
	got, err := stashmem.ReadOwned(commonDirOf(r))
	if err != nil {
		t.Fatalf("the memory of the stashes cannot be read: %v", err)
	}
	return got
}

// blockMemory makes the memory impossible to write: a regular file stands where its directory would be made.
func blockMemory(t *testing.T) (unblock func()) {
	t.Helper()
	dir := filepath.Join(os.Getenv("HOME"), ".devdesk")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(dir, "data")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(blocker); err != nil {
			t.Fatal(err)
		}
	}
}

func exists(r *gitrepo.Repo, rel string) bool {
	_, err := os.Stat(r.Path(rel))
	return err == nil
}

// expectNotRecorded holds the three things every "the entry is not ours" outcome shares: the write is done, the footer says
// so at Warn, and the memory holds nothing.
func expectNotRecorded(t *testing.T, f *flow, res GitOpResultMsg, r *gitrepo.Repo) {
	t.Helper()
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (refusal %+v): the push made the entry, the write is done", res.Outcome, res.Refusal)
	}
	if f.g.footer != notRecordedSentence || f.g.level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", f.g.footer, f.g.level, notRecordedSentence)
	}
	if got := ownedOf(t, r); len(got) != 0 {
		t.Errorf("the memory holds %+v: an entry the checks cannot call ours is never recorded", got)
	}
}
