package gitview

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// forbiddenForPush are the spellings of what a push of this view never does: forcing, deleting,
// mirroring, sending every branch or every tag, following tags, pruning, push options. None may appear
// as a string of the package: the push is built from `--porcelain`, a remote and the refspec the
// references gave, and the executor holds the rest.
var forbiddenForPush = []string{"--force", "--force-with-lease", "--force-if-includes", "-f", "--mirror", "--all", "--tags",
	"--delete", "-d", "--follow-tags", "--prune", "--push-option", "-o", "--no-verify"}

// The static half of "Z never forces" (GG-24a): the source of the package holds no literal that
// spells a forcing option, a deletion, a mirror, a tag option or a push option, and push.go holds no
// literal that starts a refspec with the sign that forces it. The executor's half is the closed list of
// the options of a push and its check of the refspec (internal/gitexec, push_test.go), and the view's
// is run against a real remote (TestZPushesOnlyTheCurrentBranch).
func TestThePushNeverForces(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			seen++
			// the deletion of a local branch (GG-29) spells --delete in its own file, for its own command, never for a push
			if slices.Contains(forbiddenForPush, s) && !(name == "delete_branch.go" && s == "--delete") {
				t.Errorf("%s: the literal %q spells what a push never does", name, s)
			}
			if name == "push.go" && strings.HasPrefix(s, "+") {
				t.Errorf("push.go: the literal %q starts with the sign that forces a refspec", s)
			}
			return true
		})
	}
	if seen < 100 {
		t.Errorf("the guard saw %d string literals: it went blind", seen)
	}
}

// The executor's half, read from its source: push.go holds no literal that spells a forcing, deleting,
// mirroring or tag option or a refspec that forces, and the options of the rule of `push` (the one entry of
// the Network profile with that key, whose literals are all the rule holds) spell none either. The rest of the
// package names some of them for other commands or to refuse them (`--force` in the refused list,
// `--tags` for ls-remote), so it is not scanned as a whole.
func TestThePushNeverForcesInTheExecutorEither(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "gitexec")
	check := func(name string, within func(n ast.Node) bool) int {
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		seen := 0
		ast.Inspect(f, func(n ast.Node) bool {
			if !within(n) {
				return true
			}
			ast.Inspect(n, func(c ast.Node) bool {
				lit, ok := c.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				seen++
				if slices.Contains(forbiddenForPush, s) || strings.HasPrefix(s, "+") {
					t.Errorf("%s: the literal %q spells what a push never does", name, s)
				}
				return true
			})
			return false
		})
		return seen
	}
	if got := check("push.go", func(n ast.Node) bool { _, ok := n.(*ast.File); return ok }); got < 10 {
		t.Errorf("the guard saw %d literals of push.go: it went blind", got)
	}
	isPush := func(n ast.Node) bool {
		kv, ok := n.(*ast.KeyValueExpr)
		if !ok {
			return false
		}
		lit, ok := kv.Key.(*ast.BasicLit)
		return ok && lit.Value == `"push"`
	}
	if got := check("rules.go", isPush); got < 3 {
		t.Errorf("the guard saw %d literals of the push rule: it went blind", got)
	}
}
