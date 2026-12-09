package gitview

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

func TestTabAndShiftTabWalkTheFourLevelsAndWrap(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	want := []keymap.GitLevel{keymap.GitChanges, keymap.GitBranches, keymap.GitStash, keymap.GitGraph}
	for _, l := range want {
		m = pressed(t, m, "tab")
		if m.Level() != l {
			t.Fatalf("tab went to %s, want %s", m.Level(), l)
		}
	}
	m = pressed(t, m, "shift+tab")
	if m.Level() != keymap.GitStash {
		t.Errorf("shift+tab from Graph went to %s, want Stash", m.Level())
	}
}

// Changing level reads nothing: the four tables were filled when the view was entered.
func TestChangingLevelReadsNothing(t *testing.T) {
	r := newRepo(t)
	isolate(t)
	c := counting()
	m := sized(withReader(New(r.Root), c.reader))
	m, cmd := feed(t, m, enteredMsg{})
	m = drive(t, m, cmd)
	before := c.reads.Load()
	for range 5 {
		next, cmd := press(t, m, "tab")
		m = drive(t, next, cmd)
	}
	if c.reads.Load() != before {
		t.Errorf("changing level made %d reads", c.reads.Load()-before)
	}
}

// esc closes the filter first, and only then leaves the view, on the repository.
func TestEscClosesTheFilterThenLeaves(t *testing.T) {
	r := newRepo(t)
	m := opened(t, r.Root)

	m, _ = press(t, m, "/")
	if !m.InEditMode() {
		t.Fatal("/ did not open the filter")
	}
	m, cmd := press(t, m, "esc")
	if m.InEditMode() {
		t.Error("esc left the filter open")
	}
	if left, ok := testutil.MsgOf[LeaveMsg](cmd); ok {
		t.Errorf("esc in the filter left the view: %+v", left)
	}

	_, cmd = press(t, m, "esc")
	left, ok := testutil.MsgOf[LeaveMsg](cmd)
	if !ok || left.Repo != r.Root {
		t.Errorf("esc did not ask to go back on %q: %+v", r.Root, left)
	}
}

// Leaving ends the git processes of the reads under way.
func TestLeavingCancelsTheReads(t *testing.T) {
	isolate(t)
	m := sized(New(newRepo(t).Root))
	m, _ = feed(t, m, enteredMsg{})
	if m.ctx == nil || m.ctx.Err() != nil {
		t.Fatal("no live context for the reads")
	}
	_, _ = press(t, m, "esc")
	if m.ctx.Err() == nil {
		t.Error("esc left the reads running")
	}
}

// A letter typed in the filter is text, never a key of the view.
func TestALetterInTheFilterIsText(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	m, _ = press(t, m, "/")
	for _, msg := range testutil.Type("DFZN") {
		m, _ = feed(t, m, msg)
	}
	if strings.Contains(footerText(m), "Not available yet") {
		t.Errorf("a letter typed in the filter acted as a key: %q", footerText(m))
	}
}

// The keys of the table that are not delivered are greyed at every level, with a reason, and
// pressing one says that reason in the footer and starts nothing (Rule 130). The diff of enter is
// delivered at Graph, where there is a commit to show (diff_test.go); everywhere else enter is
// still one of them.
func TestEveryActionKeyIsGreyedAndSaysWhy(t *testing.T) {
	r := newRepo(t)
	m := opened(t, r.Root)
	keys := []string{"enter", keymap.New, keymap.Delete, keymap.Space, keymap.Fetch, keymap.Publish}
	for _, l := range keymap.GitLevels() {
		for _, k := range keys {
			if k == "enter" && l == keymap.GitGraph {
				continue
			}
			if k == keymap.New && (l == keymap.GitGraph || l == keymap.GitBranches) {
				continue // delivered by GG-28: N opens the form (branch_form_test.go)
			}
			t.Run(string(l)+"/"+k, func(t *testing.T) {
				v := m
				for v.Level() != l {
					v = pressed(t, v, "tab")
				}
				if !testutil.HasShortcut(v.GetShortcuts(), k) {
					t.Fatalf("%s is not in the header at %s", k, l)
				}
				if !testutil.ShortcutDisabled(v.GetShortcuts(), k) {
					t.Fatalf("%s is lit at %s although no story delivers it", k, l)
				}
				gen := v.gen
				next, cmd := press(t, v, k)
				if next.gen != gen || next.reading() {
					t.Errorf("%s started a read", k)
				}
				if cmd == nil || next.footer.Text() == "" || next.footer.Level() != components.LevelWarning {
					t.Errorf("%s at %s was refused in silence (footer %q)", k, l, next.footer.Text())
				}
			})
		}
	}
}

// The header lists the same keys at every level, in the same order (Rule 130).
func TestTheHeaderKeysDoNotChangeFromALevelToAnother(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	var first []string
	for range keymap.GitLevels() {
		keys := testutil.ShortcutKeys(m.GetShortcuts())
		if first == nil {
			first = keys
		} else if strings.Join(keys, " ") != strings.Join(first, " ") {
			t.Errorf("level %s lists %v, want %v", m.Level(), keys, first)
		}
		m = pressed(t, m, "tab")
	}
}

// Every key of the key table is one the view lists in its header or acts on.
func TestEveryKeyOfTheTableIsInTheHeaderOrActs(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	for _, l := range keymap.GitLevels() {
		for _, k := range keymap.GitHelpKeys(l) {
			if testutil.HasShortcut(m.GetShortcuts(), k) {
				continue
			}
			if k == keymap.Prune {
				continue // GG-29b: declared in the table with its lower layers, the key is wired by the next change of the story
			}
			before := screen(m)
			next, cmd := press(t, m, k)
			if cmd == nil && screen(next) == before {
				t.Errorf("%s at %s is neither in the header nor does anything", k, l)
			}
		}
		m = pressed(t, m, "tab")
	}
}

// The Graph level has no sort: `.` is not bound.
func TestTheDotSortsNothing(t *testing.T) {
	r := newRepo(t)
	m := opened(t, r.Root)
	before := m.Render()
	m = pressed(t, m, ".")
	if m.Render() != before {
		t.Error("`.` changed the table: no level of this view has a sort key")
	}
	if testutil.HasShortcut(m.GetShortcuts(), ".") {
		t.Error("the header lists `.`")
	}
}
