package containers

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
	viewerpkg "github.com/anthnel/devdesk/internal/viewer"
)

// OC-32 (DEVDESK-830), Rule 114: the help of Containers names only keys the view acts on.
//
//   - criterion 1: "Logs & Inspect" cites L, enter, F and V, never l, i, ctrl+f or e;
//   - criterion 4: an alias (k, j, l, h) is cited only if the table really acts on it, which
//     is checked by sending it;
//   - criterion 5: every key the help cites is advertised by GetShortcuts or does something
//     when sent to the view.
//
// The criterion 2 footer (T in a new window) is in help_shell_footer_unix_test.go.

// ── The viewer the help sends the reader to ──────────────────────────────────

// logViewerSource stands in for the container log source: it has the three optional
// capabilities, so the viewer opened on it offers everything the "Logs & Inspect" section
// may cite (v, t, F, V, ctrl+r...).
type logViewerSource struct{}

func (logViewerSource) Name() string         { return "logs · web" }
func (logViewerSource) Kind() viewerpkg.Kind { return viewerpkg.KindLog }
func (logViewerSource) Load() ([]byte, error) {
	return []byte("INFO started\nWARN slow\nERROR boom\n"), nil
}
func (s logViewerSource) WithTimestamps(bool) viewerpkg.Source { return s }
func (logViewerSource) FollowInterval() time.Duration          { return time.Millisecond }
func (logViewerSource) PagerFeed() (*exec.Cmd, error)          { return exec.Command("true"), nil }

// inspectViewerSource stands in for the container inspect source: a JSON document, so the
// viewer opens on its tree.
type inspectViewerSource struct{}

func (inspectViewerSource) Name() string         { return "docker inspect · web" }
func (inspectViewerSource) Kind() viewerpkg.Kind { return viewerpkg.KindJSON }
func (inspectViewerSource) Load() ([]byte, error) {
	return []byte(`[{"Id":"aaaa","State":{"Status":"running"},"Config":{"Env":["MODE=prod"]}}]`), nil
}

// openViewer drives a viewer to the state the router would: sized, document loaded.
func openViewer(t *testing.T, source viewerpkg.Source) uiviewer.Model {
	t.Helper()
	m := uiviewer.NewWithSource(config.Default(), source)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m = next.(uiviewer.Model)
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("the viewer's Init returned no command: the source is never loaded")
	}
	for _, msg := range testutil.Msgs(cmd) {
		next, _ = m.Update(msg)
		m = next.(uiviewer.Model)
	}
	return m
}

// ── The states the keys are tried in ─────────────────────────────────────────

// screenOf is everything the view draws: the body and the footer, where the filter bar and the
// messages are.
func screenOf(m Model) string { return m.Render() + "\n" + m.RenderFooter(160) }

