package viewer

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	viewerpkg "github.com/anthnel/devdesk/internal/viewer"
)

// BenchmarkScrollSidewaysInAWholeFile is one → or ← on a whole file of 20 000 lines wider than the pane.
// The target is under 100 ms; it asserts no time.
func BenchmarkScrollSidewaysInAWholeFile(b *testing.B) {
	long := strings.ReplaceAll(wholeFileDiffText(), "\"some literal text\"", "\""+ruler(240)+"\"")
	for _, width := range []int{100, 200} {
		b.Run(fmt.Sprintf("%d-cells", width), func(b *testing.B) {
			m := NewWithSource(config.Default(), fakeSource{name: "big", kind: viewerpkg.KindDiff, content: long})
			next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
			m = load(b, next.(Model), []byte(viewerpkg.Visible(long)))
			keys := []tea.Msg{testutil.Key("right"), testutil.Key("left")}
			if after, _ := m.Update(keys[0]); after.(Model).Render() == m.Render() {
				b.Fatal("right did not scroll, so there is nothing to measure")
			}
			b.ResetTimer()
			for i := range b.N {
				next, _ := m.Update(keys[i%2])
				m = next.(Model)
			}
		})
	}
}
