package gitview

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitgraphtest"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
	"github.com/anthnel/devdesk/internal/viewer"
)

// GG-33a (DEVDESK-935, D243), step 8: what the hooks of a commit printed is shown in the document viewer, never anywhere else.
// The user's answers are what is held: Q3 a (64 KiB kept, 32 of the head and 32 of the tail, `… truncated` between them) and
// Q4 a (the panel opens BY ITSELF when a hook failed, the commit not made or post-commit failed, and the git view is on
// screen; otherwise the footer says how to see it, and the key shows it at any time).
//
// THE KEY. The story asked for `L`. `L` is the fallback key of the entry of the view in ws, and TestOneEntryKeyAndOneFallback
// holds that the view binds neither `J` nor `L`, so these tests use the vocabulary's Pager, `V`, through hookOutputKey: the one
// line to change if the key is decided otherwise. The sentence of the footer is built from the same constant.
//
// The contract (package gitview; every name here is read from the screen, the messages the view returns and the key table):
//
//   - the result of a commit whose hooks printed something keeps the output in the view (Model.Output(), already SafeOutput);
//   - when that commit failed (nothing committed because a hook failed, or committed and post-commit failed) AND the hooks
//     printed, the Cmd the view returns for the result carries ONE uiviewer.OpenRequestMsg whose Source is the output, and the
//     view sets m.resuming as the diff does (esc comes back to Changes and reads nothing). The router must not let that request
//     take the user away from another view (internal/app/git_hook_output_test.go fixes the behaviour at the router);
//   - the Source names itself `Hook output — pre-commit failed (exit 3)` for a commit that was not made and
//     `Hook output — commit 1a2b3c4` (seven digits) for one that was, is KindPlain and loads with no I/O;
//   - the key (ActHookOutput, Changes level) is greyed with `No hook output yet` (Warn when pressed) until a commit of this view
//     had hooks that printed, lit after; one availability read by the header and the key (Rule 130); the set of keys of the
//     header never changes; a key typed in the field of a commit is text;
//   - after a commit that printed and was not opened by itself, a footer line with no timer says `<key> shows the hook output`.

// hookOutputKey is the key that shows the output of the hooks (see the comment above).
const hookOutputKey = keymap.Pager

// hookOutputSaying is the line of the footer that says how to see the output.
const hookOutputSaying = hookOutputKey + " shows the hook output"

// finishSeeing ends the write the registry admitted like flow.result does and returns, besides the result, every message the
// view returned for it, at any depth: what a view asks of the router is in there. An OpenRequestMsg is not fed back.
func finishSeeing(t *testing.T, f *flow) (GitOpResultMsg, []tea.Msg) {
	t.Helper()
	if f.run == nil {
		text, _ := f.said()
		t.Fatalf("no write was started (footer %q)", text)
	}
	res, ok := f.run.work().(GitOpResultMsg)
	if !ok {
		t.Fatal("the write did not end with a GitOpResultMsg")
	}
	f.run = nil
	f.g.reg.Apply(res.Transition())
	m := f.g.broadcast(f.m)
	m, cmd := feed(t, m, res)
	f.g.footer, f.g.level = footerNow(m), m.footer.Level()
	var seen []tea.Msg
	queue := []tea.Cmd{cmd}
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 200 {
			t.Fatal("the view keeps returning commands")
		}
		c := queue[0]
		queue = queue[1:]
		for _, msg := range testutil.Msgs(c) {
			seen = append(seen, msg)
			switch msg.(type) {
			case LeaveMsg, uiviewer.OpenRequestMsg:
				continue
			}
			var next tea.Cmd
			m, next = feed(t, m, msg)
			queue = append(queue, next)
		}
	}
	f.m = m
	return res, seen
}

// committedSeeing types the message, presses enter and finishes the commit, keeping what the view asked of the router.
func committedSeeing(t *testing.T, r *gitrepo.Repo, message string) (*flow, GitOpResultMsg, []tea.Msg) {
	t.Helper()
	f := typed(t, r, message)
	f.key("enter")
	if !f.started() {
		text, level := f.said()
		t.Fatalf("enter started no write (footer %q at %v)", text, level)
	}
	res, seen := finishSeeing(t, f)
	return f, res, seen
}

