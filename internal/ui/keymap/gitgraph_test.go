package keymap

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The key table of the git view is data, and these tests hold what the table
// promises: every key has a name, a meaning per level and an availability per
// row; no two keys claim the same cell; no letter is spent on a risky action;
// the document that shows the table says what the declaration says.

// gitDocPath is the document that carries the readable form of the table.
var gitDocPath = filepath.Join("..", "..", "..", "docs", "architecture", "git-graph.md")

var storyCode = regexp.MustCompile(`^GG-\d+[a-z]?$`)

// every action of the table must exist as a named constant: a view or a test
// reads the action by name, never by the text of its label.
func TestEveryActionOfTheTableIsNamed(t *testing.T) {
	want := []GitAction{
		ActOpenView, ActLeave, ActNextLevel, ActPreviousLevel, ActFilter, ActRefresh, ActHelp,
		ActFetch, ActPublish, ActShowDiff, ActShowFiles, ActCreateBranch, ActDeleteBranch, ActPruneBranches, ActSwitchBranch,
		ActTrackBranch, ActStage, ActUnstage, ActStageAll, ActCommit, ActHookOutput, ActStash, ActPop, ActDrop,
	}
	have := map[GitAction]bool{}
	for _, b := range GitBindings() {
		have[b.Action] = true
	}
	for _, a := range want {
		if strings.TrimSpace(string(a)) == "" {
			t.Errorf("an action constant has an empty name")
		}
		if !have[a] {
			t.Errorf("action %q has no binding in the table", a)
		}
	}
	if len(have) != len(want) {
		t.Errorf("the table binds %d distinct actions, the named constants are %d: an action without a constant is read by its label", len(have), len(want))
	}
}

// Every declared key has a name, a meaning per level it acts on, an owner and a
// confirmation policy; a write that asks nothing says why.
func TestEveryBindingIsFullyDeclared(t *testing.T) {
	for _, b := range GitBindings() {
		id := b.Key + " " + string(b.Action)
		if b.Key == "" || b.Action == "" {
			t.Errorf("%s: a binding needs a key and an action", id)
		}
		if strings.TrimSpace(b.Meaning) == "" {
			t.Errorf("%s: no meaning", id)
		}
		if !storyCode.MatchString(b.Story) {
			t.Errorf("%s: story %q is not a story code (GG-<n>)", id, b.Story)
		}
		if b.Scope != GitScopeWorkspaces && b.Scope != GitScopeView {
			t.Errorf("%s: scope %q is neither the workspaces list nor the view", id, b.Scope)
		}
		if !slices.Contains([]GitEffect{GitNavigate, GitRead, GitWriteLocal, GitWriteRemote}, b.Effect) {
			t.Errorf("%s: unknown effect %q", id, b.Effect)
		}
		if !slices.Contains([]GitConfirm{GitNoConfirm, GitAlwaysConfirm, GitConfirmWhenRisky, GitFormConfirms}, b.Confirm) {
			t.Errorf("%s: unknown confirmation %q", id, b.Confirm)
		}
		if b.Scope == GitScopeWorkspaces && len(b.Levels) != 0 {
			t.Errorf("%s: a workspaces key has no level", id)
		}
		if len(b.Levels) == len(GitLevels()) {
			t.Errorf("%s: lists every level; leave Levels empty for \"every level\"", id)
		}
		for _, l := range b.Levels {
			if !slices.Contains(GitLevels(), l) {
				t.Errorf("%s: unknown level %q", id, l)
			}
		}
		write := b.Effect == GitWriteLocal || b.Effect == GitWriteRemote
		if write && b.Confirm == GitNoConfirm && strings.TrimSpace(b.Why) == "" {
			t.Errorf("%s: a write with no confirmation must say why none is needed", id)
		}
		if !write && b.Confirm == GitAlwaysConfirm {
			t.Errorf("%s: a read asks for a confirmation", id)
		}
		if b.Scope == GitScopeView {
			for _, l := range b.LevelList() {
				if !slices.Contains(GitTargets(l), b.On) && b.On != GitAny {
					t.Errorf("%s: acts on %q, which level %s has not", id, b.On, l)
				}
			}
		}
	}
}

