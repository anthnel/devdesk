package datatable

import (
	"slices"
	"strings"
	"testing"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-56 (DEVDESK-871): Space marks rows, in the component and not in one view (criterion 6).
//
// What the tests below hold, written from the criteria and not read back from the code:
//
//   - the marking is OFF unless Config.Marking is set: a table that does not ask never reacts to
//     Space, and no existing table changes (criterion 6);
//   - Space marks the row under the cursor, and again unmarks it (criterion 1); a mark is an
//     identity (Config.Key), so it follows the item through sort, filter, scope and refresh
//     (criterion 4), a row that is no longer in the list loses its mark and does not get it back;
//   - a mark is shown by a dedicated column (MarkColumn): untitled, SizingFixed, IconColumnWidth,
//     no Less, no Search, plain text `✓` (Rule 122), empty for an unmarked row, and never the
//     activity column (Rule 125, criterion 2);
//   - esc closes the search that has the keyboard first, and only then clears the marks; with no
//     marks it does nothing a table did not do before (criterion 3);
//   - Space is a character while the search has the keyboard, and a paste never marks (Rule 111);
//   - an empty table stays a table (Rule 139, criterion 10).
//
// The API these tests pin (proposed, see marks.go for the red-phase stubs): Config.Marking,
// MarkColumn, MarkGlyph, and on the Model Marking, IsMarked, MarkCount, MarkedKeys, Marked and
// ClearMarks. No test calls t.Parallel.

// Column indexes of marksConfig: the activity column, the mark column, then the data.
const (
	markIndicatorAt = 0
	markAt          = 1
	markNameAt      = 2
)

// marksConfig is a table with an activity column, a mark column, a Name column (the identity) and
// an Optional Size column that a narrow table drops.
func marksConfig(marking bool) Config[row] {
	return Config[row]{
		Marking:    marking,
		Key:        func(r row) string { return r.Name },
		SortColumn: markNameAt,
		Tokens:     []components.FilterToken{{Label: "running"}},
		TokenMatch: func(r row, active map[string]bool) bool { return !active["running"] || r.State == "running" },
		Columns: []Column[row]{
			IndicatorColumn(stateOf, nil, nil),
			MarkColumn[row](),
			{
				Title: "Name", Sizing: SizingContent, MinWidth: 12,
				Cell:   func(r row) string { return r.Name },
				Less:   func(a, b row) bool { return a.Name < b.Name },
				Search: func(r row) string { return r.Name },
			},
			{
				Title: "Size", Sizing: SizingFixed, Optional: true, MinWidth: 10,
				Cell: func(r row) string { return strings.Repeat("#", r.Size) },
			},
		},
	}
}

func marksTable(t *testing.T, marking bool, items ...row) Model[row] {
	t.Helper()
	m := New(marksConfig(marking))
	m.Resize(80, 10)
	if len(items) == 0 {
		items = fixtures() // api, cache, web
	}
	m.SetItems(items)
	return m
}

// onRow puts the cursor on the row of the item called name, which must be on screen.
func onRow(t *testing.T, m *Model[row], name string) {
	t.Helper()
	i := slices.IndexFunc(m.Visible(), func(r row) bool { return r.Name == name })
	if i < 0 {
		t.Fatalf("%q is not on screen; Visible() = %v", name, names(m.Visible()))
	}
	m.SetCursor(i)
}

// space presses Space on the row called name.
func space(t *testing.T, m *Model[row], name string) tea.Cmd {
	t.Helper()
	onRow(t, m, name)
	return m.Update(testutil.Key("space"))
}

// markCell is the cell of the mark column of the row of the item called name.
func markCell(t *testing.T, m *Model[row], name string) string {
	t.Helper()
	i := slices.IndexFunc(m.Visible(), func(r row) bool { return r.Name == name })
	if i < 0 {
		t.Fatalf("%q is not on screen; Visible() = %v", name, names(m.Visible()))
	}
	return m.Table().Rows()[i][markAt]
}

func wantMarked(t *testing.T, m *Model[row], want ...string) {
	t.Helper()
	got := m.MarkedKeys()
	slices.Sort(got)
	want = slices.Clone(want)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("MarkedKeys() = %q, want %q", got, want)
	}
	if m.MarkCount() != len(want) {
		t.Errorf("MarkCount() = %d, want %d", m.MarkCount(), len(want))
	}
}

// ── Criterion 6: off by default, on when asked ───────────────────────────────

