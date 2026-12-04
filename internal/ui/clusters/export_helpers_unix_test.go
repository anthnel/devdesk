//go:build unix

package clusters

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// The helpers only the tests that build for unix call: kept out of export_helpers_test.go so that no build
// leaves one of them unused.

// tryPicking opens the choice of Y and picks with keys, and says whether the choice opened. It never ends the
// test, so a goroutine may call it: a test that waits for it with a time limit fails on the limit's message
// when the choice never opens.
func tryPicking(t testing.TB, m Model, keys ...string) (Model, bool) {
	t.Helper()
	opened, _ := press(t, m, "Y")
	if !choiceIsOpen(opened) {
		return opened, false
	}
	next, _ := answerChoice(t, opened, keys...)
	return next, true
}

// pressYAdd opens the choice of Y, picks "Add to KUBECONFIG" and delivers the copy.
func pressYAdd(t testing.TB, m Model) (Model, []tea.Msg) {
	t.Helper()
	return answerChoice(t, yOpensChoice(t, m), keysAdd...)
}