// The keys come from the vocabulary: an uppercase letter is an action that
// exists, the structural keys are the ones of Rule 111, and the only ctrl key
// is the refresh the budget keeps.
func TestEveryKeyOfTheTableComesFromTheVocabulary(t *testing.T) {
	structural := []string{"esc", "enter", "tab", "shift+tab", "/", "?", Space, Refresh}
	for _, b := range GitBindings() {
		switch {
		case len([]rune(b.Key)) == 1 && b.Key >= "A" && b.Key <= "Z":
			if !IsAction(b.Key) {
				t.Errorf("%s binds %q, which no action declares", b.Action, b.Key)
			}
		case slices.Contains(structural, b.Key):
		default:
			t.Errorf("%s binds %q: neither an action nor one of %v", b.Action, b.Key, structural)
		}
	}
	for _, g := range GitGreys() {
		if !IsAction(g.Key) && g.Key != "enter" && g.Key != Space {
			t.Errorf("a greyed key %q on %s is neither an action, enter nor space", g.Key, g.Level)
		}
	}
}

// A cell (level, key, row kind) holds at most one thing: an action or a greyed
// reason. A key that acts on "any row" leaves no room for a second action on a
// kind of row at the same level.
func TestNoTwoKeysClaimTheSameCell(t *testing.T) {
	type cell struct {
		level GitLevel
		key   string
	}
	seen := map[cell][]GitTarget{}
	add := func(l GitLevel, key string, on GitTarget, what string) {
		c := cell{l, key}
		for _, other := range seen[c] {
			if other == on || other == GitAny || on == GitAny {
				t.Errorf("level %s, key %q: %s overlaps another claim on %q", l, key, what, other)
			}
		}
		seen[c] = append(seen[c], on)
	}
	for _, b := range GitBindings() {
		if b.Scope != GitScopeView {
			continue
		}
		for _, l := range b.LevelList() {
			add(l, b.Key, b.On, string(b.Action))
		}
	}
	for _, g := range GitGreys() {
		add(g.Level, g.Key, g.On, "a greyed entry")
		if strings.TrimSpace(g.Reason) == "" {
			t.Errorf("level %s, key %q: a greyed entry without its reason", g.Level, g.Key)
		}
	}
}

// Rule 130: a key the header shows is either lit or greyed on every kind of row
// of every level, never absent. The matrix of the six action keys is whole.
func TestEveryActionKeyIsLitOrGreyedOnEveryRow(t *testing.T) {
	actionKeys := []string{Fetch, Publish, New, Delete, "enter", Space}
	covered := func(l GitLevel, key string, on GitTarget) bool {
		for _, b := range GitBindings() {
			if b.Scope == GitScopeView && b.Key == key && slices.Contains(b.LevelList(), l) && (b.On == on || b.On == GitAny) {
				return true
			}
		}
		for _, g := range GitGreys() {
			if g.Key == key && g.Level == l && (g.On == on || g.On == GitAny) {
				return true
			}
		}
		return false
	}
	for _, l := range GitLevels() {
		for _, key := range actionKeys {
			for _, on := range GitTargets(l) {
				if !covered(l, key, on) {
					t.Errorf("level %s, key %q, on %q: neither an action nor a greyed reason (Rule 130)", l, key, on)
				}
			}
		}
	}
}

// Criterion 3: the table is compared with the vocabulary, and the number of
// exceptions is announced. It is zero, and a binding whose family differs from
// the action's own would be one.
func TestTheTableHasNoException(t *testing.T) {
	if got := len(GitExceptions()); got != 0 {
		t.Errorf("the table declares %d exceptions, want 0: %v", got, GitExceptions())
	}
	for _, b := range GitBindings() {
		if !IsAction(b.Key) {
			continue
		}
		want, ok := actionFamily[b.Key]
		if !ok {
			t.Errorf("%s: action %q has no family in the table", b.Action, b.Key)
			continue
		}
		if b.Family != want {
			t.Errorf("%s on %q: family %q, the vocabulary's %q is %q — that is an exception to declare, not a binding",
				b.Action, b.Key, b.Family, b.Key, want)
		}
	}
}

// Criterion 5: Z is the push, it is the generic action Publish, it takes one of
// the two last free letters and the one that remains is never used for a write.
func TestPublishSpendsOneOfTheTwoLastLetters(t *testing.T) {
	if Publish != "Z" {
		t.Fatalf("Publish is %q, want Z", Publish)
	}
	if !IsAction(Publish) {
		t.Error("Publish is not in the action vocabulary")
	}
	if got := Free(); !slices.Equal(got, []string{"Q"}) {
		t.Errorf("free letters = %v, want [Q]: Z left the list, one letter remains", got)
	}
	for _, b := range GitBindings() {
		if b.Key == "Q" {
			t.Errorf("%s binds Q: it neighbours q (quit), no write may use it", b.Action)
		}
	}
	for _, r := range GitReserved() {
		if r.Key == "Q" {
			t.Errorf("reserved action %q proposes Q", r.Action)
		}
	}
	var publish []GitBinding
	for _, b := range GitBindings() {
		if b.Key == Publish {
			publish = append(publish, b)
		}
	}
	if len(publish) != 1 || publish[0].Action != ActPublish || publish[0].Confirm != GitAlwaysConfirm || publish[0].Effect != GitWriteRemote {
		t.Errorf("Z must be one binding, a remote write that always asks: %+v", publish)
	}
}