// A table that does not set Config.Marking never reacts to Space: the keys, the rows and the
// cursor are what they were before the story.
func TestMarkingIsOffUnlessTheConfigAsksForIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		m    Model[row]
	}{
		{"a plain table", loaded(t)},
		{"a table with a mark column but Marking off", marksTable(t, false)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.m
			before := m.Table().Rows()

			cmd := m.Update(testutil.Key("space"))

			if m.Marking() {
				t.Error("Marking() = true on a table that did not ask for it")
			}
			if cmd != nil {
				t.Errorf("Space returned a command on a table with no marking")
			}
			if m.MarkCount() != 0 || len(m.MarkedKeys()) != 0 {
				t.Errorf("Space marked %q on a table with no marking", m.MarkedKeys())
			}
			if after := m.Table().Rows(); !equalRows(before, after) {
				t.Errorf("Space changed the rows of a table with no marking:\nbefore %v\nafter  %v", before, after)
			}
		})
	}
}

// Esc on such a table is not a clear either: nothing was ever marked, and nothing else changes.
func TestEscOnATableWithNoMarkingIsInert(t *testing.T) {
	m := loaded(t)
	m.SetCursor(1)
	before := m.Table().Rows()

	if cmd := m.Update(testutil.Key("esc")); cmd != nil {
		t.Error("esc returned a command on a table with no marking")
	}
	if got := m.Cursor(); got != 1 {
		t.Errorf("cursor = %d after esc, want it where it was (1)", got)
	}
	if !equalRows(before, m.Table().Rows()) {
		t.Error("esc changed the rows of a table with no marking")
	}
}

func TestMarkingIsReportedWhenTheConfigAsksForIt(t *testing.T) {
	m := marksTable(t, true)
	if !m.Marking() {
		t.Error("Marking() = false on a table configured with Marking")
	}
}

// Like the busy set, a mark is held on Config.Key: without an identity there is nothing to follow
// a row across a refresh with, and a mark that cannot follow would be a lie.
func TestMarkingNeedsAKey(t *testing.T) {
	cfg := marksConfig(true)
	cfg.Key = nil
	m := New(cfg)
	m.Resize(80, 10)
	m.SetItems(fixtures())

	m.Update(testutil.Key("space"))

	if m.MarkCount() != 0 {
		t.Errorf("Space marked %q with no Config.Key", m.MarkedKeys())
	}
}

func equalRows(a, b []table.Row) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !slices.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

// ── Criterion 1: Space marks and unmarks the row under the cursor ────────────

func TestSpaceMarksTheRowUnderTheCursorAndAgainUnmarksIt(t *testing.T) {
	m := marksTable(t, true)

	space(t, &m, "cache")
	wantMarked(t, &m, "cache")
	if !m.IsMarked("cache") || m.IsMarked("api") || m.IsMarked("web") {
		t.Errorf("IsMarked = api %v, cache %v, web %v, want only cache", m.IsMarked("api"), m.IsMarked("cache"), m.IsMarked("web"))
	}

	space(t, &m, "api")
	wantMarked(t, &m, "cache", "api")

	space(t, &m, "cache")
	wantMarked(t, &m, "api")

	space(t, &m, "api")
	wantMarked(t, &m)
}

// The marked items come back in the order of the list the table holds, whatever the order they
// were marked in and the order they are shown in.
func TestMarkedItemsComeBackInTheOrderOfItems(t *testing.T) {
	m := marksTable(t, true) // Items(): api, cache, web
	m.CycleSort()            // Name descending on screen: web, cache, api
	space(t, &m, "web")
	space(t, &m, "api")

	if got := m.MarkedKeys(); !slices.Equal(got, []string{"api", "web"}) {
		t.Errorf("MarkedKeys() = %q, want the order of Items(): [api web]", got)
	}
	if got := names(m.Marked()); !slices.Equal(got, []string{"api", "web"}) {
		t.Errorf("Marked() = %q, want the items in the order of Items(): [api web]", got)
	}
}

// ── Criterion 2: the mark column ─────────────────────────────────────────────

