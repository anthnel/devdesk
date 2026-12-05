package gitgraph

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The layout is pure: it reads no file, starts no process and knows no view.
// The allowlist is what makes that a property of the package rather than of
// today's code; a new import is a decision, made here.
var pureImports = []string{"errors", "fmt", "slices", "sort", "strconv", "strings"}

func TestThePackageImportsNothingThatReachesOutside(t *testing.T) {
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
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(pureImports, path) {
				t.Errorf("%s imports %q: the layout is pure (no UI, no git, no exec, no I/O)", name, path)
			}
		}
	}
	if seen == 0 {
		t.Fatal("no source file was read")
	}
}
