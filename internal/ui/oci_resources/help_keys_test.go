package ociresources

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-32 (DEVDESK-830), Rule 114 and Rule 138: the help of the OCI view names only keys the
// view acts on.
//
//   - criterion 3: N launches and G pulls, A is listed once, tab is the only key that
//     switches tabs, and neither Ctrl+E nor Ctrl+S is mentioned (N and S replaced them);
//   - criterion 4: an alias (k, j, l, h) is cited only if the table acts on it, which is
//     checked by sending it;
//   - criterion 5: every key the help cites is advertised by GetShortcuts or does something
//     when sent to the view, in the state the help says it works in.

// ── The states the keys are tried in ─────────────────────────────────────────

// onTab presses tab until the view is on the tab.
func onTab(t *testing.T, m Model, tab ociTab) Model {
	t.Helper()
	for i := 0; i < 8 && m.activeTab != tab; i++ {
		m = feed(t, m, testutil.Key("tab"))
	}
	if m.activeTab != tab {
		t.Fatalf("setup: tab never reached tab %d", tab)
	}
	return m
}

// screenOf is everything the view draws: the body and the footer, where the filter bar and the
// messages are.
func screenOf(m Model) string { return m.Render() + "\n" + m.RenderFooter(180) }

func ociState(name string, typing bool, scopes []string, build func(t *testing.T) Model) testutil.HelpState {
	return testutil.HelpState{
		Name:      name,
		Scopes:    scopes,
		Typing:    typing,
		Fresh:     func(t *testing.T) tea.Model { return build(t) },
		Render:    func(m tea.Model) string { return screenOf(m.(Model)) },
		Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
	}
}

// The cursor is on the second row where there are at least three, so both arrows can move it.
func ociHelpCheck() testutil.HelpCheck {
	return testutil.HelpCheck{
		States: []testutil.HelpState{
			ociState("Images tab", false, []string{"Images"}, func(t *testing.T) Model {
				return feed(t, loadedModel(t), testutil.Key("down"))
			}),
			ociState("Networks tab", false, []string{"Networks"}, func(t *testing.T) Model {
				return feed(t, onTab(t, loadedModel(t), tabNetworks), testutil.Key("down"))
			}),
			ociState("Volumes tab", false, []string{"Volumes"}, func(t *testing.T) Model {
				return onTab(t, loadedModel(t), tabVolumes)
			}),
			ociState("Registries tab", false, []string{"Registries"}, func(t *testing.T) Model {
				return onTab(t, loadedModel(t), tabRegistries)
			}),
			ociState("Registry browser, search form", true, []string{"Browser", "Browser form"}, browsingModel),
			ociState("Registry browser, tags", false, []string{"Browser", "Browser tags"}, func(t *testing.T) Model {
				withFullTagRecorder(t)
				m, _, _ := pressRight(t, selectLevelOneRow(t, drillRows(t), "hub", "library/nginx"))
				if m.registryBrowser.state != browserStateTags {
					t.Fatalf("setup: browser state = %d, want the tags level", m.registryBrowser.state)
				}
				return m
			}),
			ociState("Registry browser, image search results", false, []string{"Browser", "Browser images"}, lvl1ImagesModel),
			// OC-41: the Layers level of an image, where m and the way back act.
			ociState("Image layers", false, []string{"Layers"}, func(t *testing.T) Model {
				layersEngine(t, engine.Current(), fakecli.Reply{Stdout: nginxLayers()})
				m, cmd := openLayers(t, imagesAtWidth(t, 180))
				return answered(t, m, cmd)
			}),
			ociState("Launch form", true, []string{"Launch form"}, func(t *testing.T) Model {
				return launchingModel(t, "80/tcp")
			}),
		},
		SectionScopes: map[string][]string{
			"Images Tab":       {"Images"},
			"Networks Tab":     {"Networks"},
			"Volumes Tab":      {"Volumes"},
			"Registries Tab":   {"Registries"},
			"Registry Browser": {"Browser", "Images"},
			"Image Signatures": {"Images", "Browser"},
			"Image Layers":     {"Layers", "Images"},
			"Launch Form":      {"Launch form"},
		},
		NotKeys: map[string]string{
			"Members": "names the Members column of the Registries tab, which the binding explains",
			"Header":  "names the lines under the image count of the browser's image list, which the binding explains",
		},
		Exempt: map[string]string{keymap.CommandMode: "the router opens the command palette from every view"},
	}
}

