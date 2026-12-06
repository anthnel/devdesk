package lanedraw

import (
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"github.com/anthnel/devdesk/internal/gitgraph"
	"github.com/anthnel/devdesk/internal/gitgraph/synth"
)

func c(hash string, parents ...string) gitgraph.Commit {
	return gitgraph.Commit{Hash: hash, Parents: parents}
}

// goldens are the histories of the layout's own golden tests, drawn in both sets. The ASCII column
// is the one the layout draws for itself; the Unicode one is the same drawing with the box set.
var goldens = []struct {
	name    string
	commits []gitgraph.Commit
	ascii   []string
	unicode []string
}{
	{
		name:    "linear",
		commits: []gitgraph.Commit{c("C", "B"), c("B", "A"), c("A")},
		ascii:   []string{"*", "*", "*"},
		unicode: []string{"●", "●", "●"},
	},
	{
		name:    "a branch that joins the main line",
		commits: []gitgraph.Commit{c("C", "B"), c("F2", "F1"), c("F1", "B"), c("B", "A"), c("A")},
		ascii:   []string{"*", "| *", "+-*", "*", "*"},
		unicode: []string{"●", "│ ●", "├─●", "●", "●"},
	},
	{
		name:    "a merge",
		commits: []gitgraph.Commit{c("M", "B", "F"), c("B", "A"), c("F", "A"), c("A")},
		ascii:   []string{`*-\`, "* |", "+-*", "*"},
		unicode: []string{"●─╮", "● │", "├─●", "●"},
	},
	{
		name:    "an octopus merge",
		commits: []gitgraph.Commit{c("O", "P1", "P2", "P3", "P4"), c("P1"), c("P2"), c("P3"), c("P4")},
		ascii:   []string{`*-\-\-\`, "* | | |", "  * | |", "    * |", "      *"},
		unicode: []string{"●─┬─┬─╮", "● │ │ │", "  ● │ │", "    ● │", "      ●"},
	},
	{
		name:    "a link that crosses a lane",
		commits: []gitgraph.Commit{c("A", "Ra"), c("B", "Rb"), c("C", "Pc", "Ra"), c("Ra"), c("Rb"), c("Pc")},
		ascii:   []string{"*", "| *", "+-|-*", "* | |", "  * |", "    *"},
		unicode: []string{"●", "│ ●", "├─│─●", "● │ │", "  ● │", "    ●"},
	},
	{
		name:    "several roots",
		commits: []gitgraph.Commit{c("A2", "A1"), c("B2", "B1"), c("A1"), c("B1")},
		ascii:   []string{"*", "| *", "* |", "  *"},
		unicode: []string{"●", "│ ●", "● │", "  ●"},
	},
	{
		name: "a fork that takes a free column on the left",
		commits: []gitgraph.Commit{
			c("A", "Ra"), c("B", "Rb"), c("C", "Rc"), c("Ra"), c("Rc", "X", "Y"), c("X"), c("Y"), c("Rb"),
		},
		ascii:   []string{"*", "| *", "| | *", "* | |", `/-|-*`, "| | *", "* |", "  *"},
		unicode: []string{"●", "│ ●", "│ │ ●", "● │ │", "╭─│─●", "│ │ ●", "● │", "  ●"},
	},
	{
		name:    "a shallow boundary leaves the missing parent open",
		commits: []gitgraph.Commit{c("C", "B"), c("B", "A")},
		ascii:   []string{"*", "*"},
		unicode: []string{"●", "●"},
	},
	{
		name:    "a missing second parent keeps its lane to the end",
		commits: []gitgraph.Commit{c("M", "B", "X"), c("B", "A"), c("A")},
		ascii:   []string{`*-\`, "* |", "* |"},
		unicode: []string{"●─╮", "● │", "● │"},
	},
	{
		name:    "a link and a lane opened on one row",
		commits: []gitgraph.Commit{c("T", "B"), c("C", "B", "X"), c("B")},
		ascii:   []string{"*", `+-*-\`, "*   |"},
		unicode: []string{"●", "├─●─╮", "●   │"},
	},
}

func drawAll(t *testing.T, commits []gitgraph.Commit, g Glyphs, maxCells int) []Drawing {
	t.Helper()
	rows, _ := gitgraph.Layout(commits, gitgraph.LaneState{})
	out := make([]Drawing, len(rows))
	for i, r := range rows {
		out[i] = Draw(r, g, maxCells)
	}
	return out
}

func texts(ds []Drawing) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = strings.TrimRight(d.Text, " ")
	}
	return out
}

func TestEveryHistoryOfTheLayoutIsDrawnInBothSets(t *testing.T) {
	for _, tt := range goldens {
		t.Run(tt.name, func(t *testing.T) {
			if got := texts(drawAll(t, tt.commits, ASCII, MaxCells)); !slices.Equal(got, tt.ascii) {
				t.Errorf("ascii:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.ascii, "\n"))
			}
			if got := texts(drawAll(t, tt.commits, Unicode, MaxCells)); !slices.Equal(got, tt.unicode) {
				t.Errorf("unicode:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.unicode, "\n"))
			}
		})
	}
}

// A drawing is plain text of single-cell glyphs whose runs add up to its width: the table measures
// it before it colours it, and `Spans` counts runes.
func TestADrawingIsPlainTextAndItsRunsAddUpToItsWidth(t *testing.T) {
	for _, g := range []Glyphs{Unicode, ASCII} {
		for _, tt := range goldens {
			for i, d := range drawAll(t, tt.commits, g, MaxCells) {
				if ansi.Strip(d.Text) != d.Text || strings.ContainsRune(d.Text, '\x1b') {
					t.Errorf("%s/%s row %d holds an escape sequence: %q", g.Name, tt.name, i, d.Text)
				}
				if got := ansi.StringWidth(d.Text); got != d.Cells {
					t.Errorf("%s/%s row %d: %q is %d cells wide, the drawing says %d", g.Name, tt.name, i, d.Text, got, d.Cells)
				}
				if got := len([]rune(d.Text)); got != d.Cells {
					t.Errorf("%s/%s row %d: %q is %d runes, want one a cell (%d)", g.Name, tt.name, i, d.Text, got, d.Cells)
				}
				sum := 0
				for _, r := range d.Runs {
					sum += r.Cells
				}
				if sum != d.Cells {
					t.Errorf("%s/%s row %d: the runs cover %d cells of %d", g.Name, tt.name, i, sum, d.Cells)
				}
			}
		}
	}
}

// The same lane has the same identity from the row that opens it to the row that ends it, and a
// connector takes the lane it joins.
func TestALaneKeepsItsIdentityAlongItsLengthAndAConnectorTakesTheLaneItJoins(t *testing.T) {
	ds := drawAll(t, goldens[2].commits, ASCII, MaxCells) // the merge
	// row 0: `*-\` is the commit (lane 1), the stroke and the corner of the lane it opens (lane 2)
	want0 := []Run{{Cells: 1, Lane: 1}, {Cells: 2, Lane: 2}}
	if !slices.Equal(ds[0].Runs, want0) {
		t.Errorf("row 0 runs = %v, want %v", ds[0].Runs, want0)
	}
	// row 1: `* |`, lane 1 then lane 2 which goes straight down
	lanes := func(d Drawing) []uint32 {
		var out []uint32
		for _, r := range d.Runs {
			for range r.Cells {
				out = append(out, r.Lane)
			}
		}
		return out
	}
	if got := lanes(ds[1]); got[0] != 1 || got[len(got)-1] != 2 {
		t.Errorf("row 1 lanes = %v, want the commit in lane 1 and the open lane 2 to its right", got)
	}
	// row 2: `+-*`, the connector from the commit of lane 2 reaches lane 1 and takes its colour
	if got := lanes(ds[2]); got[0] != 1 || got[1] != 1 || got[2] != 2 {
		t.Errorf("row 2 lanes = %v, want [1 1 2]: the join and the stroke are lane 1, the commit lane 2", got)
	}
}

func TestSetsHoldNoEmojiAndNoVariationSelector(t *testing.T) {
	for _, g := range []Glyphs{Unicode, ASCII} {
		for _, s := range []string{
			g.Node, g.Vertical, g.Horizontal, g.DownLeft, g.DownRight, g.DownLeftRight, g.UpLeft, g.UpRight, g.UpLeftRight,
			g.VerticalLeft, g.VerticalRight, g.Cross, g.Group, g.GroupAfterNode,
		} {
			if s == "" {
				t.Errorf("%s has an empty glyph", g.Name)
			}
			for _, r := range s {
				if r == '️' || r == '︎' || r == '‍' {
					t.Errorf("%s: %q holds a variation selector or a joiner", g.Name, s)
				}
				if r >= 0x1F000 || unicode.Is(unicode.Sc, r) {
					t.Errorf("%s: %q holds an emoji-range rune", g.Name, s)
				}
			}
			// the grapheme width the table cuts with must be the rune count: one cell a glyph
			if got, want := ansi.StringWidth(s), len([]rune(s)); got != want {
				t.Errorf("%s: %q is %d cells for %d runes", g.Name, s, got, want)
			}
		}
	}
}

// The ASCII set is made of ASCII and measures the same under every width condition. The Unicode
// one measures one cell a glyph in the usual condition and two for some of them in the East Asian
// one, which is why the table never gets it there.
func TestTheASCIISetMeasuresTheSameWhateverTheTerminalSaysAndTheOtherDoesNot(t *testing.T) {
	ea := &runewidth.Condition{EastAsianWidth: true}
	usual := &runewidth.Condition{EastAsianWidth: false}
	all := func(g Glyphs) string {
		return g.Node + g.Vertical + g.Horizontal + g.DownLeft + g.DownRight + g.DownLeftRight + g.UpLeft + g.UpRight +
			g.UpLeftRight + g.VerticalLeft + g.VerticalRight + g.Cross + g.Group + g.GroupAfterNode
	}
	a := all(ASCII)
	for _, r := range a {
		if r >= unicode.MaxASCII {
			t.Errorf("the ASCII set holds %q", r)
		}
	}
	if ea.StringWidth(a) != usual.StringWidth(a) || ea.StringWidth(a) != len(a) {
		t.Errorf("the ASCII set measures %d and %d cells for %d bytes", ea.StringWidth(a), usual.StringWidth(a), len(a))
	}
	u := all(Unicode)
	if usual.StringWidth(u) != len([]rune(u)) {
		t.Errorf("the Unicode set is not one cell a rune in the usual condition")
	}
	if ea.StringWidth(u) <= usual.StringWidth(u) {
		t.Error("the Unicode set is as narrow under the East Asian condition: the set choice would have no reason to exist")
	}
}

func TestTheSetFollowsTheWidthCondition(t *testing.T) {
	if got := For(true).Name; got != "ascii" {
		t.Errorf("For(true) = %s, want ascii", got)
	}
	if got := For(false).Name; got != "unicode" {
		t.Errorf("For(false) = %s, want unicode", got)
	}
	prev := runewidth.DefaultCondition.EastAsianWidth
	t.Cleanup(func() { runewidth.DefaultCondition.EastAsianWidth = prev })
	runewidth.DefaultCondition.EastAsianWidth = true
	if Auto().Name != "ascii" {
		t.Error("Auto does not pick ASCII under the East Asian condition")
	}
	runewidth.DefaultCondition.EastAsianWidth = false
	if Auto().Name != "unicode" {
		t.Error("Auto does not pick Unicode under the usual condition")
	}
}

// wide builds a history whose commit sits at the right of n open lanes: n tips are open, then one
// commit joins them all.
func wide(n int) []gitgraph.Commit {
	var commits []gitgraph.Commit
	var parents []string
	for i := range n {
		h := "T" + string(rune('a'+i%26)) + string(rune('A'+i/26))
		commits = append(commits, c(h, "R"+h))
		parents = append(parents, "R"+h)
	}
	for _, p := range parents {
		commits = append(commits, c(p))
	}
	return commits
}

func TestMoreLanesThanFitAreGroupedAndTheRowKeepsItsWidth(t *testing.T) {
	commits := wide(14)
	for _, g := range []Glyphs{Unicode, ASCII} {
		for _, budget := range []int{MinCells, 9, 12, MaxCells} {
			for i, d := range drawAll(t, commits, g, budget) {
				if d.Cells > budget {
					t.Errorf("%s budget %d row %d: %q is %d cells wide", g.Name, budget, i, d.Text, d.Cells)
				}
				if got := ansi.StringWidth(d.Text); got != d.Cells {
					t.Errorf("%s budget %d row %d: width %d, drawing says %d", g.Name, budget, i, got, d.Cells)
				}
			}
		}
	}
	last := drawAll(t, commits, Unicode, MaxCells)[13]
	if !strings.HasSuffix(last.Text, "…") && !strings.HasSuffix(last.Text, "●…") {
		t.Errorf("the 14th lane is not grouped: %q", last.Text)
	}
	if got := drawAll(t, commits, ASCII, MaxCells)[13].Text; !strings.HasSuffix(got, "..") && !strings.HasSuffix(got, "*.") {
		t.Errorf("the 14th lane is not grouped in ASCII: %q", got)
	}
}

// A commit that sits in a grouped column is still drawn, in front of the marker.
func TestACommitInTheGroupIsStillDrawn(t *testing.T) {
	commits := wide(14)
	rows, _ := gitgraph.Layout(commits, gitgraph.LaneState{})
	row := rows[13] // the 14th tip is in column 13, past MaxLanes
	if row.Column < gitgraph.MaxLanes {
		t.Fatalf("column %d: the history does not reach the group", row.Column)
	}
	d := Draw(row, Unicode, MaxCells)
	if !strings.HasSuffix(d.Text, "●…") {
		t.Errorf("the commit of a hidden column is not drawn before the marker: %q", d.Text)
	}
	// the group takes no lane colour
	if last := d.Runs[len(d.Runs)-1]; last.Lane != 0 {
		t.Errorf("the marker belongs to lane %d", last.Lane)
	}
	// and a commit in a visible column is drawn as usual while the group follows it
	d = Draw(rows[0], Unicode, MaxCells)
	if strings.Contains(d.Text, "…") && !strings.HasPrefix(d.Text, "●") {
		t.Errorf("the first row lost its commit: %q", d.Text)
	}
}

func TestTheBudgetIsClampedAndEveryRowFitsIt(t *testing.T) {
	commits := wide(6)
	for _, budget := range []int{-5, 0, 1, MinCells, 7, MaxCells, 500} {
		limit := min(max(budget, MinCells), MaxCells)
		for _, d := range drawAll(t, commits, Unicode, budget) {
			if d.Cells > limit {
				t.Errorf("budget %d: %q is %d cells wide, over %d", budget, d.Text, d.Cells, limit)
			}
		}
	}
}

// Whatever the history, the set and the budget: a row never draws wider than it is given, its
// width is the one it says, its runs cover it, and it holds no escape sequence.
func TestEveryRowOfTheSyntheticHistoriesFitsItsBudget(t *testing.T) {
	for _, branches := range synth.BranchCounts {
		commits, err := synth.Generate(synth.Standard(500, branches))
		if err != nil {
			t.Fatal(err)
		}
		rows, _ := gitgraph.Layout(commits, gitgraph.LaneState{})
		for _, g := range []Glyphs{Unicode, ASCII} {
			for budget := MinCells; budget <= MaxCells; budget++ {
				for i, r := range rows {
					d := Draw(r, g, budget)
					if d.Cells > budget {
						t.Fatalf("%s/%d branches/budget %d row %d: %d cells %q", g.Name, branches, budget, i, d.Cells, d.Text)
					}
					if w := ansi.StringWidth(d.Text); w != d.Cells {
						t.Fatalf("%s/%d branches/budget %d row %d: %q is %d cells, says %d", g.Name, branches, budget, i, d.Text, w, d.Cells)
					}
					sum := 0
					for _, run := range d.Runs {
						sum += run.Cells
					}
					if sum != d.Cells || strings.ContainsRune(d.Text, '\x1b') {
						t.Fatalf("%s/%d branches/budget %d row %d: runs cover %d of %d: %q", g.Name, branches, budget, i, sum, d.Cells, d.Text)
					}
					if r.Width > 0 && d.Cells == 0 {
						t.Fatalf("%s/%d branches/budget %d row %d draws nothing for a row of width %d", g.Name, branches, budget, i, r.Width)
					}
				}
			}
		}
	}
}
