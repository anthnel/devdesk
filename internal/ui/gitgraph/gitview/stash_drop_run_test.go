package gitview

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-36a (DEVDESK-934), step 5, criteria 2, 3 and 4: what Drop runs. The contract the tests hold (package gitview; red until
// the story's code exists): in the one Cmd of the write,
//
//  1. the record is read again (the SHA must still be recorded) and then the stack, through reader.stashes; the rank of the
//     SHA must be unique. Absent: `stash-gone`. Absent from a TRUNCATED list, or a read that fails: `check-failed` (H4).
//     No longer recorded, or present twice: `repository-changed`;
//  2. exactly one write, through stashRun: WriteLocal `stash drop`, Revs `refs/stash@{<rank>}`, nothing else;
//  3. the line git printed is read (parseStashDropped). The target: stashForget, then success (`Dropped stash entry <sha>`,
//     which stays on the kept line). Another SHA: `stash-dropped-other`, naming it, the record untouched. Unreadable with
//     exit 0: the stack is read again, the target absent is a success, else `stash-drop-failed`;
//  4. git failed: the stack is read again, the target absent is `stash-gone`, anything else `stash-drop-failed`.

// forgetCalls replaces stashForget: the calls are kept, and fail (when set) is returned instead of forgetting.
func forgetCalls(t *testing.T, fail error) *[]string {
	t.Helper()
	var calls []string
	old := stashForget
	stashForget = func(common, sha string) error {
		calls = append(calls, common+" "+sha)
		if fail != nil {
			return fail
		}
		return old(common, sha)
	}
	t.Cleanup(func() { stashForget = old })
	return &calls
}

// onDrop replaces what git does for the drop alone; every other start runs as it is.
func onDrop(t *testing.T, fn func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error)) *commitSpies {
	t.Helper()
	return stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if s.Sub != "stash drop" {
			return run(ctx, s)
		}
		return fn(run, ctx, s)
	})
}

func dropError(detail string, code int) (gitexec.Result, error) {
	return gitexec.Result{ExitCode: code, Stderr: detail}, &gitexec.ExitError{Sub: "stash drop", Code: code, Detail: detail}
}

// expectSaid holds the footer a confirmed D ended with, and the code of the result when a write ran.
func expectSaid(t *testing.T, f *flow, want gitgraph.Refusal) {
	t.Helper()
	text, level, res := outcomeOf(f)
	if text != want.Text || level != want.Level {
		t.Errorf("footer %q at %v, want %q at %v", text, level, want.Text, want.Level)
	}
	if res != nil && res.Refusal.Code != want.Code {
		t.Errorf("refusal %q, want %q", res.Refusal.Code, want.Code)
	}
}

