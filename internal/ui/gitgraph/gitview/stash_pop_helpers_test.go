package gitview

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-36b (DEVDESK-937, D248): the helpers of the tests of `enter` at the Stash level (the pop of an entry the view made).
// They build on the helpers of the drop (stash_drop_helpers_test.go). As there, nothing here calls isolate() twice, and
// everything global (stashRun, stashForget) is replaced for one test, so none of these tests calls t.Parallel.

const popTitle = "Apply and drop stash entry"

// popModalOpen says the confirmation of a pop is on screen and holds the keyboard.
func popModalOpen(m Model) bool {
	return m.InEditMode() && strings.Contains(stripANSI(m.Render()), popTitle)
}

// askPop puts the cursor on the entry and presses enter: the confirmation must open.
func (f *flow) askPop(sha string) *flow {
	f.t.Helper()
	f.cursorOn(sha).key("enter")
	if !popModalOpen(f.m) {
		text, level := f.said()
		f.t.Fatalf("enter on %s did not open the confirmation (footer %q at %v, reason %q, started %v)",
			short7(sha), text, level, reasonOf(f.m, "enter"), f.started())
	}
	return f
}

// pickApply moves the focus from Cancel to Apply and answers it.
func (f *flow) pickApply() *flow { return f.key("left", "enter") }

// popWorld is a repository with one entry of the view that restores a modification of a.txt and an untracked file u.txt.
type popWorld struct {
	r   *gitrepo.Repo
	sha string
}

// stashNow stashes what the work tree holds, untracked files included, and records the entry for branch and worktree.
func stashNow(t *testing.T, r *gitrepo.Repo, branch, worktree, message string) string {
	t.Helper()
	before := stackHead(r)
	r.Git("stash", "push", "--include-untracked", "--message="+message)
	sha := stackHead(r)
	if sha == "" || sha == before {
		t.Fatalf("the stash of %q made no new entry", message)
	}
	if err := stashmem.AddOwned(commonDirOf(r), stashmem.Entry{SHA: sha, Branch: branch, Worktree: worktree}); err != nil {
		t.Fatalf("recording the entry: %v", err)
	}
	return sha
}

func newPopWorld(t *testing.T) popWorld {
	t.Helper()
	isolated(t)
	r := stashBase(t)
	r.WriteFile("a.txt", "popped a\n")
	r.WriteFile("u.txt", "untracked body\n")
	return popWorld{r: r, sha: stashNow(t, r, "main", r.Root, "work to pop")}
}

// newConflictWorld is an entry that changes a.txt and b.txt and holds u.txt, on a HEAD that moved a.txt since: applying it
// conflicts on a.txt, b.txt comes back staged and u.txt restored.
func newConflictWorld(t *testing.T) popWorld {
	t.Helper()
	isolated(t)
	r := stashBase(t)
	commitFileAs(r, "b.txt", "base b\n")
	r.WriteFile("a.txt", "stashed a\n")
	r.WriteFile("b.txt", "stashed b\n")
	r.WriteFile("u.txt", "untracked body\n")
	sha := stashNow(t, r, "main", r.Root, "conflicting work")
	commitFileAs(r, "a.txt", "committed a\n")
	return popWorld{r: r, sha: sha}
}

// readFileOf is the content of a file of the work tree, "" when it is not there.
func readFileOf(t *testing.T, r *gitrepo.Repo, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(r.Path(rel))
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// onApply replaces what git does for the apply alone; every other start runs as it is.
func onApply(t *testing.T, fn func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error)) *commitSpies {
	t.Helper()
	return stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if s.Sub != "stash apply" {
			return run(ctx, s)
		}
		return fn(run, ctx, s)
	})
}

func applyError(detail string) (gitexec.Result, error) {
	return gitexec.Result{ExitCode: 1, Stderr: detail}, &gitexec.ExitError{Sub: "stash apply", Code: 1, Detail: detail}
}

// stillHeld says the entry is in the stack and in the record.
func stillHeld(t *testing.T, w popWorld) {
	t.Helper()
	if got := stackOf(w.r); !slices.Contains(got, w.sha) {
		t.Errorf("the stack is %v, want the entry %s kept", got, short7(w.sha))
	}
	if got := recordedSHAs(t, w.r); !slices.Contains(got, w.sha) {
		t.Errorf("the record names %v, want the entry %s kept", got, short7(w.sha))
	}
}
