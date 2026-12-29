package testutil

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// GG-43: shift with a named key, for the half-width sideways scroll of a diff.
func TestKeyBuildsAShiftedNamedKey(t *testing.T) {
	for _, tc := range []struct {
		name string
		code rune
	}{{"shift+left", tea.KeyLeft}, {"shift+right", tea.KeyRight}, {"shift+tab", tea.KeyTab}} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("Key(%q) panicked: %v", tc.name, r)
				}
			}()
			got := Key(tc.name)
			if want := (tea.KeyPressMsg{Code: tc.code, Mod: tea.ModShift}); got != want {
				t.Errorf("Key(%q) = %#v, want %#v", tc.name, got, want)
			}
			if got.String() != tc.name {
				t.Errorf("String() = %q, want %q", got.String(), tc.name)
			}
		})
	}
}

func TestKeyPanicsOnAShiftedUnknownName(t *testing.T) {
	for _, name := range []string{"shift+foo", "shift+", "shift+y"} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("Key(%q) did not panic", name)
				}
			}()
			Key(name)
		})
	}
}
