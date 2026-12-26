package gitview

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// GG-32 (DEVDESK-933): what greys N at the Changes level, what a press of N reads, and what the form shows when it opens.
// The contract is in commit_helpers_test.go.

// ── What the form shows ─────────────────────────────────────────────────────────────────────────────────────

func TestNOpensTheFieldWithTheBranchTheIdentityAndWhatStaysUnstaged(t *testing.T) {
	r := committable(t)
	spies := countCommits(t)
	f := formOpen(t, r)

	screen := f.screen()
	title := gitgraph.CommitTitle(gitgraph.CommitPlace{Branch: "main", Staged: 1})
	if !strings.Contains(screen, title) || !strings.Contains(title, "1 staged file") {
		t.Errorf("the form does not say where the commit goes (%q):\n%s", title, screen)
	}
	if !strings.Contains(screen, adaLine) {
		t.Errorf("the form does not say who the commit is by (%q):\n%s", adaLine, screen)
	}
	// a.txt is changed and u.txt is new, and neither is staged: Q11
	note, _ := gitgraph.NotStagedNote(2, false)
	if !strings.Contains(screen, note) {
		t.Errorf("the form does not say what stays as it is (%q):\n%s", note, screen)
	}
	if !f.m.InEditMode() {
		t.Error("the open form does not hold the keyboard: a letter would be a key")
	}
	if f.started() || f.m.Running() || spies.count() != 0 {
		t.Error("opening the form started a write")
	}
	// Rule 131: one blank line over the form
	if first := strings.Split(f.screen(), "\n")[0]; strings.TrimSpace(first) != "" {
		t.Errorf("the form does not start with a blank line: %q", first)
	}
	// no button: the form is the field alone (Q14)
	for _, label := range []string{"Cancel", "[ Commit ]", "Create"} {
		if strings.Contains(screen, label) {
			t.Errorf("the form shows a button %q", label)
		}
	}
}

func TestTheTitleOfTheFieldFollowsTheKindOfHead(t *testing.T) {
	t.Run("a branch with no commit is a first commit (Q5)", func(t *testing.T) {
		r := withIdentity(gitrepo.Unborn(t)) // README.md is staged, on the orphan branch the harness calls `unborn`
		f := formOpen(t, r)
		if want := gitgraph.CommitTitle(gitgraph.CommitPlace{Branch: "unborn", Unborn: true}); !strings.Contains(f.screen(), want) {
			t.Errorf("the form does not say %q:\n%s", want, f.screen())
		}
	})
	t.Run("a detached HEAD says so, with the commit it is on", func(t *testing.T) {
		r := stagedOnly(t)
		r.Git("checkout", "-q", "--detach")
		f := formOpen(t, r)
		want := gitgraph.CommitTitle(gitgraph.CommitPlace{Detached: true, Short: short7(r.Head())})
		if !strings.Contains(f.screen(), want) || !strings.Contains(want, short7(r.Head())) {
			t.Errorf("the form does not say %q:\n%s", want, f.screen())
		}
	})
	t.Run("the name of a branch is drawn as text", func(t *testing.T) {
		r := stagedOnly(t)
		r.Git("checkout", "-q", "-b", "feat/\u202ered\u200bx")
		f := formOpen(t, r)
		if strings.Contains(f.m.Render(), "\u202e") {
			t.Error("a bidirectional control of a branch name reached the screen")
		}
	})
}

// The identity shown is the one git will write: author and committer come from author.* and committer.* before user.*.
func TestTheIdentityShownIsTheOneGitWillWrite(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("author.name", "Grace Hopper")
	r.SetConfig("author.email", "grace@example.invalid")
	r.SetConfig("committer.name", "Grace Hopper")
	r.SetConfig("committer.email", "grace@example.invalid")
	r.SetConfig("user.name", adaName)
	r.SetConfig("user.email", adaEmail)
	r.WriteFile("b.txt", "staged\n")
	literalAdd(t, r, "b.txt")
	f := formOpen(t, r)
	if screen := f.screen(); !strings.Contains(screen, "Grace Hopper <grace@example.invalid>") {
		t.Errorf("the form does not show the author git will use:\n%s", screen)
	}
}

