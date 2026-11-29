package cluster_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The package describes clusters without knowing a view, the router, the engine layer or a
// backend: the engine layer is reached through a UserMessage the error carries (OC-24), never
// an import. A Go test cannot import-cycle its way to this guarantee, so it reads the imports.
func TestTheClusterPackageImportsNoViewNoRouterNoEngineNoBackend(t *testing.T) {
	const module = "github.com/anthnel/devdesk/"
	forbidden := []string{
		module + "internal/docker", module + "internal/ui", module + "internal/app",
		module + "internal/kind", module + "internal/mcp",
	}
	for _, dir := range []string{".", "clustertest"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		files := 0
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			files++
			f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range f.Imports {
				p, _ := strconv.Unquote(imp.Path.Value)
				for _, bad := range forbidden {
					if p == bad || strings.HasPrefix(p, bad+"/") {
						t.Errorf("%s imports %s", filepath.Join(dir, name), p)
					}
				}
			}
		}
		if files == 0 {
			t.Errorf("no source file read in %s", dir)
		}
	}
}
