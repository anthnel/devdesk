package gitgraph_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/gitgraph"
	"github.com/anthnel/devdesk/internal/gitgraph/synth"
)

// Benchmarks of the layout on the synthetic corpora, for the budget of the
// graph (a page of 500 commits in 5 ms, 50 000 in 100 ms). They are measures:
// nothing here asserts a duration, and `go test` does not run them.
//
//	go test ./internal/gitgraph -run '^$' -bench . -benchmem -count=10

type corpusKey struct{ commits, branches int }

var (
	corpusMu sync.Mutex
	corpora  = map[corpusKey][]gitgraph.Commit{}
)

// corpus returns the standard history of that size, generated once per run.
func corpus(b *testing.B, commits, branches int) []gitgraph.Commit {
	b.Helper()
	corpusMu.Lock()
	defer corpusMu.Unlock()
	k := corpusKey{commits, branches}
	if c, ok := corpora[k]; ok {
		return c
	}
	c, err := synth.Generate(synth.Standard(commits, branches))
	if err != nil {
		b.Fatal(err)
	}
	corpora[k] = c
	return c
}

var (
	rowsSink  []gitgraph.Row
	stateSink gitgraph.LaneState
)

// BenchmarkLayout lays out a whole history from an empty state, for every
// standard size and number of branches.
func BenchmarkLayout(b *testing.B) {
	for _, n := range synth.Sizes {
		for _, branches := range synth.BranchCounts {
			commits := corpus(b, n, branches)
			b.Run(fmt.Sprintf("commits=%d/branches=%d", n, branches), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					rowsSink, stateSink = gitgraph.Layout(commits, gitgraph.LaneState{})
				}
				b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(n), "ns/commit")
			})
		}
	}
}

// BenchmarkLayoutPaged lays out 5 000 commits 500 at a time, each page on the
// state the one before left, which is how a paged view calls it.
func BenchmarkLayoutPaged(b *testing.B) {
	const page = 500
	for _, branches := range synth.BranchCounts {
		commits := corpus(b, 5000, branches)
		b.Run(fmt.Sprintf("branches=%d", branches), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				state := gitgraph.LaneState{}
				for from := 0; from < len(commits); from += page {
					rowsSink, state = gitgraph.Layout(commits[from:from+page], state)
				}
				stateSink = state
			}
		})
	}
}