// The column is declared the way every glyph column is (Rule 125), and it carries nothing a sort
// or a search could use: it is not an activity column and not a data column.
func TestTheMarkColumnHasTheShapeOfAGlyphColumn(t *testing.T) {
	c := MarkColumn[row]()
	if c.Title != "" {
		t.Errorf("Title = %q, want none: the glyph reads without a header", c.Title)
	}
	if c.Sizing != SizingFixed || c.MinWidth != IconColumnWidth {
		t.Errorf("Sizing/MinWidth = %v/%d, want SizingFixed/IconColumnWidth (%d)", c.Sizing, c.MinWidth, IconColumnWidth)
	}
	if c.Indicator != nil {
		t.Error("the mark column declares an Indicator: it is never the activity column (Rule 125)")
	}
	if c.Less != nil || c.Search != nil {
		t.Error("the mark column declares Less or Search: nobody sorts or searches by a tick")
	}
	if c.Optional {
		t.Error("the mark column is Optional: it would be dropped before the data it marks")
	}
}

// MarkGlyph is the one the story names: readable without colour.
func TestTheMarkGlyphIsACheckMark(t *testing.T) {
	if MarkGlyph != "✓" {
		t.Errorf("MarkGlyph = %q, want %q", MarkGlyph, "✓")
	}
}

// A marked row carries the glyph in the mark column, as plain text (Rule 122: nothing of colour
// is in the cell, it is measured as it is) that fits the column; an unmarked row is empty.
func TestAMarkedRowShowsAPlainCheckAndAnUnmarkedRowShowsNothing(t *testing.T) {
	m := marksTable(t, true)
	space(t, &m, "cache")

	if got := markCell(t, &m, "cache"); got != MarkGlyph {
		t.Errorf("mark cell of the marked row = %q, want exactly %q", got, MarkGlyph)
	}
	for _, name := range []string{"api", "web"} {
		if got := markCell(t, &m, name); got != "" {
			t.Errorf("mark cell of the unmarked row %q = %q, want empty", name, got)
		}
	}
	for _, row := range m.Table().Rows() {
		for i, cell := range row {
			if ansi.Strip(cell) != cell {
				t.Errorf("cell %d of %v carries an escape sequence (Rule 122): %q", i, row, cell)
			}
		}
	}
	if w := ansi.StringWidth(markCell(t, &m, "cache")); w < 1 || w > IconColumnWidth {
		t.Errorf("the mark is %d cells wide, want 1 to %d", w, IconColumnWidth)
	}
}

// What the screen shows: one glyph per marked row in the rendered table, none without a mark, and
// the header still there (Rule 139 is the empty case below).
func TestTheRenderedTableShowsOneCheckPerMarkedRow(t *testing.T) {
	m := marksTable(t, true)
	if got := strings.Count(ansi.Strip(m.View()), MarkGlyph); got != 0 {
		t.Fatalf("the table shows %d marks before anything is marked", got)
	}
	space(t, &m, "api")
	space(t, &m, "web")

	if got := strings.Count(ansi.Strip(m.View()), MarkGlyph); got != 2 {
		t.Errorf("the table shows %d marks, want 2 (one per marked row):\n%s", got, ansi.Strip(m.View()))
	}
}

// The mark column is not the activity column: marking a row leaves its activity glyph alone and
// the check never takes its place. On screen a marked running row reads, left to right, the
// activity dot, then the check, then its name.
func TestMarkingNeverTouchesTheActivityColumn(t *testing.T) {
	m := marksTable(t, true)
	dot := indicator.Glyph(indicator.Running, true) // api and web are "running" in the fixtures
	if dot == "" {
		t.Fatal("setup: the running glyph is empty")
	}
	line := func(name string) string {
		for _, l := range strings.Split(ansi.Strip(m.View()), "\n") {
			if strings.Contains(l, name) {
				return l
			}
		}
		t.Fatalf("no line of the table shows %q:\n%s", name, ansi.Strip(m.View()))
		return ""
	}
	if !strings.Contains(line("api"), dot) {
		t.Fatalf("setup: the running row api shows no activity dot: %q", line("api"))
	}

	space(t, &m, "api")
	space(t, &m, "web")

	for _, name := range []string{"api", "web"} {
		l := line(name)
		d, c, n := strings.Index(l, dot), strings.Index(l, MarkGlyph), strings.Index(l, name)
		if d < 0 || c < 0 || d >= c || c >= n {
			t.Errorf("the marked row %s reads %q, want the activity dot, then the check, then the name", name, l)
		}
	}
	if l := line("cache"); strings.Contains(l, MarkGlyph) {
		t.Errorf("the unmarked row cache shows a check: %q", l)
	}
	for i, row := range m.Table().Rows() {
		if strings.Contains(row[markIndicatorAt], MarkGlyph) {
			t.Errorf("row %d (%s) holds the check in the activity cell: %q", i, m.Visible()[i].Name, row[markIndicatorAt])
		}
	}
}