// The two modes of the Registry Browser section: without a Searcher (the suite's default) and
// with one.
func ociHelpContents(t *testing.T) map[string]help.Content {
	t.Helper()
	return map[string]help.Content{
		"no image search": loadedModel(t).GetHelpContent(),
		"image search":    lvl1ImagesModel(t).GetHelpContent(),
	}
}

// ── Criterion 5 ──────────────────────────────────────────────────────────────

func TestOCIHelpCitesOnlyKeysTheViewActsOn(t *testing.T) {
	check := ociHelpCheck()
	for mode, content := range ociHelpContents(t) {
		t.Run(mode, func(t *testing.T) {
			check.AssertHelpKeysAreBound(t, content)
		})
	}
}

// ── Criterion 3 ──────────────────────────────────────────────────────────────

func bindingByLabel(t *testing.T, c help.Content, label string) []help.KeyBinding {
	t.Helper()
	var out []help.KeyBinding
	for _, kb := range c.KeyBindings {
		if kb.Key == label {
			out = append(out, kb)
		}
	}
	return out
}

// N launches and G pulls (they already do: pinned so the next edit does not undo it).
func TestOCIHelpNamesNToLaunchAndGToPull(t *testing.T) {
	c := loadedModel(t).GetHelpContent()

	n := bindingByLabel(t, c, keymap.New+" (Images)")
	if len(n) != 1 {
		t.Fatalf("%d bindings for N (Images), want 1", len(n))
	}
	wantN := "Ask what to do with the selected image. Run container opens the launch form — a launch that mounts a sensitive part of the host " +
		"(the root, /etc, your home, ~/.ssh, ~/.devdesk, the engine socket) or that uses the host network asks first, Cancel by default. " +
		"Add tag gives the image another name (a reference such as web:dev), as many as you like; a name another image already carries asks first, " +
		"Cancel by default, and the image keeps its other names. Cancel or esc leaves everything as it was. Greyed on the placeholder row of a pull"
	if n[0].Description != wantN {
		t.Errorf("N (Images) = %q, want exactly %q", n[0].Description, wantN)
	}

	g := bindingByLabel(t, c, keymap.Get+" (Images)")
	if len(g) != 1 {
		t.Fatalf("%d bindings for G (Images), want 1", len(g))
	}
	wantG := "Update the selected image to what its Update column shows — the newer patch tag, or the same tag's new build — " +
		"then remove the image it replaces. Refused while any container, running or stopped, was created from it; the footer names them"
	if g[0].Description != wantG {
		t.Errorf("G (Images) = %q, want exactly %q", g[0].Description, wantG)
	}
}

// A is listed once, and says what the confirmation does.
func TestOCIHelpListsAOnce(t *testing.T) {
	c := loadedModel(t).GetHelpContent()
	a := bindingByLabel(t, c, keymap.ScanAll+" (Images)")
	if len(a) != 1 {
		t.Fatalf("%d bindings for A (Images), want exactly 1: %+v", len(a), a)
	}
	want := "Scan every image. The confirmation carries a checkbox to purge the cached results first — " +
		"unchecked, only what has never been scanned is scanned"
	if a[0].Description != want {
		t.Errorf("A (Images) = %q, want exactly %q", a[0].Description, want)
	}
}

// No two bindings carry the same label: a duplicate is one of them wrong.
func TestOCIHelpHasNoDuplicateBinding(t *testing.T) {
	for mode, c := range ociHelpContents(t) {
		seen := map[string]int{}
		for _, kb := range c.KeyBindings {
			seen[kb.Key]++
		}
		for label, n := range seen {
			if n > 1 {
				t.Errorf("%s: %d bindings are labelled %q", mode, n, label)
			}
		}
	}
}

// Rule 138: tab alone, in the binding and in the sentence that introduces the tabs.
func TestOCIHelpNamesTabAlone(t *testing.T) {
	c := loadedModel(t).GetHelpContent()

	tab := bindingByLabel(t, c, "tab")
	if len(tab) != 1 {
		t.Fatalf("%d bindings for tab, want exactly 1 (found keys %q)", len(tab), bindingLabels(c))
	}
	if want := "Switch between Images, Networks, Volumes, and Registries tabs"; tab[0].Description != want {
		t.Errorf("tab = %q, want exactly %q", tab[0].Description, want)
	}

	wantDescription := "This view manages the local OCI resources " + engTitleOf(t) +
		" holds: Images (with CVE scanning), Networks, Volumes, and Registries. Use Tab to switch between tabs."
	if c.Description != wantDescription {
		t.Errorf("description = %q, want exactly %q", c.Description, wantDescription)
	}
}