// Criterion 2: an entry pushed between the display and the answer moves the target from stash@{3} to stash@{4}: the rank is
// the one read right before the drop, and only the target goes. The stack is read before git is asked to drop, and nothing
// is read for the drop before Drop is answered.
func TestADropStartsOneWriteAndNamesTheRankReadJustBefore(t *testing.T) {
	w := newDropWorld(t, 4, 3, 1)
	target := w.shas[3]
	f := openStash(t, w.r)

	var events []string
	list := f.m.reads.stashes
	f.m.reads.stashes = func(ctx context.Context, repo string) (gitread.StashList, error) {
		events = append(events, "list")
		return list(ctx, repo)
	}
	spies := stashIntercept(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		if s.Sub == "stash drop" {
			events = append(events, "drop")
		}
		return run(ctx, s)
	})
	forgot := forgetCalls(t, nil)

	f.askDrop(target)
	if len(events) != 0 {
		t.Errorf("D read or ran %v before Drop was answered", events)
	}
	late := pushLate(t, w.r, "late")
	f.pickDrop()
	text, level, res := outcomeOf(f)
	if res == nil || res.Outcome != OutcomeDone || res.Op != keymap.ActDrop {
		t.Fatalf("result %+v, footer %q at %v", res, text, level)
	}

	if got := dropSpecs(spies); !slices.Equal(got, []string{"refs/stash@{4}"}) {
		t.Errorf("the drop named %v, want refs/stash@{4}: the rank after the entry pushed meanwhile", got)
	}
	if got := writeSpecs(spies); !slices.Equal(got, []string{"stash drop"}) {
		t.Errorf("the writes were %v, want the one stash drop", got)
	}
	for _, s := range spies.all() {
		if s.Sub == "stash drop" && (s.Profile != gitexec.WriteLocal || len(s.Opts) != 0 || len(s.Paths) != 0 || s.Stdin != nil) {
			t.Errorf("the Spec of the drop is %+v, want WriteLocal with a revision and nothing else", s)
		}
	}
	if len(events) < 2 || events[0] != "list" || events[1] != "drop" {
		t.Errorf("the order was %v, want the stack read and then the drop", events)
	}
	want := append([]string{late}, without(w.shas, target)...)
	if got := stackOf(w.r); !slices.Equal(got, want) {
		t.Errorf("the stack is %v, want %v: only the target goes", got, want)
	}
	if got := recordedSHAs(t, w.r); !slices.Equal(got, []string{w.shas[1]}) {
		t.Errorf("the record names %v, want only %s", got, w.shas[1])
	}
	if want := []string{commonDirOf(w.r) + " " + target}; !slices.Equal(*forgot, want) {
		t.Errorf("stashForget was called %v, want %v", *forgot, want)
	}
	if got := commitsListed(f.m); slices.Contains(got, target) {
		t.Error("the Stash level still lists the dropped entry: it was not read again")
	}
	if got := reasonOf(f.cursorOn(w.shas[1]).m, keymap.Delete); got != "" {
		t.Errorf("the other entry of the view is greyed with %q after the drop", got)
	}
}

// Criterion 4: the success names the whole SHA, and the line stays when the message has expired.
func TestTheSHAOfADroppedEntryStaysOnTheFooter(t *testing.T) {
	w := newDropWorld(t, 3, 1)
	target := w.shas[1]
	f := openStash(t, w.r).askDrop(target).pickDrop()
	text, level, res := outcomeOf(f)
	want := gitgraph.DroppedSentence(target)
	if res == nil || res.Outcome != OutcomeDone || text != want || level != components.LevelInfo {
		t.Fatalf("result %+v, footer %q at %v, want %q at Info", res, text, level, want)
	}
	if got := afterExpiry(t, f.m); !strings.Contains(got, want) {
		t.Errorf("after the message expired the footer is %q, want it to keep %q", got, want)
	}
}

// Criterion 3: the target went before the answer: nothing is run and nothing changes, the record included (H6).
func TestADropOfAnEntryThatIsGoneRunsNothing(t *testing.T) {
	w := newDropWorld(t, 3, 1)
	target := w.shas[1]
	f := openStash(t, w.r)
	spies := countStash(t)
	f.askDrop(target)
	w.r.Git("stash", "drop", "stash@{1}")
	before := memoryBytes(t)
	f.pickDrop()

	expectSaid(t, f, gitgraph.ReasonStashGone)
	if got := writeSpecs(spies); len(got) != 0 {
		t.Errorf("git was asked to write %v", got)
	}
	if got := stackOf(w.r); !slices.Equal(got, without(w.shas, target)) {
		t.Errorf("the stack is %v", got)
	}
	if memoryBytes(t) != before {
		t.Error("the record changed")
	}
}

