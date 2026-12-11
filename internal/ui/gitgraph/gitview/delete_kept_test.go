package gitview

import (
	"strings"
	"testing"
)

// GG-29, the generic half: a write may leave a sentence that stays on a line of the footer of its own, derived at every
// render with no timer (Rules 110, 128), once its message has expired. `Write.Keep func() string` is read after Run
// returned no error, like Say, and gives the text (empty keeps nothing); the result carries it (`GitOpResultMsg.kept`)
// and the view holds it (`Model.kept`). The deletion of a branch is the first to use it, for the commit the branch
// was on, but the mechanism is no deletion's: these tests drive it with the test-only write of the machinery.
//
//   - a success that kept something shows it on its own line above the message, and the budget of the footer
//     (GetFooterHeight) takes that line for as long as a sentence is kept, drawn or not;
//   - while the footer message is that very sentence the message is the line (it is not said twice) and the line takes
//     its place when the message expires;
//   - a write that never ran (refused by the check, cancelled) keeps nothing and leaves what an earlier write kept; a write
//     that ran replaces it with what it kept, and a failure keeps nothing (the sentence says what was done);
//   - what was kept goes when another write that ran replaces it and when ctrl+r reads the repository again; a read of the
//     references alone (the end of the write itself) does not clear it.

const keptSentence = "Deleted feat (was 1234abcd) — N creates it back"

func keptWrite(name string) Write {
	w := branchWrite(name)
	w.Keep = func() string { return keptSentence }
	return w
}

func footerLines(m Model) []string { return strings.Split(stripANSI(m.RenderFooter(testWidth)), "\n") }

func TestAWriteThatKeepsASentenceShowsItOnALineOfItsOwnWithNoTimer(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	base := m.GetFooterHeight()
	if strings.Contains(strings.Join(footerLines(m), "\n"), keptSentence) {
		t.Fatal("the sentence is on screen before anything kept it")
	}

	g := newRig(t)
	m, res := g.run(m, keptWrite("kept-a"))
	if res.Outcome != OutcomeDone || res.kept != keptSentence {
		t.Fatalf("outcome %v, kept %q", res.Outcome, res.kept)
	}
	if m.kept != keptSentence {
		t.Errorf("the view keeps %q", m.kept)
	}
	// the message of the write expired during the drive (FastTimers) and the sentence is still there, once
	lines := footerLines(m)
	count := 0
	for _, l := range lines {
		if strings.Contains(l, keptSentence) {
			count++
		}
	}
	if count != 1 {
		t.Errorf("the sentence is on %d lines of the footer:\n%s", count, strings.Join(lines, "\n"))
	}
	if got := m.GetFooterHeight(); got != base+1 {
		t.Errorf("the footer takes %d lines, want %d: the router budgets the kept line", got, base+1)
	}
	if len(lines) != m.GetFooterHeight() {
		t.Errorf("the footer renders %d lines and budgets %d", len(lines), m.GetFooterHeight())
	}
	for _, l := range lines {
		if w := len([]rune(l)); strings.Contains(l, keptSentence) && w > testWidth {
			t.Errorf("the line is %d cells wide", w)
		}
	}
}

// While the message is the sentence, the line is not drawn a second time (a blank one holds its place in the budget).
func TestTheKeptSentenceIsNotSaidTwice(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	m.kept = keptSentence
	m.footer.Info(keptSentence)
	if n := strings.Count(stripANSI(m.RenderFooter(testWidth)), keptSentence); n != 1 {
		t.Errorf("the sentence is drawn %d times", n)
	}
	other := openedWritable(t, newRepo(t).Root)
	// the line is reserved for as long as a sentence is kept, so that the table does not lose a row when the message
	// expires: a blank one stands in its place while the message is the sentence
	if got, want := m.GetFooterHeight(), other.GetFooterHeight()+1; got != want {
		t.Errorf("the budget is %d while the message is the line, want %d", got, want)
	}
	if n := len(footerLines(m)); n != m.GetFooterHeight() {
		t.Errorf("the footer renders %d lines and budgets %d", n, m.GetFooterHeight())
	}
}

func TestOnlyASuccessKeepsAndOnlyAnotherWriteOrARereadClearsIt(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	m, _ = g.run(m, keptWrite("kept-a"))
	if m.kept != keptSentence {
		t.Fatalf("kept %q", m.kept)
	}

	// a write the check refuses (a lock on its reference) never ran: it keeps nothing and leaves what was kept
	lock := lockAt(t, r, "refs/heads/kept-z.lock")
	refused := branchWrite("kept-z")
	refused.Keep = func() string { return "must not be kept" }
	m, res := g.run(m, refused)
	removeFile(t, lock)
	if res.Outcome == OutcomeDone || res.kept != "" || m.kept != keptSentence {
		t.Errorf("outcome %v, result kept %q, view kept %q", res.Outcome, res.kept, m.kept)
	}

	// a write that ran and keeps nothing replaces it: the picture the sentence described is of the past
	plain := branchWrite("kept-b")
	m, res = g.run(m, plain)
	if res.Outcome != OutcomeDone || m.kept != "" {
		t.Errorf("after another write: outcome %v, kept %q", res.Outcome, m.kept)
	}

	// a read of the references alone (the end of a write asks for it) does not clear what a write kept
	m, _ = g.run(m, keptWrite("kept-c"))
	n, _ := feed(t, m, RefsReadMsg{gen: m.gen, Refs: m.refs})
	if n.kept != keptSentence {
		t.Error("a read of the references cleared the sentence")
	}
	// ctrl+r reads the repository again, which is the end of the picture it described
	n, cmd := press(t, m, "ctrl+r")
	n = drive(t, n, cmd)
	if n.kept != "" {
		t.Errorf("ctrl+r left %q", n.kept)
	}
}

// A write that returns an error keeps nothing even when it gave Keep: the sentence says what was done.
func TestAFailedWriteKeepsNothing(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	w := plainStageWrite("no-such-file.txt")
	w.Keep = func() string { return keptSentence }
	m, res := newRig(t).run(m, w)
	if res.Outcome != OutcomeFailed || res.kept != "" || m.kept != "" {
		t.Errorf("outcome %v, result kept %q, view kept %q", res.Outcome, res.kept, m.kept)
	}
}
