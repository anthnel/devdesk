package lanedraw

import (
	"fmt"
	"testing"

	"github.com/anthnel/devdesk/internal/gitgraph"
	"github.com/anthnel/devdesk/internal/gitgraph/synth"
)

var drawingSink Drawing

// BenchmarkDrawPage draws the 500 rows of a page. It is a measure: nothing asserts a duration.
//
//	go test ./internal/ui/gitgraph/lanedraw -run '^$' -bench . -benchmem -count=10
func BenchmarkDrawPage(b *testing.B) {
	for _, branches := range synth.BranchCounts {
		commits, err := synth.Generate(synth.Standard(500, branches))
		if err != nil {
			b.Fatal(err)
		}
		rows, _ := gitgraph.Layout(commits, gitgraph.LaneState{})
		for _, g := range []Glyphs{Unicode, ASCII} {
			b.Run(fmt.Sprintf("branches=%d/%s", branches, g.Name), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					for _, r := range rows {
						drawingSink = Draw(r, g, MaxCells)
					}
				}
			})
		}
	}
}
