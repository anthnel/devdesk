package gitview

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// The result of a write (DEVDESK-909, GG-9): one message, handled in Update, dropped when its
// number is not the current one, said through the one footer component, with no word of git in
// it. No action of the key table starts a write yet, so the tests begin the operation the way a
// story will (beginOperation, in Update) and answer it themselves.

var _ Answer = GitOpResultMsg{} // the router hands every Answer back to the view wherever the user is

func opened2(t *testing.T) Model {
	t.Helper()
	return opened(t, newRepo(t).Root)
}

// footerNow is the text of the footer message, without its timer.
func footerNow(m Model) string { return m.footer.Text() }

func began(t *testing.T, m Model, op keymap.GitAction) (Model, int) {
	t.Helper()
	gen, ctx, ok := m.beginOperation(op)
	if !ok || ctx == nil || gen == 0 {
		t.Fatalf("beginOperation = %d, %v, %v", gen, ctx, ok)
	}
	return m, gen
}

func TestOneOperationRunsAtATime(t *testing.T) {
	m := opened2(t)
	m, _ = began(t, m, keymap.ActStage)
	if !m.Running() {
		t.Fatal("the operation does not run")
	}
	if _, _, ok := m.beginOperation(keymap.ActCommit); ok {
		t.Error("a second operation began while one runs")
	}
}

// A result of the current operation says how it ended through the footer, and the write that
// ended is no longer running.
func TestADoneResultIsSaidAndEndsTheOperation(t *testing.T) {
	m := opened2(t)
	m, gen := began(t, m, keymap.ActStage)
	m, cmd := feed(t, m, OpDone(gen, m.Repo(), keymap.ActStage, "Staged 'a.txt'", "", Snapshot{}))
	if m.Running() {
		t.Error("the operation still runs after its result")
	}
	if got := footerNow(m); got != "Staged 'a.txt'" {
		t.Errorf("footer = %q", got)
	}
	if m.footer.Level() != components.LevelInfo {
		t.Errorf("a success is said at level %v", m.footer.Level())
	}
	if len(testutil.Msgs(cmd)) > 1 { // the footer's own expiry is the only message
		t.Errorf("a result that changed nothing started a read")
	}
}

// esc asks the write to stop and does not end it: the operation keeps its number and its place, the
// footer says `Cancelling...`, and nothing else starts (no second write, no read) until its result
// comes, which is what frees the place. The result of a write that was asked to stop is never said
// as a plain success, and it reads what the write touched like any other.
func TestEscAsksTheWriteToStopAndTheResultFreesThePlace(t *testing.T) {
	m := opened2(t)
	m, gen := began(t, m, keymap.ActStage)
	m, _ = press(t, m, "esc")
	if !m.Running() {
		t.Fatal("the operation ended with esc: the place is free while the write may still hold the index lock")
	}
	if got := footerNow(m); got != noteCancelling {
		t.Errorf("footer after esc = %q", got)
	}
	if _, _, ok := m.beginOperation(keymap.ActCommit); ok {
		t.Error("a second write began while the first was stopping")
	}
	if m2, cmd := press(t, m, "ctrl+r"); len(testutil.Msgs(cmd)) > 1 || !m2.Running() {
		t.Error("ctrl+r read while a write was stopping")
	}
	for _, msg := range testutil.Msgs(func() tea.Cmd { _, c := press(t, m, "esc"); return c }()) {
		if _, left := msg.(LeaveMsg); left {
			t.Fatal("a second esc left the view while the write was still stopping")
		}
	}

	for name, c := range map[string]struct {
		res  func(gen int, repo string) GitOpResultMsg
		want string
	}{
		"it was done": {func(g int, r string) GitOpResultMsg {
			return OpDone(g, r, keymap.ActStage, "Staged 'a.txt'", "", Snapshot{Reread: RereadStatus})
		}, DetailDoneBeforeCancel},
		"it was cancelled": {func(g int, r string) GitOpResultMsg {
			return ResultOf(g, r, keymap.ActStage, gitexec.Result{}, context.Canceled, "Staged", RereadStatus)
		}, DetailCancelled},
		"it failed on the way": {func(g int, r string) GitOpResultMsg {
			return ResultOf(g, r, keymap.ActStage, gitexec.Result{}, &gitexec.ExitError{Sub: "add", Code: 128}, "Staged", RereadStatus)
		}, DetailCancelled},
	} {
		t.Run(name, func(t *testing.T) {
			next, cmd := feed(t, m, c.res(gen, m.Repo()))
			if next.Running() {
				t.Error("the result did not free the place")
			}
			if got := footerNow(next); got != c.want || next.footer.Level() != components.LevelInfo {
				t.Errorf("footer = %q at %v, want %q at Info", got, next.footer.Level(), c.want)
			}
			if !next.reading() || len(testutil.Msgs(cmd)) < 2 {
				t.Error("what the write touched was not read again")
			}
			if _, _, ok := next.beginOperation(keymap.ActCommit); !ok {
				t.Error("the place is not free for the next write")
			}
		})
	}
}

