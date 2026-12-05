package synth_test

import (
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"math"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitgraph"
	"github.com/anthnel/devdesk/internal/gitgraph/synth"
)

var hashForm = regexp.MustCompile(`^[0-9a-f]{40}$`)

func mustGenerate(t *testing.T, s synth.Spec) []gitgraph.Commit {
	t.Helper()
	commits, err := synth.Generate(s)
	if err != nil {
		t.Fatalf("Generate(%+v): %v", s, err)
	}
	return commits
}

func TestGenerateIsDeterministic(t *testing.T) {
	s := synth.Standard(5000, 10)
	a, b := mustGenerate(t, s), mustGenerate(t, s)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("the same spec gave two histories")
	}
	s.Seed++
	if c := mustGenerate(t, s); reflect.DeepEqual(a, c) {
		t.Fatal("two seeds gave the same history")
	}
}

// The first hash of a fixed spec is pinned: a change of generator or of
// random source would move every benchmark's corpus without a word.
func TestTheCorpusDoesNotMove(t *testing.T) {
	commits := mustGenerate(t, synth.Standard(5000, 10))
	const want = "37588933ab0cc5238634d0f2888e6b7d4d29179f"
	if got := commits[0].Hash; got != want {
		t.Errorf("first hash = %s, want %s", got, want)
	}
	merges, octopus := counts(commits)
	if merges != 548 || octopus != 27 {
		t.Errorf("merges = %d, octopus merges = %d, want 548 and 27", merges, octopus)
	}
}

func TestGenerateShape(t *testing.T) {
	for _, commits := range synth.Sizes {
		for _, branches := range synth.BranchCounts {
			s := synth.Standard(commits, branches)
			got := mustGenerate(t, s)
			if len(got) != commits {
				t.Fatalf("%+v: %d commits", s, len(got))
			}
			index := make(map[string]int, len(got))
			roots := 0
			for i, c := range got {
				if !hashForm.MatchString(c.Hash) {
					t.Fatalf("commit %d: hash %q", i, c.Hash)
				}
				if _, dup := index[c.Hash]; dup {
					t.Fatalf("commit %d: hash %s repeats", i, c.Hash)
				}
				index[c.Hash] = i
				if len(c.Parents) == 0 {
					roots++
				}
			}
			if roots != 1 || len(got[len(got)-1].Parents) != 0 {
				t.Errorf("%+v: %d roots, want the oldest commit alone", s, roots)
			}
			for i, c := range got {
				for _, p := range c.Parents {
					if j, ok := index[p]; !ok || j <= i {
						t.Fatalf("%+v: commit %d has parent %s at %d (found %t): not newest first", s, i, p, j, ok)
					}
				}
				if len(c.Parents) > synth.MaxOctopusParents {
					t.Fatalf("commit %d has %d parents", i, len(c.Parents))
				}
			}
		}
	}
}

func counts(commits []gitgraph.Commit) (merges, octopus int) {
	for _, c := range commits {
		if len(c.Parents) >= 2 {
			merges++
		}
		if len(c.Parents) >= 3 {
			octopus++
		}
	}
	return merges, octopus
}

func TestMergeAndOctopusRates(t *testing.T) {
	const n = 20000
	base := synth.Spec{Seed: 7, Commits: n, Branches: 10}

	none := mustGenerate(t, base)
	if m, _ := counts(none); m != 0 {
		t.Errorf("rate 0: %d merges", m)
	}

	base.MergeRate = 0.2
	plain := mustGenerate(t, base)
	merges, octopus := counts(plain)
	if merges < n/10 || merges > n*3/10 {
		t.Errorf("merge rate 0.2: %d merges in %d commits", merges, n)
	}
	if octopus != 0 {
		t.Errorf("octopus rate 0: %d octopus merges", octopus)
	}

	base.OctopusRate = 0.5
	_, octopus = counts(mustGenerate(t, base))
	if octopus == 0 {
		t.Error("octopus rate 0.5: no octopus merge")
	}

	base.Branches = 2
	if _, octopus = counts(mustGenerate(t, base)); octopus != 0 {
		t.Errorf("two branches cannot make an octopus, got %d", octopus)
	}
}

