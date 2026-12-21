package gitview

import (
	"context"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-35 (DEVDESK-924), criteria 1 to 5 and 8: the write. The contract is in stash_helpers_test.go.

// ── Criterion 1: what runs, in which order, with which message ──────────────────────────────────────────────

func TestAStashStartsThreeGitCommandsInOrderAndNothingElse(t *testing.T) {
	r := stashable(t)
	spies := countStash(t)
	f := onStash(t, r)
	next, cmd := f.m.startWrite(f.m.stashWrite())
	f.m = next.(Model)
	if spies.count() != 0 {
		t.Error("Update started git: the commands belong to the Cmd (Rule 110)")
	}
	f.settle(cmd)
	if runs := f.g.reg.Snapshot(); len(runs) != 1 || runs[0].Kind != jobs.KindGitWrite || runs[0].Items[0].Target != r.Root {
		t.Fatalf("runs = %+v, want one git-write on the repository", runs)
	}
	res := f.result()
	if res.Outcome != OutcomeDone || res.Op != keymap.ActStash {
		t.Fatalf("outcome %v (%+v), footer %q", res.Outcome, res.Refusal, f.g.footer)
	}

	specs := spies.all()
	if len(specs) != 3 {
		t.Fatalf("git was started %d times for a successful stash, want 3 (the read before, the push, the read after): %+v", len(specs), specs)
	}
	pre, push, post := specs[0], specs[1], specs[2]
	if pre.Profile != gitexec.Read || pre.Sub != "rev-parse" || !mentions(pre, "refs/stash") {
		t.Errorf("the first start is %+v, want a Read `rev-parse` of refs/stash (the head of the stack before the push)", pre)
	}
	if push.Profile != gitexec.WriteLocal || push.Sub != "stash push" {
		t.Errorf("the second start is %+v, want the WriteLocal `stash push`", push)
	}
	if post.Profile != gitexec.Read || post.Sub != "reflog" || !mentions(post, "refs/stash") {
		t.Errorf("the third start is %+v, want a Read `reflog` of refs/stash (the SHA and the subject of the entry)", post)
	}
	if !slices.Contains(push.Opts, "--include-untracked") && !slices.Contains(push.Opts, "-u") {
		t.Errorf("the push options are %v: the untracked files are part of the story", push.Opts)
	}
	for _, o := range push.Opts {
		if o == "-a" || o == "--all" || strings.HasPrefix(o, "--keep-index") || o == "-k" {
			t.Errorf("the push carries %q: the ignored files are never taken and the index is not kept", o)
		}
	}
	if len(push.Revs) != 0 || len(push.Paths) != 0 || push.Stdin != nil {
		t.Errorf("the push carries revisions %v, paths %v or an input: it stashes the whole tree and nothing else", push.Revs, push.Paths)
	}
	if want := "devdesk " + stashStamp + " main"; messageOf(push) != want {
		t.Errorf("message %q, want %q (the UTC minute of the clock and the branch)", messageOf(push), want)
	}
	if got := stackSubject(r); got != "On main: devdesk "+stashStamp+" main" {
		t.Errorf("the entry says %q", got)
	}
}

func TestAStashOnADetachedHeadNamesTheCommitInTheMessageAndRecordsNoBranch(t *testing.T) {
	r := withIdentity(gitrepo.Detached(t))
	r.WriteFile("u.txt", "untracked\n")
	head := r.Head()
	spies := countStash(t)
	f, res := stashed(t, r)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	if want := "devdesk " + stashStamp + " " + short7(head); messageOf(spies.all()[1]) != want {
		t.Errorf("message %q, want %q: a detached HEAD is named by its 7 digit commit", messageOf(spies.all()[1]), want)
	}
	owned := ownedOf(t, r)
	if len(owned) != 1 || owned[0].Branch != "" || owned[0].Worktree != r.Root || owned[0].SHA != stackHead(r) {
		t.Errorf("the memory holds %+v, want one entry with no branch, the work tree %q and the SHA %s", owned, r.Root, stackHead(r))
	}
}

// The entry as git records it, read back with the reflog: the literal UTC stamp of the pinned clock (the clock is in a zone two
// hours ahead, so a message that forgot the conversion says 10:30), and the footer carries the 7 digit SHA git itself gives.
func TestTheEntrySubjectIsExactlyWhatTheStoryPromisesAndTheFooterNamesItsShortSha(t *testing.T) {
	r := stashable(t)
	f, res := stashed(t, r)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	if got, want := strings.TrimSpace(r.Git("reflog", "-1", "--format=%gs", "refs/stash")), "On main: devdesk 2026-12-20 08:30 main"; got != want {
		t.Errorf("the entry says %q, want %q", got, want)
	}
	short := strings.TrimSpace(r.Git("rev-parse", "--short=7", "refs/stash"))
	if len(short) != 7 {
		t.Fatalf("git gave %q as the short SHA, want 7 characters", short)
	}
	if want := "Stashed 3 files — " + short; f.g.footer != want || f.g.level != components.LevelInfo {
		t.Errorf("footer %q at %v, want %q at Info", f.g.footer, f.g.level, want)
	}
}

// On a detached HEAD git names the branch part "(no branch)" in its own prefix; the view's message ends with the 7 digit commit.
func TestTheEntrySubjectOnADetachedHeadIsExactlyWhatGitWritesWithTheShortCommit(t *testing.T) {
	r := withIdentity(gitrepo.Detached(t))
	r.WriteFile("u.txt", "untracked\n")
	head := r.Head()
	f, res := stashed(t, r)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	want := "On (no branch): devdesk 2026-12-20 08:30 " + short7(head)
	if got := strings.TrimSpace(r.Git("reflog", "-1", "--format=%gs", "refs/stash")); got != want {
		t.Errorf("the entry says %q, want %q", got, want)
	}
}

// The branch is text of the repository: it reaches the message made drawable (no control, format or separator character),
// and the memory keeps it as git spells it.
func TestAStashWithAHostileBranchNameIsMadeDrawableInTheMessageAndKeptRawInTheMemory(t *testing.T) {
	r := stashable(t)
	hostile := "feat/\u202ex\u0085y" // a bidirectional override and a next-line character: git accepts both in a name
	if res := r.Try("checkout", "-q", "-b", hostile); res.Err != nil {
		t.Skipf("this git does not accept the branch name: %v", res.Err)
	}
	drawable := components.Printable(hostile)
	if drawable == hostile {
		t.Fatalf("Printable left %q as it was: the test proves nothing", hostile)
	}
	spies := countStash(t)
	f, res := stashed(t, r)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	want := "devdesk " + stashStamp + " " + drawable
	msg := messageOf(spies.all()[1])
	if msg != want {
		t.Errorf("message %q, want %q", msg, want)
	}
	for _, c := range msg {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || unicode.Is(unicode.Zl, c) || unicode.Is(unicode.Zp, c) {
			t.Errorf("the message holds %U", c)
		}
	}
	if !strings.HasSuffix(stackSubject(r), want) {
		t.Errorf("the entry says %q, want it to end with %q", stackSubject(r), want)
	}
	if owned := ownedOf(t, r); len(owned) != 1 || owned[0].Branch != hostile {
		t.Errorf("the memory holds %+v, want the branch raw (%q): whoever displays it makes it drawable", owned, hostile)
	}
}

// ── Criterion 4: the success ────────────────────────────────────────────────────────────────────────────────

func TestAStashTakesStagedUnstagedAndUntrackedFilesAndLeavesTheIgnoredOnes(t *testing.T) {
	r := stashable(t)
	f, res := stashed(t, r)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	sha := stackHead(r)
	if sha == "" {
		t.Fatal("no entry was made")
	}
	// the work tree is clean but for the ignored file, which stays, and the untracked file is gone from the tree...
	if got := porcelain(t, r); len(got) != 0 {
		t.Errorf("the status after the stash is %q, want a clean tree", got)
	}
	if exists(r, "u.txt") {
		t.Error("the untracked file is still in the work tree: the stash took it")
	}
	if got := fileContent(t, r, "debug.log"); got != "ignored\n" {
		t.Errorf("the ignored file is %q: a stash never takes it (-a is never used)", got)
	}
	// ...and in the entry, with the other two kinds of change
	if got := untrackedOfHead(r); len(got) != 1 || got[0] != "u.txt" {
		t.Errorf("the untracked parent of the entry holds %v, want u.txt alone (and never debug.log)", got)
	}
	if got := r.Git("show", "refs/stash:a.txt"); got != "changed a" {
		t.Errorf("a.txt in the entry is %q: the unstaged change is in it", got)
	}
	if got := r.Git("show", "refs/stash^2:b.txt"); got != "staged b" {
		t.Errorf("b.txt in the index parent of the entry is %q: the staged file is in it", got)
	}
	// the sentence: the grammar of filesCount, the 7 digit SHA of the entry
	if want := "Stashed 3 files — " + short7(sha); f.g.footer != want || f.g.level != components.LevelInfo {
		t.Errorf("footer %q at %v, want %q at Info", f.g.footer, f.g.level, want)
	}
	// the view read everything again: Changes is empty, the entry is listed, and N says there is nothing left
	if rows := changeFiles(f.m); len(rows) != 0 {
		t.Errorf("the Changes level still lists %d files: the list was not read again", len(rows))
	}
	if rows := f.m.stashes.Items(); len(rows) != 1 || rows[0].Entry.Commit != sha {
		t.Errorf("the Stash level lists %d entries, want the new one (%s)", len(rows), sha)
	}
	if got := reasonOf(f.m, keymap.New); got != "Nothing to stash" {
		t.Errorf("N is %q after the stash, want it greyed with %q", got, "Nothing to stash")
	}
}

func TestAStashOfOneFileSaysOneFile(t *testing.T) {
	r := stashBase(t)
	r.WriteFile("u.txt", "untracked\n")
	f, res := stashed(t, r)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	if want := "Stashed 1 file — " + short7(stackHead(r)); f.g.footer != want {
		t.Errorf("footer %q, want %q", f.g.footer, want)
	}
}

// The entry stays through a reopening of the view, and a stash made on top of an entry of another tool records only its own.
func TestTheStashEntryIsRecordedWithItsBranchAndWorktreeAndSurvivesReopeningTheView(t *testing.T) {
	r := stashBase(t)
	r.WriteFile("e.txt", "earlier\n")
	r.Git("stash", "push", "-u", "-m", "another tool")
	foreign := stackHead(r)
	dirtyStash(t, r)

	f, res := stashed(t, r)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	ours := stackHead(r)
	if ours == "" || ours == foreign {
		t.Fatalf("the stack head is %q after the stash (the other tool's entry is %s)", ours, foreign)
	}
	want := []stashmem.Entry{{SHA: ours, Branch: "main", Worktree: r.Root}}
	if got := ownedOf(t, r); !slices.Equal(got, want) {
		t.Fatalf("the memory holds %+v, want %+v: the entry of the other tool is never ours", got, want)
	}

	// a view opened again on the same repository reads the same memory by the common directory it says
	m := linux(sized(New(r.Root)))
	m = drive(t, m, m.Init())
	if got := m.facts.State.CommonDir; got != commonDirOf(r) {
		t.Fatalf("the reopened view says the common directory %q, want %q", got, commonDirOf(r))
	}
	got, err := stashmem.ReadOwned(m.facts.State.CommonDir)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("the reopened view reads %+v (%v), want %+v", got, err, want)
	}
	if rows := m.stashes.Items(); len(rows) != 2 || rows[0].Entry.Commit != ours || rows[1].Entry.Commit != foreign {
		t.Errorf("the reopened Stash level lists %d entries, want ours then the other tool's", len(rows))
	}
}

