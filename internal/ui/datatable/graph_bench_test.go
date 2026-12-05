package datatable

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/gitgraph"
	"github.com/anthnel/devdesk/internal/gitgraph/synth"
)

// Benchmarks of a commit table with a graph column, for the budget of the
// commit graph: SetItems on a page, one frame at 120x40, and the memory the
// rows hold after one page and after ten. They are measures, not tests:
// nothing here asserts a duration, and `go test` does not run them.
//
//	go test ./internal/ui/datatable -run '^$' -bench 'BenchmarkGraph' -benchmem -count=10
//
// The table is built the way the commit view will build it (a graph column,
// the short hash, the subject, the author, the date and the references), with
// the cell of the graph drawn here from gitgraph.Row. That cell is a stand-in
// for the renderer, which is not written yet: it draws the same number of
// cells with box characters, so it costs about what the real one will, and no
// more. Re-measure when the renderer lands.

// graphItem is one row of the table: the layout of a commit and its text.
type graphItem struct {
	Row                                gitgraph.Row
	Short, Subject, Author, When, Refs string
}

// boxGlyph draws one cell of the graph column with box characters.
func boxGlyph(c gitgraph.Cell) (glyph, fill string) {
	fill = " "
	if c.Flags&gitgraph.Right != 0 {
		fill = "─"
	}
	switch {
	case c.Flags&gitgraph.Node != 0:
		return "●", fill
	case c.Flags&gitgraph.Join != 0 && c.Flags&gitgraph.Up != 0:
		if c.Flags&gitgraph.Left != 0 {
			return "┤", fill
		}
		return "├", fill
	case c.Flags&gitgraph.Join != 0 && c.Flags&gitgraph.Left != 0:
		return "╮", fill
	case c.Flags&gitgraph.Join != 0:
		return "╭", fill
	case c.Flags&(gitgraph.Up|gitgraph.Down) != 0:
		if c.Flags&gitgraph.Left != 0 {
			return "┼", fill
		}
		return "│", fill
	case c.Flags&(gitgraph.Left|gitgraph.Right) != 0:
		return "─", fill
	}
	return " ", fill
}

func graphCell(it graphItem) string {
	var b strings.Builder
	for _, c := range it.Row.Cells {
		g, f := boxGlyph(c)
		b.WriteString(g)
		b.WriteString(f)
	}
	if it.Row.Grouped() {
		b.WriteString("…")
	}
	return b.String()
}

var (
	authors  = []string{"Ada Lovelace", "Grace Hopper", "Linus T.", "Margaret H.", "Édsger D.", "Barbara Liskov"}
	subjects = []string{
		"fix(scan): keep the severity of a finding when the cache is read again",
		"feat(ui): add a filter token for the unhealthy containers",
		"docs: describe the engine contracts and how to record them",
		"refactor(docker): split the list of containers from its usage",
		"test: replay the recorded exchanges of the removal",
		"chore(deps): bump the terminal libraries",
	}
)

// graphItems lays out and describes the first n commits of the standard
// history with that many branches.
func graphItems(tb testing.TB, n, branches int) []graphItem {
	tb.Helper()
	commits, err := synth.Generate(synth.Standard(n, branches))
	if err != nil {
		tb.Fatal(err)
	}
	rows, _ := gitgraph.Layout(commits, gitgraph.LaneState{})
	items := make([]graphItem, n)
	for i := range items {
		refs := ""
		if i%25 == 0 {
			refs = "origin/main, v1.2.3"
		}
		items[i] = graphItem{
			Row:     rows[i],
			Short:   commits[i].Hash[:8],
			Subject: subjects[i%len(subjects)],
			Author:  authors[i%len(authors)],
			When:    fmt.Sprintf("%d days ago", 1+i/40),
			Refs:    refs,
		}
	}
	return items
}

type graphKey struct{ n, branches int }

