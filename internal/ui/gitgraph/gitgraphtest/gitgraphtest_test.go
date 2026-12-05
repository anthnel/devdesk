package gitgraphtest

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// answering is a stand-in for the view of a level: it answers exactly the keys the table gives
// that level, the way the real view will, so the check can be run against a help of a known
// shape. A command is its way of showing that a key did something.
type answering struct{ keys []string }

func (a answering) Init() tea.Cmd { return nil }

func (a answering) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok && slices.Contains(a.keys, k.String()) {
		return a, func() tea.Msg { return nil }
	}
	return a, nil
}

func (a answering) View() tea.View { return tea.NewView("") }

func checkFor(l keymap.GitLevel) testutil.HelpCheck {
	return testutil.HelpCheck{States: []testutil.HelpState{{
		Name:   "level",
		Fresh:  func(*testing.T) tea.Model { return answering{keys: keymap.GitHelpKeys(l)} },
		Render: func(tea.Model) string { return "" },
	}}}
}

func generated(l keymap.GitLevel) help.Content {
	return help.Content{
		Title:       "Git",
		Description: "The git view.",
		KeyBindings: gitgraph.HelpBindings(l),
		Sections:    []help.Section{gitgraph.RefusalsHelpSection()},
	}
}

func TestAHelpBuiltFromTheTablePassesAtEveryLevel(t *testing.T) {
	for _, l := range keymap.GitLevels() {
		t.Run(string(l), func(t *testing.T) {
			if p := Problems(t, l, generated(l), checkFor(l)); len(p) != 0 {
				t.Errorf("problems: %v", p)
			}
			AssertHelp(t, l, generated(l), checkFor(l))
		})
	}
}

func TestTheCheckSaysWhatIsWrongWithAHelp(t *testing.T) {
	l := keymap.GitBranches
	tests := []struct {
		name   string
		mutate func(c *help.Content)
		want   string
	}{
		{"a key nobody binds", func(c *help.Content) {
			c.KeyBindings = append(c.KeyBindings, help.KeyBinding{Key: "Q", Description: "Quit it all"})
		}, `"Q"`},
		{"the key of ws", func(c *help.Content) {
			c.KeyBindings = append(c.KeyBindings, help.KeyBinding{Key: "J", Description: "Open the git view"})
		}, `"J", which is the key of ws`},
		{"a key of another level", func(c *help.Content) {
			c.KeyBindings = append(c.KeyBindings, help.KeyBinding{Key: "ctrl+y", Description: "Copy it"})
		}, `"ctrl+y"`},
		{"a key cited in prose that nothing answers", func(c *help.Content) {
			c.Description = "Press 'x' to do something."
		}, `"x"`},
		{"an action that is missing", func(c *help.Content) {
			c.KeyBindings = slices.DeleteFunc(c.KeyBindings, func(kb help.KeyBinding) bool {
				return strings.HasPrefix(kb.Description, string(keymap.ActDeleteBranch))
			})
		}, string(keymap.ActDeleteBranch)},
		{"a key that loses its action name", func(c *help.Content) {
			for i := range c.KeyBindings {
				c.KeyBindings[i].Description = strings.ReplaceAll(c.KeyBindings[i].Description, string(keymap.ActCreateBranch), "Make one")
			}
		}, string(keymap.ActCreateBranch)},
		{"a greyed key with no reason", func(c *help.Content) {
			for i := range c.KeyBindings {
				c.KeyBindings[i].Description = strings.ReplaceAll(c.KeyBindings[i].Description, keymap.GitReasonTagNotDeletable, "Not here")
			}
		}, keymap.GitReasonTagNotDeletable},
		{"a bound key whose label went missing", func(c *help.Content) {
			for i := range c.KeyBindings {
				if strings.HasPrefix(c.KeyBindings[i].Description, string(keymap.ActCreateBranch)) {
					c.KeyBindings[i].Key = ""
				}
			}
		}, `does not cite "N"`},
		{"a greyed key whose label went missing", func(c *help.Content) {
			for i := range c.KeyBindings {
				if c.KeyBindings[i].Key == "space" {
					c.KeyBindings[i].Key = ""
				}
			}
		}, `does not cite "space", which is greyed`},
		{"a greyed key that is not cited at all", func(c *help.Content) {
			c.KeyBindings = slices.DeleteFunc(c.KeyBindings, func(kb help.KeyBinding) bool {
				return kb.Key == "space"
			})
		}, `"space"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := generated(l)
			c.KeyBindings = slices.Clone(c.KeyBindings)
			tc.mutate(&c)
			problems := Problems(t, l, c, checkFor(l))
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, tc.want) }) {
				t.Errorf("no problem mentions %s: %v", tc.want, problems)
			}
		})
	}
}

// The keys are tried in the view: a key the table gives the level and the view does not answer
// is a phantom, whatever the table says.
func TestAKeyTheViewDoesNotAnswerIsAPhantom(t *testing.T) {
	l := keymap.GitBranches
	check := testutil.HelpCheck{States: []testutil.HelpState{{
		Name:   "deaf",
		Fresh:  func(*testing.T) tea.Model { return answering{} },
		Render: func(tea.Model) string { return "" },
	}}}
	problems := Problems(t, l, generated(l), check)
	if len(problems) == 0 {
		t.Fatal("a view that answers nothing passes")
	}
	if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, "does not act on") }) {
		t.Errorf("no problem says the view does not act: %v", problems)
	}
}

// A key that a level binds is not a phantom, but a help that cites it for another level is.
func TestAKeyOfAnotherLevelIsNotCitedHere(t *testing.T) {
	c := generated(keymap.GitGraph)
	c.KeyBindings = append(slices.Clone(c.KeyBindings), help.KeyBinding{Key: "Y", Description: "Copy the SHA"})
	if p := Problems(t, keymap.GitGraph, c, checkFor(keymap.GitGraph)); len(p) == 0 {
		t.Error("Y is reserved and no level binds it, and the check does not say so")
	}
}

// --- the helper never enters the binary ---

const gitgraphtestPath = "github.com/anthnel/devdesk/internal/ui/gitgraph/gitgraphtest"

// Only _test.go files import this package: it imports "testing". It reads every .go file of the
// module, imports only, and names file and line.
func TestOnlyTestsImportTheGitGraphTestHelper(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	files := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if p != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "docs-site" || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		files++
		if strings.HasSuffix(p, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		af, err := parser.ParseFile(fset, p, src, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range af.Imports {
			if path, _ := strconv.Unquote(imp.Path.Value); path == gitgraphtestPath {
				t.Errorf("%s:%d imports the test helper of the git view from non-test code", p, fset.Position(imp.Pos()).Line)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 200 {
		t.Errorf("the walk read %d files: wrong root", files)
	}
}