// ── Criterion 5: worktrees ──────────────────────────────────────────────────────────────────────────────────

func TestAStashFromALinkedWorktreeLandsInTheCommonStackAndTheCommonMemory(t *testing.T) {
	w := withIdentity(gitrepo.Worktree(t)) // on the branch `feature`; the configuration is shared with the main work tree
	w.WriteFile("u.txt", "untracked in the linked tree\n")
	if commonDirOf(w) != commonDirOf(w.Main) {
		t.Fatalf("the harness: common directories differ: %q and %q", commonDirOf(w), commonDirOf(w.Main))
	}
	f, res := stashed(t, w)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	sha := stackHead(w)
	if stackHead(w.Main) != sha || len(stackOf(w.Main)) != 1 {
		t.Errorf("the main work tree sees the stack %v, want the one entry %s: a linked tree shares the stack", stackOf(w.Main), sha)
	}
	want := []stashmem.Entry{{SHA: sha, Branch: "feature", Worktree: w.Root}}
	for name, r := range map[string]*gitrepo.Repo{"linked": w, "main": w.Main} {
		if got := ownedOf(t, r); !slices.Equal(got, want) {
			t.Errorf("the memory read through the %s tree holds %+v, want %+v (the linked tree's path, never the common directory)", name, got, want)
		}
	}
}

