package gitview

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-36b (DEVDESK-937, D248), step 5: what Apply runs. The record and the stack are read, the paths of the entry are
// checked against the ignored files, `stash apply -q <full SHA>` runs, and only when it exits 0 the entry is dropped the
// way D does it. A failed apply never drops.

// popOutcome is the footer, level and result of a confirmed Apply.
func popOutcome(t *testing.T, f *flow) (string, components.Level, *GitOpResultMsg) {
	t.Helper()
	return outcomeOf(f)
}

// ── Success ─────────────────────────────────────────────────────────────────────────────────────────────────

func TestAPopRestoresTheFilesAndRemovesTheEntryFromTheStackAndTheRecord(t *testing.T) {
	w := newPopWorld(t)
	f := openStash(t, w.r)
	var events []string
	list := f.m.reads.stashes
	f.m.reads.stashes = func(ctx context.Context, repo string) (gitread.StashList, error) {
		events = append(events, "list")
		return list(ctx, repo)
	}
	spies := stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		events = append(events, s.Sub)
		return run(ctx, s)
	})
	forgot := forgetCalls(t, nil)

	f.askPop(w.sha)
	if len(events) != 0 {
		t.Errorf("enter read or ran %v before Apply was answered", events)
	}
	f.pickApply()
	text, level, res := popOutcome(t, f)
	if res == nil || res.Outcome != OutcomeDone || res.Op != keymap.ActPop {
		t.Fatalf("result %+v, footer %q at %v", res, text, level)
	}
	if want := gitgraph.AppliedSentence(w.sha); text != want || level != components.LevelInfo {
		t.Errorf("footer %q at %v, want %q at Info", text, level, want)
	}
	if got := afterExpiry(t, f.m); !strings.Contains(got, gitgraph.DroppedSentence(w.sha)) {
		t.Errorf("after the message expired the footer is %q, want it to keep the SHA", got)
	}
	if got := readFileOf(t, w.r, "a.txt"); got != "popped a\n" {
		t.Errorf("a.txt is %q", got)
	}
	if got := readFileOf(t, w.r, "u.txt"); got != "untracked body\n" {
		t.Errorf("the untracked file is %q", got)
	}
	if got := stackOf(w.r); len(got) != 0 {
		t.Errorf("the stack is %v, want it empty", got)
	}
	if got := recordedSHAs(t, w.r); len(got) != 0 {
		t.Errorf("the record still names %v", got)
	}
	if want := []string{commonDirOf(w.r) + " " + w.sha}; !slices.Equal(*forgot, want) {
		t.Errorf("stashForget was called %v, want %v", *forgot, want)
	}
	if got := commitsListed(f.m); len(got) != 0 {
		t.Errorf("the Stash level still lists %v", got)
	}
	if got := f.m.recordedStashes(); len(got) != 0 {
		t.Errorf("the view's record still names %v", got)
	}

	// the order of what was run: resolve, apply, resolve again, drop
	if want := []string{"list", "stash apply", "list", "stash drop"}; len(events) < 4 || !slices.Equal(events[:4], want) {
		t.Errorf("the order was %v, want it to start with %v", events, want)
	}
	if got := writeSpecs(spies); !slices.Equal(got, []string{"stash apply", "stash drop"}) {
		t.Errorf("the writes were %v", got)
	}
	for _, s := range spies.all() {
		if s.Sub != "stash apply" {
			continue
		}
		if s.Profile != gitexec.WriteLocal || !slices.Equal(s.Revs, []string{w.sha}) || len(s.Paths) != 0 || s.Stdin != nil ||
			len(s.Opts) != 1 || (s.Opts[0] != "-q" && s.Opts[0] != "--quiet") {
			t.Errorf("the Spec of the apply is %+v, want WriteLocal, quiet, the full SHA and nothing else", s)
		}
	}
}

// A staged change comes back unstaged, a new file stays added (M7).
func TestAPopBringsAStagedNewFileBackAdded(t *testing.T) {
	isolated(t)
	r := stashBase(t)
	r.WriteFile("new.txt", "new\n")
	literalAdd(t, r, "new.txt")
	sha := stashNow(t, r, "main", r.Root, "staged new")
	f := openStash(t, r).askPop(sha).pickApply()
	if _, _, res := popOutcome(t, f); res == nil || res.Outcome != OutcomeDone {
		t.Fatalf("result %+v", res)
	}
	if got := strings.TrimSpace(r.Git("status", "--porcelain")); got != "A  new.txt" {
		t.Errorf("status %q, want the new file added", got)
	}
}

