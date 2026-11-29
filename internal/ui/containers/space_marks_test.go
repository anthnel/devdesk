package containers

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/datatable"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-56 (DEVDESK-871): `Space` marks rows in Containers, and the pause is a choice of `K`.
//
// What these tests hold, written from the criteria (criterion 5, the rename, is deferred to OC-72
// and has no test here; the component itself is tested in internal/ui/datatable/marks_test.go):
//
//  1. Space marks or unmarks the row, and no pause is run: no engine call, no busy row, no modal,
//     on both engines and whatever the state of the row (marking has no precondition on state);
//  2. a marked row shows a plain `✓` in a dedicated column that is never the activity column;
//  3. the header says `N selected` from N = 1 on and says nothing at 0; esc clears the selection,
//     after it has closed the search that holds the keyboard; esc with no selection changes
//     nothing;
//  4. a mark follows the container ID across a refresh, a sort, a state filter and `z`; a container
//     that leaves the list loses its mark for good;
//  7. `K` still offers Pause and Resume, and runs them on the row under the cursor only: the
//     marks have no effect on `K` (acting on the selection is OC-55);
//  9. the first Space tells, once, that the pause is in `K`;
//  10. an empty table stays a table.
//
// The engine is the test binary answering as docker or podman (fakecli, strict): a key that must
// not reach the engine leaves the journal empty. No test calls t.Parallel (the seams are global).

// markedIDs is the IDs of the marked containers, hidden ones included, in the order of the list.
func markedIDs(m Model) []string { return m.containerTable.MarkedKeys() }

// checkColumns says, for each container name on screen, the columns of its row that hold the
// mark glyph.
func checkColumns(m Model) map[string][]int {
	out := map[string][]int{}
	for _, row := range tableRows(m) {
		for i, cell := range row {
			if cell == datatable.MarkGlyph {
				out[row[columnName]] = append(out[row[columnName]], i)
			}
		}
	}
	return out
}

// markNamed puts the cursor on the container called name and presses Space. It selects first so
// that the test does not depend on whether Space moves the cursor on afterwards, and it fails the
// test at once, naming the reason, when Space did not toggle the mark of that container: every
// test that needs a selection would otherwise fail further on for a reason that is not its own.
func markNamed(t *testing.T, m Model, name string) Model {
	t.Helper()
	m = selectNamed(t, m, name)
	id := m.getSelectedContainer().ID
	was := slices.Contains(markedIDs(m), id)
	m = feed(t, m, testutil.Key(keymap.Space))
	if now := slices.Contains(markedIDs(m), id); now == was {
		t.Fatalf("Space on %q did not toggle its mark (marked: %v before, %v after; marked IDs = %q)", name, was, now, markedIDs(m))
	}
	return m
}

// selectedHeader returns the header entry that speaks of the selection, if there is one.
func selectedHeader(m Model) (string, bool) {
	for _, h := range m.GetHeaderInfo("") {
		if strings.Contains(strings.ToLower(h.Key+" "+h.Value), "selected") {
			return h.Value, true
		}
	}
	return "", false
}

// ── Criterion 6: only Containers turns the marking on here ───────────────────

func TestContainersTurnsTheMarkingOn(t *testing.T) {
	if m := newTestModel(t); !m.containerTable.Marking() {
		t.Error("the containers table was not built with Config.Marking: Space cannot mark")
	}
}

// ── Criterion 1: Space marks, nothing is paused ──────────────────────────────