var (
	graphMu    sync.Mutex
	graphCache = map[graphKey][]graphItem{}
)

// cachedGraphItems is graphItems, built once per run for a size.
func cachedGraphItems(b *testing.B, n, branches int) []graphItem {
	b.Helper()
	graphMu.Lock()
	defer graphMu.Unlock()
	k := graphKey{n, branches}
	if items, ok := graphCache[k]; ok {
		return items
	}
	items := graphItems(b, n, branches)
	graphCache[k] = items
	return items
}

func graphConfig() Config[graphItem] {
	text := func(title string, sizing Sizing, min int, get func(graphItem) string) Column[graphItem] {
		return Column[graphItem]{Title: title, Sizing: sizing, MinWidth: min, Cell: get}
	}
	return Config[graphItem]{
		Key:        func(it graphItem) string { return it.Row.Hash },
		SortColumn: -1,
		Columns: []Column[graphItem]{
			text("Graph", SizingContent, 4, graphCell),
			text("Commit", SizingFixed, 8, func(it graphItem) string { return it.Short }),
			text("Subject", SizingContent, 20, func(it graphItem) string { return it.Subject }),
			text("Author", SizingContent, 10, func(it graphItem) string { return it.Author }),
			text("Date", SizingFixed, 12, func(it graphItem) string { return it.When }),
			text("Refs", SizingContent, 8, func(it graphItem) string { return it.Refs }),
		},
	}
}

// BenchmarkGraphSetItems measures SetItems on a page of rows, which rebuilds
// every cell of every row. It runs at the sizes that tell where the table
// leaves its budget, 500 and 5 000 rows being the two the budget names.
func BenchmarkGraphSetItems(b *testing.B) {
	cases := []struct{ rows, branches int }{
		{500, 2}, {500, 10}, {500, 40},
		{1000, 10}, {2000, 10},
		{5000, 2}, {5000, 10}, {5000, 40},
		{10000, 10},
	}
	for _, c := range cases {
		items := cachedGraphItems(b, c.rows, c.branches)
		b.Run(fmt.Sprintf("rows=%d/branches=%d", c.rows, c.branches), func(b *testing.B) {
			m := New(graphConfig())
			m.Resize(120, 46)
			b.ReportAllocs()
			for b.Loop() {
				m.SetItems(items)
			}
		})
	}
}

// BenchmarkGraphView renders one frame of 120x40 over a page of 500 commits,
// the cursor on row 3.
func BenchmarkGraphView(b *testing.B) {
	for _, branches := range []int{2, 10, 40} {
		items := cachedGraphItems(b, 500, branches)
		b.Run(fmt.Sprintf("branches=%d", branches), func(b *testing.B) {
			m := New(graphConfig())
			m.Resize(120, 40)
			m.SetItems(items)
			m.SetCursor(3)
			b.ReportAllocs()
			for b.Loop() {
				viewSink = m.View()
			}
		})
	}
}

// heapMB returns the megabytes of heap that what build returns keeps alive:
// the hashes of the commits, their layout, the items and the table built over
// them (the Parents of the commits do not survive).
func heapMB(build func() any) float64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	kept := build()
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(kept)
	// A signed difference: a GC between the two reads can leave the heap smaller.
	return float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)) / (1 << 20)
}

// BenchmarkGraphMemory reports the heap held after one page of 500 commits
// and after ten, on ten branches, in a metric named heap-MB.
func BenchmarkGraphMemory(b *testing.B) {
	for _, pages := range []int{1, 10} {
		b.Run(fmt.Sprintf("pages=%d", pages), func(b *testing.B) {
			var mb float64
			for b.Loop() {
				mb = heapMB(func() any {
					items := graphItems(b, pages*500, 10)
					m := New(graphConfig())
					m.Resize(120, 46)
					m.SetItems(items)
					return &m
				})
			}
			b.ReportMetric(mb, "heap-MB")
		})
	}
}
