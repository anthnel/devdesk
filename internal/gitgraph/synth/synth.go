// Package synth generates synthetic commit histories for the tests and the
// benchmarks of the commit graph: in memory, from a seed, with a chosen number
// of branches, a merge rate and octopus merges.
//
// It is test support. It touches no file and no repository, and only test
// files import it (TestOnlyTestsImportTheGenerator). A history that needs a
// real repository belongs to the git test harness, not here.
package synth

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"

	"github.com/anthnel/devdesk/internal/gitgraph"
)

// The caps of a Spec. They keep a typo from asking for a gigabyte.
const (
	// MaxCommits is the most commits a Spec can ask for.
	MaxCommits = 1 << 20
	// MaxBranches is the most branches a Spec can ask for.
	MaxBranches = gitgraph.LaneCap
	// MaxOctopusParents is the most parents an octopus merge has.
	MaxOctopusParents = 8
)

// The corpora the benchmarks measure: every size with every branch count.
var (
	// Sizes are the numbers of commits of the standard corpora.
	Sizes = []int{500, 5000, 50000}
	// BranchCounts are the numbers of branches of the standard corpora.
	BranchCounts = []int{2, 10, 40}
)

// Merge rates of the standard corpora.
const (
	standardMergeRate   = 0.12
	standardOctopusRate = 0.05
)

// ErrInvalidSpec is what Generate answers a Spec it refuses with.
var ErrInvalidSpec = errors.New("invalid synthetic history spec")

// Spec describes a history.
type Spec struct {
	// Seed makes the history: the same Spec always gives the same commits.
	Seed uint64
	// Commits is the number of commits, 1 to MaxCommits.
	Commits int
	// Branches is the number of branches that grow at the same time, 1 to
	// MaxBranches; it sets how wide the drawing gets.
	Branches int
	// MergeRate is the share of commits that merge another branch, 0 to 1.
	MergeRate float64
	// OctopusRate is the share of merges that take several branches at once,
	// 0 to 1. It has no effect with fewer than three branches.
	OctopusRate float64
}

// Standard returns the spec of the standard corpus of that size and number of
// branches, with a fixed seed.
func Standard(commits, branches int) Spec {
	return Spec{Seed: 1, Commits: commits, Branches: branches, MergeRate: standardMergeRate, OctopusRate: standardOctopusRate}
}

func (s Spec) validate() error {
	switch {
	case s.Commits < 1 || s.Commits > MaxCommits:
		return fmt.Errorf("%w: %d commits, want 1 to %d", ErrInvalidSpec, s.Commits, MaxCommits)
	case s.Branches < 1 || s.Branches > MaxBranches:
		return fmt.Errorf("%w: %d branches, want 1 to %d", ErrInvalidSpec, s.Branches, MaxBranches)
	case !(s.MergeRate >= 0 && s.MergeRate <= 1) || math.IsNaN(s.MergeRate):
		return fmt.Errorf("%w: merge rate %v, want 0 to 1", ErrInvalidSpec, s.MergeRate)
	case !(s.OctopusRate >= 0 && s.OctopusRate <= 1) || math.IsNaN(s.OctopusRate):
		return fmt.Errorf("%w: octopus rate %v, want 0 to 1", ErrInvalidSpec, s.OctopusRate)
	}
	return nil
}

// Generate returns the history of s, newest first, every parent after its
// children, as `git log --topo-order` lists one. The oldest commit is the only
// root.
//
// The history is built oldest first: each commit extends one of the branches,
// and may merge the head of one or more others, which then carry on from the
// merge or start again from it, one time in two. The result depends on the
// seed and on nothing else, the Go version included (the random source is
// PCG, whose sequence the standard library promises).
func Generate(s Spec) ([]gitgraph.Commit, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	rng := rand.New(rand.NewPCG(s.Seed, 0x9e3779b97f4a7c15))
	n := s.Commits

	hashes := make([]string, n)
	parents := make([][]int, n)
	heads := make([]int, s.Branches)
	others := make([]int, 0, s.Branches)
	for i := range n {
		hashes[i] = fmt.Sprintf("%016x%016x%08x", rng.Uint64(), rng.Uint64(), rng.Uint32())
		if i == 0 {
			continue
		}
		b := rng.IntN(s.Branches)
		ps := []int{heads[b]}
		var merged []int
		if s.Branches > 1 && rng.Float64() < s.MergeRate {
			extra := 1
			if s.Branches > 2 && rng.Float64() < s.OctopusRate {
				extra = 2 + rng.IntN(MaxOctopusParents-2)
			}
			extra = min(extra, s.Branches-1)
			others = others[:0]
			for o := range s.Branches {
				if o != b {
					others = append(others, o)
				}
			}
			for k := range extra {
				j := k + rng.IntN(len(others)-k)
				others[k], others[j] = others[j], others[k]
				o := others[k]
				if !containsInt(ps, heads[o]) {
					ps = append(ps, heads[o])
				}
				merged = append(merged, o)
			}
		}
		parents[i] = ps
		heads[b] = i
		for _, o := range merged {
			if rng.IntN(2) == 0 {
				heads[o] = i
			}
		}
	}

	commits := make([]gitgraph.Commit, n)
	total := 0
	for _, ps := range parents {
		total += len(ps)
	}
	names := make([]string, 0, total)
	for i := range n {
		at := n - 1 - i
		start := len(names)
		for _, p := range parents[at] {
			names = append(names, hashes[p])
		}
		commits[i] = gitgraph.Commit{Hash: hashes[at], Parents: names[start:len(names):len(names)]}
		if len(parents[at]) == 0 {
			commits[i].Parents = nil
		}
	}
	return commits, nil
}

func containsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
