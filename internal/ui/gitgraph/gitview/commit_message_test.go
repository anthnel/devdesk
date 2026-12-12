package gitview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-32 (DEVDESK-933): the message field. What is typed or pasted is one line, a message that is empty or too long
// is refused in the field (Rule 140) with nothing started, and what esc closes is kept as the draft (criterion 7). The
// contract is in commit_helpers_test.go.

// ── Refusing what cannot be committed ───────────────────────────────────────────────────────────────────────

func TestAnEmptyMessageSaysSoInTheFooterAndCommitsNothing(t *testing.T) {
	for name, fill := range map[string]func(f *flow){
		"nothing typed":                func(f *flow) {},
		"spaces only":                  func(f *flow) { f.typ("    ") },
		"control characters only":      func(f *flow) { f.pasteText("\x07\x08\x1b") },
		"line breaks and tabs only":    func(f *flow) { f.pasteText("\n\t\r\n") },
		"invisible characters only":    func(f *flow) { f.pasteText("\u200b\u202e\ufeff") },
		"spaces around a control char": func(f *flow) { f.typ("  "); f.pasteText("\x07"); f.typ("  ") },
	} {
		t.Run(name, func(t *testing.T) {
			r := committable(t)
			spies := countCommits(t)
			f := formOpen(t, r)
			fill(f)
			commits := commitCount(r)

			f.key("enter")
			text, level := f.said()
			if text != gitgraph.CommitMessageEmpty || level != components.LevelError {
				t.Errorf("footer %q at %v, want %q at Error", text, level, gitgraph.CommitMessageEmpty)
			}
			if f.started() || spies.count() != 0 || commitCount(r) != commits {
				t.Error("a commit was started")
			}
			if f.m.commitForm == nil {
				t.Error("the form closed: the user fixes the message in place")
			}
			// the sentence is derived, not a message with a timer: it is still there, and it goes when the message is fixed
			if text, _ := f.said(); text != gitgraph.CommitMessageEmpty {
				t.Errorf("the sentence went by itself: %q", text)
			}
			f.typ("x")
			if text, level := f.said(); level == components.LevelError || text == gitgraph.CommitMessageEmpty {
				t.Errorf("after the correction the footer still says %q at %v", text, level)
			}
		})
	}
}

// Nothing is invalid before the first refusal (Rule 140): an empty field that was never submitted says nothing.
func TestNothingIsSaidBeforeTheFirstEnter(t *testing.T) {
	f := formOpen(t, committable(t))
	if text, level := f.said(); level == components.LevelError || strings.Contains(text, "empty") {
		t.Errorf("the empty field says %q at %v before anything was refused", text, level)
	}
}

func TestAMessageOverAThousandCharactersIsRefusedAndTheFieldIsUnderlined(t *testing.T) {
	r := committable(t)
	spies := countCommits(t)
	f := formOpen(t, r)
	f.pasteText(strings.Repeat("a", gitgraph.MaxCommitMessageChars+1))
	commits := commitCount(r)
	if strings.Contains(f.m.Render(), curlyUnderline) {
		t.Error("the field is underlined before the first enter")
	}

	f.key("enter")
	want, bad := gitgraph.CommitMessageProblem(strings.Repeat("a", gitgraph.MaxCommitMessageChars+1))
	if !bad || !strings.Contains(want, "1001") {
		t.Fatalf("CommitMessageProblem = %q, %v", want, bad)
	}
	text, level := f.said()
	if text != want || level != components.LevelError {
		t.Errorf("footer %q at %v, want %q at Error", text, level, want)
	}
	if !strings.Contains(f.m.Render(), curlyUnderline) {
		t.Error("the field is not underlined (Rule 140)")
	}
	if f.started() || spies.count() != 0 || commitCount(r) != commits {
		t.Error("a commit was started")
	}
	// the message is never cut in silence: what is in the field is what was typed
	if got := formValue(f.m); len([]rune(got)) != gitgraph.MaxCommitMessageChars+1 {
		t.Errorf("the field holds %d characters, want 1001: nothing is cut in silence", len([]rune(got)))
	}
}