// The entry made in the main work tree is applied in the linked one the view is opened on.
func TestAPopFromALinkedWorktreeAppliesThere(t *testing.T) {
	linked, sha := popFromLinked(t)
	f := openStash(t, linked).askPop(sha).pickApply()
	text, _, res := popOutcome(t, f)
	if res == nil || res.Outcome != OutcomeDone {
		t.Fatalf("result %+v, footer %q", res, text)
	}
	if got := readFileOf(t, linked, "from-main.txt"); got != "made in main\n" {
		t.Errorf("the linked worktree holds %q", got)
	}
	if got := readFileOf(t, linked.Main, "from-main.txt"); got != "" {
		t.Errorf("the main worktree was written: %q", got)
	}
	if got := stackOf(linked); len(got) != 0 {
		t.Errorf("the stack is %v", got)
	}
}

// ── A conflict and the other failures of the apply: the entry is kept, nothing is dropped ───────────────────

func TestAPopThatConflictsKeepsTheEntryAndNamesTheFiles(t *testing.T) {
	w := newConflictWorld(t)
	f := openStash(t, w.r)
	spies := countStash(t)
	forgot := forgetCalls(t, nil)
	f.askPop(w.sha).pickApply()

	expectSaid(t, f, gitgraph.StashApplyConflict([]string{"a.txt"}, 1))
	if level := f.g.level; level != components.LevelError {
		t.Errorf("level %v, want Error", level)
	}
	if got := dropSpecs(spies); len(got) != 0 {
		t.Errorf("a drop was started: %v", got)
	}
	stillHeld(t, w)
	if len(*forgot) != 0 {
		t.Errorf("the record was touched: %v", *forgot)
	}
	// git's own state: the conflict is there, the rest of the entry came back
	if got := w.r.Git("status", "--porcelain"); !strings.Contains(got, "UU a.txt") || !strings.Contains(got, "M  b.txt") {
		t.Errorf("status %q", got)
	}
	if got := readFileOf(t, w.r, "u.txt"); got != "untracked body\n" {
		t.Errorf("the untracked file is %q", got)
	}
}

func TestAnApplyThatFailsSaysWhetherTheFilesChangedAndNeverDrops(t *testing.T) {
	for name, tc := range map[string]struct {
		writes bool
		want   gitgraph.Refusal
	}{
		"nothing changed":    {false, gitgraph.ReasonStashApplyFailedUnchanged},
		"files were changed": {true, gitgraph.ReasonStashApplyFailedChanged},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPopWorld(t)
			f := openStash(t, w.r)
			spies := onApply(t, func(func(context.Context, gitexec.Spec) (gitexec.Result, error), context.Context, gitexec.Spec) (gitexec.Result, error) {
				if tc.writes {
					w.r.WriteFile("a.txt", "half\n")
				}
				return applyError("error: could not restore")
			})
			f.askPop(w.sha)
			before := memoryBytes(t)
			f.pickApply()

			expectSaid(t, f, tc.want)
			if got := dropSpecs(spies); len(got) != 0 {
				t.Errorf("a drop was started: %v", got)
			}
			stillHeld(t, w)
			if memoryBytes(t) != before {
				t.Error("the record changed")
			}
		})
	}
}

// ── Refused before git writes anything ──────────────────────────────────────────────────────────────────────

// A tree that became dirty while the confirmation was open is refused: the check of the digest comes before git.
func TestAPopOnATreeThatBecameDirtyRunsNothing(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, r *gitrepo.Repo){
		"a changed file":  func(_ *testing.T, r *gitrepo.Repo) { r.WriteFile("a.txt", "mine\n") },
		"a new file":      func(_ *testing.T, r *gitrepo.Repo) { r.WriteFile("mine.txt", "mine\n") },
		"a staged change": func(t *testing.T, r *gitrepo.Repo) { r.WriteFile("a.txt", "mine\n"); literalAdd(t, r, "a.txt") },
	} {
		t.Run(name, func(t *testing.T) {
			w := newPopWorld(t)
			f := openStash(t, w.r)
			spies := countStash(t)
			f.askPop(w.sha)
			change(t, w.r)
			before := w.r.Git("status", "--porcelain")
			f.pickApply()

			if text, _, _ := popOutcome(t, f); text != gitgraph.ReasonRepositoryChanged.Text {
				t.Errorf("footer %q, want %q", text, gitgraph.ReasonRepositoryChanged.Text)
			}
			if got := writeSpecs(spies); len(got) != 0 {
				t.Errorf("git was asked to write %v", got)
			}
			if got := w.r.Git("status", "--porcelain"); got != before {
				t.Errorf("the tree changed: %q, was %q", got, before)
			}
			stillHeld(t, w)
		})
	}
}