// Space on a row of any state marks it and starts nothing. The state does not matter: a dead or
// a restarting container can be marked even though K offers it nothing.
func TestSpaceMarksTheRowAndRunsNothingOnEitherEngine(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		for _, r := range kRows {
			t.Run(r.state, func(t *testing.T) {
				got := press(t, kModel(t, r), keymap.Space)

				if got.acted {
					t.Errorf("Space on a %s container did something besides marking: modal %v, busy %q, footer %q",
						r.state, got.model.anyModal() != nil, got.model.containerTable.BusyLabels(), got.footer)
				}
				if ids := markedIDs(got.model); !slices.Equal(ids, []string{r.id}) {
					t.Errorf("marked = %q, want [%s]", ids, r.id)
				}
				if got.level != sharedcomponents.LevelInfo && got.footer != "" {
					t.Errorf("Space on a %s container says %q at level %v: marking has nothing to refuse", r.state, got.footer, got.level)
				}
			})
		}
		wantJournal(t, fake) // Space never reaches the engine: not `pause`, not `unpause`, nothing
	})
}

func TestSpaceAgainUnmarksTheRow(t *testing.T) {
	m := markNamed(t, loadedModel(t), "web")
	if ids := markedIDs(m); !slices.Equal(ids, []string{webID}) {
		t.Fatalf("setup: marked = %q, want [%s]", ids, webID)
	}

	m = markNamed(t, m, "web")

	if ids := markedIDs(m); len(ids) != 0 {
		t.Errorf("marked = %q after the second Space, want none", ids)
	}
	if cols := checkColumns(m); len(cols) != 0 {
		t.Errorf("the table still shows marks after the second Space: %v", cols)
	}
}

// The marks are cumulative: Space on another row adds to them.
func TestSpaceMarksSeveralRows(t *testing.T) {
	m := loadedModel(t) // api, cache, web, zombie
	for _, name := range []string{"api", "web", "zombie"} {
		m = markNamed(t, m, name)
	}
	want := []string{"bbbb111122223333", "aaaa111122223333", "dddd111122223333"} // api, web, zombie, in list order
	got := markedIDs(m)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("marked = %q, want %q", got, want)
	}
}

// With no container under the cursor Space marks nothing and starts nothing. (Whether it also
// says why, as a greyed key does, is an open question of the story: no assertion on the footer.)
func TestSpaceWithNoRowMarksNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		for name, m := range map[string]Model{"no container": newTestModel(t), "every row filtered out": filteredOutModel(t)} {
			t.Run(name, func(t *testing.T) {
				got := press(t, m, keymap.Space)
				if got.acted {
					t.Error("Space with no row started something")
				}
				if ids := markedIDs(got.model); len(ids) != 0 {
					t.Errorf("marked = %q with no row under the cursor", ids)
				}
			})
		}
		wantJournal(t, fake)
	})
}

// ── Criterion 2: the mark column ─────────────────────────────────────────────

// A marked row shows the glyph in exactly one cell, as plain text; the others show none. The cell
// is in a column of its own that is not the activity column: untitled, SizingFixed,
// IconColumnWidth, no sort and no search.
func TestAMarkedRowShowsAPlainCheckInAColumnThatIsNotTheActivityColumn(t *testing.T) {
	m := markNamed(t, loadedModel(t), "web")

	cols := checkColumns(m)
	if len(cols) != 1 || len(cols["web"]) != 1 {
		t.Fatalf("check marks on screen = %v, want exactly one, on the row of web", cols)
	}
	at := cols["web"][0]
	if at == columnIndicator {
		t.Fatalf("the check is in column %d, the activity column (Rule 125)", at)
	}
	shape := m.containerTable.Shapes()[at]
	if shape.Title != "" || shape.Sizing != datatable.SizingFixed || shape.MinWidth != datatable.IconColumnWidth {
		t.Errorf("the mark column is %+v, want untitled, SizingFixed, IconColumnWidth", shape)
	}
	if shape.Indicator || shape.Less || shape.Search {
		t.Errorf("the mark column declares Indicator/Less/Search = %v/%v/%v, want none", shape.Indicator, shape.Less, shape.Search)
	}
	for i, s := range m.containerTable.Shapes() {
		if s.Indicator && i != columnIndicator {
			t.Errorf("column %d declares an activity indicator; only column %d may", i, columnIndicator)
		}
	}
	for _, row := range tableRows(m) {
		for i, cell := range row {
			if ansi.Strip(cell) != cell {
				t.Errorf("row %v cell %d carries an escape sequence (Rule 122): %q", row[columnName], i, cell)
			}
		}
		if row[columnIndicator] == datatable.MarkGlyph {
			t.Errorf("row %v shows the check in its activity cell", row[columnName])
		}
	}
}