// ── Criterion 2: the entry is recorded only when it is proven to be the one the push made ───────────────────

func TestAStashRecordsNothingWhenAForeignEntryTookTheNewestPlaceBeforeTheRead(t *testing.T) {
	r := stashable(t)
	stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		res, err := run(ctx, s)
		if s.Sub == "stash push" && err == nil {
			// another process pushes its own entry between the push and the read of the reflog
			r.WriteFile("foreign.txt", "foreign\n")
			r.Try("stash", "push", "-u", "-m", "foreign")
		}
		return res, err
	})
	f, res := stashed(t, r)
	expectNotRecorded(t, f, res, r)
	if got := stackOf(r); len(got) != 2 {
		t.Errorf("the stack holds %d entries, want ours and the foreign one", len(got))
	}
	if got := r.Git("ls-tree", "-r", "--name-only", "refs/stash@{1}^3"); got != "u.txt" {
		t.Errorf("our entry holds the untracked files %q, want u.txt: nothing is lost when the entry is not recorded", got)
	}
}

func TestAStashRecordsNothingWhenTheHeadOfTheStackDidNotMove(t *testing.T) {
	r := stashBase(t)
	r.WriteFile("e.txt", "earlier\n")
	r.Git("stash", "push", "-u", "-m", "another tool")
	earlier := stackHead(r)
	dirtyStash(t, r)
	stashIntercept(t, func(_ func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if s.Sub == "stash push" {
			return gitexec.Result{}, nil // git exits 0 and made no entry
		}
		return gitexec.Run(ctx, s)
	})
	f, res := stashed(t, r)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v, footer %q", res.Outcome, f.g.footer)
	}
	if text := strings.ToLower(f.g.footer); !strings.Contains(text, "nothing") || f.g.level != components.LevelInfo {
		t.Errorf("footer %q at %v, want a sentence at Info that says nothing was stashed", f.g.footer, f.g.level)
	}
	if got := ownedOf(t, r); len(got) != 0 {
		t.Errorf("the memory holds %+v: the head did not move, so the entry at the head is the other tool's", got)
	}
	if stackHead(r) != earlier {
		t.Error("the stack moved")
	}
}