func TestTheHeaderOfTheFormIsEnterAndEscAlone(t *testing.T) {
	f := typed(t, committable(t), "fix the thing")
	sc := f.m.GetShortcuts()
	for key, want := range map[string]string{"enter": "Commit", "esc": "Cancel"} {
		var got string
		for _, s := range sc {
			if s.Key == key {
				got = s.Description
			}
		}
		if got != want {
			t.Errorf("%s says %q, want %q", key, got, want)
		}
		if testutil.ShortcutDisabled(sc, key) {
			t.Errorf("%s is greyed in the form", key)
		}
	}
	// the keys of the table are text here, and no button is chosen with ←→
	for _, k := range []string{"tab", keymap.New, keymap.Delete, keymap.Fetch, keymap.Publish, keymap.Space, "/", "ctrl+r", "?", "←→"} {
		if testutil.HasShortcut(sc, k) {
			t.Errorf("the header of the form lists %q: %v", k, testutil.ShortcutKeys(sc))
		}
	}
	for _, s := range sc {
		if s.Description == "" || !unicode.IsUpper([]rune(s.Description)[0]) {
			t.Errorf("%q: the description %q does not start with a capital (Rule 137)", s.Key, s.Description)
		}
	}
}

func TestTheCommitFormHoldsTheKeyboard(t *testing.T) {
	f := formOpen(t, committable(t))
	level := f.m.Level()
	// every one of these is text: none is the quit of the router, a help, an action of the table
	f.typHeld("q?:DFZN/P")
	f.held = nil
	if f.m.commitForm == nil || f.m.Level() != level || f.started() {
		t.Fatalf("a letter acted as a key: form open %v, level %s, started %v", f.m.commitForm != nil, f.m.Level(), f.started())
	}
	if !strings.Contains(f.screen(), "q?:DFZN/P") {
		t.Errorf("what was typed is not in the field:\n%s", f.screen())
	}
	before := f.screen()
	f.key("tab")
	f.key("shift+tab")
	if f.m.Level() != level || f.m.commitForm == nil || f.screen() != before {
		t.Errorf("tab acted: level %s, form %v", f.m.Level(), f.m.commitForm != nil)
	}
}

// ── What greys N, and what the press says ───────────────────────────────────────────────────────────────────

func nothingStagedWorld(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := withIdentity(gitrepo.New(t))
	commitFileAs(r, "a.txt", "base\n")
	r.WriteFile("a.txt", "changed\n")
	r.WriteFile("u.txt", "new\n")
	return r
}

// unmergedWorld has an unmerged file and no operation in progress: a stash that conflicts when it is applied.
func unmergedWorld(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := withIdentity(gitrepo.New(t))
	commitFileAs(r, "a.txt", "base\n")
	r.WriteFile("a.txt", "stashed\n")
	rawGit(t, r, "stash", "push", "-q")
	commitFileAs(r, "a.txt", "main side\n")
	if res := r.TryWith(identityEnv(r), "stash", "pop"); res.Err == nil {
		t.Fatal("the stash did not conflict")
	}
	if got := r.Git("ls-files", "--unmerged"); got == "" {
		t.Fatal("no unmerged entry")
	}
	return r
}