func openRequests(msgs []tea.Msg) []uiviewer.OpenRequestMsg {
	var out []uiviewer.OpenRequestMsg
	for _, m := range msgs {
		if o, ok := m.(uiviewer.OpenRequestMsg); ok {
			out = append(out, o)
		}
	}
	return out
}

// loadText is what the viewer would show of a source: loaded with no repository and no clock.
func loadText(t *testing.T, src viewer.Source) string {
	t.Helper()
	data, err := src.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return string(data)
}

// theOnlyRequest fails unless the messages hold exactly one request to open a document, and returns its source.
func theOnlyRequest(t *testing.T, msgs []tea.Msg) viewer.Source {
	t.Helper()
	reqs := openRequests(msgs)
	if len(reqs) != 1 || reqs[0].Source == nil {
		t.Fatalf("the view asked the router to open %d document(s), want exactly one", len(reqs))
	}
	return reqs[0].Source
}

// pressedKey presses a key and returns the model and the open request its Cmd carries, if one.
func pressedKey(t *testing.T, m Model, key string) (Model, []uiviewer.OpenRequestMsg, tea.Cmd) {
	t.Helper()
	next, cmd := press(t, m, key)
	var reqs []uiviewer.OpenRequestMsg
	for _, msg := range testutil.Msgs(cmd) {
		if o, ok := msg.(uiviewer.OpenRequestMsg); ok {
			reqs = append(reqs, o)
		}
	}
	return next, reqs, cmd
}

// ── The panel opens by itself when a hook failed (Q4 a) ─────────────────────────────────────────────────────

func TestAFailedHookOpensItsOutputByItself(t *testing.T) {
	r := withHook(t, stagedOnly, "pre-commit", shHook(`echo "lint says no: foo.go:3" >&2; exit 3`))
	f, res, seen := committedSeeing(t, r, "msg")
	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v: the case is a hook that failed", res.Outcome)
	}
	src := theOnlyRequest(t, seen)
	if got, want := src.Name(), "Hook output — pre-commit failed (exit 3)"; got != want {
		t.Errorf("the document is named %q, want %q", got, want)
	}
	if src.Kind() != viewer.KindPlain {
		t.Errorf("kind %q, want %q: the output is text, not a diff and not something to sniff", src.Kind(), viewer.KindPlain)
	}
	if text := loadText(t, src); !strings.Contains(text, "lint says no: foo.go:3") {
		t.Errorf("the document does not hold what the hook printed:\n%s", text)
	}
	if !f.m.resuming {
		t.Error("the view does not expect to be entered again: esc would read the repository again")
	}
	if !strings.Contains(f.m.Output(), "lint says no") {
		t.Errorf("the view does not keep the output (Output() = %q)", f.m.Output())
	}
	if strings.Contains(footerBlock(f.m), "lint says no") || strings.Contains(f.g.footer, "lint says no") {
		t.Error("the words of the hook are in the footer")
	}
}

func TestAPostCommitThatFailedOpensItsOutputToo(t *testing.T) {
	r := withHook(t, stagedOnly, "post-commit", shHook(`echo "post says no" >&2; exit 5`))
	commits := commitCount(r)
	f, res, seen := committedSeeing(t, r, "msg")
	if res.Outcome != OutcomeDone || commitCount(r) != commits+1 {
		t.Fatalf("outcome %v, commits %d -> %d: the commit was made and a hook after it failed", res.Outcome, commits, commitCount(r))
	}
	src := theOnlyRequest(t, seen)
	if name := src.Name(); !strings.HasPrefix(name, "Hook output — ") || !strings.Contains(name, short7(r.Head())) {
		t.Errorf("the document is named %q, want `Hook output — ` and the short hash %s", name, short7(r.Head()))
	}
	if text := loadText(t, src); !strings.Contains(text, "post says no") {
		t.Errorf("the document does not hold what the hook printed:\n%s", text)
	}
	if !f.m.resuming {
		t.Error("the view does not expect to be entered again")
	}
}

