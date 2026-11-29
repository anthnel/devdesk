package containers

import (
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-56 criterion 8 (Rule 114, Rule 130, Rule 137): the header and the help say that Space marks
// and that the pause is one of K's buttons. The wording is PROPOSED: the tests pin the word
// "mark" (the story's own: "marquage") and forbid the old one ("pause") on Space.

// shortcutOf finds an advertised shortcut by key.
func shortcutOf(t *testing.T, shortcuts shortcut.Shortcuts, key string) shortcut.Shortcut {
	t.Helper()
	for _, s := range shortcuts {
		if s.Key == key {
			return s
		}
	}
	t.Fatalf("%q is not advertised: %q", key, testutil.ShortcutKeys(shortcuts))
	return shortcut.Shortcut{}
}

// bindingOf finds a help binding by key.
func bindingOf(t *testing.T, c help.Content, key string) help.KeyBinding {
	t.Helper()
	for _, kb := range c.KeyBindings {
		if kb.Key == key {
			return kb
		}
	}
	t.Fatalf("the help has no binding for %q", key)
	return help.KeyBinding{}
}

// Space stays advertised on every row (Rule 130: an entry is greyed, never removed), reads as a
// mark and no longer as a pause, and is lit wherever there is a row: marking has no condition on
// the state of the container.
func TestTheHeaderAdvertisesSpaceAsAMark(t *testing.T) {
	for _, r := range kRows {
		t.Run(r.state, func(t *testing.T) {
			shortcuts := kModel(t, r).GetShortcuts()
			s := shortcutOf(t, shortcuts, keymap.Space)

			desc := strings.ToLower(s.Description)
			if !strings.Contains(desc, "mark") {
				t.Errorf("Space is advertised as %q, want it to say it marks (OC-56)", s.Description)
			}
			if strings.Contains(desc, "pause") || strings.Contains(desc, "resume") {
				t.Errorf("Space is advertised as %q: the pause is a choice of K now", s.Description)
			}
			if first := []rune(s.Description)[0]; !unicode.IsUpper(first) {
				t.Errorf("Space's description %q does not start with a capital letter (Rule 137)", s.Description)
			}
			if s.Disabled {
				t.Errorf("Space is greyed on a %s container: marking does not depend on the state", r.state)
			}
		})
	}
}

// K's entry still tells the reader what it does, and the pause is one of its buttons in the help.
func TestTheHelpPutsThePauseInKAndTheMarkOnSpace(t *testing.T) {
	c := loadedModel(t).GetHelpContent()

	space := bindingOf(t, c, "Space")
	lower := strings.ToLower(space.Description)
	if !strings.Contains(lower, "mark") {
		t.Errorf("the help of Space = %q, want it to explain the mark", space.Description)
	}
	for _, old := range []string{"pause", "resume", "Pause needs a running container"} {
		if strings.Contains(lower, strings.ToLower(old)) {
			t.Errorf("the help of Space still says %q: %q", old, space.Description)
		}
	}

	k := bindingOf(t, c, keymap.Kill)
	for _, word := range []string{"Pause", "Resume"} {
		if !strings.Contains(k.Description, word) {
			t.Errorf("the help of K does not name %q as one of its buttons: %q", word, k.Description)
		}
	}

	for _, s := range c.Sections {
		if s.Title != "Greyed Keys" {
			continue
		}
		for _, old := range []string{"Pause needs a running container", "Space unless it is running or paused"} {
			if strings.Contains(s.Body, old) {
				t.Errorf("the Greyed Keys section still says %q: Space has no state to be greyed on", old)
			}
		}
	}
}

// The way out of a selection is written down: some binding or section says that esc clears it.
func TestTheHelpSaysEscClearsTheSelection(t *testing.T) {
	c := loadedModel(t).GetHelpContent()
	var texts []string
	for _, kb := range c.KeyBindings {
		texts = append(texts, kb.Key+" "+kb.Description)
	}
	for _, s := range c.Sections {
		texts = append(texts, s.Title+" "+s.Body)
	}
	for _, text := range texts {
		lower := strings.ToLower(text)
		if strings.Contains(lower, "esc") && strings.Contains(lower, "selection") {
			return
		}
	}
	t.Error("no binding or section of the help says that esc clears the selection")
}

// Rule 114 with a selection: whatever the help cites (esc included) does something in the state
// where there is something marked.
func TestTheHelpKeysAreBoundWhenSomethingIsMarked(t *testing.T) {
	check := containersHelpCheck()
	check.States = append(check.States, testutil.HelpState{
		Name:   "containers with a mark",
		Scopes: []string{"Containers"},
		Fresh: func(t *testing.T) tea.Model {
			return feed(t, loadedModel(t), testutil.Key(keymap.Space))
		},
		Render:    func(m tea.Model) string { return screenOf(m.(Model)) },
		Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
	})

	check.AssertHelpKeysAreBound(t, loadedModel(t).GetHelpContent())
}
