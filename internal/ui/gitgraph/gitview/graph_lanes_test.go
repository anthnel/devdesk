package gitview

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"github.com/anthnel/devdesk/internal/gitgraph"
	"github.com/anthnel/devdesk/internal/gitgraph/synth"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/lanedraw"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// GG-17b: the lanes of the Graph level, drawn in plain text and coloured by lane.

func gc(hash string, parents ...string) gitgraph.Commit {
	return gitgraph.Commit{Hash: hash, Parents: parents}
}

// pageOf is a page of commits for a history of the layout's own tests.
func pageOf(history []gitgraph.Commit) gitread.CommitPage {
	page := gitread.CommitPage{}
	for _, c := range history {
		page.Commits = append(page.Commits, gitread.Commit{Hash: c.Hash, Parents: c.Parents, Subject: "s " + c.Hash, Author: "Ada"})
	}
	return page
}

// withWidthCondition runs the test under a width condition of the terminal and restores it.
func withWidthCondition(t *testing.T, eastAsian bool) {
	t.Helper()
	prev := runewidth.DefaultCondition.EastAsianWidth
	t.Cleanup(func() { runewidth.DefaultCondition.EastAsianWidth = prev })
	runewidth.DefaultCondition.EastAsianWidth = eastAsian
}

// graphModel is a sized view that was handed a page of commits.
func graphModel(t *testing.T, width int, page gitread.CommitPage) Model {
	t.Helper()
	isolate(t)
	m := New("/repo")
	m, _ = feed(t, m, tea.WindowSizeMsg{Width: width, Height: 30})
	m, _ = feed(t, m, enteredMsg{})
	m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: page})
	return m
}

func graphCells(m Model) []string {
	cell := graphColumns()[0].Cell
	out := make([]string, 0, len(m.graph.Items()))
	for _, r := range m.graph.Items() {
		out = append(out, strings.TrimRight(cell(r), " "))
	}
	return out
}