// A result whose number is not the one of the operation that runs is dropped: one of an
// operation that ended, one of another operation, one of another repository, one with no number.
func TestAResultOfAnotherOperationOrOfOneThatEndedIsDropped(t *testing.T) {
	m := opened2(t)
	m, old := began(t, m, keymap.ActStage)
	m, _ = feed(t, m, OpDone(old, m.Repo(), keymap.ActStage, "Staged 'a.txt'", "", Snapshot{}))
	before := footerNow(m)

	// the result of the operation that ended, again, with none running
	if next, cmd := feed(t, m, OpDone(old, m.Repo(), keymap.ActStage, "Staged again", "", Snapshot{Reread: RereadEverything})); cmd != nil || footerNow(next) != before {
		t.Errorf("the result of an operation that ended was taken twice: %q", footerNow(next))
	}
	m, gen := began(t, m, keymap.ActCommit)
	for name, msg := range map[string]GitOpResultMsg{
		"another operation":  OpDone(gen+1, m.Repo(), keymap.ActCommit, "Committed", "", Snapshot{}),
		"another repository": OpDone(gen, "/elsewhere", keymap.ActCommit, "Committed", "", Snapshot{}),
		"no number":          OpDone(0, m.Repo(), keymap.ActCommit, "Committed", "", Snapshot{}),
		"the old operation":  OpDone(old, m.Repo(), keymap.ActCommit, "Committed", "", Snapshot{}),
	} {
		next, cmd := feed(t, m, msg)
		if !next.Running() || cmd != nil || footerNow(next) != before {
			t.Errorf("%s: the result was taken (running %v)", name, next.Running())
		}
	}
}

// esc has one order: the write that runs first, then back to the workspaces list.
func TestEscCancelsTheWriteBeforeItLeavesTheView(t *testing.T) {
	m := opened2(t)
	m, gen := began(t, m, keymap.ActStage)
	m, cmd := press(t, m, "esc")
	for _, msg := range testutil.Msgs(cmd) {
		if _, left := msg.(LeaveMsg); left {
			t.Fatal("the first esc left the view while a write ran")
		}
	}
	m, _ = feed(t, m, ResultOf(gen, m.Repo(), keymap.ActStage, gitexec.Result{}, context.Canceled, "Staged", 0))
	_, cmd = press(t, m, "esc")
	left := false
	for _, msg := range testutil.Msgs(cmd) {
		_, isLeave := msg.(LeaveMsg)
		left = left || isLeave
	}
	if !left {
		t.Error("esc did not leave the view once the write had ended")
	}
}

// The context of the operation ends with esc and with leaving the view, and a read that replaces
// the reads of the view leaves it alone.
func TestTheContextOfAWriteEndsWithEscAndNotWithARead(t *testing.T) {
	m := opened2(t)
	_, ctx, _ := m.beginOperation(keymap.ActStage)
	m.cancelReads()
	_ = m.startRead()
	if ctx.Err() != nil {
		t.Fatal("a read ended the write that ran")
	}
	m.Cancel() // what the router does when it drops the view
	if ctx.Err() == nil {
		t.Error("leaving the view left the write running")
	}
}

// ctrl+r says an operation runs and reads nothing: the tables would be read in the middle of a write.
func TestARefreshWaitsForTheWrite(t *testing.T) {
	m := opened2(t)
	m, _ = began(t, m, keymap.ActStage)
	m, cmd := press(t, m, "ctrl+r")
	if got := footerNow(m); got != gitgraph.ReasonOperationRunning.Text {
		t.Errorf("footer = %q", got)
	}
	if len(testutil.Msgs(cmd)) > 1 {
		t.Error("ctrl+r read while a write ran")
	}
}