// git would overwrite an ignored file where the entry adds a tracked one, and would apply half of the entry where it holds
// an untracked file: both are refused before git, and the file is intact.
func TestAPopWithAnIgnoredFileInTheWayIsRefusedAndTheFileIsIntact(t *testing.T) {
	for name, tc := range map[string]struct {
		build func(t *testing.T, r *gitrepo.Repo)
		block func(t *testing.T, r *gitrepo.Repo)
		path  string
	}{
		"a path the entry adds as tracked": {
			build: func(t *testing.T, r *gitrepo.Repo) {
				r.WriteFile("build.log", "stashed\n")
				r.Git("add", "-f", "--", "build.log")
			},
			block: func(_ *testing.T, r *gitrepo.Repo) { r.WriteFile("build.log", "precious\n") },
			path:  "build.log",
		},
		"a path of an untracked file of the entry": {
			build: func(_ *testing.T, r *gitrepo.Repo) { r.WriteFile("u.txt", "stashed\n") },
			block: func(_ *testing.T, r *gitrepo.Repo) {
				r.WriteFile(".git/info/exclude", "u.txt\n")
				r.WriteFile("u.txt", "precious\n")
			},
			path: "u.txt",
		},
	} {
		t.Run(name, func(t *testing.T) {
			isolated(t)
			r := stashBase(t)
			tc.build(t, r)
			w := popWorld{r: r, sha: stashNow(t, r, "main", r.Root, "ignored in the way")}
			tc.block(t, r)
			f := openStash(t, r)
			spies := countStash(t)
			f.askPop(w.sha).pickApply()

			expectSaid(t, f, gitgraph.StashIgnoredInWay([]string{tc.path}, 1))
			if got := writeSpecs(spies); len(got) != 0 {
				t.Errorf("git was asked to write %v", got)
			}
			if got := readFileOf(t, r, tc.path); got != "precious\n" {
				t.Errorf("the ignored file is %q", got)
			}
			stillHeld(t, w)
		})
	}
}

// When one side turns a path into a symbolic link and the other changes it, git writes a side to `<path>~<label>`, over an
// ignored file of that name.
func TestAPopWithAnIgnoredFileWhereGitWouldCopyASideIsRefused(t *testing.T) {
	skip.OnWindows(t, "a symbolic link needs a privilege on Windows")
	link := func(t *testing.T, r *gitrepo.Repo, rel string) {
		t.Helper()
		if err := os.RemoveAll(r.Path(rel)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("target", r.Path(rel)); err != nil {
			t.Fatal(err)
		}
	}
	commitAll := func(r *gitrepo.Repo) {
		r.Git("add", "-A")
		r.Git("commit", "-q", "-m", "head")
	}
	for name, tc := range map[string]struct {
		build, head func(t *testing.T, r *gitrepo.Repo)
		path        string
	}{
		"the entry made it a link": {
			build: func(t *testing.T, r *gitrepo.Repo) { link(t, r, "a.txt") },
			head:  func(_ *testing.T, r *gitrepo.Repo) { commitFileAs(r, "a.txt", "head\n") },
			path:  "a.txt~Updated upstream",
		},
		"HEAD made it a link": {
			build: func(_ *testing.T, r *gitrepo.Repo) { r.WriteFile("a.txt", "stashed\n") },
			head: func(t *testing.T, r *gitrepo.Repo) {
				link(t, r, "a.txt")
				commitAll(r)
			},
			path: "a.txt~Stashed changes",
		},
		"both added it, the entry as a link": {
			build: func(t *testing.T, r *gitrepo.Repo) {
				link(t, r, "n")
				literalAdd(t, r, "n")
			},
			head: func(_ *testing.T, r *gitrepo.Repo) { commitFileAs(r, "n", "head\n") },
			path: "n~Updated upstream",
		},
		"the name git takes when the first is one of the merge": {
			build: func(t *testing.T, r *gitrepo.Repo) {
				commitFileAs(r, "a.txt~Updated upstream", "tracked\n")
				link(t, r, "a.txt")
			},
			head: func(_ *testing.T, r *gitrepo.Repo) {
				r.Git("rm", "-q", "--", "a.txt~Updated upstream")
				commitFileAs(r, "a.txt", "head\n")
			},
			path: "a.txt~Updated upstream_0",
		},
	} {
		t.Run(name, func(t *testing.T) {
			isolated(t)
			r := stashBase(t)
			tc.build(t, r)
			w := popWorld{r: r, sha: stashNow(t, r, "main", r.Root, "type conflict")}
			tc.head(t, r)
			r.WriteFile(".git/info/exclude", "*~*\n")
			r.WriteFile(tc.path, "precious\n")
			f := openStash(t, r)
			spies := countStash(t)
			f.askPop(w.sha).pickApply()

			expectSaid(t, f, gitgraph.StashIgnoredInWay([]string{tc.path}, 1))
			if got := writeSpecs(spies); len(got) != 0 {
				t.Errorf("git was asked to write %v", got)
			}
			if got := readFileOf(t, r, tc.path); got != "precious\n" {
				t.Errorf("the ignored file is %q", got)
			}
			stillHeld(t, w)
		})
	}
}

func TestAPopOfAnEntryThatIsGoneOrNoLongerTheViewsRunsNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		after func(t *testing.T, w popWorld)
		want  gitgraph.Refusal
	}{
		"gone from the stack": {func(_ *testing.T, w popWorld) { w.r.Git("stash", "drop", "stash@{0}") }, gitgraph.ReasonStashGone},
		"the record forgot it": {func(t *testing.T, w popWorld) {
			if err := stashmem.RemoveOwned(commonDirOf(w.r), w.sha); err != nil {
				t.Fatal(err)
			}
		}, gitgraph.ReasonRepositoryChanged},
		"it stands twice": {func(_ *testing.T, w popWorld) {
			// git stores nothing when the commit already heads the stack: another entry goes on top first
			w.r.WriteFile("spare.txt", "spare\n")
			w.r.Git("stash", "push", "--include-untracked", "--message=spare")
			w.r.Git("stash", "store", "--message=copy", w.sha)
		}, gitgraph.ReasonRepositoryChanged},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPopWorld(t)
			f := openStash(t, w.r)
			spies := countStash(t)
			f.askPop(w.sha)
			tc.after(t, w)
			f.pickApply()

			expectSaid(t, f, tc.want)
			if got := writeSpecs(spies); len(got) != 0 {
				t.Errorf("git was asked to write %v", got)
			}
			if got := readFileOf(t, w.r, "a.txt"); got != "base a\n" {
				t.Errorf("a.txt is %q", got)
			}
		})
	}
}

