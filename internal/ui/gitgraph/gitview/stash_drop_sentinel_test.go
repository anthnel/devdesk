package gitview

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-36a (DEVDESK-934), step 5: a drop through the view runs no program the repository names (the raw command is the
// control), and no code of the application clears the stash.

// dropThroughTheView records the newest entry of the repository as the view's (HOME isolated) and drops it with D.
func dropThroughTheView(t *testing.T, r *gitrepo.Repo) (Outcome, string) {
	t.Helper()
	sha := stackHead(r)
	if sha == "" {
		t.Fatal("no entry to drop: the world of the test is wrong")
	}
	isolated(t)
	recordOwned(t, r, "main", sha)
	f := openStash(t, r).cursorOn(sha)
	f.key("D")
	// a vector the audit refuses is refused at the write, after the confirmation: no confirmation at all is a failure, so
	// that the silence below is the silence of a drop that was really asked for
	if !dropModalOpen(f.m) {
		text, _ := f.said()
		t.Fatalf("D opened no confirmation (footer %q)", text)
	}
	f.pickDrop()
	text, _, res := outcomeOf(f)
	if res == nil {
		return OutcomeRefused, text
	}
	if res.Outcome == OutcomeDone && len(stackOf(r)) != 0 {
		t.Errorf("the drop is done and the stack holds %v", stackOf(r))
	}
	return res.Outcome, text
}

func TestADropRunsNoHookOfTheRepositoryThroughTheView(t *testing.T) {
	skipNoSentinel(t)
	hooks := []string{"pre-commit", "post-commit", "post-checkout", "post-merge", "reference-transaction", "post-index-change", "pre-auto-gc"}
	build := func(t *testing.T, name string) (*gitrepo.Repo, *gitrepo.Sentinel) {
		t.Helper()
		r := stashBase(t)
		s := gitrepo.NewSentinel(t)
		r.WriteHook(name, s.ScriptText())
		pushEntries(t, r, "armed")
		s.Reset()
		return r, s
	}
	controlFired := false
	for _, name := range hooks {
		t.Run(name, func(t *testing.T) {
			cr, cs := build(t, name)
			cr.Try("stash", "drop", "stash@{0}")
			controlFired = controlFired || len(cs.Calls()) > 0

			r, s := build(t, name)
			if outcome, footer := dropThroughTheView(t, r); outcome != OutcomeDone {
				t.Fatalf("outcome %v, footer %q", outcome, footer)
			}
			s.NoSentinel(t)
		})
	}
	if !controlFired {
		t.Fatal("no hook fired on the raw command: the traps are dead, the silence above proves nothing")
	}
}

func TestNoVectorRunsDuringADropThroughTheView(t *testing.T) {
	skipNoSentinel(t)
	for _, v := range gitrepo.Vectors() {
		t.Run(string(v), func(t *testing.T) {
			r := stashBase(t)
			pushEntries(t, r, "armed") // before arming: arming commits, the entry stays
			tr := r.Arm(v)
			tr.Reset()
			outcome, footer := dropThroughTheView(t, r)
			tr.NoSentinel(t)
			if outcome != OutcomeDone && outcome != OutcomeRefused {
				t.Errorf("outcome %v, footer %q", outcome, footer)
			}
		})
	}
}

// ── No `stash clear`, anywhere ────────────────────────────────────────────────────────────────────────────────

var clearInText = regexp.MustCompile(`(^|\s)stash\s+clear(\s|$)`)

// literal is the value of a string written in the source, joined strings included.
func literal(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(x.Value)
		return s, err == nil
	case *ast.BinaryExpr:
		a, okA := literal(x.X)
		b, okB := literal(x.Y)
		return a + b, x.Op == token.ADD && okA && okB
	}
	return "", false
}

// clearsStash are the positions in a file where the code spells a clear of the stash: a string `stash clear`, the two words
// as neighbouring elements or arguments, or a composite (a gitexec.Spec) whose Sub is `stash` and that holds `clear`.
// Comments are not code.
func clearsStash(fset *token.FileSet, file *ast.File) []string {
	var out []string
	neighbours := func(list []ast.Expr) bool {
		for i := 1; i < len(list); i++ {
			a, okA := literal(list[i-1])
			b, okB := literal(list[i])
			if okA && okB && a == "stash" && b == "clear" {
				return true
			}
		}
		return false
	}
	ast.Inspect(file, func(n ast.Node) bool {
		found := false
		switch x := n.(type) {
		case *ast.BasicLit:
			s, ok := literal(x)
			found = ok && clearInText.MatchString(s)
		case *ast.BinaryExpr:
			s, ok := literal(x)
			found = ok && clearInText.MatchString(s)
		case *ast.CallExpr:
			found = neighbours(x.Args)
		case *ast.CompositeLit:
			found = neighbours(x.Elts)
			sub, clear := false, false
			ast.Inspect(x, func(m ast.Node) bool {
				if kv, ok := m.(*ast.KeyValueExpr); ok {
					if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Sub" {
						v, _ := literal(kv.Value)
						sub = sub || v == "stash"
					}
				}
				if e, ok := m.(ast.Expr); ok {
					v, _ := literal(e)
					clear = clear || v == "clear"
				}
				return true
			})
			found = found || (sub && clear)
		}
		if found {
			out = append(out, fset.Position(n.Pos()).String())
		}
		return true
	})
	return out
}

// A static guard, not a red test: it holds today and must go on holding. Its control proves the scan sees each spelling.
func TestTheViewNeverClearsTheStash(t *testing.T) {
	for name, src := range map[string]string{
		"one string":     `package p; var a = "stash clear"`,
		"joined strings": `package p; var a = "stash " + "clear"`,
		"arguments":      `package p; func f() { run("git", "stash", "clear") }`,
		"a slice":        `package p; var a = []string{"stash", "clear"}`,
		"a Spec":         `package p; var a = gitexec.Spec{Sub: "stash", Opts: []string{"clear"}}`,
	} {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "x.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(clearsStash(fset, file)) == 0 {
			t.Fatalf("control %q: the scan does not see it", name)
		}
	}

	fset := token.NewFileSet()
	var found []string
	scanned := 0
	root := filepath.Join("..", "..", "..") // internal/
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		scanned++
		found = append(found, clearsStash(fset, file)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 100 || len(found) != 0 {
		t.Errorf("%d files scanned, `stash clear` at %v", scanned, found)
	}
}