// Criterion 5, second half: the risky switch and the pop go through a
// confirmation on enter, and no capital letter is spent for them.
func TestRiskyActionsOnEnterAskAndSpendNoLetter(t *testing.T) {
	for _, tc := range []struct {
		action  GitAction
		confirm GitConfirm
	}{
		{ActSwitchBranch, GitConfirmWhenRisky},
		{ActTrackBranch, GitConfirmWhenRisky},
		{ActPop, GitAlwaysConfirm},
	} {
		var found bool
		for _, b := range GitBindings() {
			if b.Action != tc.action {
				continue
			}
			found = true
			if b.Key != "enter" {
				t.Errorf("%s is on %q, want enter", tc.action, b.Key)
			}
			if b.Confirm != tc.confirm {
				t.Errorf("%s confirms %q, want %q", tc.action, b.Confirm, tc.confirm)
			}
			if b.Effect != GitWriteLocal {
				t.Errorf("%s is %q, want a local write", tc.action, b.Effect)
			}
		}
		if !found {
			t.Errorf("no binding for %s", tc.action)
		}
	}
	if got := len(Actions()); got != 25 {
		t.Errorf("the vocabulary has %d actions, want 25: Publish is the only capital the table adds", got)
	}
}

// A write that destroys or reaches a remote always asks: every delete-family
// binding, the stash, staging everything, and every remote write. The remote
// write is Publish alone, so no other key reaches a remote.
func TestDestructiveWritesAlwaysAsk(t *testing.T) {
	var deletes, remote int
	for _, b := range GitBindings() {
		if b.Family == "delete" {
			deletes++
		}
		if b.Effect == GitWriteRemote {
			remote++
			if b.Key != Publish {
				t.Errorf("%s on %q reaches a remote; only Publish may", b.Action, b.Key)
			}
		}
		mustAsk := b.Family == "delete" || b.Family == "prune" || b.Action == ActStash || b.Action == ActStageAll || b.Effect == GitWriteRemote
		if mustAsk && b.Confirm != GitAlwaysConfirm {
			t.Errorf("%s on %q confirms %q, want %q", b.Action, b.Key, b.Confirm, GitAlwaysConfirm)
		}
	}
	if deletes < 2 || remote != 1 {
		t.Errorf("the detector sees %d delete bindings and %d remote writes, want at least 2 and exactly 1", deletes, remote)
	}
}

// Criterion 6: F is one key and one action in ws and in the view, and there is
// no pull key.
func TestFetchIsTheSameKeyAndTheSameActionInWorkspacesAndTheView(t *testing.T) {
	var fetch []GitBinding
	for _, b := range GitBindings() {
		if b.Key == Fetch {
			fetch = append(fetch, b)
		}
		if strings.Contains(strings.ToLower(string(b.Action)), "pull") || b.Key == Get {
			t.Errorf("%s on %q: the table has no pull key, F fetches and fast-forwards", b.Action, b.Key)
		}
	}
	if len(fetch) != 1 || fetch[0].Action != ActFetch || len(fetch[0].Levels) != 0 {
		t.Fatalf("F must be one binding for every level: %+v", fetch)
	}
	if !strings.Contains(fetch[0].Meaning, "fast-forward") || !strings.Contains(fetch[0].Meaning, "same") {
		t.Errorf("the meaning of F must say fetch then fast-forward, the same as ws: %q", fetch[0].Meaning)
	}
	boundInWorkspaces := false
	for _, c := range keySwitchClauses(t) {
		if strings.Contains(c.where, "ui/workspaces/") && slices.Contains(c.keys, Fetch) {
			boundInWorkspaces = true
		}
	}
	if !boundInWorkspaces {
		t.Error("ws no longer binds F: the claim that the view shares its key is stale")
	}
}