// A paste far past the limit of the field is refused, and the sentence tells the truth: the field cuts at maxCommitInput, so
// the number of what was pasted is not known and none is said (4096 would be the field's, not the user's). A paste that
// the field took whole is counted exactly.
func TestAPasteFarPastTheLimitIsRefusedAsTooLongWithoutAWrongNumber(t *testing.T) {
	r := committable(t)
	spies := countCommits(t)
	f := formOpen(t, r)
	f.pasteText(strings.Repeat("b", 5000))
	f.key("enter")
	text, level := f.said()
	if want := gitgraph.CommitMessageCut(maxCommitInput); text != want || level != components.LevelError || spies.count() != 0 || f.started() {
		t.Errorf("footer %q at %v, want %q at Error, %d start(s)", text, level, want, spies.count())
	}
	if strings.Contains(text, "5000") || strings.Contains(text, "4096 characters,") {
		t.Errorf("the sentence claims a count it does not have: %q", text)
	}
	// a paste the field took whole says its exact size
	g := formOpen(t, committable(t))
	g.pasteText(strings.Repeat("c", 4000))
	g.key("enter")
	if text, _ := g.said(); text != "Commit message is too long: 4000 characters, at most 1000" {
		t.Errorf("footer %q, want the exact count of a message the field holds whole", text)
	}
	// and a message typed into a full field is no better: it is cut too
	h := formOpen(t, committable(t))
	h.pasteText(strings.Repeat("d ", 2048)) // exactly the cap, spaces included
	h.key("enter")
	if text, _ := h.said(); text != gitgraph.CommitMessageCut(maxCommitInput) {
		t.Errorf("a field that is full says %q", text)
	}
}

func TestAMessageOfExactlyAThousandCharactersIsCommitted(t *testing.T) {
	r := committable(t)
	f := formOpen(t, r)
	msg := strings.Repeat("c", gitgraph.MaxCommitMessageChars)
	f.pasteText(msg)
	f.key("enter")
	if !f.started() {
		text, level := f.said()
		t.Fatalf("a message at the limit was refused: %q at %v", text, level)
	}
	f.result()
	if got := lastMessage(r); got != msg {
		t.Errorf("the message is %d characters, want %d", len(got), len(msg))
	}
}

// ── The hint on the length of the subject ───────────────────────────────────────────────────────────────────

func TestASubjectPast72CellsGetsAnInfoHintAndStillCommits(t *testing.T) {
	r := committable(t)
	f := formOpen(t, r)
	msg := "fix: " + strings.Repeat("word ", 16) + "end" // 84 characters
	f.typ(msg)
	want, ok := gitgraph.SubjectHint(gitgraph.CleanCommitMessage(msg))
	if !ok {
		t.Fatalf("no hint for %d cells", ansi.StringWidth(msg))
	}
	if text, level := f.said(); text != want || level != components.LevelInfo {
		t.Errorf("footer %q at %v, want %q at Info", text, level, want)
	}
	f.key("enter")
	if !f.started() {
		text, level := f.said()
		t.Fatalf("a long subject was refused: %q at %v", text, level)
	}
	f.result()
	if got := lastMessage(r); got != strings.TrimSpace(msg) {
		t.Errorf("the message was changed: %q", got)
	}
}

func TestTheHintCountsCellsAndGoesWhenTheSubjectIsShortAgain(t *testing.T) {
	f := formOpen(t, committable(t))
	f.pasteText(strings.Repeat("日本", 20)) // 80 cells in 40 characters
	want, ok := gitgraph.SubjectHint(strings.Repeat("日本", 20))
	if !ok {
		t.Fatal("80 cells get no hint")
	}
	if text, _ := f.said(); text != want {
		t.Errorf("footer %q, want %q", text, want)
	}
	for range 25 {
		f.key("backspace")
	}
	if text, _ := f.said(); strings.Contains(text, "Subject is") {
		t.Errorf("the hint stays on a short subject: %q", text)
	}
}

// ── One line, whatever was pasted ───────────────────────────────────────────────────────────────────────────

func TestAPastedMultiLineMessageBecomesOneLine(t *testing.T) {
	r := committable(t)
	f := formOpen(t, r)
	level := f.m.Level()
	f.pasteText("fix: one\nsecond line\r\nthird\u2028fourth\ttab")
	if f.started() || f.m.Level() != level || f.m.commitForm == nil {
		t.Fatal("a paste acted as keys (Rule 111)")
	}
	value := formValue(f.m)
	if strings.ContainsAny(value, "\n\r\u2028\u2029") {
		t.Errorf("the field holds a line break: %q", value)
	}
	// one space for each break, whatever it was made of: "\r\n" is one break, not two spaces
	const want = "fix: one second line third fourth tab"
	if value != want {
		t.Errorf("the field holds %q, want %q", value, want)
	}
	f.key("enter")
	f.result()
	got := lastMessage(r)
	if got != want || strings.Contains(got, "\n") {
		t.Errorf("committed %q, want %q on one line", got, want)
	}
}