// A hook that printed and succeeded does not take the screen: the footer says how to see it, with no timer.
func TestAChattyCommitDoesNotOpenTheOutputButSaysHowToSeeIt(t *testing.T) {
	r := withHook(t, stagedOnly, "post-commit", shHook(`echo "all good, 3 files checked" >&2`))
	f, res, seen := committedSeeing(t, r, "msg")
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
	}
	if n := len(openRequests(seen)); n != 0 {
		t.Fatalf("the view asked the router to open %d document(s) for a hook that succeeded", n)
	}
	if f.m.resuming {
		t.Error("the view expects to be entered again, and asked for nothing")
	}
	if block := footerBlock(f.m); !strings.Contains(block, hookOutputSaying) {
		t.Fatalf("the footer does not say how to see the output (%q):\n%s", hookOutputSaying, block)
	}
	// a line, not a message: the expiry of the message does not take it, and Rule 124's budget counts it
	f.feedAll(components.ClearFooterMsg{ID: f.m.footer.ID()})
	if block := footerBlock(f.m); !strings.Contains(block, hookOutputSaying) {
		t.Errorf("the line went with the expiry of the message:\n%s", block)
	}
	if got, want := len(footerLines(f.m)), f.m.GetFooterHeight(); got != want {
		t.Errorf("the footer renders %d lines and budgets %d (Rule 124)", got, want)
	}
	if !testutil.ShortcutEnabled(f.m.GetShortcuts(), hookOutputKey) {
		t.Error("the key is greyed although a hook printed")
	}
	if strings.Contains(footerBlock(f.m), "all good") {
		t.Error("the words of the hook are in the footer")
	}
}

// Nothing printed, nothing to show: no panel, no line, no lit key, whatever the hook did.
func TestAHookThatPrintedNothingOpensNothingAndSaysNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		hook, body string
		made       bool
	}{
		"a pre-commit that fails in silence":  {"pre-commit", "exit 3", false},
		"a post-commit that fails in silence": {"post-commit", "exit 5", true},
		"a hook that succeeds in silence":     {"pre-commit", "exit 0", true},
	} {
		t.Run(name, func(t *testing.T) {
			r := withHook(t, stagedOnly, tc.hook, shHook(tc.body))
			f, res, seen := committedSeeing(t, r, "msg")
			if (res.Outcome == OutcomeDone) != tc.made {
				t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
			}
			if n := len(openRequests(seen)); n != 0 {
				t.Errorf("the view asked to open %d document(s) with nothing to show", n)
			}
			if strings.Contains(footerBlock(f.m), "shows the hook output") {
				t.Errorf("the footer offers an output that is empty:\n%s", footerBlock(f.m))
			}
			if sc := f.m.GetShortcuts(); !testutil.HasShortcut(sc, hookOutputKey) || !testutil.ShortcutDisabled(sc, hookOutputKey) {
				t.Error("the key is not shown greyed when there is nothing to show")
			}
		})
	}
}

// ── The key: one availability, greyed until a hook printed (Rule 130) ──────────────────────────────────────

func TestLIsGreyedUntilAHookPrinted(t *testing.T) {
	r := committable(t)
	f := onChanges(t, r)
	grey := f.m.GetShortcuts()
	if !testutil.HasShortcut(grey, hookOutputKey) || !testutil.ShortcutDisabled(grey, hookOutputKey) {
		t.Fatalf("at the Changes level the key %q is not shown greyed from the start", hookOutputKey)
	}
	// pressing it says why, at Warn, and starts nothing
	next, reqs, _ := pressedKey(t, f.m, hookOutputKey)
	if len(reqs) != 0 {
		t.Fatal("the greyed key asked the router to open a document")
	}
	if got := next.footer.Text(); got != keymap.GitReasonNoHookOutput || next.footer.Level() != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", got, next.footer.Level(), keymap.GitReasonNoHookOutput)
	}
	if next.resuming || next.Running() {
		t.Error("the greyed key left the view expecting a viewer, or running something")
	}
	// the header carries the label of what the key does, greyed or not
	for _, s := range grey {
		if s.Key == hookOutputKey && strings.TrimSpace(s.Description) == "" {
			t.Error("the greyed key has no label")
		}
	}

	// a commit with no hook leaves it greyed
	f.key(keymap.New)
	f.typ("first")
	f.key("enter")
	if f.started() {
		finishSeeing(t, f)
	}
	if !testutil.ShortcutDisabled(f.m.GetShortcuts(), hookOutputKey) {
		t.Error("a commit that ran no hook lit the key")
	}

	// a commit whose hook printed lights it, and the set of keys of the header does not move
	chatty := withHook(t, committable, "post-commit", shHook(`echo "hello from the hook" >&2`))
	g, res, _ := committedSeeing(t, chatty, "second")
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v", res.Outcome)
	}
	lit := g.m.GetShortcuts()
	if !testutil.ShortcutEnabled(lit, hookOutputKey) {
		t.Fatal("the key is still greyed after a commit whose hook printed")
	}
	if a, b := strings.Join(testutil.ShortcutKeys(grey), " "), strings.Join(testutil.ShortcutKeys(lit), " "); a != b {
		t.Errorf("the keys of the header changed with the state: %q and %q", a, b)
	}
}