// Criterion 2: one entry key, the other kept as the fallback, and neither is
// taken by the view's own keys.
func TestOneEntryKeyAndOneFallback(t *testing.T) {
	key, fallback := GitEntry()
	if key != Jump {
		t.Errorf("entry key = %q, want J (Jump)", key)
	}
	if fallback != Logs {
		t.Errorf("fallback = %q, want L (Logs)", fallback)
	}
	entry := 0
	for _, b := range GitBindings() {
		if b.Scope == GitScopeWorkspaces {
			entry++
			if b.Key != key || b.Action != ActOpenView {
				t.Errorf("the workspaces key is %q %s, want %q %s", b.Key, b.Action, key, ActOpenView)
			}
		}
		if b.Scope == GitScopeView && (b.Key == key || b.Key == fallback) {
			t.Errorf("the view binds %q (%s): the entry and its fallback belong to ws", b.Key, b.Action)
		}
	}
	if entry != 1 {
		t.Errorf("%d workspaces keys, want exactly the entry", entry)
	}
}

// What the table reserves is not active: not in the bindings, not in the help,
// not declared as a toggle, and it collides with nothing the view binds.
func TestReservedActionsAreNotActive(t *testing.T) {
	reserved := GitReserved()
	wantActions := []string{"Copy the SHA", "Open a terminal on the repository", "Open the repository in the IDE", "Current branch or all references"}
	var got []string
	for _, r := range reserved {
		got = append(got, r.Action)
		if strings.TrimSpace(r.Why) == "" || strings.TrimSpace(r.Needs) == "" {
			t.Errorf("reserved %q must say why it is not delivered and what delivering it needs", r.Action)
		}
		if len(r.Levels) == len(GitLevels()) {
			t.Errorf("reserved %q lists every level; leave Levels empty for \"every level\"", r.Action)
		}
		for _, l := range r.LevelList() {
			for _, b := range GitBindings() {
				if b.Scope == GitScopeView && b.Key == r.Key && slices.Contains(b.LevelList(), l) {
					t.Errorf("reserved %q on %q collides with %s at level %s", r.Action, r.Key, b.Action, l)
				}
			}
			if slices.Contains(GitHelpKeys(l), r.Key) {
				t.Errorf("the help of level %s would cite the reserved key %q", l, r.Key)
			}
		}
	}
	sort.Strings(got)
	sort.Strings(wantActions)
	if !slices.Equal(got, wantActions) {
		t.Errorf("reserved actions = %v, want %v", got, wantActions)
	}
	for _, r := range reserved {
		if strings.ToLower(r.Key) == r.Key {
			for _, s := range LocalToggles() {
				if slices.Contains(s.Keys, r.Key) && strings.Contains(s.Path, "gitgraph") {
					t.Errorf("%q is reserved yet declared as a toggle on %s", r.Key, s.Name)
				}
			}
			if _, ok := SurfaceFor(filepath.Join("internal", "ui", "gitgraph", "graph.go")); ok {
				t.Error("the git view has a surface before any lowercase key is delivered: it is entitled to no lowercase letter until a story declares one")
			}
		}
	}
}

// Rule 114: the help of a level cites only keys the level binds or greys; the
// view's own help reads this list.
func TestTheHelpKeysOfALevelAreTheKeysItBinds(t *testing.T) {
	for _, l := range GitLevels() {
		keys := GitHelpKeys(l)
		if len(keys) == 0 {
			t.Errorf("level %s has no help keys", l)
		}
		for _, must := range []string{Fetch, Publish, "esc", "tab", "/", "?", Refresh} {
			if !slices.Contains(keys, must) {
				t.Errorf("level %s: help keys %v lack %q", l, keys, must)
			}
		}
		if slices.Contains(keys, Jump) {
			t.Errorf("level %s cites J, which is the key of ws", l)
		}
		seen := map[string]bool{}
		for _, k := range keys {
			if seen[k] {
				t.Errorf("level %s cites %q twice", l, k)
			}
			seen[k] = true
		}
	}
	graph := GitHelpKeys(GitGraph)
	if slices.Contains(graph, Delete) && !greysEverywhere(GitGraph, Delete) {
		t.Error("D is cited at Graph without being greyed there")
	}
}

func greysEverywhere(l GitLevel, key string) bool {
	for _, g := range GitGreys() {
		if g.Level == l && g.Key == key && g.On == GitAny {
			return true
		}
	}
	return false
}

// --- the document ---

// docCells is one row of a table of the key-table section, cell by cell.
type docCells []string