// What changed between the display and the answer and leaves the entry in the stack: the record no longer names it, or the
// same commit stands twice. Neither is the view's any more, and nothing is dropped.
func TestADropOfAnEntryThatIsNoLongerTheViewsRunsNothing(t *testing.T) {
	for name, after := range map[string]func(t *testing.T, w dropWorld){
		"the record forgot it": func(t *testing.T, w dropWorld) {
			if err := stashmem.RemoveOwned(commonDirOf(w.r), w.shas[1]); err != nil {
				t.Fatal(err)
			}
		},
		"it stands twice": func(t *testing.T, w dropWorld) { w.r.Git("stash", "store", "--message=copy", w.shas[1]) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newDropWorld(t, 3, 1)
			f := openStash(t, w.r)
			spies := countStash(t)
			f.askDrop(w.shas[1])
			after(t, w)
			stack, before := stackOf(w.r), memoryBytes(t)
			f.pickDrop()

			expectSaid(t, f, gitgraph.ReasonRepositoryChanged)
			if got := writeSpecs(spies); len(got) != 0 {
				t.Errorf("git was asked to write %v", got)
			}
			if !slices.Equal(stackOf(w.r), stack) || memoryBytes(t) != before {
				t.Error("the stack or the record changed")
			}
		})
	}
}

// H4: a stack that could not be read whole, or not at all, says nothing about whether the entry is gone.
func TestADropWhoseStackCannotBeReadWholeIsACheckThatFailed(t *testing.T) {
	for name, read := range map[string]func(target string, l gitread.StashList) (gitread.StashList, error){
		"truncated without the target": func(target string, l gitread.StashList) (gitread.StashList, error) {
			l.Entries = slices.DeleteFunc(slices.Clone(l.Entries), func(e gitread.StashEntry) bool { return e.Commit == target })
			l.Truncated = true
			return l, nil
		},
		"a read that fails": func(string, gitread.StashList) (gitread.StashList, error) {
			return gitread.StashList{}, errors.New("boom")
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newDropWorld(t, 3, 1)
			target := w.shas[1]
			f := openStash(t, w.r)
			list := f.m.reads.stashes
			armed := false
			f.m.reads.stashes = func(ctx context.Context, repo string) (gitread.StashList, error) {
				l, err := list(ctx, repo)
				if !armed || err != nil {
					return l, err
				}
				return read(target, l)
			}
			spies := countStash(t)
			f.askDrop(target)
			armed = true
			before := memoryBytes(t)
			f.pickDrop()

			expectSaid(t, f, gitgraph.ReasonCheckFailed)
			if got := writeSpecs(spies); len(got) != 0 {
				t.Errorf("git was asked to write %v", got)
			}
			if !slices.Equal(stackOf(w.r), w.shas) || memoryBytes(t) != before {
				t.Error("the stack or the record changed")
			}
		})
	}
}

// Criterion 5, Q4: an entry pushed between the read of the stack and the drop makes `refs/stash@{n}` name another entry. The
// line git prints says which: the view says it as an Error that names that SHA, keeps it on the footer, and leaves the
// record as it is.
func TestADropThatTookAnotherEntryNamesItsSHAAndLeavesTheRecord(t *testing.T) {
	w := newDropWorld(t, 4, 2, 1)
	target, removed := w.shas[2], w.shas[1]
	f := openStash(t, w.r)
	forgot := forgetCalls(t, nil)
	var window string
	onDrop(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		window = pushLate(t, w.r, "window")
		return run(ctx, s)
	})
	f.askDrop(target)
	before := memoryBytes(t)
	f.pickDrop()

	text, level, res := outcomeOf(f)
	want := gitgraph.DroppedOther(removed)
	if res == nil || res.Outcome != OutcomeFailed || res.Refusal.Code != gitgraph.CodeStashDroppedOther {
		t.Fatalf("result %+v, footer %q", res, text)
	}
	if text != want.Text || level != components.LevelError || !strings.Contains(text, removed) {
		t.Errorf("footer %q at %v, want %q at Error with the whole SHA %s", text, level, want.Text, removed)
	}
	if got := afterExpiry(t, f.m); !strings.Contains(got, gitgraph.DroppedSentence(removed)) {
		t.Errorf("after the message expired the footer is %q, want it to keep the SHA %s", got, removed)
	}
	if got := stackOf(w.r); !slices.Equal(got, append([]string{window}, without(w.shas, removed)...)) {
		t.Errorf("the stack is %v", got)
	}
	if memoryBytes(t) != before || len(*forgot) != 0 {
		t.Errorf("the record was touched (%v)", *forgot)
	}
}

