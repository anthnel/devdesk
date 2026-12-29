package viewer

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/diffview"
)

// GG-43: a diff made drawable and then scrolled sideways still holds no control character.
func FuzzClipOfVisibleNeverLeavesAControl(f *testing.F) {
	for _, s := range []string{sampleDiff, "\x1b]52;c;x\x07", "\u009b0m", "a\u202eb", "\xff\r\n", "z\u200bw\ufeff\u061c\u180e"} {
		f.Add(s, 2)
	}
	f.Fuzz(func(t *testing.T, s string, offset int) {
		offset = (offset%100 + 100) % 100
		for line := range strings.SplitSeq(Visible(s), "\n") {
			var b strings.Builder
			for _, p := range diffview.Clip(line, diffview.Window{Offset: offset, Width: 20, MaxCells: diffview.MaxCells, Cut: "…"}) {
				b.WriteString(p.Text)
			}
			got := b.String()
			if w := ansi.StringWidth(got); w != 20 {
				t.Fatalf("Clip of %q is %d cells: %q", line, w, got)
			}
			if Visible(got) != got || strings.ContainsAny(got, "\t\n\r\x1b") {
				t.Fatalf("Clip of %q kept a control: %q", line, got)
			}
		}
	})
}
