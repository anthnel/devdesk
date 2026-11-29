package datatable

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-55 (DEVDESK-870): UnmarkKeys forgets the marks of some keys and keeps the others, for a view
// that spends the marks of a frozen selection and leaves the ones set since.

// markedByName marks the rows called names (api, cache and web sort in that order).
func markedByName(t *testing.T, names ...string) Model[row] {
	t.Helper()
	m := marksTable(t, true)
	order := []string{"api", "cache", "web"}
	for _, n := range names {
		m.SetCursor(slices.Index(order, n))
		m.Update(testutil.Key("space"))
	}
	if got := m.MarkedKeys(); len(got) != len(names) {
		t.Fatalf("setup: marked = %q, want %q", got, names)
	}
	return m
}

func TestUnmarkKeys(t *testing.T) {
	tests := []struct {
		name   string
		marked []string
		unmark []string
		want   []string
	}{
		{"a marked key is removed", []string{"api", "web"}, []string{"api"}, []string{"web"}},
		{"every key of the list is removed", []string{"api", "cache", "web"}, []string{"api", "web"}, []string{"cache"}},
		{"a key that is not marked is ignored", []string{"api"}, []string{"cache", "nobody"}, []string{"api"}},
		{"marked and unmarked keys together", []string{"api", "web"}, []string{"web", "cache"}, []string{"api"}},
		{"all the marks can go", []string{"api", "cache"}, []string{"api", "cache"}, nil},
		{"an empty list has no effect", []string{"api", "web"}, nil, []string{"api", "web"}},
		{"a repeated key is harmless", []string{"api", "web"}, []string{"api", "api"}, []string{"web"}},
		{"nothing marked, nothing to do", nil, []string{"api"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := markedByName(t, tt.marked...)

			m.UnmarkKeys(tt.unmark)

			if got := m.MarkedKeys(); !slices.Equal(got, tt.want) {
				t.Errorf("MarkedKeys = %q, want %q", got, tt.want)
			}
			if got := m.MarkCount(); got != len(tt.want) {
				t.Errorf("MarkCount = %d, want %d", got, len(tt.want))
			}
			for _, k := range tt.want {
				if !m.IsMarked(k) {
					t.Errorf("%q lost its mark", k)
				}
			}
			for _, k := range tt.unmark {
				if m.IsMarked(k) {
					t.Errorf("%q is still marked", k)
				}
			}
		})
	}
}

// The mark column follows: a removed mark no longer draws the glyph, a kept one still does.
func TestUnmarkKeysRedrawsTheMarkColumn(t *testing.T) {
	m := markedByName(t, "api", "web")

	m.UnmarkKeys([]string{"api"})

	glyphs := map[string]string{}
	for _, r := range m.Table().Rows() {
		glyphs[r[markNameAt]] = r[markAt]
	}
	if glyphs["api"] != "" || glyphs["web"] != MarkGlyph {
		t.Errorf("mark cells = %q, want api empty and web %q", glyphs, MarkGlyph)
	}
}

// A copy of the model keeps its own marks: the set is replaced, never edited.
func TestUnmarkKeysDoesNotEditTheSetACopyHolds(t *testing.T) {
	m := markedByName(t, "api", "web")
	copied := m

	m.UnmarkKeys([]string{"api"})

	if got := copied.MarkedKeys(); !slices.Equal(got, []string{"api", "web"}) {
		t.Errorf("the copy's marks = %q, want [api web] untouched", got)
	}
}
