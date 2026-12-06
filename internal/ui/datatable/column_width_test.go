package datatable

import "testing"

func widthTable() Model[string] {
	cols := []Column[string]{
		{Title: "Graph", Sizing: SizingFixed, MinWidth: 5, Cell: func(s string) string { return s }},
		{Title: "Name", Sizing: SizingContent, MinWidth: 4, Flex: 1, Cell: func(s string) string { return s }},
	}
	m := New(Config[string]{Columns: cols, SortColumn: -1})
	m.SetItems([]string{"a", "b"})
	m.Resize(40, 10)
	return m
}

// A fixed column whose width follows its data takes the width it is given, and the others keep
// the room that is left: the row still spans the viewport (Rule 116).
func TestSetColumnWidthResizesAFixedColumnAndTheTableStillFills(t *testing.T) {
	m := widthTable()
	m.SetColumnWidth(0, 12)
	if got := m.Table().Columns()[0].Width; got != 12 {
		t.Errorf("the column is %d wide, want 12", got)
	}
	if got, want := m.RenderedWidth(), 40-2; got != want {
		t.Errorf("the rows span %d cells, want %d", got, want)
	}
	m.SetColumnWidth(0, 7)
	if got := m.Table().Columns()[0].Width; got != 7 {
		t.Errorf("the column is %d wide after shrinking, want 7", got)
	}
}

func TestSetColumnWidthIgnoresWhatItCannotApplyTo(t *testing.T) {
	m := widthTable()
	before := m.Table().Columns()[1].Width
	m.SetColumnWidth(1, 3)  // a content column
	m.SetColumnWidth(-1, 3) // out of range
	m.SetColumnWidth(5, 3)
	m.SetColumnWidth(0, 0) // not a width
	if got := m.Table().Columns()[1].Width; got != before {
		t.Errorf("the content column moved from %d to %d", before, got)
	}
	if got := m.Table().Columns()[0].Width; got != 5 {
		t.Errorf("the fixed column moved to %d", got)
	}
}

// The configuration the caller built is not written through: two tables built from one slice do
// not share a width.
func TestSetColumnWidthLeavesTheCallersColumnsAlone(t *testing.T) {
	cols := []Column[string]{
		{Title: "Graph", Sizing: SizingFixed, MinWidth: 5, Cell: func(s string) string { return s }},
	}
	a := New(Config[string]{Columns: cols, SortColumn: -1})
	b := New(Config[string]{Columns: cols, SortColumn: -1})
	a.Resize(30, 5)
	b.Resize(30, 5)
	a.SetColumnWidth(0, 9)
	if cols[0].MinWidth != 5 {
		t.Errorf("the caller's column was changed to %d", cols[0].MinWidth)
	}
	if got := b.Table().Columns()[0].Width; got == 9 {
		t.Error("another table over the same columns took the width")
	}
}
