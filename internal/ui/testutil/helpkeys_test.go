package testutil

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// OC-32 (DEVDESK-830), criterion 5: the check that compares the keys a help
// text cites with what the view acts on has to fail on a key nothing acts on.
// These tests pin the extractor, then prove the check on a view whose help
// names a phantom key.

func keyNames(keys []CitedKey) []string {
	var out []string
	for _, k := range keys {
		out = append(out, k.Key)
	}
	return out
}

func TestCitedKeysReadsTheBindingLabels(t *testing.T) {
	for _, tt := range []struct {
		label  string
		want   []string
		scopes []string
	}{
		{"N (Images)", []string{"N"}, []string{"Images"}},
		{"↑/k", []string{"up", "k"}, nil},
		{"tab / shift+tab", []string{"tab", "shift+tab"}, nil},
		{"/", []string{"/"}, nil},
		{"/ (Browser images)", []string{"/"}, []string{"Browser images"}},
		{". (Browser images)", []string{"."}, []string{"Browser images"}},
		{"D (Images, Networks, Volumes)", []string{"D"}, []string{"Images", "Networks", "Volumes"}},
		{"ctrl+r", []string{"ctrl+r"}, nil},
		{"Space", []string{"space"}, nil},
		{"→ (Registries)", []string{"right"}, []string{"Registries"}},
		{"enter/esc", []string{"enter", "esc"}, nil},
	} {
		t.Run(tt.label, func(t *testing.T) {
			keys, labels := CitedKeys(help.Content{KeyBindings: []help.KeyBinding{{Key: tt.label}}})
			if got := keyNames(keys); !slices.Equal(got, tt.want) {
				t.Errorf("keys = %q, want %q", got, tt.want)
			}
			if len(labels) != 0 {
				t.Errorf("labels = %v, want none", labels)
			}
			for _, k := range keys {
				if !slices.Equal(k.Scopes, tt.scopes) {
					t.Errorf("scopes of %q = %q, want %q", k.Key, k.Scopes, tt.scopes)
				}
			}
		})
	}
}

func TestCitedKeysSeparatesALabelFromAKey(t *testing.T) {
	keys, labels := CitedKeys(help.Content{KeyBindings: []help.KeyBinding{
		{Key: "Members (Registries)"}, {Key: "Header (Browser images)"}, {Key: "G (Images)"},
	}})
	if got := keyNames(keys); !slices.Equal(got, []string{"G"}) {
		t.Errorf("keys = %q, want only G", got)
	}
	var words []string
	for _, l := range labels {
		words = append(words, l.Word)
	}
	if !slices.Equal(words, []string{"Members", "Header"}) {
		t.Errorf("labels = %q, want Members and Header", words)
	}
}

func TestCitedKeysReadsProse(t *testing.T) {
	body := "'l' opens the logs. The viewer: 'v' filters, '/' searches, ctrl+f follows and 'e' pages. " +
		"Press Ctrl+E to launch, press G to pull. f switches the display. A key with a name: Enter and Esc. " +
		"Net RX/TX, '1.2kB', '-' and 'exit' are not keys. I think a thing is not one either. node:1 → 2 is prose."
	keys, _ := CitedKeys(help.Content{Sections: []help.Section{{Title: "S", Body: body}}})
	got := keyNames(keys)
	for _, want := range []string{"l", "v", "/", "ctrl+f", "e", "ctrl+e", "G", "f", "enter", "esc"} {
		if !slices.Contains(got, want) {
			t.Errorf("%q is cited and was not read; read %q", want, got)
		}
	}
	for _, not := range []string{"-", "a", "A", "I", "exit", "R", "X", "1", "right"} {
		if slices.Contains(got, not) {
			t.Errorf("%q is not a cited key and was read; read %q", not, got)
		}
	}
	for _, k := range keys {
		if k.Section != "S" {
			t.Errorf("%q has section %q, want S", k.Key, k.Section)
		}
	}
}