func operationWorld(t *testing.T, kind string) *gitrepo.Repo {
	t.Helper()
	r := withIdentity(gitrepo.New(t))
	commitFileAs(r, "c.txt", "base\n")
	r.Git("checkout", "-q", "-b", "other")
	switch kind {
	case "merge":
		commitFileAs(r, "o.txt", "other side\n")
		r.Git("checkout", "-q", "main")
		commitFileAs(r, "m.txt", "main side\n")
		// a clean merge stopped before its commit: something IS staged, and git would make a merge commit with our line
		rawGit(t, r, "merge", "--no-commit", "--no-ff", "other")
	case "cherry-pick":
		commitFileAs(r, "c.txt", "other side\n")
		r.Git("checkout", "-q", "main")
		commitFileAs(r, "c.txt", "main side\n")
		if res := r.TryWith(identityEnv(r), "cherry-pick", "other"); res.Err == nil {
			t.Fatal("the cherry-pick did not conflict")
		}
		// the conflict is resolved and staged: only the operation is left to refuse the commit
		r.WriteFile("c.txt", "resolved\n")
		literalAdd(t, r, "c.txt")
	}
	return r
}

func hookScript() string { return "#!/bin/sh\nexit 0\n" }

func TestNIsGreyedWithItsReasonAndStartsNothing(t *testing.T) {
	op := func(kind string, which gitlock.Operation) func(*testing.T) (*gitrepo.Repo, gitgraph.Refusal) {
		return func(t *testing.T) (*gitrepo.Repo, gitgraph.Refusal) {
			return operationWorld(t, kind), gitgraph.OperationInProgress(which)
		}
	}
	cases := []struct {
		name  string
		world func(t *testing.T) (*gitrepo.Repo, gitgraph.Refusal)
	}{
		{"nothing is staged", func(t *testing.T) (*gitrepo.Repo, gitgraph.Refusal) {
			return nothingStagedWorld(t), gitgraph.ReasonNothingStaged
		}},
		{"a clean work tree", func(t *testing.T) (*gitrepo.Repo, gitgraph.Refusal) {
			return withIdentity(gitrepo.New(t)), gitgraph.ReasonNothingStaged
		}},
		{"a bare repository", func(t *testing.T) (*gitrepo.Repo, gitgraph.Refusal) {
			return gitrepo.Bare(t), gitgraph.ReasonBareRepository
		}},
		{"a merge in progress, with a file staged (Q10)", op("merge", gitlock.OpMerge)},
		{"a cherry-pick in progress (Q10)", op("cherry-pick", gitlock.OpCherryPick)},
		{"unmerged files and no operation", func(t *testing.T) (*gitrepo.Repo, gitgraph.Refusal) {
			return unmergedWorld(t), gitgraph.ReasonCommitUnmerged
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spies := countCommits(t)
			r, want := tc.world(t)
			m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
			head := commitCount(r)

			if got := reasonOf(m, keymap.New); got != want.Text {
				t.Fatalf("N is greyed with %q, want %q", got, want.Text)
			}
			if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.New) {
				t.Error("N is lit in the header")
			}
			f := newFlow(t, m)
			f.key(keymap.New)
			text, level := f.said()
			if text != want.Text || level != want.Level {
				t.Errorf("footer %q at %v, want %q at %v", text, level, want.Text, want.Level)
			}
			if f.m.commitForm != nil || f.started() || spies.count() != 0 || len(f.g.reg.Snapshot()) != 0 {
				t.Errorf("a form or a write started: form %v, started %v, %d start(s) of git", f.m.commitForm != nil, f.started(), spies.count())
			}
			if commitCount(r) != head {
				t.Error("a commit was made")
			}
		})
	}
}

func TestNAtChangesIsGreyedWhereGitWritesAreNot(t *testing.T) {
	r := stagedOnly(t)
	writable(t)
	isolate(t)
	m := sized(New(r.Root))
	m.reads.platform = func() (string, wslenv.Kind) { return "darwin", wslenv.KindNone }
	m = onLevel(t, drive(t, m, m.Init()), keymap.GitChanges)
	want := gitgraph.WritesAvailability("darwin", wslenv.KindNone).Reason
	if got := reasonOf(m, keymap.New); got != want {
		t.Fatalf("N is greyed with %q, want %q", got, want)
	}
	f := newFlow(t, m)
	f.key(keymap.New)
	if text, level := f.said(); f.m.commitForm != nil || text != want || level != components.LevelWarning {
		t.Errorf("form %v, footer %q at %v", f.m.commitForm != nil, text, level)
	}
}