func TestControlAndBidirectionalCharactersAreRemovedAndTheJoinerIsKept(t *testing.T) {
	r := committable(t)
	f := formOpen(t, r)
	f.pasteText("a\x1b[31mb\u202ec\u200bd\u200de\u0085f\ufeffg\x07h")
	f.key("enter")
	if !f.started() {
		text, _ := f.said()
		t.Fatalf("not started: %q", text)
	}
	f.result()
	got := lastMessage(r)
	for _, bad := range []string{"\x1b", "\u202e", "\u200b", "\ufeff", "\x07", "\u0085"} {
		if strings.Contains(got, bad) {
			t.Errorf("the message holds %q: %q", bad, got)
		}
	}
	if !strings.Contains(got, "d\u200de") {
		t.Errorf("the zero width joiner was removed: %q (emoji sequences need it)", got)
	}
	if want := gitgraph.CleanCommitMessage(formValue(f.m)); want != "" && got == "" {
		t.Error("nothing was committed")
	}
}

// A message that looks like an option is a message: it goes in the file, never on the command line (D-a).
func TestAMessageThatLooksLikeAnOptionIsCommittedLiterally(t *testing.T) {
	for _, msg := range []string{"--amend", "-m x", "--no-verify", "-F /etc/passwd", "--", "-", "--allow-empty --message=y", "-a"} {
		t.Run(msg, func(t *testing.T) {
			r := committable(t)
			before := r.Head()
			spies := countCommits(t)
			f, res := committed(t, r, msg)
			if res.Outcome != OutcomeDone {
				t.Fatalf("outcome %v, refusal %+v", res.Outcome, res.Refusal)
			}
			if got := lastMessage(r); got != msg {
				t.Errorf("committed %q, want %q", got, msg)
			}
			if strings.TrimSpace(r.Git("rev-parse", "HEAD~1")) != before {
				t.Error("the commit is not a new one on top of the old head: an option was read")
			}
			// only the staged file is in it: -a was never given
			if files := filesOfHead(r); len(files) != 1 || files[0] != "b.txt" {
				t.Errorf("the commit holds %v, want b.txt alone", files)
			}
			specs := spies.all()
			if len(specs) != 1 || specs[0].Message != msg {
				t.Fatalf("specs %+v", specs)
			}
			for _, o := range specs[0].Opts {
				if o == msg {
					t.Errorf("the message is in an option: %q", o)
				}
			}
			_ = f
		})
	}
}

// Q7: the message is taken as typed, with no rule on its prefix, no prefix added and no suggestion.
func TestTheMessageIsTakenAsTypedWithNoRuleOnPrefixes(t *testing.T) {
	for _, msg := range []string{"wip", "feat(x)!: add it", "Fixed some stuff", "#123 fix", "# a comment-looking line"} {
		t.Run(msg, func(t *testing.T) {
			r := committable(t)
			r.SetConfig("commit.cleanup", "strip")
			r.SetConfig("core.commentChar", "#")
			f := formOpen(t, r)
			f.typ(msg)
			if text, level := f.said(); level == components.LevelWarning || level == components.LevelError {
				t.Errorf("the footer says %q at %v about a prefix", text, level)
			}
			f.key("enter")
			f.result()
			if got := lastMessage(r); got != msg {
				t.Errorf("committed %q, want %q: the repository's cleanup setting must not eat it", got, msg)
			}
		})
	}
}

func TestSurroundingSpacesAreTrimmedAndInnerOnesKept(t *testing.T) {
	r := committable(t)
	f := formOpen(t, r)
	f.typ("   spaced   out   ")
	f.key("enter")
	f.result()
	if got := lastMessage(r); got != "spaced   out" {
		t.Errorf("committed %q", got)
	}
}

// ── Folded for the eye, one line for git ────────────────────────────────────────────────────────────────────

func TestALongMessageIsFoldedOnScreenAndStaysOneLine(t *testing.T) {
	r := committable(t)
	f := formOpen(t, r)
	words := strings.Fields(strings.Repeat("alpha bravo charlie delta echo foxtrot ", 6))
	msg := strings.Join(words, " ")
	f.typ(msg)
	screen := f.screen()
	for _, line := range strings.Split(screen, "\n") {
		if w := ansi.StringWidth(line); w > testWidth {
			t.Fatalf("a line of the form is %d cells wide, the window has %d:\n%s", w, testWidth, line)
		}
	}
	for _, w := range []string{"alpha", "bravo", "foxtrot"} {
		if !strings.Contains(screen, w) {
			t.Errorf("%q is not on screen", w)
		}
	}
	if strings.Contains(formValue(f.m), "\n") {
		t.Error("the field holds a line break: the fold is for the eye only")
	}
	f.key("enter")
	f.result()
	if got := lastMessage(r); got != msg || strings.Contains(got, "\n") {
		t.Errorf("committed %q", got)
	}
}