func TestCitedKeysInADescriptionNeedsAQuoteAChordOrPress(t *testing.T) {
	keys, _ := CitedKeys(help.Content{KeyBindings: []help.KeyBinding{
		{Key: "F", Description: "Follow. Press F again to stop; leave the pager with 'q'; a is not one, nor is e alone"},
	}})
	got := keyNames(keys)
	if !slices.Equal(got, []string{"F", "F", "q"}) {
		t.Errorf("keys = %q, want the binding F, the Press F of its description, then the quoted q", got)
	}
}

// toyView acts on one key, x, and advertises another, y; it cites x, y and z.
type toyView struct{ presses int }

func (m toyView) Init() tea.Cmd { return nil }
func (m toyView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok && k.String() == "x" {
		m.presses++
	}
	return m, nil
}
func (m toyView) View() tea.View { return tea.NewView("") }

func toyCheck() HelpCheck {
	return HelpCheck{States: []HelpState{{
		Name:   "toy",
		Scopes: []string{"Toy"},
		Fresh:  func(*testing.T) tea.Model { return toyView{} },
		Render: func(m tea.Model) string { return strings.Repeat("x", m.(toyView).presses) },
		Shortcuts: func(tea.Model) shortcut.Shortcuts {
			return shortcut.Shortcuts{{Key: "y", Description: "Greyed", Disabled: true}}
		},
	}}}
}

// The proof of criterion 5: a key the view neither advertises nor acts on is
// reported, and one it acts on, or advertises greyed, is not.
func TestAHelpTextCitingAPhantomKeyIsReported(t *testing.T) {
	content := help.Content{
		KeyBindings: []help.KeyBinding{{Key: "x"}, {Key: "y"}, {Key: "z"}},
		Sections:    []help.Section{{Title: "Notes", Body: "Press w to wander."}},
	}
	got := toyCheck().Phantoms(t, content)
	if len(got) != 2 {
		t.Fatalf("phantoms = %q, want exactly z and w", got)
	}
	if !strings.Contains(got[0], `"z"`) || !strings.Contains(got[1], `"w"`) {
		t.Errorf("phantoms = %q, want z first and w second", got)
	}
}

func TestAHelpTextCitingOnlyKeysTheViewActsOnPasses(t *testing.T) {
	content := help.Content{KeyBindings: []help.KeyBinding{{Key: "x (Toy)"}, {Key: "y"}}}
	if got := toyCheck().Phantoms(t, content); len(got) != 0 {
		t.Errorf("phantoms = %q, want none", got)
	}
}

func TestAnUnqualifiedScopeAndAnUndeclaredLabelAreReported(t *testing.T) {
	content := help.Content{KeyBindings: []help.KeyBinding{{Key: "x (Elsewhere)"}, {Key: "Members (Toy)"}}}
	got := toyCheck().Phantoms(t, content)
	if len(got) != 2 {
		t.Fatalf("phantoms = %q, want the unknown scope and the undeclared label", got)
	}
	check := toyCheck()
	check.NotKeys = map[string]string{"Members": "names a column"}
	if got := check.Phantoms(t, content); len(got) != 1 || !strings.Contains(got[0], "Elsewhere") {
		t.Errorf("with the label declared, phantoms = %q, want only the unknown scope", got)
	}
	check.Exempt = map[string]string{"x": "not this view's"}
	if got := check.Phantoms(t, content); len(got) != 0 {
		t.Errorf("with x exempt too, phantoms = %q, want none", got)
	}
}

func TestATypingStateDoesNotLetAPrintableKeyPassForFree(t *testing.T) {
	check := toyCheck()
	check.States[0].Typing = true
	check.States[0].Shortcuts = nil
	content := help.Content{KeyBindings: []help.KeyBinding{{Key: "x"}}}
	if got := check.Phantoms(t, content); len(got) != 1 {
		t.Errorf("phantoms = %q, want x reported: in a typing state only a shortcut counts", got)
	}
}
