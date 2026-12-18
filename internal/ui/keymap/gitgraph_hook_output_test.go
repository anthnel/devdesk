package keymap

import (
	"slices"
	"strings"
	"testing"
)

// GG-33a (DEVDESK-935, D243), step 8: the output the hooks of a commit printed is shown in the viewer by a key of the Changes
// level. The story asked for `L`, and `L` is the fallback key of the entry of the view in ws (TestOneEntryKeyAndOneFallback:
// "neither is taken by the view's own keys"), so the key is the vocabulary's Pager, `V`, which the git view does not bind and
// which means "look at this in the pager" everywhere it is bound (the containers' log, the templates' preview).

// What the key is in the table: one read at the Changes level, nothing confirmed, nothing written, its own reason greyed.
func TestTheHookOutputActionIsAReadOnTheChangesLevel(t *testing.T) {
	var found []GitBinding
	for _, b := range GitBindings() {
		if b.Action == ActHookOutput {
			found = append(found, b)
		}
	}
	if len(found) != 1 {
		t.Fatalf("the table binds %d rows for %q, want exactly one", len(found), ActHookOutput)
	}
	b := found[0]
	if b.Key != Pager {
		t.Errorf("the key is %q, want %q (L is the fallback entry key of ws, N is the commit, so the free key that means to look at is V)", b.Key, Pager)
	}
	if b.Scope != GitScopeView || !slices.Equal(b.Levels, []GitLevel{GitChanges}) || b.On != GitAny {
		t.Errorf("scope %q levels %v on %q, want the view's Changes level on any row", b.Scope, b.Levels, b.On)
	}
	if b.Effect != GitRead || b.Confirm != GitNoConfirm {
		t.Errorf("effect %q confirm %q: showing what a hook printed is a read that asks nothing", b.Effect, b.Confirm)
	}
	if b.Story != "GG-33a" {
		t.Errorf("story %q, want GG-33a", b.Story)
	}
	if !IsAction(b.Key) {
		t.Errorf("%q is not a letter of the vocabulary", b.Key)
	}
	if !strings.Contains(strings.ToLower(b.Meaning), "output") || !strings.Contains(strings.ToLower(b.Meaning), "hook") {
		t.Errorf("the meaning %q does not say what the key shows", b.Meaning)
	}
	if !strings.Contains(b.When, GitReasonNoHookOutput) {
		t.Errorf("the greyed state of the key is not described: when = %q, want it to hold %q", b.When, GitReasonNoHookOutput)
	}
	if GitReasonNoHookOutput != "No hook output yet" {
		t.Errorf("the reason is %q", GitReasonNoHookOutput)
	}
}

// The table has no key that skips what a commit runs: not a second commit action, not a word of a shortcut around the hooks
// or the checks in any row, and nothing that writes next to the one commit key N. (The static guard of the sources of the view
// is the story's step 9, TestNoKeySkipsTheHooks.)
func TestTheKeyTableHasNoActionThatSkipsTheHooks(t *testing.T) {
	banned := []string{"no-verify", "--no-verify", "skip the hook", "skip hook", "skips the hook", "skips hook", "without hook", "without the hook",
		"bypass", "ignore the hook", "disable the hook", "hooks off", "hooks are off", "run no hook"}
	commits := 0
	for _, b := range GitBindings() {
		text := strings.ToLower(string(b.Action) + " | " + b.Meaning + " | " + b.When + " | " + b.Why)
		for _, word := range banned {
			if strings.Contains(text, word) {
				t.Errorf("%s on %q: %q is a way round the hooks", b.Action, b.Key, word)
			}
		}
		if strings.Contains(strings.ToLower(string(b.Action)), "commit") && b.Effect != GitRead {
			commits++
			if b.Action != ActCommit || b.Key != New || len(b.Levels) != 1 || b.Levels[0] != GitChanges {
				t.Errorf("%s on %q at %v writes a commit besides N at the Changes level", b.Action, b.Key, b.Levels)
			}
		}
	}
	if commits != 1 {
		t.Errorf("%d rows commit, want exactly the form of N", commits)
	}
	// the one new row is a read: nothing in it can start git with an option
	rows := 0
	for _, b := range GitBindings() {
		if b.Action != ActHookOutput {
			continue
		}
		rows++
		if b.Effect != GitRead {
			t.Errorf("%s is a %s: showing the output of a hook writes nothing", b.Action, b.Effect)
		}
	}
	if rows != 1 {
		t.Errorf("%d rows show the output of the hooks, want one", rows)
	}
	// and no other key of the Changes level was given the commit's letter in another form
	for _, b := range GitBindings() {
		if b.Key == New && b.Action == ActHookOutput {
			t.Errorf("N shows the output of the hooks: it is the commit's key")
		}
	}
}