// On screen the check is there, once, on the marked row, and the other rows show none.
func TestTheScreenShowsTheCheckOnTheMarkedRowOnly(t *testing.T) {
	m := markNamed(t, loadedModel(t), "cache")

	var marked, unmarked []string
	for _, line := range strings.Split(ansi.Strip(m.Render()), "\n") {
		switch {
		case strings.Contains(line, "cache") && strings.Contains(line, datatable.MarkGlyph):
			marked = append(marked, line)
		case (strings.Contains(line, "web") || strings.Contains(line, "api") || strings.Contains(line, "zombie")) && strings.Contains(line, datatable.MarkGlyph):
			unmarked = append(unmarked, line)
		}
	}
	if len(marked) != 1 {
		t.Errorf("%d lines show the check on cache, want 1:\n%s", len(marked), ansi.Strip(m.Render()))
	}
	if len(unmarked) != 0 {
		t.Errorf("rows that were not marked show the check: %q", unmarked)
	}
}

// A row that is busy keeps its activity dot and shows its mark too: the two columns are independent.
func TestAMarkedRowThatIsBusyKeepsBothItsDotAndItsCheck(t *testing.T) {
	m := markNamed(t, loadedModel(t), "web")
	m.containerTable.MarkBusy(webID, "Stopping web")

	cols := checkColumns(m)
	if len(cols["web"]) != 1 {
		t.Fatalf("the busy marked row shows the check %d times, want once: %v", len(cols["web"]), cols)
	}
	line := ""
	for _, l := range strings.Split(ansi.Strip(m.Render()), "\n") {
		if strings.Contains(l, "web") {
			line = l
		}
	}
	if !rowGlyphs(line) {
		t.Errorf("the busy marked row shows no activity glyph: %q", line)
	}
	if !strings.Contains(line, datatable.MarkGlyph) {
		t.Errorf("the busy marked row shows no check: %q", line)
	}
}

// ── Criterion 3: the header, and esc ─────────────────────────────────────────

func TestTheHeaderSaysHowManyRowsAreSelectedFromOneOn(t *testing.T) {
	m := loadedModel(t)
	if got, ok := selectedHeader(m); ok {
		t.Fatalf("the header speaks of a selection with nothing marked: %q", got)
	}

	for i, tc := range []struct{ name, want string }{
		{"api", "1 selected"}, {"cache", "2 selected"}, {"web", "3 selected"},
	} {
		m = markNamed(t, m, tc.name)
		if got, ok := selectedHeader(m); !ok || got != tc.want {
			t.Errorf("after %d mark(s) the header says %q (present %v), want exactly %q", i+1, got, ok, tc.want)
		}
	}

	// The count still goes down, and disappears with the last mark.
	m = markNamed(t, m, "cache")
	if got, _ := selectedHeader(m); got != "2 selected" {
		t.Errorf("after an unmark the header says %q, want %q", got, "2 selected")
	}
	m = markNamed(t, markNamed(t, m, "api"), "web")
	if got, ok := selectedHeader(m); ok {
		t.Errorf("the header still says %q with nothing marked", got)
	}
}

// The header keeps saying what the list holds: the selection is one more entry, not a replacement.
func TestTheHeaderKeepsTheContainerCountBesideTheSelection(t *testing.T) {
	m := markNamed(t, loadedModel(t), "web")
	var count string
	for _, h := range m.GetHeaderInfo("") {
		if h.Key == "Containers" {
			count = h.Value
		}
	}
	if count != "4" {
		t.Errorf("the Containers entry says %q with a selection, want %q", count, "4")
	}
}

