package containers

import (
	"slices"
	"sort"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-55 (DEVDESK-870): the header (Rule 130), `P` (criterion 5), the help (Rule 114) and the
// canary of guard G9.

// ── Rule 130: one availability for the header and the handler ────────────────────────────────

// With a selection, K and D answer to the SELECTION, not to the row under the cursor: a dead row
// (K has nothing for it) does not grey them.
func TestKAndDAreLitOnASelectionWhateverTheRowUnderTheCursorIs(t *testing.T) {
	runEngine(t, engine.Docker)
	m := marked(t, selModel(t), "alpha")
	m = selectNamed(t, m, "foxtrot") // dead: with no selection K is greyed here
	if m.lifecycle().Enabled() && m.containerTable.MarkCount() == 0 {
		t.Fatal("setup")
	}
	shortcuts := m.GetShortcuts()
	for _, key := range []string{keymap.Kill, keymap.Delete} {
		if !testutil.ShortcutEnabled(shortcuts, key) {
			t.Errorf("%s is greyed on a selection that holds a running container", key)
		}
	}
}

// The key set does not depend on the selection but for the one esc entry OC-56 already adds.
func TestTheKeysOfTheHeaderAreTheSameWithASelection(t *testing.T) {
	runEngine(t, engine.Docker)
	without := testutil.ShortcutKeys(selModel(t).GetShortcuts())
	with := testutil.ShortcutKeys(marked(t, selModel(t), "alpha", "charlie").GetShortcuts())
	with = slices.DeleteFunc(slices.Clone(with), func(k string) bool { return k == "esc" })
	without = slices.DeleteFunc(slices.Clone(without), func(k string) bool { return k == "esc" })
	if strings.Join(with, ",") != strings.Join(without, ",") {
		t.Errorf("the keys with a selection are %q, without %q", with, without)
	}
}

// ── Criterion 5: P stays the global prune ───────────────────────────────────────────────────

// With a selection, P lists the stopped containers of the whole list (not the marked ones) and
// removes exactly them; the selection is neither used nor touched.
func TestPIgnoresTheSelection(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape, rmOK(idAPI, idZombie, idFresh)...)
		m := feed(t, newTestModel(t), ContainersListMsg{Containers: stoppedFixtures()})
		m = allStates(t, m)
		m = marked(t, m, "web", "cache") // a running and a paused one: neither is pruned

		m = preview(t, m)
		text := modalText2(t, m)
		wantModalNames(t, text, []string{"api", "zombie", "fresh"}, []string{"web", "cache"})
		m = confirm(t, m)

		wantRemoved(t, fake, idAPI, idZombie, idFresh)
		if m.containerTable.MarkCount() != 2 {
			t.Errorf("MarkCount = %d after P, want the 2 marks untouched", m.containerTable.MarkCount())
		}
	})
}

// modalText2 is the open confirmation as drawn, without style.
func modalText2(t *testing.T, m Model) string {
	t.Helper()
	return ansi.Strip(openModalTextRaw(t, m))
}

// ── Rule 114: the help ──────────────────────────────────────────────────────────────────────

// K and D say they act on the selection and that a container the action does not apply to is
// `skipped`; the help does not cite a key the view does not act on.
func TestTheHelpDescribesKAndDOnASelection(t *testing.T) {
	c := loadedModel(t).GetHelpContent()
	for _, key := range []string{keymap.Kill, keymap.Delete} {
		d := bindingOf(t, c, key).Description
		l := strings.ToLower(d)
		for _, word := range []string{"selection", "skipped"} {
			if !strings.Contains(l, word) {
				t.Errorf("the help of %s does not mention %q:\n%s", key, word, d)
			}
		}
	}
	if !strings.Contains(strings.ToLower(bindingOf(t, c, keymap.Prune).Description), "selection") {
		t.Errorf("the help of P does not say that the selection has no effect:\n%s", bindingOf(t, c, keymap.Prune).Description)
	}
}

// Whatever the help cites does something in a state with a selection of several containers.
func TestTheHelpKeysAreBoundWithASelectionOfSeveral(t *testing.T) {
	check := containersHelpCheck()
	check.States = append(check.States, testutil.HelpState{
		Name:   "containers with three marks",
		Scopes: []string{"Containers"},
		Fresh: func(t *testing.T) tea.Model {
			runEngine(t, engine.Docker)
			return marked(t, selModel(t), "alpha", "bravo", "charlie")
		},
		Render:    func(m tea.Model) string { return screenOf(m.(Model)) },
		Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
	})
	check.AssertHelpKeysAreBound(t, loadedModel(t).GetHelpContent())
}

// ── Guard G9: the canary ────────────────────────────────────────────────────────────────────

// OC-50's decoy directory is the current directory while `K` and `D` act on a selection: the
// canary is on none of the surfaces, the decoy is untouched, no argv holds `compose`, and the
// engine receives exactly the calls of the two actions.
func TestComposeDecoyReachesNothingWhenAnActionOnASelectionRuns(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		home, homeFiles := canary.Home(t)
		canary.AssertWired(t, home, homeFiles)
		logs := canary.CaptureLog(t, "DevDesk log")
		decoy := composeDecoyDir(t)
		canary.AssertPresent(t, decoy.Surface())

		rows := selRowsNamed("alpha", "bravo", "golf")
		exchanges := append(verbsOnFull("restart", rows...), selDeleteExchanges(rows...)...)
		fake := installScopeWith(t, shape, psFull(rows...), exchanges...)
		// The listing the view issues on its own is not the point; the batch reads the full IDs.

		var seen canary.Recorder
		show := func(m Model) {
			seen.Record(ansi.Strip(m.Render()))
			seen.Record(footerText(m, 160))
			seen.Record(m.footer.Text())
		}
		var surfaces canary.Surfaces
		surfaces.Add(
			homeFiles, logs, canary.Environ("DevDesk process environment"),
			seen.Surface("every screen, modal and footer shown"),
			canary.Lines("engine argv", engineArgv(fake)),
			canary.Lines("engine child environment", engineEnviron(fake)),
		)

		m := selModel(t, rows...)
		show(m)

		// K, Restart, the confirmation, the batch.
		o := &scopeOutcome{}
		m = marked(t, m, "alpha", "bravo", "golf")
		m = o.walkToConfirmation(t, m, "Restart")
		show(m)
		m = o.affirm(t, m)
		m = o.finish(t, m)
		show(m)

		// D, the confirmation, the batch.
		o = &scopeOutcome{}
		m = marked(t, m, "alpha", "bravo", "golf")
		m = o.pressDelete(t, m)
		show(m)
		m = o.affirm(t, m)
		m = o.finish(t, m)
		show(m)

		var want []string
		for _, argv := range append(journalOnFull("restart", rows...), selDeleteJournal(rows...)...) {
			want = append(want, strings.Join(argv, " "))
		}
		sort.Strings(want)
		if got := journalLines(fake); !slices.Equal(got, want) {
			t.Errorf("engine calls = %q, want exactly %q", got, want)
		}
		for _, call := range fake.Invocations() {
			if word := composeArgvWord(call.Args); word != "" {
				t.Errorf("the engine was asked %q: the word %q holds compose (S7)", call.Args, word)
			}
		}

		surfaces.AssertAbsent(t)
		decoy.AssertUntouched(t)
	})
}