// The glyph column is not cut before the data (Rule 116): on a table too narrow for every column
// the Optional one goes, the mark stays, and the rendered row still fills the viewport.
func TestTheMarkColumnStaysOnANarrowTable(t *testing.T) {
	m := marksTable(t, true)
	m.Resize(30, 10)
	space(t, &m, "api")

	if got, want := m.RenderedWidth(), 30-2; got != want {
		t.Errorf("RenderedWidth() = %d at 30 columns, want %d (Rule 116)", got, want)
	}
	if got := markCell(t, &m, "api"); got != MarkGlyph {
		t.Errorf("mark cell at 30 columns = %q, want %q", got, MarkGlyph)
	}
	if !strings.Contains(ansi.Strip(m.View()), MarkGlyph) {
		t.Errorf("the check is not on screen at 30 columns:\n%s", ansi.Strip(m.View()))
	}
}

// ── Criterion 4: a mark follows the identity ─────────────────────────────────

func TestMarksFollowTheKeyThroughASort(t *testing.T) {
	m := marksTable(t, true)
	space(t, &m, "api")

	m.CycleSort() // Name descending: api is now last

	if got := m.Visible()[len(m.Visible())-1].Name; got != "api" {
		t.Fatalf("setup: api is not last after the sort, Visible() = %v", names(m.Visible()))
	}
	wantMarked(t, &m, "api")
	if got := markCell(t, &m, "api"); got != MarkGlyph {
		t.Errorf("api's mark cell after the sort = %q, want %q", got, MarkGlyph)
	}
	for _, name := range []string{"cache", "web"} {
		if got := markCell(t, &m, name); got != "" {
			t.Errorf("%s's mark cell after the sort = %q, want empty", name, got)
		}
	}
}

// A row a filter hides stays marked (OC-55 will build on it): the search, a toggle token and a
// scope each take the row off the screen without taking its mark.
func TestAMarkedRowHiddenByAFilterStaysMarked(t *testing.T) {
	m := marksTable(t, true)
	space(t, &m, "cache") // exited

	t.Run("search", func(t *testing.T) {
		m := m
		m.Update(testutil.Key("/"))
		for _, msg := range testutil.Type("api") {
			m.Update(msg)
		}
		m.Update(testutil.Key("enter"))
		if got := names(m.Visible()); !slices.Equal(got, []string{"api"}) {
			t.Fatalf("setup: Visible() = %v, want [api]", got)
		}
		wantMarked(t, &m, "cache")
		if got := m.Table().Rows()[0][markAt]; got != "" {
			t.Errorf("the one visible row (api) shows %q in its mark cell, want empty", got)
		}
	})
	t.Run("token", func(t *testing.T) {
		m := m
		m.SetTokenActive("running", true)
		if slices.Contains(names(m.Visible()), "cache") {
			t.Fatalf("setup: the token left cache on screen: %v", names(m.Visible()))
		}
		wantMarked(t, &m, "cache")
		m.SetTokenActive("running", false)
		if got := markCell(t, &m, "cache"); got != MarkGlyph {
			t.Errorf("cache's mark cell once the token is off = %q, want %q", got, MarkGlyph)
		}
	})
	t.Run("scope", func(t *testing.T) {
		m := m
		m.SetScope(func(r row) bool { return r.Name == "web" })
		if got := names(m.Visible()); !slices.Equal(got, []string{"web"}) {
			t.Fatalf("setup: Visible() = %v, want [web]", got)
		}
		wantMarked(t, &m, "cache")
		m.SetScope(nil)
		if got := markCell(t, &m, "cache"); got != MarkGlyph {
			t.Errorf("cache's mark cell once the scope is lifted = %q, want %q", got, MarkGlyph)
		}
	})
}

