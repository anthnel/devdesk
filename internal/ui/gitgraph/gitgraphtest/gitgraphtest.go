// Package gitgraphtest is the model test of the help of a level of the git view (Rule 114).
// A level's test builds the model of the view in each state a key of the level can be tried
// in, hands over the help it returns, and calls AssertHelp:
//
//	check := testutil.HelpCheck{States: []testutil.HelpState{...}}
//	gitgraphtest.AssertHelp(t, keymap.GitBranches, m.GetHelpContent(), check)
//
// It holds the help to two things. What it cites is bound: every key it names is one the
// level binds or greys in the key table (internal/ui/keymap) and one the view acts on when it
// is sent (testutil.HelpCheck). What the table declares is there: every action of the level
// with its key, and every greyed cell with its key and its reason. The condition of an action
// that the table words in prose is the story's own sentence and is not compared; the fixed
// reasons are.
//
// Only _test.go files import it (it imports "testing").
package gitgraphtest

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// Problems returns one sentence per way the help breaks the rule at the level; empty means it
// is whole and cites only bound keys.
func Problems(t *testing.T, l keymap.GitLevel, c help.Content, check testutil.HelpCheck) []string {
	t.Helper()
	problems := check.Phantoms(t, c)

	allowed := keymap.GitHelpKeys(l)
	cited, _ := testutil.CitedKeys(c)
	citedKeys := map[string]bool{}
	for _, k := range cited {
		citedKeys[k.Key] = true
		if slices.Contains(allowed, k.Key) {
			continue
		}
		if k.Key == keymap.Jump {
			problems = append(problems, fmt.Sprintf("%s cites %q, which is the key of ws and not the view's", k.Source, k.Key))
			continue
		}
		problems = append(problems, fmt.Sprintf("%s cites %q, which level %s neither binds nor greys", k.Source, k.Key, l))
	}

	text := strings.ToLower(contentText(c))
	for _, b := range keymap.GitBindings() {
		if b.Scope != keymap.GitScopeView || !slices.Contains(b.LevelList(), l) {
			continue
		}
		if !citedKeys[b.Key] {
			problems = append(problems, fmt.Sprintf("level %s: the help does not cite %q, which is %q", l, b.Key, b.Action))
		}
		if !strings.Contains(text, strings.ToLower(string(b.Action))) {
			problems = append(problems, fmt.Sprintf("level %s: the help does not name the action %q of %q", l, b.Action, b.Key))
		}
	}
	for _, g := range keymap.GitGreys() {
		if g.Level != l {
			continue
		}
		if !citedKeys[g.Key] {
			problems = append(problems, fmt.Sprintf("level %s: the help does not cite %q, which is greyed on %s", l, g.Key, g.On))
		}
		if !strings.Contains(contentText(c), g.Reason) {
			problems = append(problems, fmt.Sprintf("level %s: the help does not give the reason %q of %q on %s", l, g.Reason, g.Key, g.On))
		}
	}
	return problems
}

// AssertHelp fails the test once per problem.
func AssertHelp(t *testing.T, l keymap.GitLevel, c help.Content, check testutil.HelpCheck) {
	t.Helper()
	for _, p := range Problems(t, l, c, check) {
		t.Error(p)
	}
}

// contentText is everything a reader of the help can read.
func contentText(c help.Content) string {
	var b strings.Builder
	b.WriteString(c.Title + "\n" + c.Description + "\n")
	for _, kb := range c.KeyBindings {
		b.WriteString(kb.Key + " " + kb.Description + "\n")
	}
	for _, s := range c.Sections {
		b.WriteString(s.Title + "\n" + s.Body + "\n")
	}
	return b.String()
}
