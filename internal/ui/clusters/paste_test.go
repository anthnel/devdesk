package clusters

import (
	"testing"

	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-62 (DEVDESK-879), step 62a.2, DEVDESK-201 D3 and Rule 111: a paste reaches the filter once `/` has
// opened it, newlines become spaces, and no action fires; with no field focused a paste is dropped.

func TestAPasteReachesTheFilter(t *testing.T) {
	for _, tc := range []struct{ name, paste, want string }{
		{"word", "alpha", "alpha"},
		{"with a space", "x y", "x y"},
		{"multi-line", "a\nb", "a b"},
		{"action letters", "NDYKq", "NDYKq"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := loaded(t, threeClusters()...)
			m, _ = press(t, m, "/")
			m, _ = step(t, m, testutil.Paste(tc.paste))
			if got := m.table.FilterBar().SearchQuery(); got != tc.want {
				t.Errorf("search query = %q after pasting %q, want %q", got, tc.paste, tc.want)
			}
			if m.footer.IsSet() {
				t.Errorf("a paste fired an action: %q", m.footer.Text())
			}
		})
	}
}

func TestAPasteIsIgnoredOutsideTheFilter(t *testing.T) {
	m := loaded(t, threeClusters()...)
	before := m.Render()

	next, cmd := step(t, m, testutil.Paste("NDY/\nx"))

	if after := next.Render(); after != before {
		t.Errorf("a paste changed the table:\n--- before\n%s\n--- after\n%s", before, after)
	}
	if next.footer.IsSet() {
		t.Errorf("a paste fired the action behind a letter: %q", next.footer.Text())
	}
	if n := len(testutil.Msgs(cmd)); n != 0 {
		t.Errorf("a paste produced %d message(s), want none", n)
	}
	if next.InEditMode() {
		t.Error("a paste opened the filter")
	}
}
