package gitgraph

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// Rule 114: a help cites only keys the level binds. The help of a level can be built from the
// table, and what it cites is then bound by construction; a view that writes its own help is
// held to the same by gitgraphtest.
func TestTheHelpBindingsOfALevelAreTheKeysItBindsOrGreys(t *testing.T) {
	for _, l := range keymap.GitLevels() {
		var got []string
		for _, kb := range HelpBindings(l) {
			if kb.Description == "" {
				t.Errorf("level %s: %q has no description", l, kb.Key)
			}
			if r := []rune(kb.Description)[0]; r < 'A' || r > 'Z' {
				t.Errorf("level %s: %q starts with a lower-case letter (Rule 137)", l, kb.Description)
			}
			got = append(got, kb.Key)
		}
		allowed := keymap.GitHelpKeys(l)
		for _, k := range got {
			found := false
			for _, a := range allowed {
				found = found || a == k
			}
			if !found {
				t.Errorf("level %s cites %q, which is not in GitHelpKeys %v", l, k, allowed)
			}
		}
		for _, a := range allowed {
			found := false
			for _, k := range got {
				found = found || a == k
			}
			if !found {
				t.Errorf("level %s: the key %q is bound or greyed and the help does not cite it", l, a)
			}
		}
	}
}

func TestEveryBindingAndEveryGreyOfALevelIsInItsHelp(t *testing.T) {
	for _, l := range keymap.GitLevels() {
		text := helpText(HelpBindings(l))
		for _, b := range keymap.GitBindings() {
			if b.Scope != keymap.GitScopeView || !levelListed(b.LevelList(), l) {
				continue
			}
			if !strings.Contains(text, string(b.Action)) {
				t.Errorf("level %s: the action %q is not in the help", l, b.Action)
			}
		}
		for _, g := range keymap.GitGreys() {
			if g.Level == l && !strings.Contains(text, g.Reason) {
				t.Errorf("level %s: the reason %q of %s is not in the help", l, g.Reason, g.Key)
			}
		}
	}
}

func TestTheHelpDoesNotCiteTheKeyOfWs(t *testing.T) {
	for _, l := range keymap.GitLevels() {
		for _, kb := range HelpBindings(l) {
			if kb.Key == keymap.Jump {
				t.Errorf("level %s cites %s, the key of ws", l, kb.Key)
			}
		}
	}
}

func TestTheRefusalsSectionListsTheFixedReasonsAndNamesNoKey(t *testing.T) {
	s := RefusalsHelpSection()
	if s.Title == "" || s.Body == "" {
		t.Fatalf("empty section: %+v", s)
	}
	for _, want := range []string{ReasonGitAbsent.Text, ReasonNotARepository.Text, ReasonWritesNeedLinux.Text, ReasonHeadDetached.Text, ReasonNoUpstream.Text} {
		if !strings.Contains(s.Body, want) {
			t.Errorf("the section lacks %q", want)
		}
	}
	// A section body that names a key is a key the help must answer for.
	cited, _ := testutil.CitedKeys(help.Content{Sections: []help.Section{s}})
	if len(cited) != 0 {
		t.Errorf("the section cites keys: %+v", cited)
	}
	for _, e := range Entries() {
		if e.Scope == ScopeCell {
			continue
		}
		if e.Level != components.LevelWarning && strings.Contains(s.Body, e.Sample().Text) {
			t.Errorf("%s: a notice or an error is not a reason a key is greyed", e.Code)
		}
	}
}

func helpText(bs []help.KeyBinding) string {
	var b strings.Builder
	for _, kb := range bs {
		b.WriteString(kb.Key + " " + kb.Description + "\n")
	}
	return b.String()
}

// A level's help holds its own bindings and its own greyed cells, and nothing of the others.
func TestTheHelpOfALevelHoldsOnlyItsOwnRows(t *testing.T) {
	for _, l := range keymap.GitLevels() {
		bound, greyed := 0, 0
		for _, b := range keymap.GitBindings() {
			if b.Scope == keymap.GitScopeView && levelListed(b.LevelList(), l) {
				bound++
			}
		}
		for _, g := range keymap.GitGreys() {
			if g.Level == l {
				greyed++
			}
		}
		gotGreyed := 0
		for _, kb := range HelpBindings(l) {
			if strings.HasPrefix(kb.Description, "Greyed on ") {
				gotGreyed++
			}
		}
		if got := len(HelpBindings(l)); got != bound+greyed {
			t.Errorf("level %s: %d lines, want %d bindings and %d greyed cells", l, got, bound, greyed)
		}
		if gotGreyed != greyed {
			t.Errorf("level %s: %d greyed lines, want %d", l, gotGreyed, greyed)
		}
	}
}
