package gitgraph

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

	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-33a (DEVDESK-935), step 9: a commit that runs the hooks can end in many ways, and each is a reason of the registry that
// the commit, and only the commit, declares. The generic suite (TestEveryDeclaredRefusalIsARegisteredReason,
// TestNoReasonOfTheRegistryIsOrphaned) holds the registry and the declarations to each other; this holds the sources of the
// commit to both, from the other side: a code a source names that the declaration does not list would be a sentence no key
// is allowed to say.

// isCommitCode says a code is one of the commit's: `commit-...` or `committed-...` ("commits-not-deletable" is another action's).
func isCommitCode(c Code) bool {
	return strings.HasPrefix(string(c), "commit-") || strings.HasPrefix(string(c), "committed-")
}

// codeValues maps the name of every `Code...` constant of refusal.go to its text.
func codeValues(t *testing.T) map[string]Code {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "refusal.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Code{}
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, id := range vs.Names {
			if !strings.HasPrefix(id.Name, "Code") || i >= len(vs.Values) {
				continue
			}
			if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, _ := strconv.Unquote(lit.Value)
				out[id.Name] = Code(s)
			}
		}
		return true
	})
	return out
}

// codesNamedBy returns the codes a Go source names, as `CodeX` or `gitgraph.CodeX`, once each, by their text.
func codesNamedBy(src []byte, values map[string]Code) []Code {
	f, err := parser.ParseFile(token.NewFileSet(), "src.go", src, 0)
	if err != nil {
		return nil
	}
	var out []Code
	add := func(name string) {
		if c, ok := values[name]; ok && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Ident:
			add(x.Name)
		case *ast.SelectorExpr:
			add(x.Sel.Name)
		}
		return true
	})
	return out
}

func TestEveryCommitHookRefusalIsInTheRegistryAndAnActionDeclaresIt(t *testing.T) {
	values := codeValues(t)
	declared, ok := ActionRefusals(keymap.ActCommit)
	if !ok {
		t.Fatal("the commit declares no refusal")
	}

	// the registry's commit reasons are the commit's and nobody else's
	var ofTheCommit []Code
	for _, e := range Entries() {
		if !isCommitCode(e.Code) {
			continue
		}
		ofTheCommit = append(ofTheCommit, e.Code)
		if !slices.Contains(declared, e.Code) {
			t.Errorf("the registry holds %q and the commit does not declare it", e.Code)
		}
		for _, a := range DeclaredActions() {
			if codes, _ := ActionRefusals(a); a != keymap.ActCommit && slices.Contains(codes, e.Code) {
				t.Errorf("%q declares %q, a reason of the commit", a, e.Code)
			}
		}
	}
	// the hook reasons GG-33a added are all there: the guard is not looking at an empty list
	for _, want := range []Code{CodeCommitHookFailed, CodeCommitHookSignal, CodeCommitHookNotStarted, CodeCommitHookFailedUnnamed, CodeCommitHooksTimeout,
		CodeCommittedHookFailed, CodeCommittedHookTimeout, CodeCommitHeadUnexpected, CodeCommitHookIndexChanged, CodeCommitHookModifiedFiles,
		CodeCommitHookSkipped, CodeCommitHookAddedFiles, CodeCommitHooksUnknown} {
		if !slices.Contains(ofTheCommit, want) {
			t.Errorf("the registry has no %q", want)
		}
		if !slices.Contains(declared, want) {
			t.Errorf("the commit does not declare %q", want)
		}
	}

	// every commit reason a source of the commit names is declared, whichever package says it
	var sources []string
	for _, pattern := range []string{"commit*.go", "gitview/commit*.go", "gitview/hook*.go"} {
		names, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			if !strings.HasSuffix(n, "_test.go") {
				sources = append(sources, n)
			}
		}
	}
	if len(sources) < 5 {
		t.Fatalf("%d source(s) read (%v): the guard went blind", len(sources), sources)
	}
	named := map[Code]bool{}
	for _, name := range sources {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range codesNamedBy(src, values) {
			if !isCommitCode(c) {
				continue
			}
			named[c] = true
			if !slices.Contains(declared, c) {
				t.Errorf("%s names %q, which the commit does not declare", name, c)
			}
		}
	}
	// and the other way: a declared hook reason that no source names is a sentence nothing can say
	for _, c := range declared {
		if isCommitCode(c) && !named[c] {
			t.Errorf("the commit declares %q and no source of the commit names it", c)
		}
	}
}

// The reader finds a code named either way and none that is not a constant of the registry, so the test above is not green
// for lack of eyes.
func TestTheRegistrySourceReaderSeesWhatItShould(t *testing.T) {
	values := codeValues(t)
	if len(values) < 100 {
		t.Fatalf("%d codes read from refusal.go", len(values))
	}
	got := codesNamedBy([]byte(`package x
var a = CodeCommitHookFailed
var b = gitgraph.CodeCommittedHookTimeout
var c = notACode.CodeMadeUp
var d = CodeCommitHookFailed
`), values)
	want := []Code{CodeCommitHookFailed, CodeCommittedHookTimeout}
	if !slices.Equal(got, want) {
		t.Errorf("codes %v, want %v", got, want)
	}
}