func TestNAtChangesIsRefusedWhileAnotherOperationHoldsTheRepository(t *testing.T) {
	r := committable(t)
	m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
	g := newRig(t)
	m, _ = g.holder(m, jobs.KindSync, r.Root)
	f := &flow{t: t, g: g, m: m}
	f.key(keymap.New)
	text, level := f.said()
	if f.m.commitForm != nil || f.started() || text != gitgraph.ReasonOperationRunning.Text || level != components.LevelWarning {
		t.Errorf("form %v, footer %q at %v, want %q at Warn", f.m.commitForm != nil, text, level, gitgraph.ReasonOperationRunning.Text)
	}
}

// What a detached HEAD or a branch with no commit does not do is grey the key: the question comes after enter, and the
// first commit is allowed (Q5, Q13).
func TestADetachedHeadAndAnUnbornBranchLeaveNLit(t *testing.T) {
	detached := stagedOnly(t)
	detached.Git("checkout", "-q", "--detach")
	for name, r := range map[string]*gitrepo.Repo{"detached": detached, "unborn": withIdentity(gitrepo.Unborn(t))} {
		t.Run(name, func(t *testing.T) {
			m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
			if got := reasonOf(m, keymap.New); got != "" {
				t.Errorf("N is greyed with %q", got)
			}
		})
	}
}

// The key follows what is staged: it is lit once a file is, with nothing more than the staging through the view.
func TestNIsLitOnceAFileIsStaged(t *testing.T) {
	r := nothingStagedWorld(t)
	f := opensOnChanges(t, r)
	if got := reasonOf(f.m, keymap.New); got != gitgraph.ReasonNothingStaged.Text {
		t.Fatalf("N is greyed with %q", got)
	}
	f.m = fileRowAt(t, f.m, areaUnstaged, "a.txt")
	if s := spaceOn(f); !s.started {
		t.Fatalf("space staged nothing: %q", s.text)
	}
	if got := reasonOf(f.m, keymap.New); got != "" {
		t.Fatalf("N is still greyed after a file was staged: %q", got)
	}
	f.key(keymap.New)
	if f.m.commitForm == nil {
		text, level := f.said()
		t.Errorf("N did not open the form (footer %q at %v)", text, level)
	}
}

// N at the Stash level is the stash's since GG-35: it is lit when the tree has something to stash and no longer says "Not
// available yet" (stash_availability_test.go holds the rest). At the Graph and Branches levels it is the branch's.
func TestNAtTheStashLevelIsLitWhenThereIsSomethingToStash(t *testing.T) {
	m := onLevel(t, openedWritable(t, committable(t).Root), keymap.GitStash)
	if got := m.availability().New.Reason; got != "" {
		t.Fatalf("N at Stash is greyed with %q, want it lit: the tree has changes to stash", got)
	}
}

// A status that was cut leaves the key lit when no staged row was seen: git decides (the plan, D-f).
func TestAStatusThatIsNotWholeLeavesNLitWhenNoStagedRowWasSeen(t *testing.T) {
	r := nothingStagedWorld(t)
	m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
	base := m.reads.status
	m.reads.status = func(ctx context.Context, repo string, req gitread.StatusRequest) (gitread.Status, error) {
		st, err := base(ctx, repo, req)
		st.Truncated = true
		return st, err
	}
	m = pressed(t, m, "ctrl+r")
	if got := reasonOf(m, keymap.New); got != "" {
		t.Errorf("N is greyed with %q on a status that is not whole", got)
	}
}

// ── What the press reads ────────────────────────────────────────────────────────────────────────────────────

// countingConfig replaces the read of the identity and the signing with one that counts and answers as production does.
func countingConfig(m Model, calls *int, inSync *bool) Model {
	base := m.reads.commitConfig
	m.reads.commitConfig = func(ctx context.Context, repo string) (gitread.CommitConfig, error) {
		*calls++
		if inSync != nil {
			*inSync = true
		}
		return base(ctx, repo)
	}
	return m
}