// esc clears the selection, with no footer message and no command, and nothing reaches the engine.
func TestEscClearsTheSelection(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		m := markNamed(t, markNamed(t, loadedModel(t), "api"), "web")
		if got, _ := selectedHeader(m); got != "2 selected" {
			t.Fatalf("setup: the header says %q, want %q", got, "2 selected")
		}
		m = feed(t, m, sharedcomponents.ClearFooterMsg{ID: m.footer.ID()}) // the first Space's tip is not what esc is judged on

		next, cmd := step(t, m, testutil.Key("esc"))

		if ids := markedIDs(next); len(ids) != 0 {
			t.Errorf("marked = %q after esc, want none", ids)
		}
		if cols := checkColumns(next); len(cols) != 0 {
			t.Errorf("the table still shows marks after esc: %v", cols)
		}
		if got, ok := selectedHeader(next); ok {
			t.Errorf("the header still says %q after esc", got)
		}
		if next.footer.IsSet() || cmd != nil {
			t.Errorf("esc set the footer %q or returned a command: clearing a selection is silent", next.footer.Text())
		}
		wantJournal(t, fake)
	})
}

// The search that holds the keyboard closes first and keeps the selection; the next esc clears it.
func TestEscClosesTheSearchBeforeItClearsTheSelection(t *testing.T) {
	m := markNamed(t, loadedModel(t), "web")
	m = feed(t, m, testutil.Key("/"))
	m = feed(t, m, testutil.Type("ca")...)
	if !m.InEditMode() {
		t.Fatal("setup: the search does not have the keyboard")
	}

	m = feed(t, m, testutil.Key("esc"))

	if m.InEditMode() {
		t.Error("the first esc left the search open")
	}
	if ids := markedIDs(m); !slices.Equal(ids, []string{webID}) {
		t.Errorf("marked = %q after the first esc, want [%s]: the search closes first", ids, webID)
	}

	m = feed(t, m, testutil.Key("esc"))
	if ids := markedIDs(m); len(ids) != 0 {
		t.Errorf("marked = %q after the second esc, want none", ids)
	}
}

// A modal takes esc before the table does: cancelling a K modal on a marked row keeps the marks.
func TestEscOnAnOpenModalDoesNotClearTheSelection(t *testing.T) {
	m := markNamed(t, kModel(t, kRowNamed(t, "run1")), "run1")
	m, _ = pressKey(t, m)
	if m.choiceModal == nil {
		t.Fatal("setup: K opened no modal")
	}

	m, cmd := step(t, m, testutil.Key("esc"))
	m = feed(t, m, testutil.Msgs(cmd)...)

	if m.choiceModal != nil {
		t.Error("esc did not close the K modal")
	}
	if ids := markedIDs(m); !slices.Equal(ids, []string{kRowNamed(t, "run1").id}) {
		t.Errorf("marked = %q after esc on a modal, want the mark kept", ids)
	}
}

// With nothing selected, esc is what it was before the story: it changes nothing, and in
// particular it drops no filter.
func TestEscWithNoSelectionChangesNothing(t *testing.T) {
	m := loadedModel(t)
	m = feed(t, m, testutil.Key("s")) // the stopped token goes off, so api and zombie are hidden
	m = selectNamed(t, m, "web")
	wantName := m.getSelectedContainer().Name
	wantRows := len(m.containerTable.Visible())
	tokens := map[string]bool{}
	for _, label := range filterTokens {
		tokens[label] = m.containerTable.IsTokenActive(label)
	}

	next, cmd := step(t, m, testutil.Key("esc"))

	if cmd != nil || next.footer.IsSet() {
		t.Errorf("esc with no selection returned a command or set the footer %q", next.footer.Text())
	}
	if c := next.getSelectedContainer(); c == nil || c.Name != wantName {
		t.Errorf("the cursor moved off %q", wantName)
	}
	if got := len(next.containerTable.Visible()); got != wantRows {
		t.Errorf("%d rows after esc, want %d: esc dropped a filter", got, wantRows)
	}
	for _, label := range filterTokens {
		if got := next.containerTable.IsTokenActive(label); got != tokens[label] {
			t.Errorf("token %q is %v after esc, was %v", label, got, tokens[label])
		}
	}
	if next.confirmModal != nil || next.choiceModal != nil || len(next.containerTable.BusyLabels()) != 0 {
		t.Error("esc opened a modal or started an action")
	}
}

