package gitgraph

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// c builds a commit.
func c(hash string, parents ...string) Commit { return Commit{Hash: hash, Parents: parents} }

// glyph draws one cell in ASCII. It exists for the golden tests only: the
// real glyph sets belong to the renderer.
func glyph(cell Cell) (string, string) {
	filler := " "
	if cell.Flags&Right != 0 {
		filler = "-"
	}
	switch {
	case cell.Flags&Node != 0:
		return "*", filler
	case cell.Flags&Join != 0 && cell.Flags&Up != 0:
		return "+", filler
	case cell.Flags&Join != 0 && cell.Flags&Left != 0:
		return `\`, filler
	case cell.Flags&Join != 0 && cell.Flags&Right != 0:
		return "/", filler
	case cell.Flags&(Up|Down) != 0:
		return "|", filler
	case cell.Flags&(Left|Right) != 0:
		return "-", filler
	}
	return " ", filler
}

// ascii draws a row, two characters a column, without trailing blanks.
func ascii(r Row) string {
	var b strings.Builder
	for _, cell := range r.Cells {
		g, f := glyph(cell)
		b.WriteString(g)
		b.WriteString(f)
	}
	return strings.TrimRight(b.String(), " ")
}

func drawn(rows []Row) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = ascii(r)
	}
	return out
}

var goldens = []struct {
	name    string
	commits []Commit
	want    []string
	pending []string
}{
	{
		name:    "linear",
		commits: []Commit{c("C", "B"), c("B", "A"), c("A")},
		want:    []string{"*", "*", "*"},
	},
	{
		name:    "a branch that joins the main line",
		commits: []Commit{c("C", "B"), c("F2", "F1"), c("F1", "B"), c("B", "A"), c("A")},
		want:    []string{"*", "| *", "+-*", "*", "*"},
	},
	{
		name:    "a merge of two parents is drawn on the commit row",
		commits: []Commit{c("M", "B", "F"), c("B", "A"), c("F", "A"), c("A")},
		want:    []string{`*-\`, "* |", "+-*", "*"},
	},
	{
		name:    "an octopus merge",
		commits: []Commit{c("O", "P1", "P2", "P3", "P4"), c("P1"), c("P2"), c("P3"), c("P4")},
		want:    []string{`*-\-\-\`, "* | | |", "  * | |", "    * |", "      *"},
	},
	{
		name:    "a link that crosses a lane",
		commits: []Commit{c("A", "Ra"), c("B", "Rb"), c("C", "Pc", "Ra"), c("Ra"), c("Rb"), c("Pc")},
		want:    []string{"*", "| *", "+-|-*", "* | |", "  * |", "    *"},
	},
	{
		name:    "several roots",
		commits: []Commit{c("A2", "A1"), c("B2", "B1"), c("A1"), c("B1")},
		want:    []string{"*", "| *", "* |", "  *"},
	},
	{
		name:    "a new tip takes the first free column",
		commits: []Commit{c("A2", "A1"), c("B2", "B1"), c("A1"), c("X", "Y"), c("B1"), c("Y")},
		want:    []string{"*", "| *", "* |", "* |", "| *", "*"},
	},
	{
		name: "a fork takes a free column on the left when none is free on the right",
		commits: []Commit{
			c("A", "Ra"), c("B", "Rb"), c("C", "Rc"), c("Ra"), c("Rc", "X", "Y"), c("X"), c("Y"), c("Rb"),
		},
		want: []string{"*", "| *", "| | *", "* | |", `/-|-*`, "| | *", "* |", "  *"},
	},
	{
		name:    "only the first parent can carry the lane on, and a linked one does not",
		commits: []Commit{c("T", "B"), c("C", "B", "X"), c("B")},
		want:    []string{"*", `+-*-\`, "*   |"},
		pending: []string{"X"},
	},
	{
		name:    "a shallow boundary leaves the missing parent open",
		commits: []Commit{c("C", "B"), c("B", "A")},
		want:    []string{"*", "*"},
		pending: []string{"A"},
	},
	{
		name:    "a missing second parent keeps its lane to the end",
		commits: []Commit{c("M", "B", "X"), c("B", "A"), c("A")},
		want:    []string{`*-\`, "* |", "* |"},
		pending: []string{"X"},
	},
	{
		name:    "a repeated parent counts once",
		commits: []Commit{c("M", "B", "B"), c("B")},
		want:    []string{"*", "*"},
	},
	{
		name:    "a repeat of a linked or opened parent draws one connector",
		commits: []Commit{c("T", "B"), c("M", "X", "Y", "Y", "B", "B"), c("B"), c("X"), c("Y")},
		want:    []string{"*", `+-*-\`, "* | |", "  * |", "    *"},
	},
	{
		name:    "a commit that lists itself as its parent is a root",
		commits: []Commit{c("S", "S")},
		want:    []string{"*"},
	},
	{
		name:    "an empty hash is never tracked",
		commits: []Commit{c("", "B"), c("B")},
		want:    []string{"*", "*"},
	},
}

func TestLayoutGoldens(t *testing.T) {
	for _, tt := range goldens {
		t.Run(tt.name, func(t *testing.T) {
			rows, state := Layout(tt.commits, LaneState{})
			if len(rows) != len(tt.commits) {
				t.Fatalf("got %d rows for %d commits", len(rows), len(tt.commits))
			}
			for i, r := range rows {
				if r.Hash != tt.commits[i].Hash {
					t.Errorf("row %d is for %q, want %q", i, r.Hash, tt.commits[i].Hash)
				}
			}
			if got := drawn(rows); !slices.Equal(got, tt.want) {
				t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
			if got := state.Pending(); !slices.Equal(got, tt.pending) {
				t.Errorf("pending = %q, want %q", got, tt.pending)
			}
			if err := checkGeometry(rows); err != nil {
				t.Error(err)
			}
		})
	}
}

// Two calls on consecutive pages give what one call on the whole list gives,
// wherever the cut falls.
func TestLayoutPagesEqualOneCall(t *testing.T) {
	for _, tt := range goldens {
		t.Run(tt.name, func(t *testing.T) {
			whole, wholeState := Layout(tt.commits, LaneState{})
			for cut := 0; cut <= len(tt.commits); cut++ {
				first, mid := Layout(tt.commits[:cut], LaneState{})
				second, end := Layout(tt.commits[cut:], mid)
				got := append(slices.Clone(first), second...)
				if !reflect.DeepEqual(got, whole) {
					t.Fatalf("cut at %d: rows differ:\n%v\nwant:\n%v", cut, drawn(got), drawn(whole))
				}
				if !reflect.DeepEqual(end, wholeState) {
					t.Fatalf("cut at %d: states differ", cut)
				}
			}
		})
	}
}

func TestLayoutDoesNotChangeItsInputState(t *testing.T) {
	_, mid := Layout([]Commit{c("M", "B", "F"), c("B", "A")}, LaneState{})
	before := LaneState{slots: slices.Clone(mid.slots), next: mid.next}
	rest := []Commit{c("F", "A"), c("A")}
	one, _ := Layout(rest, mid)
	two, _ := Layout(rest, mid)
	if !reflect.DeepEqual(one, two) {
		t.Errorf("the same page on the same state drew two ways: %v and %v", drawn(one), drawn(two))
	}
	if !reflect.DeepEqual(mid, before) {
		t.Errorf("the state given to Layout changed: %+v, was %+v", mid, before)
	}
}

func TestLayoutIsDeterministic(t *testing.T) {
	for _, tt := range goldens {
		a, sa := Layout(tt.commits, LaneState{})
		b, sb := Layout(tt.commits, LaneState{})
		if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(sa, sb) {
			t.Errorf("%s: two runs differ", tt.name)
		}
	}
}

func TestLayoutOfNothing(t *testing.T) {
	rows, state := Layout(nil, LaneState{})
	if len(rows) != 0 || len(state.Pending()) != 0 {
		t.Errorf("got %d rows and pending %q", len(rows), state.Pending())
	}
}

// A lane keeps its identity from the row that opens it to the one that ends
// it, and the first parent carries it on.
func TestLanesKeepTheirIdentity(t *testing.T) {
	rows, _ := Layout([]Commit{c("M", "B", "F"), c("B", "A"), c("F", "A"), c("A")}, LaneState{})
	main, feature := rows[0].Cells[0].Lane, rows[0].Cells[1].Lane
	if main == 0 || feature == 0 || main == feature {
		t.Fatalf("lanes %d and %d must be set and distinct", main, feature)
	}
	if got := rows[1].Cells[0].Lane; got != main {
		t.Errorf("the first parent's lane is %d, want %d", got, main)
	}
	if got := rows[1].Cells[1].Lane; got != feature {
		t.Errorf("the feature lane is %d on row 1, want %d", got, feature)
	}
	if got := rows[2].Cells[1].Lane; got != feature {
		t.Errorf("the feature lane is %d on row 2, want %d", got, feature)
	}
	// The link on the commit row takes the colour of the lane it reaches.
	if got := rows[2].Cells[0].Lane; got != main {
		t.Errorf("the joined lane is %d, want %d", got, main)
	}
	if got := rows[2].Cells[0].Link; got != main {
		t.Errorf("the link is %d, want %d", got, main)
	}
	// The fork on the merge row belongs to the lane it opens.
	if got := rows[0].Cells[0].Link; got != feature {
		t.Errorf("the merge's connector is %d, want %d", got, feature)
	}
}

func TestFlagsOfAMergeRow(t *testing.T) {
	rows, _ := Layout([]Commit{c("M", "B", "F"), c("B"), c("F")}, LaneState{})
	r := rows[0]
	if r.Column != 0 || r.Width != 2 || r.Hidden != 0 {
		t.Errorf("column %d, width %d, hidden %d", r.Column, r.Width, r.Hidden)
	}
	if got, want := r.Cells[0].Flags, Node|Down|Right; got != want {
		t.Errorf("node cell = %06b, want %06b", got, want)
	}
	if got, want := r.Cells[1].Flags, Join|Down|Left; got != want {
		t.Errorf("fork cell = %06b, want %06b", got, want)
	}
}

// More than MaxLanes columns: the row keeps the first ones and says how many
// it left out.
func TestRowsOfMoreThanTenLanesAreGrouped(t *testing.T) {
	const tips = MaxLanes + 2
	commits := make([]Commit, tips)
	for i := range commits {
		commits[i] = c(fmt.Sprintf("t%02d", i), fmt.Sprintf("r%02d", i))
	}
	rows, state := Layout(commits, LaneState{})
	for i, r := range rows {
		width := i + 1
		wantHidden := max(0, width-MaxLanes)
		if r.Column != i || r.Width != width || r.Hidden != wantHidden || len(r.Cells) != width-wantHidden {
			t.Errorf("row %d: column %d width %d hidden %d cells %d", i, r.Column, r.Width, r.Hidden, len(r.Cells))
		}
		if r.Grouped() != (wantHidden > 0) {
			t.Errorf("row %d: Grouped() = %t", i, r.Grouped())
		}
	}
	if got := len(state.Pending()); got != tips {
		t.Errorf("the state tracks %d lanes, want %d: grouping is a drawing, not a loss", got, tips)
	}
}

// A merge whose connector reaches past the visible columns is still a merge.
func TestAConnectorIntoTheGroupStopsAtTheLastColumn(t *testing.T) {
	var commits []Commit
	for i := range MaxLanes + 1 {
		commits = append(commits, c(fmt.Sprintf("t%02d", i), fmt.Sprintf("r%02d", i)))
	}
	commits = append(commits, c("M", "p", "r10"))
	rows, _ := Layout(commits, LaneState{})
	last := rows[len(rows)-1]
	if len(last.Cells) != MaxLanes || last.Hidden != last.Width-MaxLanes {
		t.Fatalf("cells %d, width %d, hidden %d", len(last.Cells), last.Width, last.Hidden)
	}
}

// Past LaneCap lanes a commit is still drawn, but nothing more is tracked, and
// the row says what was not.
func TestLanesPastTheCapAreCountedNotTracked(t *testing.T) {
	var commits []Commit
	for i := range LaneCap + 3 {
		commits = append(commits, c(fmt.Sprintf("t%04d", i), fmt.Sprintf("r%04d", i)))
	}
	rows, state := Layout(commits, LaneState{})
	if got := len(state.Pending()); got != LaneCap {
		t.Fatalf("tracks %d lanes, want the cap %d", got, LaneCap)
	}
	for i, r := range rows {
		wantDropped := 0
		if i >= LaneCap {
			wantDropped = 1
		}
		if r.Dropped != wantDropped {
			t.Errorf("row %d: dropped %d, want %d", i, r.Dropped, wantDropped)
		}
	}
	if got := rows[LaneCap].Column; got != LaneCap {
		t.Errorf("an untracked commit sits in column %d, want %d", got, LaneCap)
	}
}

func TestAnExtraParentPastTheCapIsDropped(t *testing.T) {
	var commits []Commit
	for i := range LaneCap - 1 {
		commits = append(commits, c(fmt.Sprintf("t%04d", i), fmt.Sprintf("r%04d", i)))
	}
	commits = append(commits, c("M", "p1", "p2"))
	rows, state := Layout(commits, LaneState{})
	last := rows[len(rows)-1]
	if last.Dropped != 1 {
		t.Errorf("dropped = %d, want 1 (the second parent did not fit)", last.Dropped)
	}
	if got := len(state.Pending()); got != LaneCap {
		t.Errorf("tracks %d lanes, want %d", got, LaneCap)
	}
}

// A history that is not in topological order is a caller's fault, never a
// crash, and it is drawn the same way twice.
func TestLayoutSurvivesAHistoryOutOfOrder(t *testing.T) {
	commits := []Commit{c("A"), c("B", "A"), c("A", "B"), c("A"), c("B", "B", "A", "A")}
	a, _ := Layout(commits, LaneState{})
	b, _ := Layout(commits, LaneState{})
	if !reflect.DeepEqual(a, b) || len(a) != len(commits) {
		t.Errorf("got %d rows, or two runs differ", len(a))
	}
}