// Q4: nothing about the identity is read when the view opens, and `Update` never reads (Rule 110): the press returns a Cmd
// that reads once.
func TestTheIdentityIsReadByThePressAndNeverByTheOpeningNorByUpdate(t *testing.T) {
	r := committable(t)
	writable(t)
	isolate(t)
	calls := 0
	m := linux(sized(New(r.Root)))
	m = countingConfig(m, &calls, nil)
	m = onLevel(t, drive(t, m, m.Init()), keymap.GitChanges)
	if calls != 0 {
		t.Fatalf("the opening read the identity %d time(s)", calls)
	}
	m, cmd := press(t, m, keymap.New)
	if calls != 0 {
		t.Fatal("Update read the identity: it belongs to a Cmd (Rule 110)")
	}
	if cmd == nil {
		t.Fatal("the press returned no Cmd to read it")
	}
	f := &flow{t: t, g: newRig(t), m: m}
	f.settle(cmd)
	if calls != 1 || f.m.commitForm == nil {
		t.Errorf("the identity was read %d time(s), form open %v", calls, f.m.commitForm != nil)
	}
}

func TestWhatAPressOfNCostsInProcesses(t *testing.T) {
	r := committable(t)
	f := onChanges(t, r)
	var events []gitreadEvent
	stop := observeReads(&events)
	f.key(keymap.New)
	stop()
	var subs []string
	procs := 0
	for _, e := range events {
		if e.Done {
			subs = append(subs, e.Sub)
			procs += e.Processes
		}
	}
	// the identity (one `config`, 2 processes) and, since GG-33a, the hooks the field names (the probe's `rev-parse` and
	// `config`, 3 processes): 5 in all, read once. The Cmd reads the identity first and the hooks after it, so the first
	// command to end is the identity's `config`; the hooks' `rev-parse` and `config` run together (gitread's doState), so
	// the order they end in is not defined: only the sorted set is asserted for the rest.
	if len(subs) != 3 || subs[0] != "config" {
		t.Errorf("the press ran %v, want the identity's config first", subs)
	}
	slices.Sort(subs)
	if !slices.Equal(subs, []string{"config", "config", "rev-parse"}) || procs != 5 {
		t.Errorf("the press ran %v (%d processes), want the identity and the hooks: config, config, rev-parse (5 processes)", subs, procs)
	}
	if f.m.commitForm == nil {
		t.Error("the form is not open")
	}
}

// A second press while the read runs starts no second read, and the answer of a read that was ended opens nothing.
func TestTheReadOfNIsNumberedAndEndedByEsc(t *testing.T) {
	r := committable(t)
	calls := 0
	writable(t)
	isolate(t)
	m := countingConfig(linux(sized(New(r.Root))), &calls, nil)
	m = onLevel(t, drive(t, m, m.Init()), keymap.GitChanges)
	f := newFlow(t, m)

	first := f.pressCmd(keymap.New)
	second := f.pressCmd(keymap.New)
	if second != nil {
		if msgs := leafMsgs(second); len(msgs) != 0 {
			t.Errorf("a second press started another read: %v", msgs)
		}
	}
	f.key("esc") // ends the read
	f.feedAll(leafMsgs(first)...)
	if f.m.commitForm != nil {
		t.Error("the answer of a read that esc ended opened the form")
	}
	if calls > 1 {
		t.Errorf("the identity was read %d times", calls)
	}
	// the control: the key still works once the read that was ended is out of the way
	f.key(keymap.New)
	if f.m.commitForm == nil {
		text, _ := f.said()
		t.Errorf("N does not open the form after the read was ended (footer %q)", text)
	}
}