// ── Criterion 4: the marks follow the ID ─────────────────────────────────────

func containerWith(id, name, state string) docker.Container {
	return docker.Container{ID: id, Name: name, Image: "busybox", State: state}
}

// A refresh that reorders the list, changes values and drops a container: the marks follow the
// IDs, and the container that left loses its mark for good.
func TestTheMarksFollowTheContainerIDAcrossARefresh(t *testing.T) {
	m := loadedModel(t) // api bbbb, cache cccc, web aaaa, zombie dddd
	m = markNamed(t, markNamed(t, m, "web"), "cache")

	// web is renamed and changes state, zombie comes first, cache is gone.
	m = feed(t, m, ContainersListMsg{Containers: []docker.Container{
		containerWith("dddd111122223333", "zombie", "exited"),
		containerWith("aaaa111122223333", "web-renamed", "paused"),
		containerWith("bbbb111122223333", "api", "running"),
	}})

	if ids := markedIDs(m); !slices.Equal(ids, []string{"aaaa111122223333"}) {
		t.Errorf("marked = %q after the refresh, want only web's ID: cache is gone, and a mark is an ID, not a name", ids)
	}
	if cols := checkColumns(m); len(cols["web-renamed"]) != 1 {
		t.Errorf("the refreshed row of web shows no check: %v", cols)
	}

	// cache comes back: it was marked before it left, and is not any more.
	m = feed(t, m, ContainersListMsg{Containers: []docker.Container{
		containerWith("cccc111122223333", "cache", "paused"),
		containerWith("aaaa111122223333", "web-renamed", "paused"),
	}})
	if ids := markedIDs(m); !slices.Equal(ids, []string{"aaaa111122223333"}) {
		t.Errorf("marked = %q after cache returned, want it unmarked", ids)
	}
}

// A mark outlives what hides its row: the state filters, `z`, a search, a sort and a refresh read
// again are not clears. (That `z` keeps the selection is PROPOSED and is an open question.)
func TestAFilterHidingAMarkedRowDoesNotClearItsMark(t *testing.T) {
	m := markNamed(t, loadedModel(t), "api") // exited
	apiID := "bbbb111122223333"

	for name, keys := range map[string][]string{
		"z, back to running only": {"z"},
		"the running token only":  {"s", "p", "t"}, // turns three of the four tokens off again
		"a sort":                  {".", "."},
	} {
		t.Run(name, func(t *testing.T) {
			next := feed(t, m, testutil.Keys(keys...)...)
			if ids := markedIDs(next); !slices.Equal(ids, []string{apiID}) {
				t.Errorf("marked = %q after %v, want [%s]", ids, keys, apiID)
			}
		})
	}

	t.Run("z hides the row and the mark waits", func(t *testing.T) {
		next := feed(t, m, testutil.Key("z"))
		if slices.ContainsFunc(next.containerTable.Visible(), func(c docker.Container) bool { return c.ID == apiID }) {
			t.Fatal("setup: z left the exited container on screen")
		}
		if ids := markedIDs(next); !slices.Equal(ids, []string{apiID}) {
			t.Errorf("marked = %q while the row is hidden, want [%s]", ids, apiID)
		}
		back := allStates(t, next)
		if cols := checkColumns(back); len(cols["api"]) != 1 {
			t.Errorf("the row is back on screen and shows no check: %v", cols)
		}
	})

	t.Run("a search", func(t *testing.T) {
		next := feed(t, m, testutil.Key("/"))
		next = feed(t, next, testutil.Type("web")...)
		next = feed(t, next, testutil.Key("enter"))
		if ids := markedIDs(next); !slices.Equal(ids, []string{apiID}) {
			t.Errorf("marked = %q under a search that hides the row, want [%s]", ids, apiID)
		}
	})

	t.Run("the list read again", func(t *testing.T) {
		next := feed(t, m, testutil.Key("z"))
		next = feed(t, next, ContainersListMsg{Containers: containerFixtures()})
		if ids := markedIDs(next); !slices.Equal(ids, []string{apiID}) {
			t.Errorf("marked = %q after a refresh with the row hidden, want [%s]", ids, apiID)
		}
	})
}