// The snapshot says what is read again, and only that.
func TestAResultReadsAgainWhatItTouched(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reads Reads
		want  int64
	}{
		{"nothing", 0, 0},
		{"the status", RereadStatus, 1},
		{"HEAD and the references", RereadHead | RereadRefs, 2},
		{"the commits and the stashes", RereadCommits | RereadStashes, 2},
		{"everything (the state too)", RereadEverything, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolate(t)
			c := counting()
			m := sized(New(newRepo(t).Root))
			m.reads = c.reader
			m = drive(t, m, m.Init())
			before := c.reads.Load()
			m, gen := began(t, m, keymap.ActStage)
			m, cmd := feed(t, m, OpDone(gen, m.Repo(), keymap.ActStage, "Done", "", Snapshot{Reread: tc.reads}))
			m = drive(t, m, cmd)
			if got := c.reads.Load() - before; got != tc.want {
				t.Errorf("%d reads, want %d", got, tc.want)
			}
			if m.reading() {
				t.Error("a read is still pending")
			}
		})
	}
}

// A refusal says the reason of the registry, at the registry's level, and reads nothing: the
// repository is as it was. A refusal made up outside the registry is not shown as one.
func TestARefusedResultSaysTheRegistrysReason(t *testing.T) {
	m := opened2(t)
	m, gen := began(t, m, keymap.ActStage)
	r := gitgraph.ReasonOperationRunning
	m, cmd := feed(t, m, OpRefused(gen, m.Repo(), keymap.ActStage, r))
	if m.Running() || footerNow(m) != r.Text || m.footer.Level() != r.Level {
		t.Errorf("footer %q at %v, running %v", footerNow(m), m.footer.Level(), m.Running())
	}
	if len(testutil.Msgs(cmd)) > 1 {
		t.Error("a refusal started a read")
	}

	m, gen = began(t, m, keymap.ActStage)
	made := gitgraph.Refusal{Code: "made-up", Level: components.LevelWarning, Text: "\x1b[31mevil"}
	m, _ = feed(t, m, OpRefused(gen, m.Repo(), keymap.ActStage, made))
	if got := footerNow(m); strings.Contains(got, "evil") || strings.Contains(got, "\x1b") {
		t.Errorf("a reason the registry does not hold was shown: %q", got)
	}
	// the text of a registry reason that takes a subject is made drawable and masked
	m, gen = began(t, m, keymap.ActSwitchBranch)
	m, _ = feed(t, m, OpRefused(gen, m.Repo(), keymap.ActSwitchBranch, gitgraph.BranchElsewhere("a\x1b[2Jb")))
	if got := footerNow(m); !strings.Contains(got, "is checked out in another worktree") || strings.Contains(got, "\x1b") {
		t.Errorf("footer = %q", got)
	}
}

// A failure shows one fixed sentence at level Error and keeps git's own words for the log: the
// footer has no word of what git printed, and a credential in it is nowhere.
func TestAFailedResultIsAFixedSentenceAndGitsWordsAreForTheLog(t *testing.T) {
	cause := &gitexec.ExitError{Sub: "push", Code: 1, Detail: "fatal: could not read from https://user:s3cret@host/x.git"}
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"git failed":     {cause, detailGitFailed},
		"a timeout":      {gitexec.ErrTimeout, detailTimeout},
		"too much":       {gitexec.ErrOutputTooLarge, detailTooMuch},
		"a signal":       {&gitexec.ExitError{Sub: "push", Code: -1, Signal: "terminated"}, detailSignal},
		"a refused spec": {gitexec.ErrInvalidSpec, detailRefusedSpec},
		"not started":    {errors.New("exec: git: not found"), detailNotStarted},
	} {
		t.Run(name, func(t *testing.T) {
			m := opened2(t)
			m, gen := began(t, m, keymap.ActPublish)
			res := gitexec.Result{Stderr: "fatal: could not read from https://user:s3cret@host/x.git"}
			msg := ResultOf(gen, m.Repo(), keymap.ActPublish, res, c.err, "Published", RereadRefs)
			if msg.Outcome != OutcomeFailed || msg.Detail != c.want {
				t.Fatalf("outcome %v detail %q", msg.Outcome, msg.Detail)
			}
			m, _ = feed(t, m, msg)
			got := footerNow(m)
			if got != c.want || m.footer.Level() != components.LevelError {
				t.Errorf("footer %q at %v", got, m.footer.Level())
			}
			if strings.Contains(got, "fatal") || strings.Contains(got, "s3cret") {
				t.Errorf("git's words reached the footer: %q", got)
			}
			if log := msg.LogText(); !strings.Contains(log, "Publish failed") || strings.Contains(log, "s3cret") {
				t.Errorf("LogText = %q", log)
			}
		})
	}
}

