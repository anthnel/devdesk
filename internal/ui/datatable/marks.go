package datatable

// OC-56 (DEVDESK-871): Space marks rows. The marks are held here, on the identity Config.Key
// gives, so that one mechanism serves every table that asks for it (Config.Marking) and a mark
// follows its item through a sort, a filter, a scope and a refresh.

// MarkGlyph is what a marked row shows in the mark column: readable without colour, one cell wide.
const MarkGlyph = "✓"

// MarkColumn is the dedicated mark column: untitled, fixed at IconColumnWidth, with no sort and no
// search, and never the activity column (Rule 125). Its cell is the plain MarkGlyph for a marked
// row and empty for the others, decided by the table (cellText), so the column does not know the
// Model; Cell is only what a table that does not read Mark would show.
func MarkColumn[T any]() Column[T] {
	return Column[T]{
		Sizing: SizingFixed, MinWidth: IconColumnWidth,
		Mark: true,
		Cell: func(T) string { return "" },
	}
}

// Marking reports whether the table was configured with Config.Marking.
func (m *Model[T]) Marking() bool { return m.cfg.Marking }

// marksOn reports whether the marks are in use: asked for, and with an identity to hold them on.
func (m *Model[T]) marksOn() bool { return m.cfg.Marking && m.cfg.Key != nil }

// cellText is the one text of a cell, read by the measurement (rebuild) and by the rendering
// (rowLine): the mark column shows the glyph of a marked row, any other column its own Cell.
func (m *Model[T]) cellText(c Column[T], item T) string {
	if c.Mark {
		if m.isMarkedItem(item) {
			return MarkGlyph
		}
		return ""
	}
	return c.Cell(item)
}

func (m *Model[T]) isMarkedItem(item T) bool {
	return len(m.marks) > 0 && m.marksOn() && m.IsMarked(m.cfg.Key(item))
}

// IsMarked reports whether the item with this Key is marked.
func (m *Model[T]) IsMarked(key string) bool {
	_, ok := m.marks[key]
	return ok
}

// MarkCount is how many items are marked, those a filter hides included.
func (m *Model[T]) MarkCount() int { return len(m.marks) }

// MarkedKeys returns the Key of every marked item, in the order of Items().
func (m *Model[T]) MarkedKeys() []string {
	var out []string
	for _, item := range m.markedItems() {
		out = append(out, m.cfg.Key(item))
	}
	return out
}

// Marked returns the marked items, in the order of Items().
func (m *Model[T]) Marked() []T { return m.markedItems() }

func (m *Model[T]) markedItems() []T {
	if len(m.marks) == 0 || !m.marksOn() {
		return nil
	}
	var out []T
	for _, item := range m.items {
		if m.IsMarked(m.cfg.Key(item)) {
			out = append(out, item)
		}
	}
	return out
}

// ClearMarks forgets every mark.
func (m *Model[T]) ClearMarks() {
	if len(m.marks) == 0 {
		return
	}
	m.marks = nil
	m.rebuild()
}

// UnmarkKeys forgets the marks of these keys and keeps the others. Like ClearMarks it builds a new
// set, which a copy of the Model may share; a key that is not marked is ignored.
func (m *Model[T]) UnmarkKeys(keys []string) {
	if len(m.marks) == 0 || len(keys) == 0 {
		return
	}
	drop := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		drop[k] = struct{}{}
	}
	kept := make(map[string]struct{}, len(m.marks))
	for k := range m.marks {
		if _, gone := drop[k]; !gone {
			kept[k] = struct{}{}
		}
	}
	if len(kept) == len(m.marks) {
		return
	}
	if len(kept) == 0 {
		kept = nil
	}
	m.marks = kept
	m.rebuild()
}

// toggleMark marks the item under the cursor, or unmarks it. Nothing under the cursor, nothing
// to mark.
func (m *Model[T]) toggleMark() {
	item, ok := m.Selected()
	if !ok || !m.marksOn() {
		return
	}
	key := m.cfg.Key(item)
	if key == "" { // MarkBusy ignores an empty Key too: it identifies nothing
		return
	}
	next := make(map[string]struct{}, len(m.marks)+1)
	for k := range m.marks {
		if k != key {
			next[k] = struct{}{}
		}
	}
	if !m.IsMarked(key) {
		next[key] = struct{}{}
	}
	m.marks = next
	m.rebuild()
}

// pruneMarks drops the marks of the items that are no longer in the list. It reads the list, not
// the visible rows: a row a filter or a scope hides is not a row that is gone. It builds a new
// set rather than editing the held one, which a copy of the Model may share.
func (m *Model[T]) pruneMarks(items []T) {
	if len(m.marks) == 0 {
		return
	}
	if !m.marksOn() {
		m.marks = nil
		return
	}
	kept := make(map[string]struct{}, len(m.marks))
	for _, item := range items {
		if key := m.cfg.Key(item); m.IsMarked(key) {
			kept[key] = struct{}{}
		}
	}
	m.marks = kept
}