// ctrl+r reads the list again: it is not a clear either.
func TestARefreshKeyKeepsTheSelection(t *testing.T) {
	m := markNamed(t, loadedModel(t), "web")
	m = feed(t, m, testutil.Key("ctrl+r"))
	if ids := markedIDs(m); !slices.Equal(ids, []string{webID}) {
		t.Errorf("marked = %q after ctrl+r, want [%s]", ids, webID)
	}
}

// ── Criterion 10: an empty table stays a table ───────────────────────────────

func TestAnEmptyContainersTableStaysATableWithMarkingOn(t *testing.T) {
	for name, m := range map[string]Model{
		"no container at all":    newTestModel(t),
		"every row filtered out": filteredOutModel(t),
	} {
		t.Run(name, func(t *testing.T) {
			m = feed(t, m, testutil.Key(keymap.Space), testutil.Key("esc"))
			screen := ansi.Strip(m.Render())
			if !strings.Contains(screen, "Name") {
				t.Errorf("the empty table lost its header (Rule 139):\n%s", screen)
			}
			if strings.Contains(screen, datatable.MarkGlyph) {
				t.Errorf("an empty table shows a mark:\n%s", screen)
			}
			if got, ok := selectedHeader(m); ok {
				t.Errorf("the header says %q on an empty table", got)
			}
		})
	}
}

// ── Criterion 9: the first Space says where the pause went ───────────────────

var theKKey = regexp.MustCompile(`\bK\b`)

// firstSpace presses Space on the first running container of a fresh model and returns the model
// and what Update returned run to its end. The engine is the fake one, strict: a Space that still
// paused would reach it and fail the test with the argv it received, never a real engine.
func firstSpace(t *testing.T) (Model, []tea.Msg) {
	t.Helper()
	installEngine(t, runEngine(t, engine.Docker)) // also shortens the footer timer
	m := kModel(t, kRowNamed(t, "run1"))
	next, cmd := step(t, m, testutil.Key(keymap.Space))
	return next, testutil.Msgs(cmd)
}

// The first Space, in a session, marks the row and says in the footer, at level Info and with
// one expiry timer, that the pause is in K. The wording is PROPOSED: it has to name K and the
// pause, and must not read as an error.
func TestTheFirstSpaceSaysThePauseIsInK(t *testing.T) {
	m, after := firstSpace(t)

	if ids := markedIDs(m); !slices.Equal(ids, []string{kRowNamed(t, "run1").id}) {
		t.Errorf("marked = %q, want the row marked: the tip does not replace the mark", ids)
	}
	if !m.footer.IsSet() {
		t.Fatal("the first Space said nothing: a user who pressed it to pause does not learn where the pause went")
	}
	if m.footer.Level() != sharedcomponents.LevelInfo {
		t.Errorf("the tip is at level %v, want Info (Rule 128): nothing was refused", m.footer.Level())
	}
	text := m.footer.Text()
	if !theKKey.MatchString(text) || !strings.Contains(strings.ToLower(text), "pause") {
		t.Errorf("the tip reads %q, want it to name K and the pause", text)
	}
	if ids := footerTimers(after); len(ids) != 1 || ids[0] != m.footer.ID() {
		t.Errorf("footer timers = %v, want exactly one, for the tip %d (Rule 128)", ids, m.footer.ID())
	}
}

