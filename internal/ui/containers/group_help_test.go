package containers

import (
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-57: `g` is announced in the header (Rule 137: a capital letter and an imperative verb; Rule
// 130: lit in every state, the same set of keys whatever the row or the grouping) and cited in the
// help (Rule 114), where AssertHelpKeysAreBound checks the key acts.

// groupShortcut is the entry of `g` in the header.
func groupShortcut(t *testing.T, m Model) shortcut.Shortcut {
	t.Helper()
	for _, s := range m.GetShortcuts() {
		if s.Key == "g" {
			return s
		}
	}
	t.Fatalf("the header does not announce g; keys = %v", testutil.ShortcutKeys(m.GetShortcuts()))
	return shortcut.Shortcut{}
}

func TestTheHeaderAnnouncesGroupByProject(t *testing.T) {
	s := groupShortcut(t, groupModel(t))
	r := []rune(s.Description)
	if len(r) == 0 || !unicode.IsUpper(r[0]) {
		t.Errorf("g description = %q, want a capital letter first (Rule 137)", s.Description)
	}
	if low := strings.ToLower(s.Description); !strings.Contains(low, "group") || !strings.Contains(low, "project") {
		t.Errorf("g description = %q, want it to say it groups by project", s.Description)
	}
}

// Rule 130: `g` acts on the list, so it is lit with no row, on any row, while grouped, with a modal
// closed or not, and the header never gains or loses a key from one state to the next.
func TestGroupIsAlwaysLitAndTheShortcutKeysDoNotMove(t *testing.T) {
	states := map[string]Model{
		"a row":         selectNamed(t, groupModel(t), "dbase"),
		"an exited row": selectNamed(t, groupModel(t), "jobs1"),
		"no project":    selectNamed(t, groupModel(t), "solo1"),
		"grouped":       selectNamed(t, grouped(t, groupModel(t)), "dbase"),
		"grouped, none": feed(t, grouped(t, newTestModel(t)), ContainersListMsg{Containers: []docker.Container{}}),
		"no container":  feed(t, newTestModel(t), ContainersListMsg{Containers: nil}),
		"busy":          busyVia(t, "stop"),
	}
	want := testutil.ShortcutKeys(selectNamed(t, groupModel(t), "dbase").GetShortcuts())
	if !slices.Contains(want, "g") {
		t.Fatalf("the header does not announce g; keys = %v", want)
	}
	for name, m := range states {
		if !testutil.ShortcutEnabled(m.GetShortcuts(), "g") {
			t.Errorf("%s: g is not announced and lit; shortcuts = %v", name, testutil.ShortcutKeys(m.GetShortcuts()))
		}
		if got := testutil.ShortcutKeys(m.GetShortcuts()); !slices.Equal(got, want) {
			t.Errorf("%s: shortcut keys = %v, want %v", name, got, want)
		}
	}
}

// The help describes `g` in its key bindings, once, and says what it groups by.
func TestTheHelpCitesGroupByProjectOnce(t *testing.T) {
	var found []string
	for _, kb := range loadedModel(t).GetHelpContent().KeyBindings {
		if kb.Key == "g" {
			found = append(found, kb.Description)
		}
	}
	if len(found) != 1 {
		t.Fatalf("the help has %d entries for g, want exactly one", len(found))
	}
	if low := strings.ToLower(found[0]); !strings.Contains(low, "project") {
		t.Errorf("the g entry = %q, want it to say it groups by Compose project", found[0])
	}
	// The one thing a second press does is worth a word: a user must not have to guess how to leave it.
	if low := strings.ToLower(found[0]); !strings.Contains(low, "again") && !strings.Contains(low, "second") {
		t.Errorf("the g entry = %q, want it to say what pressing g again does", found[0])
	}
}

// The checker has to see the key: it reads what the help cites, and this one test fails if the
// help stops naming g, which would make TestContainersHelpCitesOnlyKeysTheViewActsOn say nothing about it.
func TestTheHelpCheckSeesG(t *testing.T) {
	cited, _ := testutil.CitedKeys(loadedModel(t).GetHelpContent())
	for _, k := range cited {
		if k.Key == "g" {
			return
		}
	}
	t.Error("testutil.CitedKeys finds no `g` in the help of Containers")
}

// In the state the help describes (a list, the cursor on a row), `g` acts: the screen is not the
// same after it, so the help check finds no phantom.
func TestGActsInTheStateTheHelpIsCheckedIn(t *testing.T) {
	check := containersHelpCheck()
	if !check.Acts(t, check.States[0], "g") {
		t.Error("g does nothing in the state the help is checked in")
	}
}

// The footer sentence is described somewhere in the help, in words (Rule 114), so a user who sees
// `shop — 3 of 4 running` can find what it counts.
func TestTheHelpSaysWhatTheProjectLineCounts(t *testing.T) {
	var all []string
	c := loadedModel(t).GetHelpContent()
	for _, kb := range c.KeyBindings {
		all = append(all, kb.Description)
	}
	for _, s := range c.Sections {
		all = append(all, s.Body)
	}
	text := strings.ToLower(strings.Join(all, "\n"))
	if !strings.Contains(text, "of 4 running") && !strings.Contains(text, "n of m running") && !strings.Contains(text, "3 of 4") {
		t.Error("the help never shows what the project line looks like (for instance `shop — 3 of 4 running`)")
	}
}

// groupHeader is the value of the Group entry of the header, and whether there is one.
func groupHeader(m Model) (string, bool) {
	for _, h := range m.GetHeaderInfo("") {
		if h.Key == "Group" {
			return h.Value, true
		}
	}
	return "", false
}

// The grouping is visible in the header whatever the selected row says: on a container with no
// project, with no row at all, and not at all outside the grouping.
func TestTheHeaderSaysTheListIsGrouped(t *testing.T) {
	if _, ok := groupHeader(groupModel(t)); ok {
		t.Error("the header has a Group entry before g")
	}
	for name, m := range map[string]Model{
		"a row of a project": selectNamed(t, grouped(t, groupModel(t)), "dbase"),
		"no project":         selectNamed(t, grouped(t, groupModel(t)), "solo1"),
		"no row":             grouped(t, feed(t, newTestModel(t), ContainersListMsg{Containers: nil})),
	} {
		if got, ok := groupHeader(m); !ok || got != "project" {
			t.Errorf("%s: the Group entry = %q (present %v), want project", name, got, ok)
		}
		count := ""
		for _, h := range m.GetHeaderInfo("") {
			if h.Key == "Containers" {
				count = h.Value
			}
		}
		if count == "" {
			t.Errorf("%s: the Containers count is gone from the header", name)
		}
	}
	if _, ok := groupHeader(grouped(t, grouped(t, groupModel(t)))); ok {
		t.Error("the header still has a Group entry after g g")
	}
}

// The help says the header carries it.
func TestTheHelpSaysTheHeaderShowsTheGrouping(t *testing.T) {
	c := loadedModel(t).GetHelpContent()
	var all []string
	for _, kb := range c.KeyBindings {
		all = append(all, kb.Description)
	}
	for _, s := range c.Sections {
		all = append(all, s.Body)
	}
	if text := strings.Join(all, "\n"); !strings.Contains(text, "Group: project") {
		t.Error("the help never says the header shows `Group: project`")
	}
}
