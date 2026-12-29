package gitread

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/viewer"
)

// DEVDESK-1045 (D3): the cut of the Remediation diff and the git view's are the same cut.
func TestBoundDiffAgreesWithTheGitReadCut(t *testing.T) {
	corpus := []string{
		"", "a", "a\n", "a\nb", "a\nb\nc\n", "\n\n\n",
		"éééé", "ab😀cd\nef\n", "é\né\né\n", "one very long line with no line feed",
		strings.Repeat("0123456789\n", 20), "short\n" + strings.Repeat("x", 50),
		"a\n\xff\xfe", "\xff\xfe\xff\xfe\xff",
	}
	for i, text := range corpus {
		for _, b := range []int{0, 1, 3, 5, 10, 11, 64, 1 << 20} {
			for _, l := range []int{1, 2, 3, 19, 20000} {
				t.Run(fmt.Sprintf("text %d, %d bytes, %d lines", i, b, l), func(t *testing.T) {
					want := boundDiff(text, int64(b), l, false)
					got, lines, cut := viewer.BoundDiff(text, b, l)
					if got != want.Text || lines != want.Lines || cut != want.Truncated {
						t.Errorf("viewer %q %d %v, gitread %q %d %v", got, lines, cut, want.Text, want.Lines, want.Truncated)
					}
				})
			}
		}
	}
}