// At most once per session: not again while it is on screen, and not after it expired.
func TestTheTipIsShownAtMostOncePerSession(t *testing.T) {
	m, _ := firstSpace(t)
	if !m.footer.IsSet() {
		t.Fatal("setup: the first Space said nothing")
	}
	firstID, firstText := m.footer.ID(), m.footer.Text()

	// Again while the tip is still on screen: the same message, no second one, no second timer.
	again, cmd := step(t, m, testutil.Key(keymap.Space))
	if again.footer.ID() != firstID || again.footer.Text() != firstText {
		t.Errorf("a second Space re-posted the tip (id %d, %q), want the first one left alone (id %d)", again.footer.ID(), again.footer.Text(), firstID)
	}
	if ids := footerTimers(testutil.Msgs(cmd)); len(ids) != 0 {
		t.Errorf("a second Space armed %d timer(s), want none", len(ids))
	}

	// After it expired, and on other rows, nothing comes back.
	expired := feed(t, again, sharedcomponents.ClearFooterMsg{ID: firstID})
	if expired.footer.IsSet() {
		t.Fatalf("setup: the tip did not expire: %q", expired.footer.Text())
	}
	for _, name := range []string{"pau1", "ex000", "run1"} {
		expired = feed(t, selectNamed(t, expired, name), testutil.Key(keymap.Space))
		if expired.footer.IsSet() {
			t.Errorf("Space on %s says %q: the tip is for the first Space of the session only", name, expired.footer.Text())
		}
	}
}

// Marking is not the occasion for any other message: `z`, a search or esc before the first Space
// do not use up the tip, and K never shows it.
func TestOnlyTheFirstSpaceShowsTheTip(t *testing.T) {
	installEngine(t, runEngine(t, engine.Docker))
	m := kModel(t, kRowNamed(t, "run1"))
	for _, key := range []string{"down", "up", "esc", "/", "esc"} {
		m = feed(t, m, testutil.Key(key))
		if theKKey.MatchString(m.footer.Text()) && strings.Contains(strings.ToLower(m.footer.Text()), "pause") {
			t.Fatalf("%q showed the tip: %q", key, m.footer.Text())
		}
	}
	m, _ = pressKey(t, m)
	m = feed(t, m, sharedcomponents.ChoiceModalCancelledMsg{})
	if m.footer.IsSet() {
		t.Errorf("K then cancel left the footer at %q", m.footer.Text())
	}
	m = feed(t, m, testutil.Key(keymap.Space))
	if !m.footer.IsSet() {
		t.Error("the first Space said nothing after other keys: they used up the tip")
	}
}

// ── Criterion 7: the pause stays possible without Space ──────────────────────

// K offers Pause on a running container and Resume on a paused one, and runs them on the row
// under the cursor. A mark would make K act on the selection instead (OC-55), so the marks set
// here are removed again with Space before K is pressed: an empty selection is the row.
func TestKPausesAndResumesTheRowUnderTheCursorOnceTheMarksAreRemoved(t *testing.T) {
	cases := []struct{ row, label, verb, want string }{
		{"run1", "Pause", "pause", "Paused 'run1'"},
		{"pau1", "Resume", "unpause", "Resumed 'pau1'"},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, c := range cases {
			t.Run(c.verb, func(t *testing.T) {
				row := kRowNamed(t, c.row)
				fake := installEngine(t, shape, verbOK(c.verb, row.id))

				m := kModel(t, row)
				m = markNamed(t, m, "ex000") // another row
				m = markNamed(t, m, row.name)
				m = markNamed(t, m, "ex000") // unmarked again
				m = markNamed(t, m, row.name)
				if marked := markedIDs(m); len(marked) != 0 {
					t.Fatalf("setup: marked = %q, want none", marked)
				}
				m, _ = pressKey(t, m)
				if !slices.Contains(modalOffers(m), c.label) {
					t.Fatalf("K on a %s container offers %q, want %q among them", row.state, modalOffers(m), c.label)
				}
				m, cmd := pickInModal(t, m, c.label)
				after, next := answered(t, m, cmd)

				wantJournal(t, fake, []string{c.verb, row.id})
				wantSuccess(t, after, next, c.want)
			})
		}
	})
}