// The key shows what the last commit's hooks printed: the same document, the same name, nothing read, no process started.
func TestTheHookOutputKeyOpensTheOutputOfTheLastCommit(t *testing.T) {
	r := withHook(t, stagedOnly, "post-commit", shHook(`echo "post-commit says hi" >&2`))
	spies := countCommits(t)
	f, _, _ := committedSeeing(t, r, "msg")
	started := spies.count()

	var events int
	stop := gitread.Observe(func(gitread.Event) { events++ })
	defer stop()
	m, reqs, _ := pressedKey(t, f.m, hookOutputKey)
	if len(reqs) != 1 || reqs[0].Source == nil {
		text, level := said(m)
		t.Fatalf("the key asked to open %d document(s) (footer %q at %v)", len(reqs), text, level)
	}
	src := reqs[0].Source
	if got, want := src.Name(), "Hook output — commit "+short7(r.Head()); got != want {
		t.Errorf("name %q, want %q", got, want)
	}
	if src.Kind() != viewer.KindPlain {
		t.Errorf("kind %q", src.Kind())
	}
	if !m.resuming {
		t.Error("the view does not expect to be entered again: esc would read the repository")
	}
	if spies.count() != started || events != 0 {
		t.Errorf("showing the output started %d commit(s) and %d read(s): it reads nothing", spies.count()-started, events)
	}
	// no I/O: the repository can be gone when the viewer loads
	want := loadText(t, src)
	if err := os.RemoveAll(r.Root); err != nil {
		t.Fatal(err)
	}
	if got := loadText(t, src); got != want || !strings.Contains(got, "post-commit says hi") {
		t.Errorf("Load changed after the repository went: %q", got)
	}
}

// A commit that failed and was opened by itself can be shown again by the key, under the same name.
func TestTheKeyShowsAgainTheOutputOfAFailedCommit(t *testing.T) {
	r := withHook(t, stagedOnly, "pre-commit", shHook(`echo "lint says no" >&2; exit 3`))
	f, _, seen := committedSeeing(t, r, "msg")
	if len(openRequests(seen)) != 1 {
		t.Fatalf("no document opened by itself")
	}
	if !testutil.ShortcutEnabled(f.m.GetShortcuts(), hookOutputKey) {
		t.Fatal("the key is greyed after a failed hook that printed")
	}
	_, reqs, _ := pressedKey(t, f.m, hookOutputKey)
	if len(reqs) != 1 || reqs[0].Source.Name() != "Hook output — pre-commit failed (exit 3)" {
		t.Fatalf("the key did not show the output of the failed commit again: %+v", reqs)
	}
}

// With the field of a commit open, the key is a letter of the message, as every uppercase letter is (Rule 111).
func TestTheHookOutputKeyIsTextInTheFieldOfACommit(t *testing.T) {
	r := withHook(t, stagedOnly, "post-commit", shHook(`echo "chatty" >&2`))
	f, _, _ := committedSeeing(t, r, "msg")
	r.WriteFile("c.txt", "another\n")
	literalAdd(t, r, "c.txt")
	f.key(keymap.Refresh)
	f.key(keymap.New)
	if f.m.commitForm == nil {
		text, level := f.said()
		t.Fatalf("N did not open the field (footer %q at %v)", text, level)
	}
	m, reqs, _ := pressedKey(t, f.m, hookOutputKey)
	if len(reqs) != 0 {
		t.Error("the key opened the output from inside the field of a commit")
	}
	if got := formValue(m); got != hookOutputKey {
		t.Errorf("the field holds %q, want the typed key %q", got, hookOutputKey)
	}
}

// ── What reaches the viewer is neutralised ──────────────────────────────────────────────────────────────────