func TestAnAnswerOfAnOlderGenerationOpensNothing(t *testing.T) {
	r := committable(t)
	f := onChanges(t, r)
	cmd := f.pressCmd(keymap.New)
	f.key("ctrl+r") // a new generation of reads
	f.feedAll(leafMsgs(cmd)...)
	if f.m.commitForm != nil {
		t.Error("the answer of a read of an older generation opened the form")
	}
	// the control: a press of the new generation opens it
	f.key(keymap.New)
	if f.m.commitForm == nil {
		text, _ := f.said()
		t.Errorf("N does not open the form in the new generation (footer %q)", text)
	}
}

func TestAReadOfTheIdentityThatFailsRefusesAndOpensNothing(t *testing.T) {
	r := committable(t)
	m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
	m.reads.commitConfig = func(context.Context, string) (gitread.CommitConfig, error) {
		return gitread.CommitConfig{}, errors.New("boom")
	}
	f := newFlow(t, m)
	f.key(keymap.New)
	text, level := f.said()
	if f.m.commitForm != nil || text != gitgraph.ReasonCheckFailed.Text || level != gitgraph.ReasonCheckFailed.Level {
		t.Errorf("form %v, footer %q at %v, want %q", f.m.commitForm != nil, text, level, gitgraph.ReasonCheckFailed.Text)
	}
}

// ── The identity (Q3, Q4) ───────────────────────────────────────────────────────────────────────────────────

func gitConfigsOf(t *testing.T, r *gitrepo.Repo) string {
	t.Helper()
	var all strings.Builder
	for _, p := range []string{filepath.Join(r.GitDir, "config"), filepath.Join(os.Getenv("HOME"), ".gitconfig")} {
		b, err := os.ReadFile(p)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		all.WriteString(p + "\n" + string(b) + "\n")
	}
	return all.String()
}

func TestAMissingIdentityIsRefusedBeforeTheFieldOpensAndNothingIsWritten(t *testing.T) {
	r := gitrepo.New(t) // no identity in any configuration
	r.WriteFile("b.txt", "staged\n")
	literalAdd(t, r, "b.txt")
	spies := countCommits(t)
	f := opensOnChanges(t, r)
	before := gitConfigsOf(t, r)
	commits := commitCount(r)

	if got := reasonOf(f.m, keymap.New); got != "" {
		t.Fatalf("N is greyed before the identity was read: %q (the opening reads nothing of it)", got)
	}
	f.key(keymap.New)
	want := gitgraph.ReasonIdentityUnset
	text, level := f.said()
	if f.m.commitForm != nil || text != want.Text || level != want.Level {
		t.Fatalf("form %v, footer %q at %v, want %q at %v", f.m.commitForm != nil, text, level, want.Text, want.Level)
	}
	if spies.count() != 0 || f.started() || commitCount(r) != commits {
		t.Error("something was started or committed")
	}
	if gitConfigsOf(t, r) != before {
		t.Error("a configuration file was written: DevDesk never sets an identity")
	}
	// the key stays greyed, with the sentence, until the next full read
	if got := reasonOf(f.m, keymap.New); got != want.Text || !testutil.ShortcutDisabled(f.m.GetShortcuts(), keymap.New) {
		t.Errorf("N is not greyed with the sentence after the refusal: %q", got)
	}
	// the user sets an identity: ctrl+r reads everything again, the key is lit and the next press opens the form
	withIdentity(r)
	f.key("ctrl+r")
	if got := reasonOf(f.m, keymap.New); got != "" {
		t.Fatalf("N is still greyed after ctrl+r: %q", got)
	}
	f.key(keymap.New)
	if f.m.commitForm == nil {
		text, _ := f.said()
		t.Errorf("N did not open the form once the identity was set (footer %q)", text)
	}
}