// Without any mark, K does it exactly the same (non-regression of OC-29).
func TestKPausesWithNoSelection(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		row := kRowNamed(t, "run1")
		fake := installEngine(t, shape, verbOK("pause", row.id))

		m, _ := pressKey(t, kModel(t, row))
		m, cmd := pickInModal(t, m, "Pause")
		answered(t, m, cmd)

		wantJournal(t, fake, []string{"pause", row.id})
	})
}

// ── Review fixes: the tip and the marks of a view whose engine went away ─────

// A Warning or an Error on screen is never replaced by the tip (Rule 128), and the tip is not
// used up by a Space that could not show it: it comes with the next Space once the error left.
func TestTheTipNeverHidesAnErrorAndWaitsForTheNextSpace(t *testing.T) {
	m := feed(t, loadedModel(t), ContainersListMsg{Err: errors.New("boom")})
	const failed = "Failed to load containers — check logs"
	footerIsExactly(t, m, sharedcomponents.LevelError, failed)
	errID := m.footer.ID()

	m = markNamed(t, m, "web")

	footerIsExactly(t, m, sharedcomponents.LevelError, failed)
	if m.footer.ID() != errID {
		t.Error("the first Space re-posted the footer over the error")
	}
	m = feed(t, m, sharedcomponents.ClearFooterMsg{ID: errID})
	if m.footer.IsSet() {
		t.Fatalf("setup: the error did not expire: %q", m.footer.Text())
	}

	m = markNamed(t, m, "web") // unmarks: the tip is about the first Space that can be heard

	footerIsExactly(t, m, sharedcomponents.LevelInfo, markTip)
}

// An engine that cannot be asked empties the table and keeps the marks: nothing that re-applies
// the list (ctrl+r, the scans joined, an update check, z, a metrics merge) forgets them. Only a
// new list from the engine prunes.
func TestMarksSurviveAnUnavailableEngineAndEveryReapplication(t *testing.T) {
	useEngine(t, engine.Docker)
	m := markNamed(t, markNamed(t, loadedModel(t), "web"), "api")
	m = feed(t, m, ContainersListMsg{Err: &docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: engine.Docker, Label: "docker ps"}})
	if len(m.containerTable.Items()) != 0 {
		t.Fatal("setup: the table still holds rows with the engine down")
	}
	if n := m.containerTable.MarkCount(); n != 2 {
		t.Fatalf("MarkCount = %d with the engine down, want the 2 marks kept", n)
	}

	for name, msg := range map[string]tea.Msg{
		"ctrl+r":            testutil.Key("ctrl+r"),
		"the scans joined":  ImageScansLoadedMsg{},
		"an update check":   ContainerUpdatesCheckedMsg{},
		"z":                 testutil.Key("z"),
		"a metrics merge":   ContainerMetricsMsg{Metrics: map[string]docker.Container{}},
		"the engine's list": nil,
	} {
		if msg == nil {
			continue
		}
		m = feed(t, m, msg)
		if n := m.containerTable.MarkCount(); n != 2 {
			t.Errorf("after %s MarkCount = %d, want 2", name, n)
		}
	}

	// The engine is back and web is gone: only a list that succeeded prunes.
	m = feed(t, m, ContainersListMsg{Containers: []docker.Container{containerWith("bbbb111122223333", "api", "running")}})
	if ids := markedIDs(m); !slices.Equal(ids, []string{"bbbb111122223333"}) || m.containerTable.MarkCount() != 1 {
		t.Errorf("after the engine's list marked = %q (count %d), want only api", ids, m.containerTable.MarkCount())
	}
}