// ── esc and the draft (criterion 7) ─────────────────────────────────────────────────────────────────────────

func TestEscClosesTheFormCommitsNothingAndKeepsTheDraft(t *testing.T) {
	r := committable(t)
	spies := countCommits(t)
	f := formOpen(t, r)
	f.typ("work in progress")
	commits := commitCount(r)

	msgs := leafMsgs(f.pressCmd("esc"))
	if f.m.commitForm != nil || f.started() || f.m.Running() {
		t.Fatalf("form open %v, started %v", f.m.commitForm != nil, f.started())
	}
	if hasLeave(msgs) {
		t.Error("esc left the view: it closes the form first")
	}
	if commitCount(r) != commits || spies.count() != 0 || len(f.g.reg.Snapshot()) != 0 {
		t.Error("a commit was made or a run registered")
	}
	if f.m.commitDraft != "work in progress" {
		t.Errorf("the draft is %q", f.m.commitDraft)
	}
	if f.m.Level() != keymap.GitChanges {
		t.Errorf("the level changed to %s", f.m.Level())
	}

	f.key(keymap.New)
	if f.m.commitForm == nil || formValue(f.m) != "work in progress" {
		t.Fatalf("the form does not come back with the draft: open %v, %q", f.m.commitForm != nil, formValue(f.m))
	}
	// a second esc, with no form, leaves as before
	f.key("esc")
	if !hasLeave(leafMsgs(f.pressCmd("esc"))) {
		t.Error("esc with no form open did not leave the view")
	}
}

func TestTheDraftIsTheRawTextAndSurvivesAnErrorInTheField(t *testing.T) {
	f := formOpen(t, committable(t))
	f.typ("   ")
	f.key("enter") // refused: empty
	f.key("esc")
	if f.m.commitDraft != "   " {
		t.Errorf("the draft is %q, want what was typed", f.m.commitDraft)
	}
	if text, level := f.said(); level == components.LevelError {
		t.Errorf("the refusal of the field stays after esc: %q", text)
	}
}

func TestACommitThatWasMadeClearsTheDraftAndOneThatFailedKeepsIt(t *testing.T) {
	t.Run("made", func(t *testing.T) {
		f := formOpen(t, committable(t))
		f.typ("first")
		f.key("esc")
		f.key(keymap.New)
		f.key("enter")
		f.result()
		if f.m.commitDraft != "" || f.m.commitForm != nil {
			t.Errorf("draft %q, form open %v after a commit", f.m.commitDraft, f.m.commitForm != nil)
		}
	})
	t.Run("failed", func(t *testing.T) {
		r := committable(t)
		stubCommit(t, gitexecResultOf("fatal: something git said\n"), exitErrorOf(128, "fatal: something git said"))
		f := typed(t, r, "keep me")
		f.key("enter")
		if res := f.result(); res.Outcome != OutcomeFailed {
			t.Fatalf("outcome %v", res.Outcome)
		}
		if f.m.commitDraft != "keep me" {
			t.Errorf("the draft is %q after a failure", f.m.commitDraft)
		}
		f.key(keymap.New)
		if f.m.commitForm == nil || formValue(f.m) != "keep me" {
			t.Errorf("the form does not come back with what failed: %q", formValue(f.m))
		}
	})
	t.Run("a refusal of the check keeps it too", func(t *testing.T) {
		r := committable(t)
		f := typed(t, r, "still here")
		r.WriteFile("appeared.txt", "after the view read the status\n")
		f.key("enter")
		if res := f.result(); res.Outcome != OutcomeRefused {
			t.Fatalf("outcome %v", res.Outcome)
		}
		if f.m.commitDraft != "still here" {
			t.Errorf("the draft is %q after a refusal", f.m.commitDraft)
		}
	})
}

// The draft lives as long as the view: a view that is built again starts empty.
func TestTheDraftDiesWithTheView(t *testing.T) {
	r := committable(t)
	f := formOpen(t, r)
	f.typ("gone with the view")
	f.key("esc")
	if f.m.commitDraft == "" {
		t.Fatal("no draft was kept")
	}
	fresh := formOpen(t, r)
	if v := formValue(fresh.m); v != "" {
		t.Errorf("a new view opens the form with %q", v)
	}
	if New(r.Root).commitDraft != "" {
		t.Error("a new model has a draft")
	}
}