// The marks survive a refresh of the list: the rows that are still there keep theirs, whatever
// the new order and the new values; a row that is gone loses its mark for good.
func TestARefreshKeepsTheMarksOfTheRowsThatSurvive(t *testing.T) {
	m := marksTable(t, true)
	space(t, &m, "api")
	space(t, &m, "web")

	// A refresh: another order, another value for web, cache and api still there.
	m.SetItems([]row{
		{Name: "web", Size: 5, State: "exited"},
		{Name: "cache", Size: 1, State: "exited"},
		{Name: "api", Size: 3, State: "running"},
	})
	wantMarked(t, &m, "api", "web")
	if got := markCell(t, &m, "web"); got != MarkGlyph {
		t.Errorf("web's mark cell after the refresh = %q, want %q", got, MarkGlyph)
	}

	// api disappears: its mark goes with it.
	m.SetItems([]row{{Name: "web", Size: 5, State: "exited"}, {Name: "cache", Size: 1, State: "exited"}})
	wantMarked(t, &m, "web")

	// And it does not come back with the row.
	m.SetItems(fixtures())
	wantMarked(t, &m, "web")
	if got := markCell(t, &m, "api"); got != "" {
		t.Errorf("api's mark cell after it reappeared = %q, want empty: a row that was gone lost its mark", got)
	}
}

// A row hidden by a filter is not a row that is gone: a refresh under an active scope keeps the
// mark of a hidden item that is still in the list, and drops the one of an item that is not.
func TestARefreshUnderAFilterKeepsTheMarksOfHiddenRows(t *testing.T) {
	m := marksTable(t, true)
	space(t, &m, "cache")
	space(t, &m, "web")
	m.SetScope(func(r row) bool { return r.Name == "api" })
	wantMarked(t, &m, "cache", "web")

	m.SetItems([]row{{Name: "api", Size: 3, State: "running"}, {Name: "cache", Size: 1, State: "exited"}}) // web is gone
	wantMarked(t, &m, "cache")

	m.SetScope(nil)
	if got := markCell(t, &m, "cache"); got != MarkGlyph {
		t.Errorf("cache's mark cell once the scope is lifted = %q, want %q", got, MarkGlyph)
	}
}

// Sorting, toggling a token and re-reading the list are not clears: only esc and ClearMarks are.
func TestNothingButEscAndClearMarksClearsTheMarks(t *testing.T) {
	m := marksTable(t, true)
	space(t, &m, "cache")

	m.CycleSort()
	m.SetTokenActive("running", true)
	m.SetTokenActive("running", false)
	m.SetItems(m.Items())
	m.Remeasure()
	m.Resize(100, 12)
	wantMarked(t, &m, "cache")

	m.ClearMarks()
	wantMarked(t, &m)
	for _, name := range names(m.Visible()) {
		if got := markCell(t, &m, name); got != "" {
			t.Errorf("%s's mark cell after ClearMarks = %q, want empty", name, got)
		}
	}
}

// ── Criterion 3: esc ─────────────────────────────────────────────────────────

func TestEscClearsTheMarksEvenTheOnesAFilterHides(t *testing.T) {
	m := marksTable(t, true)
	space(t, &m, "cache")
	space(t, &m, "web")
	m.SetScope(func(r row) bool { return r.Name == "api" }) // cache and web are hidden, still marked
	wantMarked(t, &m, "cache", "web")

	cmd := m.Update(testutil.Key("esc"))

	wantMarked(t, &m)
	if cmd != nil {
		t.Error("esc returned a command: clearing the marks is state, not I/O")
	}
	m.SetScope(nil)
	for _, name := range names(m.Visible()) {
		if got := markCell(t, &m, name); got != "" {
			t.Errorf("%s still shows %q after esc", name, got)
		}
	}
}

// The bar that has the keyboard closes first: the first esc leaves the search (the query is
// dropped, as before the story) and keeps the marks, the second one clears them.
func TestEscClosesTheSearchBeforeItClearsTheMarks(t *testing.T) {
	m := marksTable(t, true)
	space(t, &m, "api")
	m.Update(testutil.Key("/"))
	for _, msg := range testutil.Type("we") {
		m.Update(msg)
	}
	if !m.InEditMode() {
		t.Fatal("setup: the search does not have the keyboard")
	}

	m.Update(testutil.Key("esc"))

	if m.InEditMode() {
		t.Error("the first esc left the search open")
	}
	if q := m.FilterBar().SearchQuery(); q != "" {
		t.Errorf("the first esc left the query %q", q)
	}
	wantMarked(t, &m, "api")

	m.Update(testutil.Key("esc"))
	wantMarked(t, &m)
}

