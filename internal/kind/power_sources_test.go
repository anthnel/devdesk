package kind

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// OC-70 (DEVDESK-888), the part of guards G2 and G3 that reaches internal/kind: stopping and starting a cluster
// are verbs of the ENGINE, and the engine is started by internal/docker alone. internal/kind is a home of the
// destructive verbs as a whole (the static guard G3 does not read it), so this package keeps the promise that
// its run-time counterpart (destructive_test.go) cannot: no function here spells the argv of a lifecycle
// verb. Stop and Start go through docker.ApplyToContainers, which builds a bare `<verb> <full id>` after it
// validated the identifier, never forced, with the context; the probe is docker.ProbeAPIReady.
//
// The test reads the non-test sources of the package and fails, with file and line, on a []string literal that
// holds a word of the engine's lifecycle: stop, start, kill, restart, pause, unpause, rm, exec. It is green
// today (nothing spells them) and stays the net under the new power.go. Its detector is proved below.

var engineVerbs = []string{"stop", "start", "kill", "restart", "pause", "unpause", "rm", "exec"}

type verbSite struct {
	File string
	Line int
	Word string
}

func scanEngineVerbs(name string, src []byte) ([]verbSite, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out []verbSite
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if arr, ok := lit.Type.(*ast.ArrayType); !ok || arr.Len != nil {
			return true
		} else if id, ok := arr.Elt.(*ast.Ident); !ok || id.Name != "string" {
			return true
		}
		for _, e := range lit.Elts {
			b, ok := e.(*ast.BasicLit)
			if !ok || b.Kind != token.STRING {
				continue
			}
			if s, err := strconv.Unquote(b.Value); err == nil && slices.Contains(engineVerbs, s) {
				out = append(out, verbSite{File: name, Line: fset.Position(b.Pos()).Line, Word: s})
			}
		}
		return true
	})
	return out, nil
}

func TestNoFunctionOfTheBackendSpellsALifecycleVerbOfTheEngine(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	files := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(e.Name())
		if err != nil {
			t.Fatal(err)
		}
		sites, err := scanEngineVerbs(e.Name(), src)
		if err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		files++
		for _, s := range sites {
			t.Errorf("%s:%d: a []string literal holds %q, a verb of the engine: stop, start and the probe go through internal/docker "+
				"(ApplyToContainers, ProbeAPIReady), which validate the identifier and build the argv", s.File, s.Line, s.Word)
		}
	}
	if files < 5 {
		t.Fatalf("read %d non-test files of internal/kind, want the package", files)
	}
}

func TestTheEngineVerbDetectorSeesWhatItShould(t *testing.T) {
	for _, tt := range []struct {
		name, src string
		want      []string
	}{
		{"an argv", `package p
func f(id string) []string { return []string{"stop", id} }
`, []string{"stop"}},
		{"a probe", `package p
func f(id string) []string { return []string{"exec", id, "kubectl", "get"} }
`, []string{"exec"}},
		{"two verbs", `package p
var a = []string{"kill"}
var b = []string{"x", "rm"}
`, []string{"kill", "rm"}},
		{"the tool's own argv", `package p
func f() []string { return []string{"get", "clusters"} }
`, nil},
		{"a word in a sentence", `package p
func f() string { return "stop the world" }
`, nil},
		{"an array is not an argv", `package p
var a = [1]string{"stop"}
`, nil},
		{"a slice of something else", `package p
var a = []int{1}
`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sites, err := scanEngineVerbs("x.go", []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range sites {
				got = append(got, s.Word)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("words = %q, want %q", got, tt.want)
			}
		})
	}
}
