package viewer

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-32 (DEVDESK-830), Rule 114: the help of the viewer names only keys the viewer acts on.
//
//   - criterion 1 (the viewer's side of it): F follows and V opens the pager, where the
//     "Reload and follow" section said ctrl+f and e;
//   - criterion 4: the aliases →/l and ←/h (and ↑/k, ↓/j) are cited only if the viewer acts on
//     them, which is checked by sending them;
//   - criterion 5: every key the help cites is advertised by GetShortcuts or does something
//     when sent to the viewer, on the kind of document the help says it works on.

// pathedSource is a document backed by a file on disk: it unlocks O.
type pathedSource struct{ fakeSource }

func (pathedSource) Path() string { return "/tmp/Dockerfile" }

func screenOf(m Model) string { return m.Render() + "\n" + m.RenderFooter(80) }

func viewerState(name string, build func(t *testing.T) Model) testutil.HelpState {
	return testutil.HelpState{
		Name:      name,
		Scopes:    []string{name},
		Fresh:     func(t *testing.T) tea.Model { return build(t) },
		Render:    func(m tea.Model) string { return screenOf(m.(Model)) },
		Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
	}
}

// Every kind of document the help talks about: the tree and the text of a JSON document, a
// container log (verbosity, timestamps, follow, pager), a maskable inspect and a file.
func viewerHelpCheck() testutil.HelpCheck {
	return testutil.HelpCheck{
		States: []testutil.HelpState{
			viewerState("tree", func(t *testing.T) Model { return jsonModel(t) }),
			viewerState("text", func(t *testing.T) Model { return feed(t, jsonModel(t), testutil.Key("f")) }),
			viewerState("long text", func(t *testing.T) Model {
				// Longer than the pane, scrolled once: both arrows have somewhere to go.
				lines := make([]string, 120)
				for i := range lines {
					lines[i] = "line " + strings.Repeat("x", i%7)
				}
				m := open(t, fakeSource{name: "notes.txt", kind: "plain", content: strings.Join(lines, "\n")})
				return feed(t, m, testutil.Key("down"), testutil.Key("down"), testutil.Key("down"))
			}),
			viewerState("log", func(t *testing.T) Model {
				return logModel(t, "INFO started\nWARN slow\nERROR boom\n")
			}),
			viewerState("inspect", func(t *testing.T) Model {
				return open(t, maskableSource{fakeSource: fakeSource{name: "inspect · web", content: maskFixture}})
			}),
			// A diff, in one column and in two: d is cited by the help and must act in both.
			viewerState("diff, one column", func(t *testing.T) Model { return diffModel(t, sideBySide, 100) }),
			viewerState("diff, two columns", func(t *testing.T) Model { return diffModel(t, sideBySide, 150) }),
			// A diff of the git view reads both ways: a is cited by the help and must act on each.
			viewerState("diff, whole file", func(t *testing.T) Model { m, _ := wholeModel(t, true, 100); return m }),
			viewerState("diff, changed lines", func(t *testing.T) Model { m, _ := wholeModel(t, false, 150); return m }),
			viewerState("file", func(t *testing.T) Model {
				return open(t, pathedSource{fakeSource{name: "Dockerfile", kind: "dockerfile", content: "FROM alpine\n"}})
			}),
		},
		Exempt: map[string]string{
			"q":                "the system pager's own key to leave, not the viewer's (V hands the document to the pager)",
			keymap.CommandMode: "the router opens the command palette from every view",
		},
	}
}

// ── Criterion 5 ──────────────────────────────────────────────────────────────

func TestViewerHelpCitesOnlyKeysTheViewerActsOn(t *testing.T) {
	viewerHelpCheck().AssertHelpKeysAreBound(t, jsonModel(t).GetHelpContent())
}

// ── Criterion 1, viewer side ─────────────────────────────────────────────────

func TestViewerHelpReloadAndFollowNamesFAndV(t *testing.T) {
	var body string
	for _, s := range jsonModel(t).GetHelpContent().Sections {
		if s.Title == "Reload and follow" {
			body = s.Body
		}
	}
	// F follows in the pane and suspends nothing; only V hands the terminal to the pager.
	want := "ctrl+r re-reads the document from where it came from — the file on disk, or docker. For " +
		"container logs, F follows live output inside the panel (it suspends nothing) and V opens the " +
		"system pager, which suspends the TUI (leave it with q); the document is re-read on the way back."
	if body != want {
		t.Errorf("Reload and follow =\n%q\nwant exactly\n%q", body, want)
	}
}

// ── Criterion 4 ──────────────────────────────────────────────────────────────

var vimAliases = map[string]string{"k": "up", "j": "down", "l": "right", "h": "left"}

// The proof the help must not cite them: sent to the viewer, the aliases do nothing, in the
// tree and in a long text, while the arrows they stood for do.
func TestVimAliasesDoNothingInTheViewer(t *testing.T) {
	check := viewerHelpCheck()
	tree, long := check.States[0], check.States[2]
	for alias, arrow := range vimAliases {
		state := long
		if arrow == "left" || arrow == "right" {
			state = tree // ← and → collapse and expand a node, which only the tree has
		}
		if !check.Acts(t, state, arrow) {
			t.Errorf("setup: %q does nothing in the %s", arrow, state.Name)
		}
		for _, st := range check.States {
			if check.Acts(t, st, alias) {
				t.Errorf("%q does something in the %s: Rule 111 retired it, and so must this test", alias, st.Name)
			}
		}
	}
}

func TestViewerHelpAliasesAreOnlyThoseTheViewerActsOn(t *testing.T) {
	check := viewerHelpCheck()
	cited, _ := testutil.CitedKeys(jsonModel(t).GetHelpContent())
	for _, k := range cited {
		if _, isAlias := vimAliases[k.Key]; !isAlias {
			continue
		}
		acted := false
		for _, st := range check.States {
			acted = acted || check.Acts(t, st, k.Key)
		}
		if !acted {
			t.Errorf("%s cites the alias %q, which the viewer does not act on", k.Source, k.Key)
		}
	}
}

// One key each, as the viewer handles them: ↑ ↓ scroll, → expands, ← collapses.
func TestViewerHelpListsEveryKeyOnce(t *testing.T) {
	var got []string
	for _, kb := range jsonModel(t).GetHelpContent().KeyBindings {
		got = append(got, kb.Key)
	}
	want := []string{
		"↑", "↓", "→", "←", "←/→", "shift+←/→", "f", "c", "m", keymap.Copy, keymap.IDE, "w", "v", "/", "s", "n", "g", "t",
		"ctrl+r", keymap.Fetch, keymap.Pager, "esc", "?",
	}
	if !slices.Equal(got, want) {
		t.Errorf("key bindings of the help =\n%q\nwant exactly\n%q", got, want)
	}
}

// ── Retired spellings ────────────────────────────────────────────────────────

func TestViewerHelpNamesNoRetiredChord(t *testing.T) {
	c := jsonModel(t).GetHelpContent()
	texts := []string{c.Title, c.Description}
	for _, kb := range c.KeyBindings {
		texts = append(texts, kb.Key, kb.Description)
	}
	for _, s := range c.Sections {
		texts = append(texts, s.Title, s.Body)
	}
	for _, text := range texts {
		lower := strings.ToLower(text)
		for _, retired := range []string{"ctrl+f", "ctrl+e", "ctrl+s", "[s]"} {
			if strings.Contains(lower, retired) {
				t.Errorf("the help still says %q: %.80q…", retired, text)
			}
		}
	}
}