// With nothing marked, esc is what it was: it does not clear a confirmed search or a token, and
// it does not move the cursor.
func TestEscWithNoMarksChangesNothing(t *testing.T) {
	m := marksTable(t, true)
	m.Update(testutil.Key("/"))
	for _, msg := range testutil.Type("e") { // cache, web
		m.Update(msg)
	}
	m.Update(testutil.Key("enter"))
	m.SetTokenActive("running", true)
	m.SetCursor(0)
	visible, cursor, query := names(m.Visible()), m.Cursor(), m.FilterBar().SearchQuery()

	cmd := m.Update(testutil.Key("esc"))

	if cmd != nil {
		t.Error("esc with no marks returned a command")
	}
	if got := names(m.Visible()); !slices.Equal(got, visible) {
		t.Errorf("Visible() = %v after esc, was %v", got, visible)
	}
	if m.Cursor() != cursor {
		t.Errorf("cursor = %d after esc, was %d", m.Cursor(), cursor)
	}
	if q := m.FilterBar().SearchQuery(); q != query {
		t.Errorf("query = %q after esc, was %q", q, query)
	}
	if !m.IsTokenActive("running") {
		t.Error("esc turned a toggle token off")
	}
}

// ── Rule 111: Space is a character in a field, and a paste is not a key ──────

func TestSpaceIsACharacterWhileTheSearchHasTheKeyboard(t *testing.T) {
	m := marksTable(t, true)
	onRow(t, &m, "api")
	m.Update(testutil.Key("/"))

	m.Update(testutil.Key("a"))
	m.Update(testutil.Key("space"))
	m.Update(testutil.Key("b"))

	if q := m.FilterBar().SearchQuery(); q != "a b" {
		t.Errorf("query = %q, want %q: Space is typed in the search", q, "a b")
	}
	wantMarked(t, &m)
}

func TestAPasteMarksNothing(t *testing.T) {
	t.Run("in the table", func(t *testing.T) {
		m := marksTable(t, true)
		onRow(t, &m, "api")
		m.Update(testutil.Paste("a b"))
		m.Update(testutil.Paste(" "))
		wantMarked(t, &m)
	})
	t.Run("in the search", func(t *testing.T) {
		m := marksTable(t, true)
		onRow(t, &m, "api")
		m.Update(testutil.Key("/"))
		m.Update(testutil.Paste("a b"))
		wantMarked(t, &m)
	})
}

// ── Criterion 10: an empty table stays a table ───────────────────────────────

func TestAnEmptyTableStaysATableAndSpaceMarksNothing(t *testing.T) {
	m := marksTable(t, true)
	m.SetItems(nil)

	m.Update(testutil.Key("space"))
	m.Update(testutil.Key("esc"))

	wantMarked(t, &m)
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "Name") {
		t.Errorf("an empty marking table lost its header (Rule 139):\n%s", view)
	}
	if strings.Contains(view, MarkGlyph) {
		t.Errorf("an empty table shows a mark:\n%s", view)
	}
}

// A table whose rows are all hidden by the search stays a table too, marks or not.
func TestAMarkedTableWithEveryRowFilteredOutStaysATable(t *testing.T) {
	m := marksTable(t, true)
	space(t, &m, "api")
	m.Update(testutil.Key("/"))
	for _, msg := range testutil.Type("zzz") {
		m.Update(msg)
	}
	m.Update(testutil.Key("enter"))

	m.Update(testutil.Key("space")) // no row under the cursor

	wantMarked(t, &m, "api")
	if !strings.Contains(ansi.Strip(m.View()), "Name") {
		t.Errorf("a table with every row filtered out lost its header (Rule 139):\n%s", ansi.Strip(m.View()))
	}
}

// ── Review fixes ─────────────────────────────────────────────────────────────

// An empty Key identifies nothing (MarkBusy ignores it too): it is never marked.
func TestARowWithAnEmptyKeyIsNotMarked(t *testing.T) {
	m := marksTable(t, true, row{Name: "", State: "running"})

	m.Update(testutil.Key("space"))

	wantMarked(t, &m)
}

// Refresh rebuilds the rows from the items held and never prunes; only a new list does.
func TestRefreshKeepsTheMarksOfAnEmptiedTable(t *testing.T) {
	m := marksTable(t, true)
	space(t, &m, "api")

	m.SetItemsKeepingMarks(nil)
	m.Refresh()
	m.SetItemsKeepingMarks(m.Items())

	if m.MarkCount() != 1 {
		t.Errorf("MarkCount() = %d after an emptied list and a refresh, want the mark kept", m.MarkCount())
	}
	if got := m.MarkedKeys(); len(got) != 0 {
		t.Errorf("MarkedKeys() = %q with no items, want none (the selection is unresolved)", got)
	}

	m.SetItems(fixtures())
	wantMarked(t, &m, "api")
	m.SetItems(nil)
	wantMarked(t, &m)
}
