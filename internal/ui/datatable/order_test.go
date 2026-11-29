package datatable

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-57 (DEVDESK-872): SetOrder puts the items in an order the view computes and leaves the column
// sort alone. The tests use marksConfig (a Key, a token, marking, Name sorted ascending) and an
// order that no column sort gives: by size ascending, which is cache, web, api on fixtures().

// bySize is the order under test: a permutation of what it is given.
func bySize(items []row) []row {
	slices.SortStableFunc(items, func(a, b row) int { return a.Size - b.Size })
	return items
}

func orderTable(t *testing.T) Model[row] {
	t.Helper()
	m := marksTable(t, true)
	m.SetOrder(bySize)
	return m
}

func wantNames(t *testing.T, m *Model[row], want ...string) {
	t.Helper()
	if got := names(m.Visible()); !slices.Equal(got, want) {
		t.Errorf("Visible() = %q, want %q", got, want)
	}
}

func TestSetOrderOrdersTheRowsAndKeepsTheSort(t *testing.T) {
	m := marksTable(t, true)
	column0, desc0 := m.SortState()
	wantNames(t, &m, "api", "cache", "web")

	m.SetOrder(bySize)

	wantNames(t, &m, "cache", "web", "api")
	if column, desc := m.SortState(); column != column0 || desc != desc0 {
		t.Errorf("SortState = (%d, %v) while ordered, want (%d, %v)", column, desc, column0, desc0)
	}
	if title := m.Table().Columns()[markNameAt].Title; strings.ContainsAny(title, "▲▼") {
		t.Errorf("the Name header is %q while an order is set: an arrow would name a sort that is not applied", title)
	}
}

func TestSetOrderNilGivesBackExactlyTheSort(t *testing.T) {
	for _, tc := range []struct {
		name   string
		column int
		desc   bool
	}{
		{"name ascending", markNameAt, false},
		{"name descending", markNameAt, true},
		{"no explicit sort", -1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := marksTable(t, true)
			m.SetSort(tc.column, tc.desc)
			before, header := names(m.Visible()), m.View()

			m.SetOrder(bySize)
			m.SetOrder(nil)

			if column, desc := m.SortState(); column != tc.column || desc != tc.desc {
				t.Errorf("SortState = (%d, %v), want (%d, %v)", column, desc, tc.column, tc.desc)
			}
			wantNames(t, &m, before...)
			if got := m.View(); got != header {
				t.Errorf("the table drawn after SetOrder(nil) differs from the one before:\n%s\nwant\n%s", got, header)
			}
		})
	}
}

// The order is applied again by every path that rebuilds the rows.
func TestTheOrderSurvivesEveryRebuild(t *testing.T) {
	next := []row{
		{Name: "zed", Size: 9, State: "running"}, {Name: "api", Size: 3, State: "running"},
		{Name: "cache", Size: 1, State: "exited"}, {Name: "web", Size: 2, State: "running"},
	}
	for _, tc := range []struct {
		name string
		do   func(m *Model[row])
		want []string
	}{
		{"SetItems", func(m *Model[row]) { m.SetItems(next) }, []string{"cache", "web", "api", "zed"}},
		{"SetItemsKeepingMarks", func(m *Model[row]) { m.SetItemsKeepingMarks(next) }, []string{"cache", "web", "api", "zed"}},
		{"Refresh", func(m *Model[row]) { m.Refresh() }, []string{"cache", "web", "api"}},
		{"a token", func(m *Model[row]) { m.SetTokenActive("running", true) }, []string{"web", "api"}},
		{"a scope", func(m *Model[row]) { m.SetScope(func(r row) bool { return r.Name != "web" }) }, []string{"cache", "api"}},
		{"a search", func(m *Model[row]) {
			for _, msg := range append(testutil.Keys("/"), testutil.Type("a")...) {
				m.Update(msg)
			}
			m.Update(testutil.Key("enter"))
		}, []string{"cache", "api"}},
		{"a mark", func(m *Model[row]) { space(t, m, "web") }, []string{"cache", "web", "api"}},
		{"the sort key", func(m *Model[row]) { m.Update(testutil.Key(".")) }, []string{"cache", "web", "api"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := orderTable(t)
			tc.do(&m)
			wantNames(t, &m, tc.want...)
		})
	}
}

// `.` still moves the column sort under the order, and lifting the order shows the new sort.
func TestTheSortKeyMovesTheSortUnderTheOrder(t *testing.T) {
	m := orderTable(t)
	m.Update(testutil.Key("."))
	if column, desc := m.SortState(); column != markNameAt || !desc {
		t.Fatalf("SortState = (%d, %v) after one `.`, want (name, desc)", column, desc)
	}
	m.SetOrder(nil)
	wantNames(t, &m, "web", "cache", "api")
}

// An order function that loses or duplicates an item would hide a container or run an action on
// one identity twice: the table falls back on the column sort.
func TestAnOrderThatIsNotAPermutationIsIgnored(t *testing.T) {
	for name, order := range map[string]func([]row) []row{
		"drops a row":      func(items []row) []row { return items[:len(items)-1] },
		"duplicates a row": func(items []row) []row { items[len(items)-1] = items[0]; return items },
		"adds a row":       func(items []row) []row { return append(items, items[0]) },
		"invents a row":    func(items []row) []row { items[0].Name = "ghost"; return items },
	} {
		t.Run(name, func(t *testing.T) {
			m := marksTable(t, true)
			m.SetOrder(order)
			wantNames(t, &m, "api", "cache", "web")
			if got := len(m.Table().Rows()); got != 3 {
				t.Errorf("%d rows drawn, want 3", got)
			}
		})
	}
}

// The function is given a copy: a refused order leaves the items the table holds as they were.
func TestARefusedOrderDoesNotTouchTheItems(t *testing.T) {
	m := marksTable(t, true)
	m.SetOrder(func(items []row) []row { items[0].Name = "ghost"; return items[:1] })
	if got := names(m.Items()); !slices.Equal(got, []string{"api", "cache", "web"}) {
		t.Errorf("Items() = %q after a refused order", got)
	}
}

// An empty table accepts the order and keeps it for the list that comes next.
func TestSetOrderOnAnEmptyTableIsKept(t *testing.T) {
	m := New(marksConfig(true))
	m.Resize(80, 10)
	m.SetOrder(bySize)
	if len(m.Visible()) != 0 {
		t.Fatal("rows on an empty table")
	}
	m.SetItems(fixtures())
	wantNames(t, &m, "cache", "web", "api")
}
