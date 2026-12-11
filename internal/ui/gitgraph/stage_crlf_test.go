package gitgraph

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// GG-31 (DEVDESK-923), review point 2: "stage all" says, at Warn, that git converts line endings in some of the files it
// staged, by a count and never by a name.
func TestAStagedLotSaysHowManyFilesGetTheirLineEndingsConverted(t *testing.T) {
	for _, tc := range []struct {
		total, converted int
		want             string
	}{
		{12, 2, "Staged 12 files — git will convert line endings in 2 of them"},
		{12, 1, "Staged 12 files — git will convert line endings in 1 of them"},
		{3, 3, "Staged 3 files — git will convert line endings in all of them"},
		{1, 1, "Staged 1 file — git will convert its line endings"},
		{12, 0, "Staged 12 files"},
	} {
		if got := StagedAllLineEndingsSentence(tc.total, tc.converted); got != tc.want {
			t.Errorf("(%d, %d) = %q, want %q", tc.total, tc.converted, got, tc.want)
		}
	}
}

func TestTheLotSentenceOfLineEndingsFitsTheFooterAtTheLargestCounts(t *testing.T) {
	for _, n := range []int{9, 99, 999, 4999, 99999, 1 << 30} {
		s := StagedAllLineEndingsSentence(n+1, n)
		if w := ansi.StringWidth(s); w > 80 {
			t.Errorf("%q is %d cells wide", s, w)
		}
		if strings.ContainsAny(s, "/\\'\"") {
			t.Errorf("a name or a quote is in %q", s)
		}
	}
}