// A success, a cancelled context and a nil error are told apart from the executor's error.
func TestResultOfClassifiesWhatTheExecutorAnswered(t *testing.T) {
	ok := ResultOf(7, "/r", keymap.ActStage, gitexec.Result{Stdout: "out"}, nil, "Staged", RereadStatus)
	if ok.Outcome != OutcomeDone || ok.Detail != "Staged" || ok.Output != "out" || ok.Snapshot.Reread != RereadStatus {
		t.Errorf("done: %+v", ok)
	}
	cancelled := ResultOf(7, "/r", keymap.ActStage, gitexec.Result{}, context.Canceled, "Staged", RereadStatus)
	if cancelled.Outcome != OutcomeCancelled || cancelled.Detail != DetailCancelled {
		t.Errorf("cancelled: %+v", cancelled)
	}
	// a timeout is not a cancellation, though a deadline error may wrap both words
	timed := ResultOf(7, "/r", keymap.ActStage, gitexec.Result{}, gitexec.ErrTimeout, "Staged", RereadStatus)
	if timed.Outcome != OutcomeFailed {
		t.Errorf("timeout: %+v", timed)
	}
	// a failure may have changed what it touches, so it asks for the reads of a success
	if timed.Snapshot.Reread != RereadStatus {
		t.Errorf("a failure reads nothing again: %+v", timed.Snapshot)
	}
}

// What a command printed keeps its beginning and its end, is cut at MaxOutput, is made drawable
// (an escape sequence of a hook cannot reach the terminal) and has the credentials of its URLs masked
// before it is cut: a cut inside a URL would leave the start of a password no mask could find.
func TestTheOutputOfAWriteIsCappedAndDrawable(t *testing.T) {
	big := "FIRST LINE\n" + strings.Repeat("é", MaxOutput) + "\nLAST LINE\x1b[2J"
	capped := CapOutput(big)
	if len(capped) > MaxOutput+len(outputCutMarker) || !strings.Contains(capped, "[output cut]") {
		t.Errorf("CapOutput kept %d bytes", len(capped))
	}
	if !strings.HasPrefix(capped, "FIRST LINE") || !strings.HasSuffix(capped, "LAST LINE\x1b[2J") {
		t.Error("CapOutput lost the beginning or the end")
	}
	if !utf8.ValidString(capped) {
		t.Error("CapOutput cut inside a character")
	}
	if CapOutput("short") != "short" {
		t.Error("a short output was changed")
	}

	m := opened2(t)
	m, gen := began(t, m, keymap.ActCommit)
	msg := GitOpResultMsg{Gen: gen, Repo: m.Repo(), Op: keymap.ActCommit, Outcome: OutcomeDone, Detail: "Committed",
		Output: "head\n" + strings.Repeat("x", 3*MaxOutput) + "\ntail\x1b]0;title\x07\x1b[31m"} // not built by the constructors
	m, _ = feed(t, m, msg)
	got := m.Output()
	if len(got) > MaxOutput+len(outputCutMarker) || strings.ContainsRune(got, '\x1b') {
		t.Errorf("Output holds %d bytes, escape %v", len(got), strings.ContainsRune(got, '\x1b'))
	}
	if !strings.HasPrefix(got, "head") || !strings.HasSuffix(got, "tail") {
		t.Errorf("Output lost its beginning or its end: %q ... %q", got[:10], got[len(got)-10:])
	}
	m, gen = began(t, m, keymap.ActCommit)
	m, _ = feed(t, m, OpDone(gen, m.Repo(), keymap.ActCommit, "Committed", "pre-commit says \x1b[31mhello\x07\nsecond line\there", Snapshot{}))
	if got := m.Output(); strings.ContainsAny(got, "\x1b\x07\t") || !strings.Contains(got, "hello") || !strings.Contains(got, "\nsecond line") {
		t.Errorf("Output = %q", got)
	}
}