func TestTheHookOutputIsNeutralised(t *testing.T) {
	script := shHook(`printf 'one\033]0;pwn\007two\033[31mred\033[0m\n' >&2
printf 'rtl \342\200\256evil\n' >&2
printf 'crlf line\r\nnext\n' >&2
printf 'progress 50%%\rprogress 100%%\n' >&2
exit 3`)
	r := withHook(t, stagedOnly, "pre-commit", script)
	_, res, seen := committedSeeing(t, r, "msg")
	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v", res.Outcome)
	}
	src := theOnlyRequest(t, seen)
	text := loadText(t, src)

	for i, c := range text {
		switch {
		case c == '\n' || c == '\t':
		case c == '\x1b' || c == '\a' || c == '\r' || c == 0x7f:
			t.Fatalf("a raw control %U at byte %d reaches the viewer:\n%q", c, i, text)
		case unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || unicode.Is(unicode.Zl, c) || unicode.Is(unicode.Zp, c):
			t.Fatalf("the character %U (control, bidirectional or invisible) at byte %d reaches the viewer:\n%q", c, i, text)
		}
	}
	if !utf8.ValidString(text) {
		t.Error("the document is not valid UTF-8")
	}
	for _, want := range []string{"one", "two", "red", "evil", "next"} {
		if !strings.Contains(text, want) {
			t.Errorf("the text %q is gone:\n%s", want, text)
		}
	}
	// a CRLF is a line break and is not flagged; a lone CR is not one and says so instead of overwriting the line
	if !strings.Contains(text, "crlf line\nnext") {
		t.Errorf("a CRLF is not a plain line break:\n%q", text)
	}
	if !strings.Contains(text, "progress 50%") || !strings.Contains(text, "progress 100%") || strings.Contains(text, "50%progress") {
		t.Errorf("a lone carriage return is neither kept visible nor kept apart:\n%q", text)
	}

	// in the real viewer: no escape sequence of the hook is on the terminal
	v := loaded(t, src)
	raw := v.Render() + v.RenderFooter(testWidth)
	if strings.Contains(raw, "\x1b]") || strings.Contains(raw, "\a") {
		t.Errorf("an operating system command of the hook reached the terminal:\n%q", raw)
	}
	if got := shown(v); !strings.Contains(got, "crlf line") || !strings.Contains(got, "two") {
		t.Errorf("the viewer does not show the output:\n%s", got)
	}
}

// ── A huge output keeps its head and its tail and says it was cut (Q3 a) ────────────────────────────────────

func TestAHugeHookOutputKeepsHeadAndTailAndSaysTruncated(t *testing.T) {
	const marker = "\n… truncated\n"
	for name, size := range map[string]int{
		"3 MB":                              3_000_000,
		"just over what the executor keeps": 100_000,
	} {
		t.Run(name, func(t *testing.T) {
			script := shHook(`printf 'HEAD-MARK first line\n' >&2
yes 'filler line of the hook output ..........' | head -c ` + strconv.Itoa(size) + ` >&2
printf '\nTAIL-MARK last line\n' >&2
exit 3`)
			r := withHook(t, stagedOnly, "pre-commit", script)
			_, res, seen := committedSeeing(t, r, "msg")
			if res.Outcome != OutcomeFailed {
				t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
			}
			text := loadText(t, theOnlyRequest(t, seen))
			if len(text) > MaxOutput+len(marker) {
				t.Errorf("the document holds %d bytes, past the %d the story keeps", len(text), MaxOutput)
			}
			if len(res.Output) > MaxOutput+len(marker) {
				t.Errorf("the result carries %d bytes", len(res.Output))
			}
			if !strings.HasPrefix(text, "HEAD-MARK first line") {
				t.Errorf("the head is lost: %q", text[:min(60, len(text))])
			}
			if !strings.HasSuffix(strings.TrimRight(text, "\n"), "TAIL-MARK last line") {
				t.Errorf("the tail is lost: %q", text[max(0, len(text)-60):])
			}
			if strings.Count(text, marker) != 1 {
				t.Fatalf("the cut is said %d times, want once, as a line of its own (%q)", strings.Count(text, marker), "… truncated")
			}
			if at := strings.Index(text, marker); at < 1000 || at > len(text)-1000 {
				t.Errorf("the marker is at byte %d of %d: it is not between a head and a tail", at, len(text))
			}
			if !utf8.ValidString(text) {
				t.Error("the cut fell inside a character")
			}
		})
	}
}