// The checks every write makes apply to a pop: a lock on refs/stash.
func TestAPopMeetsTheLockOfTheStash(t *testing.T) {
	w := newPopWorld(t)
	f := openStash(t, w.r)
	spies := countStash(t)
	f.askPop(w.sha)
	lockAt(t, w.r, "refs/stash.lock")
	f.pickApply()

	if text, _, _ := popOutcome(t, f); !strings.HasPrefix(text, "Another git process is running in this repository") {
		t.Errorf("footer %q", text)
	}
	if got := writeSpecs(spies); len(got) != 0 {
		t.Errorf("git was asked to write %v", got)
	}
	stillHeld(t, w)
}

// ── The apply worked and the drop did not do what it was asked ──────────────────────────────────────────────

func TestAnApplyFollowedByAFailedDropSaysTheEntryWasKept(t *testing.T) {
	w := newPopWorld(t)
	f := openStash(t, w.r)
	forgot := forgetCalls(t, nil)
	onDrop(t, func(func(context.Context, gitexec.Spec) (gitexec.Result, error), context.Context, gitexec.Spec) (gitexec.Result, error) {
		return dropError("error: something went wrong", 1)
	})
	f.askPop(w.sha).pickApply()

	expectSaid(t, f, gitgraph.ReasonStashAppliedNotDropped)
	stillHeld(t, w)
	if len(*forgot) != 0 {
		t.Errorf("the record was touched: %v", *forgot)
	}
	if got := readFileOf(t, w.r, "u.txt"); got != "untracked body\n" {
		t.Errorf("the apply is not there: u.txt %q", got)
	}
	if got := afterExpiry(t, f.m); strings.Contains(got, gitgraph.DroppedSentence(w.sha)) {
		t.Errorf("the footer claims a drop: %q", got)
	}
}

// The stack cannot say the entry is there after the drop failed: its SHA is kept to be looked for.
func TestAFailedDropWithAnEntryNotReadBackKeepsTheSHAToCheck(t *testing.T) {
	w := newPopWorld(t)
	f := openStash(t, w.r)
	onDrop(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if res, err := run(ctx, s); err != nil {
			return res, err
		}
		return dropError("error: killed", 128)
	})
	f.askPop(w.sha).pickApply()
	popOutcome(t, f)
	if got := afterExpiry(t, f.m); !strings.Contains(got, gitgraph.CheckStashSentence(w.sha)) {
		t.Errorf("the footer keeps %q, want %q", got, gitgraph.CheckStashSentence(w.sha))
	}
}