func bindingLabels(c help.Content) []string {
	var out []string
	for _, kb := range c.KeyBindings {
		out = append(out, kb.Key)
	}
	return out
}

// engTitleOf is the engine's display name as the help writes it, read from the help's own
// title-less sentence so this file does not depend on how the engine is configured.
func engTitleOf(t *testing.T) string {
	t.Helper()
	d := loadedModel(t).GetHelpContent().Description
	const lead, tail = "This view manages the local OCI resources ", " holds: "
	i := strings.Index(d, lead)
	j := strings.Index(d, tail)
	if i != 0 || j < 0 {
		t.Fatalf("the description no longer reads %q<engine>%q…: %q", lead, tail, d)
	}
	return d[len(lead):j]
}

// Neither chord exists any more (N and S replaced them), nor does shift+tab as a way to
// switch tabs. Nothing in the help may say so, in any mode of the section.
func TestOCIHelpNamesNoRetiredChord(t *testing.T) {
	for mode, c := range ociHelpContents(t) {
		texts := []string{c.Title, c.Description}
		for _, kb := range c.KeyBindings {
			texts = append(texts, kb.Key, kb.Description)
		}
		for _, s := range c.Sections {
			texts = append(texts, s.Title, s.Body)
		}
		for _, text := range texts {
			lower := strings.ToLower(text)
			for _, retired := range []string{"ctrl+e", "ctrl+s", "shift+tab", "[s]"} {
				if strings.Contains(lower, retired) {
					t.Errorf("%s: the help still says %q: %.90q…", mode, retired, text)
				}
			}
		}
	}
}

// The Images tab section ends with the two keys that replaced the chords, N and S, and says
// what S does (it scans the image: it opens no Security view).
func TestOCIHelpImagesTabNamesNAndS(t *testing.T) {
	var body string
	for _, s := range loadedModel(t).GetHelpContent().Sections {
		if s.Title == "Images Tab" {
			body = s.Body
		}
	}
	if body == "" {
		t.Fatal("no Images Tab section")
	}
	lines := strings.Split(body, "\n")
	if len(lines) < 2 {
		t.Fatalf("the Images Tab section has %d line(s)", len(lines))
	}
	got := lines[len(lines)-2:]
	want := []string{
		"Press N to launch a container from the selected image (opens a form with pre-filled port mappings from EXPOSE metadata, published on 127.0.0.1).",
		"Press S to scan the selected image.",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the last two lines of Images Tab =\n%q\nwant exactly\n%q", got, want)
	}
}

// ── Criterion 4 ──────────────────────────────────────────────────────────────

var vimAliases = map[string]string{"k": "up", "j": "down", "l": "right", "h": "left"}

// The proof the help must not cite them: sent to the Images and Networks tables (three rows or more, the cursor on the second), the
// aliases do nothing while the arrows they stood for do.
func TestVimAliasesDoNothingInTheOCITables(t *testing.T) {
	check := ociHelpCheck()
	for _, st := range check.States[:2] {
		for alias, arrow := range vimAliases {
			if arrow == "left" || arrow == "right" {
				continue
			}
			if !check.Acts(t, st, arrow) {
				t.Errorf("setup: %q does nothing on the %s", arrow, st.Name)
			}
			if check.Acts(t, st, alias) {
				t.Errorf("%q does something on the %s: Rule 111 retired it, and so must this test", alias, st.Name)
			}
		}
	}
}

// An alias is in the help only if some table acts on it.
func TestOCIHelpAliasesAreOnlyThoseTheTablesActOn(t *testing.T) {
	check := ociHelpCheck()
	for mode, c := range ociHelpContents(t) {
		cited, _ := testutil.CitedKeys(c)
		for _, k := range cited {
			if _, isAlias := vimAliases[k.Key]; !isAlias {
				continue
			}
			acted := false
			for _, st := range check.States {
				acted = acted || check.Acts(t, st, k.Key)
			}
			if !acted {
				t.Errorf("%s: %s cites the alias %q, which no table acts on", mode, k.Source, k.Key)
			}
		}
	}
}