func TestTheOutputOfAWriteHasNoCredential(t *testing.T) {
	const url = "https://user:s3cretpass@example.com/team/app.git"
	for name, out := range map[string]string{
		"at the start":   "fatal: unable to access '" + url + "'\n" + strings.Repeat("y", 2*MaxOutput),
		"at the end":     strings.Repeat("y", 2*MaxOutput) + "\nremote: " + url,
		"at the cut":     strings.Repeat("y", MaxOutput/2-30) + url + strings.Repeat("y", 2*MaxOutput),
		"in the middle":  strings.Repeat("y", MaxOutput) + url + strings.Repeat("y", MaxOutput),
		"on every line":  strings.Repeat("push to "+url+"\n", 4000),
		"with an escape": "to \x1b[31m" + url + "\x1b[0m\n",
	} {
		t.Run(name, func(t *testing.T) {
			got := SafeOutput(out)
			for _, secret := range []string{"s3cretpass", "user:s3"} {
				if strings.Contains(got, secret) {
					t.Fatalf("a credential reached the output (%q)", secret)
				}
			}
			if msg := OpDone(1, "/r", keymap.ActPublish, "Published", out, Snapshot{}); strings.Contains(msg.Output, "s3cretpass") {
				t.Error("a credential reached the message")
			}
		})
	}
}

// A write that ends while the view is still opening must not lose the reads the opening had not
// finished: the generation it replaces answers to nobody, so the reads it still owed are read again
// with what the write touched (the union).
func TestAWriteThatEndsDuringTheOpeningLosesNoRead(t *testing.T) {
	isolate(t)
	r := newRepo(t)
	m := sized(New(r.Root))
	// the first read and the state answered; the commits, the references, the stashes and the status did not
	m, cmd := feed(t, m, enteredMsg{})
	_ = cmd
	m, _ = feed(t, m, FactsReadMsg{gen: m.gen, Facts: repoFacts{GOOS: "linux"}})
	m, _ = feed(t, m, StateReadMsg{gen: m.gen})
	m, _ = feed(t, m, HeadReadMsg{gen: m.gen})
	if m.pending&partRefs == 0 || m.pending&partCommits == 0 {
		t.Fatalf("pending = %b: the opening is not under way", m.pending)
	}
	m, gen := began(t, m, keymap.ActStage)
	m, cmd = feed(t, m, OpDone(gen, m.Repo(), keymap.ActStage, "Staged", "", Snapshot{Reread: RereadStatus}))
	m = drive(t, m, cmd)
	if m.reading() {
		t.Errorf("a read is still pending: %b", m.pending)
	}
	if len(m.branches.Items()) == 0 || len(m.graph.Items()) == 0 {
		t.Errorf("a read of the opening was lost: %d refs, %d commits", len(m.branches.Items()), len(m.graph.Items()))
	}
}

// Everything is a whole new generation, as ctrl+r makes, so the kind of the repository and its work
// trees are read too, which the five reads do not cover.
func TestRereadEverythingReadsTheKindOfTheRepositoryToo(t *testing.T) {
	isolate(t)
	c := counting()
	m := sized(New(newRepo(t).Root))
	m.reads = c.reader
	m = drive(t, m, m.Init())
	before := c.reads.Load()
	m, gen := began(t, m, keymap.ActStage)
	m, cmd := feed(t, m, OpDone(gen, m.Repo(), keymap.ActStage, "Done", "", Snapshot{Reread: RereadEverything}))
	m = drive(t, m, cmd)
	// the state, HEAD, the commits, the references, the stashes and the status: what an opening reads
	if got := c.reads.Load() - before; got != 6 {
		t.Errorf("%d reads, want the 6 of an opening", got)
	}
}

// The sentence of a success is bounded and made drawable like any text that crossed a goroutine.
func TestTheDetailOfAResultIsDrawableAndBounded(t *testing.T) {
	m := opened2(t)
	m, gen := began(t, m, keymap.ActStage)
	m, _ = feed(t, m, OpDone(gen, m.Repo(), keymap.ActStage, "Staged \x1b[31m"+strings.Repeat("a", 500), "", Snapshot{}))
	got := footerNow(m)
	if strings.Contains(got, "\x1b") || len([]rune(got)) > maxDetailCells {
		t.Errorf("footer = %q", got)
	}
	m, gen = began(t, m, keymap.ActStage)
	m, _ = feed(t, m, OpDone(gen, m.Repo(), keymap.ActStage, "", "", Snapshot{}))
	if got := footerNow(m); got != "Done" {
		t.Errorf("an empty detail says %q", got)
	}
}