// git answers that the drop failed: the stack read again says whether the target is still there.
func TestADropThatGitRefusesSaysWhetherTheEntryIsStillThere(t *testing.T) {
	for name, tc := range map[string]struct {
		gone bool
		err  string
		code int
		want gitgraph.Refusal
	}{
		"the entry went": {true, "fatal: log for 'stash' only has 2 entries", 128, gitgraph.ReasonStashGone},
		"it is there":    {false, "error: something went wrong", 1, gitgraph.ReasonStashDropFailed},
	} {
		t.Run(name, func(t *testing.T) {
			w := newDropWorld(t, 3, 1)
			target := w.shas[1]
			f := openStash(t, w.r)
			forgot := forgetCalls(t, nil)
			onDrop(t, func(func(context.Context, gitexec.Spec) (gitexec.Result, error), context.Context, gitexec.Spec) (gitexec.Result, error) {
				if tc.gone {
					w.r.Git("stash", "drop", "stash@{1}")
				}
				return dropError(tc.err, tc.code)
			})
			f.askDrop(target)
			before := memoryBytes(t)
			f.pickDrop()

			expectSaid(t, f, tc.want)
			if memoryBytes(t) != before || len(*forgot) != 0 {
				t.Errorf("the record was touched (%v)", *forgot)
			}
			if got := slices.Contains(stackOf(w.r), target); got == tc.gone {
				t.Errorf("the target is in the stack: %v", got)
			}
		})
	}
}

// Exit 0 with a line nobody can read is never taken for a success on its word: the stack decides.
func TestADropWhoseLineCannotBeReadIsDecidedByTheStack(t *testing.T) {
	for name, drops := range map[string]bool{"the entry went": true, "it is still there": false} {
		t.Run(name, func(t *testing.T) {
			w := newDropWorld(t, 3, 1)
			target := w.shas[1]
			f := openStash(t, w.r)
			onDrop(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
				if drops {
					if res, err := run(ctx, s); err != nil {
						return res, err
					}
				}
				return gitexec.Result{Stdout: "garbage\n"}, nil
			})
			f.askDrop(target).pickDrop()
			text, level, res := outcomeOf(f)
			if res == nil {
				t.Fatalf("no write ran (footer %q)", text)
			}
			if drops {
				if res.Outcome != OutcomeDone || text != gitgraph.DroppedSentence(target) || level != components.LevelInfo {
					t.Errorf("outcome %v, footer %q at %v, want the success", res.Outcome, text, level)
				}
				if got := recordedSHAs(t, w.r); len(got) != 0 {
					t.Errorf("the record still names %v", got)
				}
				return
			}
			if res.Refusal.Code != gitgraph.CodeStashDropFailed || text != gitgraph.ReasonStashDropFailed.Text || level != components.LevelError {
				t.Errorf("refusal %q, footer %q at %v", res.Refusal.Code, text, level)
			}
			if got := recordedSHAs(t, w.r); !slices.Equal(got, []string{target}) || !slices.Contains(stackOf(w.r), target) {
				t.Errorf("the record names %v", got)
			}
		})
	}
}

// Q2: the drop worked and the record could not be updated: a success said at Warn, the SHA still kept.
func TestADropWhoseRecordCannotBeUpdatedIsASuccessSaidAtWarn(t *testing.T) {
	w := newDropWorld(t, 3, 1)
	target := w.shas[1]
	f := openStash(t, w.r)
	forgetCalls(t, errors.New("the disk went away"))
	f.askDrop(target).pickDrop()

	text, level, res := outcomeOf(f)
	want := gitgraph.RecordNotUpdated(target)
	if res == nil || res.Outcome != OutcomeDone || text != want.Text || level != components.LevelWarning {
		t.Fatalf("result %+v, footer %q at %v, want %q at Warn", res, text, level, want.Text)
	}
	if got := afterExpiry(t, f.m); !strings.Contains(got, gitgraph.DroppedSentence(target)) {
		t.Errorf("after the message expired the footer is %q, want it to keep the SHA", got)
	}
	if !slices.Equal(stackOf(w.r), without(w.shas, target)) || !slices.Equal(recordedSHAs(t, w.r), []string{target}) {
		t.Errorf("stack %v, record %v", stackOf(w.r), recordedSHAs(t, w.r))
	}
}