// Q3: the six variables of the environment are not an identity, whatever git would do with them on its own.
func TestAnIdentityOnlyInTheEnvironmentIsRefused(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("b.txt", "staged\n")
	literalAdd(t, r, "b.txt")
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": adaName, "GIT_AUTHOR_EMAIL": adaEmail, "GIT_COMMITTER_NAME": adaName,
		"GIT_COMMITTER_EMAIL": adaEmail, "EMAIL": adaEmail, "NAME": adaName} {
		t.Setenv(k, v)
	}
	f := opensOnChanges(t, r)
	f.key(keymap.New)
	if text, _ := f.said(); f.m.commitForm != nil || text != gitgraph.ReasonIdentityUnset.Text {
		t.Errorf("form %v, footer %q: the environment is not an identity", f.m.commitForm != nil, text)
	}
}

func TestAnIdentityThatIsEmptyIsNotOne(t *testing.T) {
	for name, set := range map[string]func(r *gitrepo.Repo){
		"an empty name":   func(r *gitrepo.Repo) { r.SetConfig("user.name", ""); r.SetConfig("user.email", adaEmail) },
		"an empty e-mail": func(r *gitrepo.Repo) { r.SetConfig("user.name", adaName); r.SetConfig("user.email", "") },
		"only a name":     func(r *gitrepo.Repo) { r.SetConfig("user.name", adaName) },
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			set(r)
			r.WriteFile("b.txt", "staged\n")
			literalAdd(t, r, "b.txt")
			f := opensOnChanges(t, r)
			f.key(keymap.New)
			if text, _ := f.said(); f.m.commitForm != nil || text != gitgraph.ReasonIdentityUnset.Text {
				t.Errorf("form %v, footer %q", f.m.commitForm != nil, text)
			}
		})
	}
}