func TestAStashRecordsNothingWhenTheSubjectDoesNotEndWithOurMessage(t *testing.T) {
	r := stashable(t)
	stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if s.Sub == "stash push" {
			for i, o := range s.Opts {
				if strings.HasPrefix(o, "--message=") {
					s.Opts = slices.Clone(s.Opts)
					s.Opts[i] = "--message=somebody else's entry"
				}
			}
		}
		return run(ctx, s)
	})
	f, res := stashed(t, r)
	expectNotRecorded(t, f, res, r)
	if got := untrackedOfHead(r); len(got) != 1 || got[0] != "u.txt" {
		t.Errorf("the entry holds the untracked files %v, want u.txt", got)
	}
}

// A tree that was cleaned between the confirmation and the start: git says there is nothing to save, exits 0 and makes no
// entry. Nothing is recorded and the footer says nothing was stashed.
func TestATreeThatBecameCleanStashesNothingAndRecordsNothing(t *testing.T) {
	r := stashable(t)
	stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if s.Sub == "stash push" {
			r.Try("reset", "--hard", "-q")
			r.Try("clean", "-fdq")
		}
		return run(ctx, s)
	})
	f, res := stashed(t, r)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (refusal %+v), footer %q", res.Outcome, res.Refusal, f.g.footer)
	}
	if text := strings.ToLower(f.g.footer); !strings.Contains(text, "nothing") || f.g.level != components.LevelInfo {
		t.Errorf("footer %q at %v, want a sentence at Info that says nothing was stashed", f.g.footer, f.g.level)
	}
	if got := ownedOf(t, r); len(got) != 0 {
		t.Errorf("the memory holds %+v", got)
	}
	if got := stackOf(r); len(got) != 0 {
		t.Errorf("the stack holds %v: git made no entry", got)
	}
}

// ── Criterion 8: serialization and the count of starts ──────────────────────────────────────────────────────

func TestASecondStashIsRefusedWhileTheFirstRunsAndTheFirstEndsWholeAfterwards(t *testing.T) {
	r := stashable(t)
	spies := countStash(t)
	f := onStash(t, r)
	g := f.g
	first := gate(f.m.stashWrite())
	m, in, busy := g.begin(f.m, first.Write)
	if in == nil {
		t.Fatalf("the first stash was not admitted (busy answer %v), footer %q", busy, footerNow(m))
	}
	done := inBackground(in)
	wait(t, first.started, "the first stash to start")

	second, cmd := m.startWriteM(t, m.stashWrite())
	if got := footerNow(second); got != gitgraph.ReasonOperationRunning.Text {
		t.Errorf("a second stash says %q, want %q", got, gitgraph.ReasonOperationRunning.Text)
	}
	for _, msg := range msgsOf(cmd) {
		if _, started := msg.(jobs.StartMsg); started {
			t.Error("a second stash was handed to the router while the first runs")
		}
	}
	if spies.count() != 0 {
		t.Errorf("git was started %d times by the refused one: nothing starts before the first is released", spies.count())
	}

	close(first.release)
	res := wait(t, done, "the first stash to end")
	m = g.settle(m, res)
	if res.Outcome != OutcomeDone {
		t.Fatalf("the first stash ended %v (footer %q)", res.Outcome, g.footer)
	}
	if spies.count() != 3 {
		t.Errorf("git was started %d times for one successful stash, want 3", spies.count())
	}
	if len(ownedOf(t, r)) != 1 {
		t.Error("the first stash is not recorded")
	}
	if len(changeFiles(m)) != 0 {
		t.Error("the Changes level was not read again")
	}
}