// The checks every write makes apply to a drop (H7): a file changed during the confirmation, a lock on refs/stash.
func TestADropMeetsTheChecksOfEveryWrite(t *testing.T) {
	for name, tc := range map[string]struct {
		after  func(t *testing.T, w dropWorld)
		prefix string
	}{
		"a file changed": {func(_ *testing.T, w dropWorld) { w.r.WriteFile("a.txt", "changed\n") }, gitgraph.ReasonRepositoryChanged.Text},
		"refs/stash is locked": {func(t *testing.T, w dropWorld) { lockAt(t, w.r, "refs/stash.lock") },
			"Another git process is running in this repository"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newDropWorld(t, 3, 1)
			f := openStash(t, w.r)
			spies := countStash(t)
			f.askDrop(w.shas[1])
			tc.after(t, w)
			before := memoryBytes(t)
			f.pickDrop()

			if text, _, _ := outcomeOf(f); !strings.HasPrefix(text, tc.prefix) {
				t.Errorf("footer %q, want %q", text, tc.prefix)
			}
			if got := writeSpecs(spies); len(got) != 0 {
				t.Errorf("git was asked to write %v", got)
			}
			if !slices.Equal(stackOf(w.r), w.shas) || memoryBytes(t) != before {
				t.Error("the stack or the record changed")
			}
		})
	}
}

// esc while the drop runs says it cannot be interrupted and cancels nothing; a second D is refused while it runs.
func TestEscAndASecondDWhileADropRuns(t *testing.T) {
	w := newDropWorld(t, 3, 2, 1)
	f := openStash(t, w.r).askDrop(w.shas[1]).pickDrop()
	if !f.started() {
		text, _ := f.said()
		t.Fatalf("nothing started (footer %q)", text)
	}
	if runs := f.g.reg.Snapshot(); len(runs) != 1 || runs[0].Kind != jobs.KindGitWrite {
		t.Fatalf("runs = %+v, want one git-write", runs)
	}
	m, _ := press(t, f.m, "esc")
	if got := footerNow(m); got != "Dropping can't be interrupted once started" {
		t.Errorf("esc says %q", got)
	}
	if m.op.stopping {
		t.Error("esc asked the drop to stop")
	}
	second := &flow{t: t, g: f.g, m: m}
	second.cursorOn(w.shas[2]).key(keymap.Delete)
	if text, _ := second.said(); text != gitgraph.ReasonOperationRunning.Text || dropModalOpen(second.m) {
		t.Errorf("a second D: footer %q, confirmation %v", text, dropModalOpen(second.m))
	}
	f.m = second.m
	if res := f.result(); res.Outcome != OutcomeDone || slices.Contains(stackOf(w.r), w.shas[1]) {
		t.Errorf("outcome %v, stack %v", res.Outcome, stackOf(w.r))
	}
}

// A foreign entry is never dropped: D opens nothing on it, and dropping the view's entry between two of them leaves both.
func TestADropNeverTouchesAForeignEntry(t *testing.T) {
	w := newDropWorld(t, 3, 1)
	f := openStash(t, w.r)
	spies := countStash(t)
	for _, rank := range []int{0, 2} {
		f.cursorOn(w.shas[rank]).key(keymap.Delete)
		if dropModalOpen(f.m) || f.started() {
			t.Fatalf("D acted on the foreign entry at rank %d", rank)
		}
	}
	if got := spies.count(); got != 0 {
		t.Errorf("D on foreign entries started git %d time(s)", got)
	}
	f.askDrop(w.shas[1]).pickDrop()
	if text, _, res := outcomeOf(f); res == nil || res.Outcome != OutcomeDone {
		t.Fatalf("result %+v, footer %q", res, text)
	}
	if got := stackOf(w.r); !slices.Equal(got, []string{w.shas[0], w.shas[2]}) {
		t.Errorf("the stack is %v, want the two foreign entries", got)
	}
}

