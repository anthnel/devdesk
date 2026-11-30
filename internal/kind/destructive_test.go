package kind

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-59b1 (DEVDESK-970), step 1.6: the run-time counterpart of guard G3 for internal/kind.
// internal/kind is a home of destructive verbs (`delete cluster`, `delete clusters`): the static
// guard (internal/engineguard/destructive_guard_test.go) does not read it, and exempts it only if
// the package holds TestEveryDestructiveFunctionIsCovered, as internal/docker does
// (destructive_ids_test.go): an exemption without a counterpart is a hole (OC-06, DEVDESK-803,
// plan D21).
//
// This test reads the non-test sources of the package with go/parser and fails on a function
// that spells the destructive verb of the tool, a `delete` word next to a `cluster` or `clusters`
// word in a string literal of its body, if that function is not declared in destructiveFunctions.
// Each declared function is a method of the backend that must refuse, BEFORE any process is
// started, the zero name and a kubeconfig that is not the dedicated one.
//
// In 59b1 the table was empty and true: nothing built the verb. 59b2 adds deleteArgv (argv.go,
// the ONE function that spells `delete cluster`, read by guard G4) and the run-time check of
// Backend.Delete through it; Backend.Delete itself must not spell both words in a literal of its
// body (a log line "delete cluster ..." would put it in this table's way). The detector below is
// proved on sources, so a table is never read by a blind one.

// destructiveFunctions are the functions of the package allowed to spell `delete cluster`, with
// how to call each for the run-time check. deleteArgv is the argv of the only destructive method
// of the backend: the check goes through Backend.Delete, the one caller.
var destructiveFunctions = map[string]func(ctx context.Context, b cluster.Backend, name cluster.Name, kubeconfig string) error{
	"deleteArgv": func(ctx context.Context, b cluster.Backend, name cluster.Name, kubeconfig string) error {
		return b.Delete(ctx, name, kubeconfig)
	},
}

// destructiveSite is a function that spells the verb.
type destructiveSite struct {
	File string
	Line int
	Func string
}

// scanDestructiveWords parses src and returns the functions whose body holds, in its string
// literals, the word `delete` and the word `cluster` or `clusters` (as separate words of one
// literal, or in separate literals of one composite literal or call).
func scanDestructiveWords(name string, src []byte) ([]destructiveSite, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out []destructiveSite
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		var words []string
		first := token.NoPos
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			words = append(words, strings.Fields(s)...)
			if first == token.NoPos {
				first = lit.Pos()
			}
			return true
		})
		if slices.Contains(words, "delete") && (slices.Contains(words, "cluster") || slices.Contains(words, "clusters")) {
			out = append(out, destructiveSite{File: name, Line: fset.Position(first).Line, Func: funcName(fn)})
		}
	}
	return out, nil
}

func funcName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) != 1 {
		return fn.Name.Name
	}
	typ := fn.Recv.List[0].Type
	if s, ok := typ.(*ast.StarExpr); ok {
		typ = s.X
	}
	if id, ok := typ.(*ast.Ident); ok {
		return id.Name + "." + fn.Name.Name
	}
	return fn.Name.Name
}

func TestEveryDestructiveFunctionIsCovered(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var found []destructiveSite
	files := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(e.Name())
		if err != nil {
			t.Fatal(err)
		}
		sites, err := scanDestructiveWords(e.Name(), src)
		if err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		files++
		found = append(found, sites...)
	}
	if files < 5 {
		t.Fatalf("read %d non-test files of internal/kind, want the package", files)
	}

	for _, s := range found {
		if _, ok := destructiveFunctions[s.Func]; !ok {
			t.Errorf("%s:%d: %s spells the destructive verb of the tool and is not in destructiveFunctions: "+
				"declare it there with the run-time check (zero name and foreign kubeconfig refused before any process), "+
				"and keep the verb in the one argv function guard G4 reads", s.File, s.Line, s.Func)
		}
	}
	for name := range destructiveFunctions {
		if !slices.ContainsFunc(found, func(s destructiveSite) bool { return s.Func == name }) {
			t.Errorf("destructiveFunctions lists %s but no function of that name spells the verb: delete the entry", name)
		}
	}

	// Each declared function refuses a zero name and a kubeconfig that is not the dedicated one
	// before any process is started and before anything is written.
	names := make([]string, 0, len(destructiveFunctions))
	for name := range destructiveFunctions {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		call := destructiveFunctions[name]
		forEachEngine(t, func(t *testing.T, shape engine.Shape) {
			fake := install(t, shape, nil, toolBinary, shape.Name) // strict, no exchange
			b := open(t, shape)
			req, home := validRequest(t)
			if err := call(context.Background(), b, cluster.Name{}, req.Kubeconfig); err == nil {
				t.Errorf("%s accepted the zero name", name)
			}
			if err := call(context.Background(), b, req.Name, filepath.Join(home, ".ssh", "config")); err == nil {
				t.Errorf("%s accepted a kubeconfig that is not the dedicated one", name)
			}
			if n := len(fake.Invocations()); n != 0 {
				t.Errorf("%s started %d process(es) for input it had to refuse", name, n)
			}
			if _, err := os.Lstat(filepath.Join(home, ".kube")); !os.IsNotExist(err) {
				t.Errorf("%s left ~/.kube behind (%v): input it refuses is refused before anything is prepared", name, err)
			}
		})
	}
}

// The detector is not blind: it sees the verb in the forms a function would spell it, and not in
// a sentence or a function that only mentions one word.
func TestTheDestructiveDetectorSeesWhatItShould(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string // the functions that spell the verb
	}{
		{"one literal", `package p
func argv() []string { return []string{"delete cluster", "--name"} }
`, []string{"argv"}},
		{"separate words", `package p
func argv(n string) []string { return []string{"delete", "cluster", "--name", n} }
`, []string{"argv"}},
		{"the plural", `package p
func argv() []string { return []string{"delete", "clusters"} }
`, []string{"argv"}},
		{"a method", `package p
type B struct{}
func (b *B) Delete() []string { return []string{"delete", "cluster"} }
`, []string{"B.Delete"}},
		{"two functions, one spells it", `package p
func a() string { return "delete" }
func b() []string { return []string{"delete", "cluster"} }
`, []string{"b"}},
		{"get clusters is not destructive", `package p
func list() []string { return []string{"get", "clusters"} }
`, nil},
		{"delete alone", `package p
func f() string { return "delete the file" }
`, nil},
		{"a sentence in a comment", `package p
// delete cluster is spelled in argv.go.
func f() {}
`, nil},
		{"a word of another function", `package p
func a() string { return "delete" }
func b() string { return "cluster" }
`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sites, err := scanDestructiveWords("x.go", []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range sites {
				got = append(got, s.Func)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("functions = %q, want %q", got, tt.want)
			}
		})
	}
}