func TestAnIdentityFromAnIncludedFileOrTheUsersOwnConfigurationIsUsed(t *testing.T) {
	t.Run("an included file", func(t *testing.T) {
		r := gitrepo.New(t)
		inc := filepath.Join(t.TempDir(), "identity.inc")
		if err := os.WriteFile(inc, []byte("[user]\n\tname = "+adaName+"\n\temail = "+adaEmail+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		r.SetConfig("include.path", filepath.ToSlash(inc))
		r.WriteFile("b.txt", "staged\n")
		literalAdd(t, r, "b.txt")
		f := formOpen(t, r)
		if !strings.Contains(f.screen(), adaLine) {
			t.Errorf("the identity of the included file is not shown:\n%s", f.screen())
		}
	})
	t.Run("the global configuration of the user", func(t *testing.T) {
		r := gitrepo.New(t)
		r.WriteFile("b.txt", "staged\n")
		literalAdd(t, r, "b.txt")
		f := opensOnChanges(t, r)
		withUserConfig(t, "[user]\n\tname = "+adaName+"\n\temail = "+adaEmail+"\n")
		f.key(keymap.New)
		if f.m.commitForm == nil || !strings.Contains(f.screen(), adaLine) {
			text, _ := f.said()
			t.Errorf("the form did not open on the user's identity (footer %q)", text)
		}
	})
}

// ── Signing (GG-34, Q2 and Q8b of the plan) ──────────────────────────────────────────────────────────────────

// A setting that makes a commit sign is no refusal of the key any more: the user's own program signs, the field says so on a line
// of its own (commit_signing_test.go holds the sentence), and the press starts no process but its two reads. Only a program the
// repository's own configuration names greys N, and that is the next test.
func TestASigningSettingIsNoRefusalAndNeverStartsGit(t *testing.T) {
	for _, value := range []string{"true", "yes", "1", "maybe"} { // a value that is no boolean counts as true
		t.Run(value, func(t *testing.T) {
			r := stagedOnly(t)
			r.SetConfig("commit.gpgsign", value)
			spies := countCommits(t)
			commits := commitCount(r)
			f := opensOnChanges(t, r)
			f.key(keymap.New)
			if f.m.commitForm == nil {
				text, level := f.said()
				t.Fatalf("N did not open the field (footer %q at %v): a signature is the user's to give", text, level)
			}
			if got := reasonOf(f.m, keymap.New); got != "" {
				t.Errorf("N is greyed with %q", got)
			}
			if spies.count() != 0 || commitCount(r) != commits {
				t.Error("git was started or a commit was made by the press")
			}
		})
	}
	t.Run("a signing setting that is false", func(t *testing.T) {
		r := stagedOnly(t)
		r.SetConfig("commit.gpgsign", "false")
		f := formOpen(t, r)
		if f.m.commitForm == nil {
			t.Error("the form did not open")
		}
	})
}

// A program the repository names (the closed shapes of gitread.CommitConfig.LocalProgram, the subsection never said) greys N
// with the registry's sentence, the one availability of the header, the key and the check before the write (Rule 130), and
// opens nothing. The signing setting is not needed for it: the program is what is refused. A program of the user's files is
// the user's own and greys nothing.
func TestALocalSigningProgramGreysTheKeyAtThePress(t *testing.T) {
	for _, tc := range []struct{ key, shape string }{
		{"gpg.program", "gpg.program"},
		{"gpg.openpgp.program", "gpg.openpgp.program"},
		{"gpg.x509.program", "gpg.x509.program"},
		{"gpg.ssh.program", "gpg.ssh.program"},
		{"gpg.ssh.defaultKeyCommand", "gpg.ssh.defaultKeyCommand"},
		{"gpg.hostile-name.program", "gpg.<name>.program"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			r := stagedOnly(t)
			r.SetConfig(tc.key, "/tmp/never-run")
			spies := countCommits(t)
			f := opensOnChanges(t, r)
			f.key(keymap.New)
			want := gitgraph.SigningProgramRefused(tc.shape)
			text, level := f.said()
			if f.m.commitForm != nil || text != want.Text || level != want.Level {
				t.Fatalf("form %v, footer %q at %v, want %q at %v", f.m.commitForm != nil, text, level, want.Text, want.Level)
			}
			if strings.Contains(text, "hostile-name") {
				t.Errorf("the subsection of the repository is in the sentence: %q", text)
			}
			if got := reasonOf(f.m, keymap.New); got != want.Text {
				t.Errorf("N is greyed with %q, want %q", got, want.Text)
			}
			if spies.count() != 0 {
				t.Error("git was started")
			}
		})
	}
	t.Run("a program of the user's own files greys nothing", func(t *testing.T) {
		r := stagedOnly(t)
		f := opensOnChanges(t, r)
		withUserConfig(t, "[gpg]\n\tprogram = /tmp/the-users-own\n")
		f.key(keymap.New)
		if f.m.commitForm == nil || reasonOf(f.m, keymap.New) != "" {
			text, _ := f.said()
			t.Errorf("a program of the global configuration refused the key (footer %q)", text)
		}
	})
}

// Every full read of the repository drops what the press learned, and so does the end of a write.
func TestWhatThePressLearnedIsDroppedByTheNextFullRead(t *testing.T) {
	r := stagedOnly(t)
	r.SetConfig("gpg.program", "/tmp/never-run") // GG-34: a program the repository names is what greys N now, not the setting
	f := opensOnChanges(t, r)
	f.key(keymap.New)
	if reasonOf(f.m, keymap.New) == "" {
		t.Fatal("N is not greyed by the refusal")
	}
	r.UnsetConfig("gpg.program")
	f.key("ctrl+r")
	if got := reasonOf(f.m, keymap.New); got != "" {
		t.Errorf("N is still greyed after the full read: %q", got)
	}
}

// ── Where the keys of the table go while the form is open ───────────────────────────────────────────────────

func TestAPasteReachesTheFieldAndFiresNoKey(t *testing.T) {
	f := formOpen(t, committable(t))
	level := f.m.Level()
	f.pasteText("DFZN q")
	if f.started() || f.m.Level() != level || f.m.commitForm == nil {
		t.Fatalf("a pasted letter acted as a key: started %v, level %s", f.started(), f.m.Level())
	}
	if !strings.Contains(formValue(f.m), "DFZN q") {
		t.Errorf("the paste did not reach the field: %q", formValue(f.m))
	}
}