func width(t *testing.T, commits []gitgraph.Commit) int {
	t.Helper()
	rows, _ := gitgraph.Layout(commits, gitgraph.LaneState{})
	w := 0
	for _, r := range rows {
		w = max(w, r.Width)
	}
	return w
}

// The number of branches is what sets how wide the drawing gets.
func TestBranchesSetTheWidth(t *testing.T) {
	var widths []int
	for _, branches := range synth.BranchCounts {
		widths = append(widths, width(t, mustGenerate(t, synth.Standard(5000, branches))))
	}
	t.Logf("widths for %v branches: %v", synth.BranchCounts, widths)
	if !slices.IsSorted(widths) || widths[0] >= widths[1] || widths[1] >= widths[2] {
		t.Errorf("widths %v do not grow with the branches", widths)
	}
	if widths[0] > 4 {
		t.Errorf("two branches drew %d columns", widths[0])
	}
	if widths[2] <= gitgraph.MaxLanes {
		t.Errorf("forty branches drew %d columns, not even enough to be grouped", widths[2])
	}
}

func TestInvalidSpecs(t *testing.T) {
	ok := synth.Standard(10, 2)
	tests := []struct {
		name string
		edit func(*synth.Spec)
	}{
		{"no commit", func(s *synth.Spec) { s.Commits = 0 }},
		{"too many commits", func(s *synth.Spec) { s.Commits = synth.MaxCommits + 1 }},
		{"no branch", func(s *synth.Spec) { s.Branches = 0 }},
		{"too many branches", func(s *synth.Spec) { s.Branches = synth.MaxBranches + 1 }},
		{"negative merge rate", func(s *synth.Spec) { s.MergeRate = -0.1 }},
		{"merge rate above 1", func(s *synth.Spec) { s.MergeRate = 1.1 }},
		{"NaN merge rate", func(s *synth.Spec) { s.MergeRate = math.NaN() }},
		{"negative octopus rate", func(s *synth.Spec) { s.OctopusRate = -1 }},
		{"octopus rate above 1", func(s *synth.Spec) { s.OctopusRate = 2 }},
		{"NaN octopus rate", func(s *synth.Spec) { s.OctopusRate = math.NaN() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := ok
			tt.edit(&s)
			got, err := synth.Generate(s)
			if !errors.Is(err, synth.ErrInvalidSpec) || got != nil {
				t.Errorf("got %d commits and %v", len(got), err)
			}
		})
	}
	if _, err := synth.Generate(ok); err != nil {
		t.Errorf("the reference spec is refused: %v", err)
	}
}

func TestASingleCommitIsARoot(t *testing.T) {
	got := mustGenerate(t, synth.Spec{Seed: 1, Commits: 1, Branches: 1})
	if len(got) != 1 || len(got[0].Parents) != 0 {
		t.Errorf("got %+v", got)
	}
}

// The generator is test support: no program imports it, and it reaches
// nothing outside the process.
func TestOnlyTestsImportTheGenerator(t *testing.T) {
	const path = "github.com/anthnel/devdesk/internal/gitgraph/synth"
	root := filepath.Join("..", "..", "..")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n != "." && n != ".." && (strings.HasPrefix(n, ".") || n == "node_modules") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range f.Imports {
			if got, _ := strconv.Unquote(spec.Path.Value); got == path && filepath.Dir(p) != "." {
				t.Errorf("%s imports the synthetic generator: it is for tests", p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTheGeneratorImportsNothingThatReachesOutside(t *testing.T) {
	allowed := []string{"errors", "fmt", "math", "math/rand/v2", "github.com/anthnel/devdesk/internal/gitgraph"}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		seen++
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range f.Imports {
			if path, _ := strconv.Unquote(spec.Path.Value); !slices.Contains(allowed, path) {
				t.Errorf("%s imports %q", name, path)
			}
		}
	}
	if seen == 0 {
		t.Fatal("no source file was read")
	}
}
