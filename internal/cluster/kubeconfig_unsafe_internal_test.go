package cluster

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// OC-59b2, step 2.1 (plan decision D28): the sentinel of the class after ClassEngineNotSupported
// (plan 4.1: ErrKubeconfigUnsafe), read through the unexported class table, and the two new
// exported symbols looked for in the sources, so this file compiles before the production change
// and fails by assertion.

func TestKubeconfigUnsafeIsMatchedByItsSentinelOnly(t *testing.T) {
	class := ClassEngineNotSupported + 1
	sentinel := sentinels[class]
	if sentinel == nil {
		t.Fatal("ClassKubeconfigUnsafe (the class after ClassEngineNotSupported) has no sentinel: ErrKubeconfigUnsafe is missing")
	}
	e := NewError(class, OpDelete, Name{}, "", nil)
	if !errors.Is(e, sentinel) {
		t.Errorf("errors.Is(error of the class, its sentinel) is false")
	}
	for c, other := range sentinels {
		if c == class {
			continue
		}
		if other == sentinel {
			t.Errorf("the sentinel of the new class is also the sentinel of class %d", int(c))
		}
		if errors.Is(e, other) {
			t.Errorf("an error of the new class matches the sentinel of class %d", int(c))
		}
		if errors.Is(NewError(c, OpDelete, Name{}, "", nil), sentinel) {
			t.Errorf("an error of class %d matches the sentinel of the new class", int(c))
		}
	}
	if sentinel.Error() == "" || toolWordInternal(sentinel.Error()) {
		t.Errorf("the sentinel text %q is empty or names the tool", sentinel.Error())
	}
}

// The plan's two exported symbols exist with the shapes OC-65 and the views will call:
// func KubeconfigUnsafeMessage(n Name) string and var ErrKubeconfigUnsafe error.
func TestTheKubeconfigUnsafeSymbolsExist(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var message, sentinel bool
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(".", e.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil && d.Name.Name == "KubeconfigUnsafeMessage" && d.Type.Params.NumFields() == 1 && d.Type.Results.NumFields() == 1 {
					message = true
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if vs, ok := spec.(*ast.ValueSpec); ok {
						for _, n := range vs.Names {
							if n.Name == "ErrKubeconfigUnsafe" {
								sentinel = true
							}
						}
					}
				}
			}
		}
	}
	if !message {
		t.Error("func KubeconfigUnsafeMessage(n Name) string is missing (plan 4.1)")
	}
	if !sentinel {
		t.Error("var ErrKubeconfigUnsafe is missing (plan 4.1)")
	}
}