func keyTableSection(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(gitDocPath)
	if err != nil {
		t.Fatalf("read %s: %v", gitDocPath, err)
	}
	text := string(raw)
	start := strings.Index(text, "\n## Key table")
	if start < 0 {
		t.Fatal("docs/architecture/git-graph.md has no \"## Key table\" section")
	}
	rest := text[start+1:]
	if end := strings.Index(rest[len("## Key table"):], "\n## "); end >= 0 {
		rest = rest[:len("## Key table")+end]
	}
	return rest
}

// docTables returns, per "### heading", the cells of every table row; the first
// cell is read without its backticks.
func docTables(section string) map[string][]docCells {
	out := map[string][]docCells{}
	heading := ""
	for _, line := range strings.Split(section, "\n") {
		if h, ok := strings.CutPrefix(line, "### "); ok {
			heading = strings.TrimSpace(h)
			continue
		}
		if heading == "" || !strings.HasPrefix(line, "| `") {
			continue
		}
		raw := strings.Split(strings.Trim(line, "| "), "|")
		row := make(docCells, len(raw))
		for i, c := range raw {
			row[i] = strings.TrimSpace(c)
		}
		row[0] = strings.Trim(row[0], "`")
		out[heading] = append(out[heading], row)
	}
	return out
}

func sortCells(rows []docCells) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = strings.Join(r, " | ")
	}
	sort.Strings(out)
	return out
}

func bindingCells(b GitBinding) docCells {
	confirm := string(b.Confirm)
	if b.Why != "" {
		confirm += " — " + b.Why
	}
	return docCells{b.Key, string(b.On), string(b.Action), b.Meaning, string(b.Effect), confirm, b.When, b.Story}
}

func greyCells(g GitGrey) docCells {
	return docCells{g.Key, string(g.On), "Greyed", "—", "—", "—", g.Reason, g.Story}
}

// The document and the declaration say the same thing, cell for cell, so the
// readable table cannot drift from the one the tests check.
func TestTheDocumentShowsTheDeclaredTable(t *testing.T) {
	tables := docTables(keyTableSection(t))

	want := map[string][]docCells{}
	for _, b := range GitBindings() {
		switch {
		case b.Scope == GitScopeWorkspaces:
			want["Workspaces"] = append(want["Workspaces"], bindingCells(b))
		case len(b.Levels) == 0:
			want["Every level"] = append(want["Every level"], bindingCells(b))
		default:
			for _, l := range b.Levels {
				want[string(l)] = append(want[string(l)], bindingCells(b))
			}
		}
	}
	for _, g := range GitGreys() {
		want[string(g.Level)] = append(want[string(g.Level)], greyCells(g))
	}
	for heading, rows := range want {
		got, wantRows := sortCells(tables[heading]), sortCells(rows)
		if !slices.Equal(got, wantRows) {
			t.Errorf("section %q of the document differs from the declaration.\n document:\n  %s\n declared:\n  %s",
				heading, strings.Join(got, "\n  "), strings.Join(wantRows, "\n  "))
		}
	}
	for heading := range tables {
		if _, ok := want[heading]; !ok && heading != "Reserved, not delivered" {
			t.Errorf("the document has a table under %q that the declaration does not know", heading)
		}
	}

	var reserved []docCells
	for _, r := range GitReserved() {
		levels := "every level"
		if len(r.Levels) > 0 {
			parts := make([]string, len(r.Levels))
			for i, l := range r.Levels {
				parts[i] = string(l)
			}
			levels = strings.Join(parts, ", ")
		}
		reserved = append(reserved, docCells{r.Key, levels, r.Action, r.Why, r.Needs})
	}
	got, wantRows := sortCells(tables["Reserved, not delivered"]), sortCells(reserved)
	if !slices.Equal(got, wantRows) {
		t.Errorf("the reserved table differs.\n document:\n  %s\n declared:\n  %s",
			strings.Join(got, "\n  "), strings.Join(wantRows, "\n  "))
	}
}

// The section announces its exception count and the letters that are left, and
// it keeps the vocabulary of the project: no pointer to working notes.
func TestTheDocumentSaysWhatTheCriteriaAskFor(t *testing.T) {
	section := keyTableSection(t)
	for _, phrase := range []string{
		"0 exceptions",
		"`Z`",
		"`Q`",
		"no separate pull key",
		"`J`",
		"`L`",
	} {
		if !strings.Contains(section, phrase) {
			t.Errorf("the key table does not say %q", phrase)
		}
	}
	lower := strings.ToLower(section)
	for _, banned := range []string{".claude/plans", "docs/product", "scratchpad", " plan ", "step ", "pr #"} {
		if strings.Contains(lower, banned) {
			t.Errorf("the key table refers to %q, which is not a source the project keeps", banned)
		}
	}
}
