package clusters

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-62 (DEVDESK-878), step 62a.2: `.` sorts, `/` filters (Rule 136). While the filter has the keyboard
// the uppercase vocabulary is text (Rule 111).

// sortedBy is the column the table is sorted by, by its title, and the direction.
func sortedBy(m Model) (string, bool) {
	column, desc := m.table.SortState()
	if column < 0 {
		return "", desc
	}
	return m.table.Shapes()[column].Title, desc
}

func TestTheTableOpensSortedByNameAndDotWalksTheColumns(t *testing.T) {
	m := loaded(t, threeClusters()...)
	if title, desc := sortedBy(m); title != "Name" || desc {
		t.Fatalf("the table opens sorted by %q (desc %v), want Name ascending", title, desc)
	}

	// Each column shows its two directions, then the next column takes over.
	var walked []string
	for range 8 {
		m, _ = press(t, m, ".")
		title, desc := sortedBy(m)
		dir := "asc"
		if desc {
			dir = "desc"
		}
		walked = append(walked, title+" "+dir)
	}
	want := []string{
		"Name desc", "Origin asc", "Origin desc", "Nodes asc", "Nodes desc", "State asc", "State desc", "Name asc",
	}
	if !slices.Equal(walked, want) {
		t.Errorf("`.` walked %q, want %q: Name, Origin, Nodes and State sort, the activity column does not", walked, want)
	}
}

func TestEachColumnSortsByItsOwnValue(t *testing.T) {
	m := loaded(t,
		rowOf(clusterOf("x", 1, 2), cluster.OriginOther),   // 1 of 3, partial
		rowOf(clusterOf("y", 1, 0), cluster.OriginDevDesk), // 1 of 1, running
		rowOf(clusterOf("z", 0, 5), cluster.OriginOther),   // 0 of 5, stopped
		rowOf(clusterOf("w", 2, 0), cluster.OriginDevDesk), // 2 of 2, running
		rowOf(clusterOf("v", 0, 0), cluster.OriginOther),   // none, partial
	)
	sortBy := func(presses int) Model {
		s := m
		for range presses {
			s, _ = press(t, s, ".")
		}
		return s
	}

	for _, tc := range []struct {
		name     string
		presses  int
		wantName []string
	}{
		{"Name ascending", 0, []string{"v", "w", "x", "y", "z"}},
		{"Name descending", 1, []string{"z", "y", "x", "w", "v"}},
		// DevDesk before other; ties keep a stable order of the table.
		{"Origin ascending puts DevDesk first", 2, nil},
		// By the nodes that run, then by the nodes there are: 0/0 < 0/5 < 1/1 < 1/3 < 2/2.
		{"Nodes ascending", 4, []string{"v", "z", "y", "x", "w"}},
		{"Nodes descending", 5, []string{"w", "x", "y", "z", "v"}},
		// The state word, alphabetically: partial < running < stopped.
		{"State ascending", 6, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := namesOf(sortBy(tc.presses))
			switch tc.name {
			case "Origin ascending puts DevDesk first":
				if !startsWithAnyOrder(got, "w", "y") {
					t.Errorf("order = %q, want the two DevDesk clusters (w, y) first", got)
				}
			case "State ascending":
				if !startsWithAnyOrder(got, "x", "v") || got[4] != "z" {
					t.Errorf("order = %q, want partial (x, v), then running (y, w), then stopped (z)", got)
				}
			default:
				if !slices.Equal(got, tc.wantName) {
					t.Errorf("order = %q, want %q", got, tc.wantName)
				}
			}
		})
	}
}

// ── The filter (Rule 136) ────────────────────────────────────────────────────

