package gitview

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
)

func withReader(m Model, r reader) Model { m.reads = r; return m }

// Update reads nothing (Rule 110): every read is a Cmd it returns, and only running the Cmd
// reaches git.
func TestUpdateReadsNothingAndTheCmdsDo(t *testing.T) {
	r := newRepo(t)
	isolate(t)
	c := counting()
	m := sized(withReader(New(r.Root), c.reader))

	m, cmd := feed(t, m, enteredMsg{})
	for _, key := range []string{"tab", "shift+tab", "down", "up", "/", "esc", "N", "D", "F", "Z", "space", "enter", "ctrl+r"} {
		m, _ = press(t, m, key)
	}
	if n := c.reads.Load(); n != 0 {
		t.Fatalf("Update made %d reads, want none", n)
	}
	if cmd == nil {
		t.Fatal("entering the view returned no Cmd: nothing would ever be read")
	}

	m = sized(withReader(New(r.Root), c.reader))
	m, cmd = feed(t, m, enteredMsg{})
	drive(t, m, cmd)
	if c.reads.Load() == 0 {
		t.Fatal("running the Cmds read nothing")
	}
}

// The four levels are filled from the four reads of gitread.
func TestEveryLevelIsFilledFromItsRead(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("new.txt", "untracked\n")
	m := opened(t, r.Root)

	if got := len(m.graph.Items()); got != 3 {
		t.Errorf("Graph holds %d commits, want the 3 of the repository", got)
	}
	if got := len(m.changes.Items()); got != 1 || m.changes.Items()[0].Area != areaUntracked {
		t.Errorf("Changes holds %+v, want the one untracked file", m.changes.Items())
	}
	rows := m.branches.Items()
	if len(rows) != 1 || rows[0].name != "main" || rows[0].Ref.Kind != gitread.RefBranch || !rows[0].Ref.Current {
		t.Errorf("Branches holds %+v, want main, current", rows)
	}
	if len(m.stashes.Items()) != 0 {
		t.Errorf("Stash holds %d entries, want none", len(m.stashes.Items()))
	}
	if m.reading() {
		t.Error("the view says it is still reading")
	}
}

// An answer of an older generation is dropped: a late read of the view before a refresh must
// not replace the rows of the one after it.
func TestAStaleAnswerIsDropped(t *testing.T) {
	r := newRepo(t)
	m := opened(t, r.Root)
	before := len(m.graph.Items())

	stale := CommitsReadMsg{gen: m.gen - 1, Page: gitread.CommitPage{}}
	m, _ = feed(t, m, stale)
	if got := len(m.graph.Items()); got != before {
		t.Errorf("a stale answer replaced the rows: %d, want %d", got, before)
	}
	m, _ = feed(t, m, CommitsReadMsg{gen: 0})
	if got := len(m.graph.Items()); got != before {
		t.Errorf("an answer of no generation replaced the rows: %d", got)
	}
}

// The generation counter belongs to the package: a view built again (a context switch) never
// takes a late answer of the old one for its own.
func TestTheGenerationCounterIsThePackages(t *testing.T) {
	isolate(t)
	a, _ := feed(t, New("/x"), enteredMsg{})
	b, _ := feed(t, New("/x"), enteredMsg{})
	if a.gen == b.gen || a.gen == 0 || b.gen == 0 {
		t.Errorf("two views share generation %d and %d", a.gen, b.gen)
	}
}

// ctrl+r reads again, and is refused with a reason while a read is under way.
func TestRefreshReadsAgainAndIsRefusedWhileReading(t *testing.T) {
	r := newRepo(t)
	m := opened(t, r.Root)
	gen := m.gen

	m2, start := press(t, m, "ctrl+r")
	if start == nil || m2.gen == gen || !m2.reading() {
		t.Fatalf("ctrl+r started no read (gen %d -> %d)", gen, m2.gen)
	}
	m3, again := press(t, m2, "ctrl+r")
	if m3.gen != m2.gen {
		t.Error("a second ctrl+r started a second read")
	}
	if again == nil || !strings.Contains(footerText(m3), "An operation is already running") {
		t.Errorf("a second ctrl+r did not say why it did nothing: %q", footerText(m3))
	}
	if done := drive(t, m2, start); done.reading() {
		t.Error("the read did not finish")
	}
}