// The cap and the marker on the pure function: head and tail intact, the marker a line of its own, short text untouched.
func TestCapOutputKeepsBothEndsWithTheNewMarker(t *testing.T) {
	big := "FIRST LINE\n" + strings.Repeat("filler\n", 3_000_000/7) + "LAST LINE\n"
	got := SafeOutput(big)
	if len(got) > MaxOutput+len("\n… truncated\n") {
		t.Errorf("SafeOutput kept %d bytes", len(got))
	}
	if !strings.HasPrefix(got, "FIRST LINE") || !strings.HasSuffix(got, "LAST LINE\n") || strings.Count(got, "\n… truncated\n") != 1 {
		t.Errorf("head, tail or marker wrong: %q ... %q", got[:20], got[len(got)-20:])
	}
	if strings.Contains(got, "[output cut]") {
		t.Error("the old marker is still there")
	}
	if SafeOutput("short\n") != "short\n" {
		t.Error("a short output was changed")
	}
}

// The executor drops what lies between the head and the tail it keeps: the 64 KiB that are left fit under the cap, and the
// output must still say something was cut (Result.StderrDropped).
func TestTheMarkerIsSaidWhenTheExecutorDroppedBytesEvenUnderTheCap(t *testing.T) {
	half := MaxOutput / 2
	kept := strings.Repeat("a", half) + strings.Repeat("b", half)
	run := func(dropped int64) string {
		res := gitexec.Result{Stderr: kept, StderrDropped: dropped}
		return ResultOf(1, "/r", keymap.ActCommit, res, nil, "Committed", 0).Output
	}
	with := run(123)
	const marker = "\n… truncated\n"
	at := strings.Index(with, marker)
	if at < 0 {
		t.Fatalf("bytes were dropped by the executor and the output does not say so (%d bytes)", len(with))
	}
	if strings.LastIndex(with[:at], "b") >= 0 || strings.Contains(with[at+len(marker):], "a") {
		t.Errorf("the marker is not between the head and the tail")
	}
	if without := run(0); strings.Contains(without, "truncated") || without != kept {
		t.Error("nothing was dropped and the output was changed or says it was cut")
	}
}

// ── The help ────────────────────────────────────────────────────────────────────────────────────────────────

func hookHelpBody(t *testing.T, m Model) string {
	t.Helper()
	for _, s := range m.GetHelpContent().Sections {
		if s.Title == "Commit hooks" {
			return s.Body
		}
	}
	t.Fatal("the help has no section `Commit hooks`")
	return ""
}

func TestTheHelpDescribesTheCommitHooksAndTheKeyThatShowsTheirOutput(t *testing.T) {
	m := onLevel(t, openedWritable(t, committable(t).Root), keymap.GitChanges)
	body := hookHelpBody(t, m)
	for _, want := range []string{hookOutputKey, "hook", "output", "esc", "announce"} {
		if !strings.Contains(body, want) {
			t.Errorf("the section does not mention %q:\n%s", want, body)
		}
	}
	if !strings.Contains(body, "opens by itself") && !strings.Contains(body, "opens on its own") && !strings.Contains(body, "opens automatically") {
		t.Errorf("the section does not say the output opens by itself when a hook failed:\n%s", body)
	}
}

// Rule 114: every key the help cites acts, with the output available too (the key is lit there).
func TestTheHelpOfTheChangesLevelHoldsWithTheHookOutputAvailable(t *testing.T) {
	m := onLevel(t, openedWritable(t, committable(t).Root), keymap.GitChanges)
	check := helpCheck(m)
	check.States = append(check.States, testutil.HelpState{
		Name: "after a commit whose hook printed",
		Fresh: func(t *testing.T) tea.Model {
			r := withHook(t, stagedOnly, "post-commit", shHook(`echo "hello" >&2`))
			f, _, _ := committedSeeing(t, r, "msg")
			return f.m
		},
		Render:    func(m tea.Model) string { return screen(m.(Model)) },
		Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
	})
	gitgraphtest.AssertHelp(t, keymap.GitChanges, m.GetHelpContent(), check)
	if !strings.Contains(hookHelpBodyOr(m), hookOutputKey) {
		t.Errorf("the help of the level does not cite %q", hookOutputKey)
	}
}

func hookHelpBodyOr(m Model) string {
	for _, s := range m.GetHelpContent().Sections {
		if s.Title == "Commit hooks" {
			return s.Body
		}
	}
	return ""
}