func containersHelpCheck() testutil.HelpCheck {
	return testutil.HelpCheck{
		States: []testutil.HelpState{
			{
				Name:   "containers, cursor on the second row",
				Scopes: []string{"Containers"},
				Fresh:  func(t *testing.T) tea.Model { return feed(t, loadedModel(t), testutil.Key("down")) },
				Render: func(m tea.Model) string { return screenOf(m.(Model)) },
				Shortcuts: func(m tea.Model) shortcut.Shortcuts {
					return m.(Model).GetShortcuts()
				},
			},
			{
				// esc clears the selection only while there is one (OC-56): the help cites it, so
				// there is a state where it does something.
				Name:   "containers with a mark",
				Scopes: []string{"Containers"},
				Fresh:  func(t *testing.T) tea.Model { return feed(t, loadedModel(t), testutil.Key(keymap.Space)) },
				Render: func(m tea.Model) string { return screenOf(m.(Model)) },
				Shortcuts: func(m tea.Model) shortcut.Shortcuts {
					return m.(Model).GetShortcuts()
				},
			},
			{
				// The section about logs and inspect explains the keys of the viewer that
				// opens, so they are checked there. Explicit only: a key of the viewer
				// cited anywhere else in this help would be a key this list does not have.
				Name:         "the viewer on container logs",
				Scopes:       []string{"Viewer"},
				ExplicitOnly: true,
				Fresh:        func(t *testing.T) tea.Model { return openViewer(t, logViewerSource{}) },
				Render:       func(m tea.Model) string { v := m.(uiviewer.Model); return v.Render() + "\n" + v.RenderFooter(80) },
				Shortcuts: func(m tea.Model) shortcut.Shortcuts {
					return m.(uiviewer.Model).GetShortcuts()
				},
			},
			{
				Name:         "the viewer on a container inspect",
				Scopes:       []string{"Viewer"},
				ExplicitOnly: true,
				Fresh:        func(t *testing.T) tea.Model { return openViewer(t, inspectViewerSource{}) },
				Render:       func(m tea.Model) string { v := m.(uiviewer.Model); return v.Render() + "\n" + v.RenderFooter(80) },
				Shortcuts: func(m tea.Model) shortcut.Shortcuts {
					return m.(uiviewer.Model).GetShortcuts()
				},
			},
			{
				// Esc stops an action on several containers only while one runs (OC-53); the
				// section about project actions cites it.
				Name:         "an action on several containers is running",
				Scopes:       []string{"Batch"},
				ExplicitOnly: true,
				Fresh: func(t *testing.T) tea.Model {
					m := loadedModel(t)
					m.batch = &runningBatch{}
					return m
				},
				Render: func(m tea.Model) string { return screenOf(m.(Model)) },
				Shortcuts: func(m tea.Model) shortcut.Shortcuts {
					return m.(Model).GetShortcuts()
				},
			},
			{
				// Enter confirms and Esc clears only while the search bar holds the keyboard.
				Name:         "the search bar of the filter",
				Scopes:       []string{"Filter"},
				ExplicitOnly: true,
				Fresh:        func(t *testing.T) tea.Model { return feed(t, loadedModel(t), testutil.Key("/")) },
				Render:       func(m tea.Model) string { return screenOf(m.(Model)) },
				Shortcuts: func(m tea.Model) shortcut.Shortcuts {
					return m.(Model).GetShortcuts()
				},
			},
		},
		SectionScopes: map[string][]string{
			"Logs & Inspect": {"Containers", "Viewer"},
			"Filter":         {"Containers", "Filter"},
			// 'K' is answered in the list, Esc while a lot runs.
			"Actions on several containers": {"Containers", "Batch"},
		},
		Exempt: map[string]string{keymap.CommandMode: "the router opens the command palette from every view"},
	}
}

// ── Criterion 5 ──────────────────────────────────────────────────────────────

func TestContainersHelpCitesOnlyKeysTheViewActsOn(t *testing.T) {
	containersHelpCheck().AssertHelpKeysAreBound(t, loadedModel(t).GetHelpContent())
}

// ── Criterion 1 ──────────────────────────────────────────────────────────────

func containersSection(t *testing.T, title string) string {
	t.Helper()
	for _, s := range loadedModel(t).GetHelpContent().Sections {
		if s.Title == title {
			return s.Body
		}
	}
	t.Fatalf("the help has no %q section", title)
	return ""
}

// The keys are the real ones: L opens the logs, enter the inspect, F follows and V opens the
// pager in the viewer. The body is compared whole so a reworded line is a decision.
func TestContainersHelpLogsAndInspectNamesTheRealKeys(t *testing.T) {
	eng := engine.Current().Name
	want := "Both open in the document viewer, and Esc there returns to this list.\n\n" +
		"'L' opens the last 500 lines of the container's logs. The viewer reads their levels: 'v' filters " +
		"by verbosity, '/' searches, 'w' wraps long lines, 't' toggles timestamps, ctrl+r reloads, " +
		"'F' follows live output and 'V' opens the system pager. A line with no level of its own " +
		"belongs to the entry above it, so filtering never breaks a stack trace apart.\n\n" +
		"'enter' opens '" + eng + " inspect' as a navigable JSON tree: → expands a node, ← collapses it, and 'f' " +
		"shows the raw JSON instead. Neither suspends the TUI."

	got := containersSection(t, "Logs & Inspect")
	if got != want {
		t.Errorf("Logs & Inspect =\n%q\nwant exactly\n%q", got, want)
	}

	cited, _ := testutil.CitedKeys(help.Content{Sections: []help.Section{{Title: "Logs & Inspect", Body: got}}})
	var names []string
	for _, k := range cited {
		names = append(names, k.Key)
	}
	for _, key := range []string{"L", "enter", "F", "V"} {
		if !slices.Contains(names, key) {
			t.Errorf("Logs & Inspect does not cite %q; it cites %q", key, names)
		}
	}
	for _, key := range []string{"l", "i", "ctrl+f", "e"} {
		if slices.Contains(names, key) {
			t.Errorf("Logs & Inspect still cites %q, which is not bound to what it says", key)
		}
	}
}