var lanesGoldens = []struct {
	name    string
	history []gitgraph.Commit
	ascii   []string
	unicode []string
}{
	{"linear", []gitgraph.Commit{gc("C", "B"), gc("B", "A"), gc("A")}, []string{"*", "*", "*"}, []string{"●", "●", "●"}},
	{
		"a simple branch",
		[]gitgraph.Commit{gc("C", "B"), gc("F2", "F1"), gc("F1", "B"), gc("B", "A"), gc("A")},
		[]string{"*", "| *", "+-*", "*", "*"}, []string{"●", "│ ●", "├─●", "●", "●"},
	},
	{
		"a merge",
		[]gitgraph.Commit{gc("M", "B", "F"), gc("B", "A"), gc("F", "A"), gc("A")},
		[]string{`*-\`, "* |", "+-*", "*"}, []string{"●─╮", "● │", "├─●", "●"},
	},
	{
		"an octopus",
		[]gitgraph.Commit{gc("O", "P1", "P2", "P3", "P4"), gc("P1"), gc("P2"), gc("P3"), gc("P4")},
		[]string{`*-\-\-\`, "* | | |", "  * | |", "    * |", "      *"},
		[]string{"●─┬─┬─╮", "● │ │ │", "  ● │ │", "    ● │", "      ●"},
	},
	{
		"several roots",
		[]gitgraph.Commit{gc("A2", "A1"), gc("B2", "B1"), gc("A1"), gc("B1")},
		[]string{"*", "| *", "* |", "  *"}, []string{"●", "│ ●", "● │", "  ●"},
	},
	{
		"a shallow boundary",
		[]gitgraph.Commit{gc("M", "B", "X"), gc("B", "A")},
		[]string{`*-\`, "* |"}, []string{"●─╮", "● │"},
	},
}

// AC 1: each history of the layout is drawn in the table, in both sets of glyphs.
func TestTheGraphColumnDrawsEachHistoryOfTheLayout(t *testing.T) {
	for _, tt := range lanesGoldens {
		for _, set := range []struct {
			name      string
			eastAsian bool
			want      []string
		}{{"unicode", false, tt.unicode}, {"ascii", true, tt.ascii}} {
			t.Run(tt.name+"/"+set.name, func(t *testing.T) {
				withWidthCondition(t, set.eastAsian)
				m := graphModel(t, testWidth, pageOf(tt.history))
				if got := graphCells(m); !slices.Equal(got, set.want) {
					t.Errorf("the Graph column reads:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(set.want, "\n"))
				}
			})
		}
	}
}

// AC 2: a Graph cell is plain text, on every row of every history, and the colour is the column's.
func TestAGraphCellIsPlainText(t *testing.T) {
	cell := graphColumns()[0].Cell
	for _, eastAsian := range []bool{false, true} {
		withWidthCondition(t, eastAsian)
		for _, tt := range lanesGoldens {
			m := graphModel(t, testWidth, pageOf(tt.history))
			for i, r := range m.graph.Items() {
				got := cell(r)
				if ansi.Strip(got) != got || strings.ContainsRune(got, '\x1b') {
					t.Errorf("%s row %d: the cell holds an escape sequence: %q", tt.name, i, got)
				}
			}
		}
	}
	if graphColumns()[0].Spans == nil {
		t.Error("the Graph column paints its lanes through Spans")
	}
}

// styledCell is one cell of a rendered line with the foreground it was drawn in.
type styledCell struct {
	r  rune
	fg string // "r;g;b" or ""
}

var fgPattern = regexp.MustCompile(`38;2;(\d+);(\d+);(\d+)`)

// styledCells reads a rendered line cell by cell. Only 24-bit foregrounds are tracked: that is
// what every colour of the theme is drawn in.
func styledCells(line string) []styledCell {
	var out []styledCell
	fg := ""
	for i := 0; i < len(line); {
		if line[i] == '\x1b' && i+1 < len(line) && line[i+1] == '[' {
			end := strings.IndexByte(line[i:], 'm')
			if end < 0 {
				break
			}
			params := line[i+2 : i+end]
			if params == "" {
				fg = ""
			} else if m := fgPattern.FindStringSubmatch(params); m != nil {
				fg = m[1] + ";" + m[2] + ";" + m[3]
			}
			i += end + 1
			continue
		}
		r := []rune(line[i:])[0]
		out = append(out, styledCell{r, fg})
		i += len(string(r))
	}
	return out
}

// laneRGB is the foreground a lane is drawn in, as styledCells reads it.
func laneRGB(lane uint32) string {
	hex := theme.Hex(theme.LaneColor(lane))
	var r, g, b int
	if _, err := fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b); err != nil {
		panic(err)
	}
	return strconv.Itoa(r) + ";" + strconv.Itoa(g) + ";" + strconv.Itoa(b)
}

// glyphs of a row of the table, from its first cell (a padding cell) over the width of the column.
func graphGlyphs(line string, cells int) []styledCell {
	all := styledCells(line)
	var out []styledCell
	for _, c := range all[1 : 1+cells] {
		if c.r != ' ' {
			out = append(out, c)
		}
	}
	return out
}

// AC 2: the same lane keeps the same colour on every row it crosses, and a connector takes the
// colour of the lane it joins. The cursor row keeps the lane colours too.
func TestALaneKeepsItsColourAlongItsLength(t *testing.T) {
	withWidthCondition(t, false)
	m := graphModel(t, testWidth, pageOf(lanesGoldens[2].history)) // a merge
	lines := strings.Split(m.graph.View(), "\n")
	// the lane of each glyph that is not a blank, per row, from the layout's own identities
	want := [][]uint32{{1, 2, 2}, {1, 2}, {1, 1, 2}, {1}}
	for i, lanes := range want {
		got := graphGlyphs(lines[1+i], 3)
		if len(got) != len(lanes) {
			t.Fatalf("row %d draws %d glyphs, want %d", i, len(got), len(lanes))
		}
		for j, lane := range lanes {
			if got[j].fg != laneRGB(lane) {
				t.Errorf("row %d glyph %d (%q) is drawn in %s, want lane %d's %s", i, j, got[j].r, got[j].fg, lane, laneRGB(lane))
			}
		}
	}
	// the cursor is on row 0: bold on the selection background, and still in the lane colours
	if !strings.Contains(lines[1], "\x1b[1;38;2;") {
		t.Errorf("the cursor row is not bold: %q", lines[1])
	}
}

// A lane that is not the first of its row is a different colour from its neighbours.
func TestNeighbouringLanesAreDrawnInDifferentColours(t *testing.T) {
	m := graphModel(t, testWidth, pageOf(lanesGoldens[3].history)) // an octopus: four lanes side by side
	lines := strings.Split(m.graph.View(), "\n")
	row := graphGlyphs(lines[2], 7) // `● │ │ │`
	if len(row) != 4 {
		t.Fatalf("drew %d glyphs: %v", len(row), row)
	}
	seen := map[string]bool{}
	for _, c := range row {
		if seen[c.fg] {
			t.Errorf("two of the four lanes share the colour %s", c.fg)
		}
		seen[c.fg] = true
	}
}

// AC 3: under an East Asian width condition the graph column is ASCII only: no box character, no
// dot, no emoji, no variation selector, and the column keeps its alignment.
func TestAnEastAsianWidthConditionDrawsOnlyASCII(t *testing.T) {
	withWidthCondition(t, true)
	history := synthHistory(t, 200, 10)
	m := graphModel(t, 120, pageOf(history))
	for i, got := range graphCells(m) {
		for _, r := range got {
			if r >= 0x80 {
				t.Fatalf("row %d: %q holds %q under an East Asian condition", i, got, r)
			}
		}
	}
	frame := m.Render()
	lines := strings.Split(frame, "\n")
	want := ansi.StringWidth(lines[0])
	for i, line := range lines {
		if got := ansi.StringWidth(line); got != want {
			t.Errorf("row %d is %d cells wide, the header %d", i, got, want)
		}
	}
	// and the usual condition draws the box set again, from the same layout
	withWidthCondition(t, false)
	m.redrawLanes()
	if joined := strings.Join(graphCells(m), ""); !strings.ContainsAny(joined, "●│") {
		t.Errorf("the usual condition did not draw the box set: %q", joined[:min(len(joined), 40)])
	}
}

// synthHistory is the first n commits of a synthetic history with that many branches.
func synthHistory(tb testing.TB, n, branches int) []gitgraph.Commit {
	tb.Helper()
	commits, err := synth.Generate(synth.Standard(n, branches))
	if err != nil {
		tb.Fatal(err)
	}
	return commits
}

// wideHistory is n tips whose lanes are all open at once, then their parents.
func wideHistory(n int) []gitgraph.Commit {
	var out []gitgraph.Commit
	for i := range n {
		out = append(out, gc(fmt.Sprintf("tip%03d", i), fmt.Sprintf("root%03d", i)))
	}
	for i := range n {
		out = append(out, gc(fmt.Sprintf("root%03d", i)))
	}
	return out
}

// AC 5: past the width of the window or ten lanes, the extra lanes are grouped and the columns
// after the graph do not move: every row has the Commit column at the same place, at every width.
func TestExtraLanesAreGroupedAndTheColumnsAfterThemKeepTheirAlignment(t *testing.T) {
	for _, eastAsian := range []bool{false, true} {
		withWidthCondition(t, eastAsian)
		for _, width := range []int{40, 50, 60, 80, 100, 120, 200} {
			t.Run(fmt.Sprintf("ea=%v/w=%d", eastAsian, width), func(t *testing.T) {
				m := graphModel(t, width, pageOf(wideHistory(14)))
				lines := strings.Split(ansi.Strip(m.graph.View()), "\n")
				header := lines[0]
				commitAt := strings.Index(header, "Commit")
				if commitAt < 0 {
					t.Skipf("the window of %d cells drops the Commit column", width)
				}
				wantWidth := ansi.StringWidth(header)
				grouped := false
				for i, line := range lines[1 : 1+28] {
					if got := ansi.StringWidth(line); got != wantWidth {
						t.Errorf("row %d is %d cells wide, the header %d: %q", i, got, wantWidth, line)
					}
					prefix := ansi.Truncate(line, commitAt, "")
					rest := line[len(prefix):]
					hash := strings.Fields(rest)
					if len(hash) == 0 || !strings.HasPrefix(hash[0], "tip") && !strings.HasPrefix(hash[0], "root") {
						t.Errorf("row %d: the Commit column does not start at cell %d: %q", i, commitAt, line)
					}
					if strings.Contains(prefix, "…") || strings.Contains(prefix, "..") {
						grouped = true
					}
				}
				if !grouped && width <= 100 {
					t.Errorf("14 lanes in %d cells were not grouped", width)
				}
			})
		}
	}
}

// AC 5: the Graph column takes what it draws and no more, and the window gives it the rest.
func TestTheGraphColumnFollowsWhatItDrawsAndTheWindow(t *testing.T) {
	withWidthCondition(t, false)
	narrow := graphModel(t, 120, pageOf(lanesGoldens[0].history)) // a line of commits: one cell
	if got := narrow.graph.Table().Columns()[0].Width; got != graphTitleCells {
		t.Errorf("a linear history gives the column %d cells, want its title's %d", got, graphTitleCells)
	}
	wide := graphModel(t, 120, pageOf(lanesGoldens[3].history)) // an octopus: seven cells
	if got := wide.graph.Table().Columns()[0].Width; got != 7 {
		t.Errorf("the octopus gives the column %d cells, want 7", got)
	}
	// a smaller window leaves fewer cells to the lanes and draws the same rows again
	tiny := graphModel(t, 45, pageOf(wideHistory(14)))
	small := tiny.graph.Table().Columns()[0].Width
	if limit := graphBudget(45); small > limit {
		t.Errorf("the column is %d cells wide in a window that leaves %d to the lanes", small, limit)
	}
	big, _ := feed(t, tiny, tea.WindowSizeMsg{Width: 200, Height: 30})
	if got := big.graph.Table().Columns()[0].Width; got <= small {
		t.Errorf("a wider window left the column at %d cells, from %d", got, small)
	}
}

func TestGraphBudgetNeverLeavesLessThanOneLaneNorMoreThanTheLayoutDraws(t *testing.T) {
	for _, w := range []int{0, 10, 36, 37, 50, 80, 120, 400} {
		got := graphBudget(w)
		if got < lanedraw.MinCells || got > lanedraw.MaxCells {
			t.Errorf("graphBudget(%d) = %d, out of [%d, %d]", w, got, lanedraw.MinCells, lanedraw.MaxCells)
		}
	}
	if graphBudget(200) != lanedraw.MaxCells {
		t.Errorf("a wide window does not reach the widest drawing")
	}
}

// The cursor stays on its commit when the window changes the drawing, and the filter finds the
// same rows.
func TestRedrawingTheLanesKeepsTheCursor(t *testing.T) {
	m := graphModel(t, 120, pageOf(wideHistory(14)))
	m.graph.SetCursor(5)
	want := m.graph.Items()[m.graph.Cursor()].Commit.Hash
	m, _ = feed(t, m, tea.WindowSizeMsg{Width: 50, Height: 30})
	if row, ok := m.graph.Selected(); !ok || row.Commit.Hash != want {
		t.Errorf("the cursor moved from %s to %v", want, row.Commit.Hash)
	}
}

// The references and HEAD answer after the commits: the lanes are not drawn again nor changed.
func TestTheReferencesDoNotMoveTheLanes(t *testing.T) {
	m := graphModel(t, testWidth, pageOf(lanesGoldens[2].history))
	before := graphCells(m)
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: gitread.RefList{
		Branches: []gitread.Ref{{Kind: gitread.RefBranch, Name: "main", Commit: "M", Current: true}},
	}})
	if got := graphCells(m); !slices.Equal(got, before) {
		t.Errorf("the lanes changed with the references: %v then %v", before, got)
	}
}

// BenchmarkTheGraphLevelWithLanes measures what the view does with a page of 500 commits whose
// history has real lanes: the layout, the rows and the labels (SetItems), then one frame (View).
// It is a measure: nothing asserts a duration.
//
//	go test ./internal/ui/gitgraph/gitview -run '^$' -bench WithLanes -benchmem -count=10
func BenchmarkTheGraphLevelWithLanes(b *testing.B) {
	for _, branches := range []int{2, 10, 40} {
		page := pageOf(synthHistory(b, gitread.PageSize, branches))
		b.Run(fmt.Sprintf("branches=%d/SetItems", branches), func(b *testing.B) {
			m := sized(New("/repo"))
			b.ReportAllocs()
			for b.Loop() {
				m.setCommits(page)
			}
		})
		b.Run(fmt.Sprintf("branches=%d/View", branches), func(b *testing.B) {
			m := sized(New("/repo"))
			m.setCommits(page)
			b.ReportAllocs()
			for b.Loop() {
				_ = m.graph.View()
			}
		})
		b.Run(fmt.Sprintf("branches=%d/SetItemsThenView", branches), func(b *testing.B) {
			m := sized(New("/repo"))
			b.ReportAllocs()
			for b.Loop() {
				m.setCommits(page)
				_ = m.graph.View()
			}
		})
	}
}
