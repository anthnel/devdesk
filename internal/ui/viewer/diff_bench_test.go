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

// bigDiffText is a diff of the size GG-19 caps a read at: 20 000 lines, about a megabyte, in hunks of
// context, modified lines, additions and removals.
func bigDiffText() string {
	var b strings.Builder
	n := 0
	for hunk := 1; n < 20000; hunk++ {
		fmt.Fprintf(&b, "diff --git a/pkg/file%d.go b/pkg/file%d.go\nindex 1111111..2222222 100644\n--- a/pkg/file%d.go\n+++ b/pkg/file%d.go\n", hunk, hunk, hunk, hunk)
		fmt.Fprintf(&b, "@@ -%d,60 +%d,64 @@ func Handle%d(ctx context.Context) error {\n", hunk*100, hunk*100, hunk)
		n += 5
		for i := range 20 {
			fmt.Fprintf(&b, " \tres, err := svc.Do(ctx, req, opt%d, \"some literal text\")\n", i)
		}
		for i := range 15 {
			fmt.Fprintf(&b, "-\tres, err := svc.Do(ctx, req, opt%d, \"some literal text\", wait)\n", i)
		}
		for i := range 15 {
			fmt.Fprintf(&b, "+\tres, err := svc.Do(ctx, req, optX%d, \"some literal text\", tries)\n", i)
		}
		for i := range 4 {
			fmt.Fprintf(&b, "+\tlog.Info(\"added line %d with some text to look like code\")\n", i)
		}
		for i := range 5 {
			fmt.Fprintf(&b, "-\tlog.Debug(\"removed line %d with some text to look like code\")\n", i)
		}
		for i := range 5 {
			fmt.Fprintf(&b, " \treturn nil // context line %d\n", i)
		}
		n += 64
	}
	return b.String()
}

// wholeFileDiffText is the diff of one file read whole at the size of the cap: a single hunk of 20 000
// lines, most of them unchanged, with a modified line every two thousand.
func wholeFileDiffText() string {
	var b strings.Builder
	n := 19995
	b.WriteString("diff --git a/pkg/big.go b/pkg/big.go\nindex 1111111..2222222 100644\n--- a/pkg/big.go\n+++ b/pkg/big.go\n")
	fmt.Fprintf(&b, "@@ -1,%d +1,%d @@\n", n, n)
	for i := range n {
		if i%2000 == 1000 {
			fmt.Fprintf(&b, "-\tres, err := svc.Do(ctx, req, opt%d, \"some literal text\", wait)\n+\tres, err := svc.Do(ctx, req, optX%d, \"some literal text\", tries)\n", i, i)
			continue
		}
		fmt.Fprintf(&b, " \tres, err := svc.Do(ctx, req, opt%d, \"some literal text\")\n", i)
	}
	return b.String()
}

func wholeFileViewer(tb testing.TB, width int) (Model, []byte) {
	tb.Helper()
	text := wholeFileDiffText()
	m := NewWithSource(config.Default(), fakeSource{name: "big", kind: viewerpkg.KindDiff, content: text})
	next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
	return next.(Model), []byte(viewerpkg.Visible(text))
}

// BenchmarkOpenAWholeFileOfTwentyThousandLines is the opening of a whole file at the cap, in one column
// (100 cells) and in two (200): the colouring, the parse, the layout and the styling of every row.
func BenchmarkOpenAWholeFileOfTwentyThousandLines(b *testing.B) {
	for _, width := range []int{100, 200} {
		b.Run(fmt.Sprintf("%d-cells", width), func(b *testing.B) {
			m, content := wholeFileViewer(b, width)
			b.ResetTimer()
			for range b.N {
				load(b, m, content)
			}
		})
	}
}

func BenchmarkRebuildAWholeFileOfTwentyThousandLinesInTwoColumns(b *testing.B) {
	m, content := wholeFileViewer(b, 200)
	m = load(b, m, content)
	b.ResetTimer()
	for range b.N {
		m.rebuildText()
	}
}

func bigDiffViewer(tb testing.TB, width int) (Model, []byte) {
	tb.Helper()
	text := bigDiffText()
	m := NewWithSource(config.Default(), fakeSource{name: "big", kind: viewerpkg.KindDiff, content: text})
	next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
	return next.(Model), []byte(viewerpkg.Visible(text))
}

func load(tb testing.TB, m Model, content []byte) Model {
	tb.Helper()
	next, _ := m.Update(DocumentLoadedMsg{Name: "big", Kind: viewerpkg.KindDiff, Content: content})
	return next.(Model)
}

// BenchmarkOpenABigDiff is the whole opening: the colouring of the unified text, the parse into rows,
// the layout and the styling of every row. Asserts nothing: the figures are in the docs.
func BenchmarkOpenABigDiff(b *testing.B) {
	for _, width := range []int{100, 200} {
		b.Run(fmt.Sprintf("%d-cells", width), func(b *testing.B) {
			m, content := bigDiffViewer(b, width)
			b.ResetTimer()
			for range b.N {
				load(b, m, content)
			}
		})
	}
}

func BenchmarkRebuildABigDiffInTwoColumns(b *testing.B) {
	m, content := bigDiffViewer(b, 200)
	m = load(b, m, content)
	b.ResetTimer()
	for range b.N {
		m.rebuildText()
	}
}

// BenchmarkSearchInABigDiffInTwoColumns is one keystroke of a search: the lines are looked through
// for the query, then the rows that hold one are laid out.
func BenchmarkSearchInABigDiffInTwoColumns(b *testing.B) {
	m, content := bigDiffViewer(b, 200)
	m = load(b, m, content)
	msgs := append([]tea.Msg{testutil.Key("/")}, testutil.Type("optX7")...)
	for _, msg := range append(msgs, testutil.Key("enter")) {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	b.ResetTimer()
	for range b.N {
		m.rebuildText()
	}
}