// The line git prints, read as data: exactly one `Dropped refs/stash@{n} (<full sha>)` among the lines, anything else is not.
func TestTheDroppedLineIsReadStrictly(t *testing.T) {
	sha1, sha256 := strings.Repeat("a", 40), strings.Repeat("e", 64)
	line := func(rank, sha string) string { return "Dropped refs/stash@{" + rank + "} (" + sha + ")\n" }
	for name, tc := range map[string]struct {
		out  string
		rank int
		sha  string
	}{
		"SHA-1":                        {line("2", sha1), 2, sha1},
		"SHA-256":                      {line("0", sha256), 0, sha256},
		"with no final newline":        {strings.TrimSuffix(line("499", sha1), "\n"), 499, sha1},
		"after another line":           {"warning: something\n" + line("3", sha1), 3, sha1},
		"nothing":                      {"", 0, ""},
		"something else":               {"garbage\n", 0, ""},
		"a short SHA":                  {line("1", sha1[:7]), 0, ""},
		"63 digits":                    {line("1", sha256[:63]), 0, ""},
		"upper case":                   {line("1", strings.ToUpper(sha1)), 0, ""},
		"not the full reference":       {"Dropped stash@{1} (" + sha1 + ")\n", 0, ""},
		"no parentheses":               {"Dropped refs/stash@{1} " + sha1 + "\n", 0, ""},
		"trailing text":                {"Dropped refs/stash@{1} (" + sha1 + ") and more\n", 0, ""},
		"leading text":                 {"x Dropped refs/stash@{1} (" + sha1 + ")\n", 0, ""},
		"a rank with a leading zero":   {line("02", sha1), 0, ""},
		"a rank that is not a number":  {line("-1", sha1), 0, ""},
		"two such lines":               {line("1", sha1) + line("2", sha1), 0, ""},
		"an escape sequence around it": {"\x1b[31m" + line("1", sha1), 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			rank, sha, ok := parseStashDropped(tc.out)
			if ok != (tc.sha != "") || (ok && (rank != tc.rank || sha != tc.sha)) {
				t.Errorf("parseStashDropped(%q) = %d, %q, %v; want %d, %q", tc.out, rank, sha, ok, tc.rank, tc.sha)
			}
		})
	}
}

// git ends in error: unless the entry is read back in the stack, its SHA stays on the footer, without claiming a drop.
func TestAFailedDropKeepsTheSHAWhenTheEntryMayBeGone(t *testing.T) {
	for name, gone := range map[string]bool{"the entry went": true, "it is still there": false} {
		t.Run(name, func(t *testing.T) {
			w := newDropWorld(t, 3, 1)
			target := w.shas[1]
			f := openStash(t, w.r)
			onDrop(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
				if gone {
					if res, err := run(ctx, s); err != nil {
						return res, err
					}
				}
				return dropError("error: killed", 128)
			})
			f.askDrop(target).pickDrop()
			outcomeOf(f)
			got := afterExpiry(t, f.m)
			if strings.Contains(got, gitgraph.CheckStashSentence(target)) != gone || strings.Contains(got, gitgraph.DroppedSentence(target)) {
				t.Errorf("the footer keeps %q, entry gone %v", got, gone)
			}
		})
	}
}

// The record the view holds is read again after a drop.
func TestTheRecordHeldByTheViewForgetsADroppedEntry(t *testing.T) {
	w := newDropWorld(t, 3, 2, 1)
	target := w.shas[1]
	f := openStash(t, w.r).askDrop(target).pickDrop()
	if _, _, res := outcomeOf(f); res == nil || res.Outcome != OutcomeDone {
		t.Fatalf("result %+v", res)
	}
	if got := f.m.recordedStashes(); !slices.Equal(got, []string{w.shas[2]}) {
		t.Errorf("the view's record is %v, want only %s", got, w.shas[2])
	}
}
