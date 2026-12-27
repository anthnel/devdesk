package gitgraph

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// DEVDESK-1067: the note of a status that misses folders git could not open.
func TestStatusUnreadableNote(t *testing.T) {
	long := "deep/" + strings.Repeat("d1234567890/", 30)
	for _, c := range []struct {
		name  string
		paths []string
		total int
		want  string
	}{
		{"none", nil, 0, ""},
		{"one", []string{"sub/deep/"}, 1, "Not every change is listed: git could not read sub/deep/"},
		{"one not named", nil, 1, "Not every change is listed: git could not read a folder"},
		{"several", []string{"a/", "b/"}, 3, "Not every change is listed: git could not read 3 folders"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := StatusUnreadableNote(c.paths, c.total); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	got := StatusUnreadableNote([]string{long}, 1)
	if w := ansi.StringWidth(got); w > maxFooterCells {
		t.Errorf("a long path gives %d cells: %q", w, got)
	}
	if !strings.HasSuffix(got, "d1234567890/") {
		t.Errorf("a long path is not shown by its end: %q", got)
	}
	hostile := StatusUnreadableNote([]string{"e\x1b[31mvil/"}, 1)
	if strings.ContainsRune(hostile, '\x1b') {
		t.Errorf("an escape of the repository reached the footer: %q", hostile)
	}
}
