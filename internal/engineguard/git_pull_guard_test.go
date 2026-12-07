package engineguard_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Guard of GG-22 (DEVDESK-920): `F` of the git view and of `ws` is a fetch and then `merge --ff-only`,
// never `git pull`. A pull reads `pull.rebase`, `pull.ff`, `branch.<b>.rebase` and
// `branch.<b>.mergeOptions`, and can make a merge commit, a rebase or an autostash of someone's work: none of
// that may be reachable from the key, so the word is looked for where the key's code lives.
//
//   - TestTheViewNeverPulls fails, with file and line, on a string literal that is the subcommand `pull` (alone,
//     or the first word of a command line such as "pull --rebase") and on the options a pull takes to rebase
//     or stash (`--rebase`, `--autostash`, `--no-autostash`) in the non-test files of the packages that start
//     what the keys run: internal/git, internal/ui/gitgraph (the view and the registry) and
//     internal/ui/workspaces;
//   - the registry of what each action runs names no `pull` and no profile of the executor allows it
//     (TestNoActionRunsAPullAndNoProfileAllowsOne, internal/ui/gitgraph, which this package cannot import).
//
// Limits: a word built at run time and a name held in a constant of another package are not seen.

var pullWords = map[string]bool{"--rebase": true, "--autostash": true, "--no-autostash": true}

func isPullWord(s string) bool {
	if pullWords[s] {
		return true
	}
	first, _, _ := strings.Cut(strings.TrimSpace(s), " ")
	return first == "pull"
}

func scanForPull(t *testing.T, root string, dirs ...string) (hits []string, files int) {
	t.Helper()
	for _, dir := range dirs {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			files++
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				if s, err := strconv.Unquote(lit.Value); err == nil && isPullWord(s) {
					rel, _ := filepath.Rel(root, path)
					hits = append(hits, rel+":"+strconv.Itoa(fset.Position(lit.Pos()).Line)+": "+lit.Value)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(hits)
	return hits, files
}

func TestTheViewNeverPulls(t *testing.T) {
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	hits, files := scanForPull(t, root, "internal/git", "internal/ui/gitgraph", "internal/ui/workspaces")
	if files < 30 {
		t.Fatalf("the guard read %d files: it is blind", files)
	}
	for _, h := range hits {
		t.Errorf("a pull, or an option that makes one rebase or stash, is spelled where F lives: %s", h)
	}
}

func TestThePullDetectorSeesAPull(t *testing.T) {
	for _, s := range []string{"pull", "pull --rebase", " pull", "--rebase", "--autostash"} {
		if !isPullWord(s) {
			t.Errorf("%q is not seen", s)
		}
	}
	for _, s := range []string{"fetch", "merge", "pulled", "--ff-only", "Pull", "pull-request"} {
		if isPullWord(s) {
			t.Errorf("%q is taken for a pull", s)
		}
	}
}