// An entry pushed between the second read of the stack and the drop makes the rank name another one.
func TestAPopThatDroppedAnotherEntryNamesItsSHAAndLeavesTheRecord(t *testing.T) {
	w := newPopWorld(t)
	// a spare entry made and dropped: its commit stays, and `stash store` puts it on the stack without touching the tree
	w.r.WriteFile("spare.txt", "spare\n")
	w.r.Git("stash", "push", "--include-untracked", "--message=spare")
	spare := stackHead(w.r)
	w.r.Git("stash", "drop")
	f := openStash(t, w.r)
	forgot := forgetCalls(t, nil)
	onDrop(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		w.r.Git("stash", "store", "--message=window", spare)
		return run(ctx, s)
	})
	f.askPop(w.sha)
	before := memoryBytes(t)
	f.pickApply()

	expectSaid(t, f, gitgraph.StashAppliedDroppedOther(spare))
	if got := afterExpiry(t, f.m); !strings.Contains(got, gitgraph.DroppedSentence(spare)) {
		t.Errorf("the footer keeps %q, want the SHA of the dropped entry", got)
	}
	if got := stackOf(w.r); !slices.Equal(got, []string{w.sha}) {
		t.Errorf("the stack is %v, want the applied entry kept", got)
	}
	if memoryBytes(t) != before || len(*forgot) != 0 {
		t.Errorf("the record was touched: %v", *forgot)
	}
}

func TestAPopWhoseRecordCannotBeUpdatedIsASuccessSaidAtWarn(t *testing.T) {
	w := newPopWorld(t)
	f := openStash(t, w.r)
	forgetCalls(t, errors.New("the disk went away"))
	f.askPop(w.sha).pickApply()

	text, level, res := popOutcome(t, f)
	want := gitgraph.AppliedRecordNotUpdated(w.sha)
	if res == nil || res.Outcome != OutcomeDone || text != want || level != components.LevelWarning {
		t.Fatalf("result %+v, footer %q at %v, want %q at Warn", res, text, level, want)
	}
	if got := stackOf(w.r); len(got) != 0 {
		t.Errorf("the stack is %v", got)
	}
}

// ── While it runs ───────────────────────────────────────────────────────────────────────────────────────────

func TestEscAndASecondEnterWhileAPopRuns(t *testing.T) {
	w := newPopWorld(t)
	f := openStash(t, w.r).askPop(w.sha).pickApply()
	if !f.started() {
		text, _ := f.said()
		t.Fatalf("nothing started (footer %q)", text)
	}
	if runs := f.g.reg.Snapshot(); len(runs) != 1 || runs[0].Kind != jobs.KindGitWrite {
		t.Fatalf("runs = %+v, want one git-write", runs)
	}
	if got := footerText(f.m); !strings.Contains(got, "Applying stash entry...") {
		t.Errorf("the footer while it runs is %q", got)
	}
	m, _ := press(t, f.m, "esc")
	if got := footerNow(m); got != "Applying a stash entry can't be interrupted once started" {
		t.Errorf("esc says %q", got)
	}
	if m.op.stopping {
		t.Error("esc asked the apply to stop")
	}
	second := &flow{t: t, g: f.g, m: m}
	second.cursorOn(w.sha).key("enter")
	if text, _ := second.said(); text != gitgraph.ReasonOperationRunning.Text || popModalOpen(second.m) {
		t.Errorf("a second enter: footer %q, confirmation %v", text, popModalOpen(second.m))
	}
	f.m = second.m
	if res := f.result(); res.Outcome != OutcomeDone || len(stackOf(w.r)) != 0 {
		t.Errorf("outcome %v, stack %v", res.Outcome, stackOf(w.r))
	}
}

// A list of the paths of the entry that could not be read whole leaves an ignored file possibly unseen: nothing is written.
func TestAPopWhosePathsCannotBeCheckedRunsNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		paths gitread.StashPaths
		err   error
	}{
		"the read fails":   {err: errors.New("boom")},
		"the list was cut": {paths: gitread.StashPaths{Truncated: true}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPopWorld(t)
			f := openStash(t, w.r)
			f.m.reads.stashPaths = func(context.Context, string, string) (gitread.StashPaths, error) {
				return tc.paths, tc.err
			}
			spies := countStash(t)
			f.askPop(w.sha).pickApply()

			expectSaid(t, f, gitgraph.ReasonCheckFailed)
			if got := writeSpecs(spies); len(got) != 0 {
				t.Errorf("git was asked to write %v", got)
			}
			stillHeld(t, w)
		})
	}
}
