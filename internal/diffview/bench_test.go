package diffview

import (
	"fmt"
	"strings"
	"testing"
)

// bigDiff is a diff of about the size GG-19 caps a read at: 20 000 lines and a megabyte. Each hunk
// holds context, modified lines (a removed line and an added one that share most of their text),
// pure additions and pure removals.
func bigDiff(lines int) string {
	var b strings.Builder
	n := 0
	for hunk := 1; n < lines; hunk++ {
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

// wholeFileDiff is the diff of one file of the cap's size read whole (GG-42): a single hunk of about
// 19 995 lines, nearly all of them context, with a few modified lines among them.
func wholeFileDiff(lines int) string {
	var b strings.Builder
	n := lines - 5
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

func BenchmarkParseAWholeFileOfTwentyThousandLines(b *testing.B) {
	text := wholeFileDiff(20000)
	b.SetBytes(int64(len(text)))
	b.ResetTimer()
	for range b.N {
		Parse(text)
	}
}

func BenchmarkRenderAWholeFileOfTwentyThousandLines(b *testing.B) {
	d := Parse(wholeFileDiff(20000))
	opts := Options{Width: 200, Hatch: "╱", Sep: "│", Cut: "…"}
	b.ResetTimer()
	for range b.N {
		Render(d, opts)
	}
}

func TestTheWholeFileDiffHoldsEveryLineOnceInOrder(t *testing.T) {
	text := wholeFileDiff(20000)
	d := Parse(text)
	assertEveryLineOnceInOrder(t, "whole file", text, d)
	if d.MaxNum < 19990 || len(d.Rows) < 19990 {
		t.Errorf("%d rows, widest number %d", len(d.Rows), d.MaxNum)
	}
}

func BenchmarkParseTwentyThousandLines(b *testing.B) {
	text := bigDiff(20000)
	b.SetBytes(int64(len(text)))
	b.ResetTimer()
	for range b.N {
		Parse(text)
	}
}

func BenchmarkRenderTwentyThousandLines(b *testing.B) {
	d := Parse(bigDiff(20000))
	opts := Options{Width: 200, Hatch: "╱", Sep: "│", Cut: "…"}
	b.ResetTimer()
	for range b.N {
		Render(d, opts)
	}
}

func TestTheBigDiffIsAsBigAsTheCap(t *testing.T) {
	text := bigDiff(20000)
	d := Parse(text)
	t.Logf("%d bytes, %d lines, %d rows", len(text), d.Lines, len(d.Rows))
	if d.Lines < 20000 || len(text) < 900_000 || len(text) > 1<<20+200_000 {
		t.Errorf("the synthetic diff is %d lines and %d bytes", d.Lines, len(text))
	}
	assertEveryLineOnceInOrder(t, "big", text, d)
}