// ── Criterion 4 ──────────────────────────────────────────────────────────────

// vimAliases maps each retired alias to the structural key it used to stand for.
var vimAliases = map[string]string{"k": "up", "j": "down", "l": "right", "h": "left"}

// The proof the help must not cite them: sent to the view, the aliases do nothing, while the
// arrows they stood for do.
func TestVimAliasesDoNothingInTheContainersTable(t *testing.T) {
	check := containersHelpCheck()
	rows := check.States[0]
	for alias, arrow := range vimAliases {
		if arrow == "left" || arrow == "right" {
			continue // the containers table has no levels to drill into
		}
		if !check.Acts(t, rows, arrow) {
			t.Errorf("setup: %q does nothing in the containers table, so there is nothing to compare %q with", arrow, alias)
		}
		if check.Acts(t, rows, alias) {
			t.Errorf("%q does something in the containers table: Rule 111 retired it, and so must this test", alias)
		}
	}
}

// An alias that the table ignores must not be in the help (a key and its description, or a
// word of a section).
func TestContainersHelpAliasesAreOnlyThoseTheTableActsOn(t *testing.T) {
	check := containersHelpCheck()
	content := loadedModel(t).GetHelpContent()
	cited, _ := testutil.CitedKeys(content)
	for _, k := range cited {
		if _, isAlias := vimAliases[k.Key]; !isAlias {
			continue
		}
		if !check.Acts(t, check.States[0], k.Key) {
			t.Errorf("%s cites the alias %q, which the table does not act on", k.Source, k.Key)
		}
	}
}

// The movement keys are listed one key each, as the table handles them.
func TestContainersHelpListsEveryKeyOfTheViewOnce(t *testing.T) {
	var got []string
	for _, kb := range loadedModel(t).GetHelpContent().KeyBindings {
		got = append(got, kb.Key)
	}
	want := []string{
		keymap.Kill, "Space", "esc", keymap.Prune, keymap.Delete, keymap.Terminal, keymap.Logs, keymap.Jump, keymap.Scan,
		// "g" (OC-57, DEVDESK-872) is placed after the filter keys, before the sort: the position is
		// the one thing this test fixes that the story does not.
		"enter", "r", "p", "s", "t", "u", "z", "g", ".", "ctrl+r", "/", "↑", "↓", "ctrl+p", "?",
	}
	if !slices.Equal(got, want) {
		t.Errorf("key bindings of the help =\n%q\nwant exactly\n%q", got, want)
	}
}

// ── Retired spellings ────────────────────────────────────────────────────────

func TestContainersHelpNamesNoRetiredSpelling(t *testing.T) {
	c := loadedModel(t).GetHelpContent()
	texts := []string{c.Title, c.Description}
	for _, kb := range c.KeyBindings {
		texts = append(texts, kb.Key, kb.Description)
	}
	for _, s := range c.Sections {
		texts = append(texts, s.Title, s.Body)
	}
	for _, text := range texts {
		lower := strings.ToLower(text)
		for _, retired := range []string{"[s]", "ctrl+e", "ctrl+s", "ctrl+f"} {
			if strings.Contains(lower, retired) {
				t.Errorf("the help still says %q: %.80q…", retired, text)
			}
		}
	}
}