func TestSlashOpensTheFilterAndTheLettersAreText(t *testing.T) {
	m := loaded(t, threeClusters()...)

	m, _ = press(t, m, "/")
	if !m.InEditMode() {
		t.Fatal("/ did not give the keyboard to the filter: the router would keep reading the keys as actions")
	}

	// N, D, Y are actions everywhere else: here they are letters.
	m = typeText(t, m, "NDY")
	if m.footer.IsSet() {
		t.Errorf("typing N, D and Y in the filter fired an action: %q", m.footer.Text())
	}
	if got := m.table.FilterBar().SearchQuery(); got != "NDY" {
		t.Errorf("the filter holds %q, want NDY", got)
	}
}

// The filter carries the name, the origin and the state WORD (review finding A): the Nodes column is not
// searchable, so "0/3 running" (a stopped cluster) is not found by "running", and a count finds nothing.
func TestTheFilterMatchesNameOriginAndState(t *testing.T) {
	m := loaded(t,
		rowOf(clusterOf("alpha", 3, 0), cluster.OriginDevDesk),   // 3/3 running, state running
		rowOf(clusterOf("bravo", 0, 2), cluster.OriginOther),     // 0/2 running, state stopped
		rowOf(clusterOf("charlie", 1, 2), cluster.OriginDevDesk), // 1/3 running, state partial
		rowOf(clusterOf("delta", 0, 3), cluster.OriginOther),     // 0/3 running, state stopped
	)
	filter := func(query string) []string {
		f := typeText(t, feed(t, m, testutil.Key("/")), query)
		return namesOf(f)
	}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"alp", []string{"alpha"}},
		{"other", []string{"bravo", "delta"}},
		{"devdesk", []string{"alpha", "charlie"}},
		{"stopped", []string{"bravo", "delta"}},
		{"partial", []string{"charlie"}},
		// The word of the Nodes cell is not the state: only the cluster whose STATE is running.
		{"running", []string{"alpha"}},
		{"1/3", nil},
		{"3/3", nil},
		{"0/3 running", nil},
		{"zzzz", nil},
	} {
		if got := filter(tc.query); !slices.Equal(got, tc.want) {
			t.Errorf("/%s shows %q, want %q", tc.query, got, tc.want)
		}
	}
}

// Review finding E: the Search of the Origin column is its cell, so a dash finds the rows whose origin
// could not be read, as the user reads it.
func TestTheFilterFindsAnUnknownOriginByItsDash(t *testing.T) {
	m := loaded(t,
		rowOf(clusterOf("alpha", 3, 0), cluster.OriginDevDesk),
		rowOf(clusterOf("bravo", 2, 0), cluster.OriginUnknown),
		rowOf(clusterOf("charlie", 1, 0), cluster.OriginOther),
	)
	if got := cellsOf(m)[1][2]; got != "-" {
		t.Fatalf("setup: the Origin cell of the unknown row is %q, want a dash", got)
	}
	f := typeText(t, feed(t, m, testutil.Key("/")), "-")
	if got := namesOf(f); !slices.Equal(got, []string{"bravo"}) {
		t.Errorf("/- shows %q, want only bravo, whose origin is a dash", got)
	}
}

// esc has nothing to go back to at this level: no message, no Cmd (as in :jobs).
func TestEscSaysNothingAtTheTopLevel(t *testing.T) {
	m := loaded(t, threeClusters()...)
	next, cmd := press(t, m, "esc")
	if cmd != nil || next.footer.IsSet() {
		t.Errorf("esc returned a Cmd (%v) or a message (%q): there is no level above the list", cmd != nil, next.footer.Text())
	}
	if len(next.table.Visible()) != 3 {
		t.Error("esc changed the rows")
	}
}

// startsWithAnyOrder reports whether the first len(want) names are the wanted ones, in any order: rows
// that compare equal keep the order the table gave them.
func startsWithAnyOrder(got []string, want ...string) bool {
	if len(got) < len(want) {
		return false
	}
	head := slices.Clone(got[:len(want)])
	slices.Sort(head)
	slices.Sort(want)
	return slices.Equal(head, want)
}
