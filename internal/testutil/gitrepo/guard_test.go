package gitrepo

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The git harness never enters the binary `dk`: only _test.go files import
// internal/testutil/gitrepo (it imports "testing" and starts git itself).
// Modelled on C2 (internal/testutil/canary/guard_test.go): every .go file of the
// module is read with go/parser, imports only, and a site is reported with file
// and line. It cannot see an import path built at run time or a copy of the files.

const (
	gitrepoPackagePath = "github.com/anthnel/devdesk/internal/testutil/gitrepo"
	// guardMinimum is how many files the walk must read, so a walk that finds
	// nothing (a wrong root) cannot pass.
	guardMinimum = 200
)

var guardExcluded = []string{".worktrees", ".git", "vendor", "testdata", "docs-site", "node_modules"}

type importSite struct {
	File string
	Line int
}

func (s importSite) String() string { return fmt.Sprintf("%s:%d", s.File, s.Line) }

// importSites returns the imports of the package in one source file. A _test.go
// file is never reported; no directory is exempt.
func importSites(rel string, src []byte) ([]importSite, error) {
	if strings.HasSuffix(rel, "_test.go") {
		return nil, nil
	}
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, rel, src, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	var out []importSite
	for _, imp := range af.Imports {
		if p, _ := strconv.Unquote(imp.Path.Value); p == gitrepoPackagePath {
			out = append(out, importSite{File: rel, Line: fset.Position(imp.Pos()).Line})
		}
	}
	return out, nil
}

func walkImports(root string) ([]importSite, int, error) {
	var all []importSite
	files := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || slices.Contains(guardExcluded, d.Name())) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sites, err := importSites(filepath.ToSlash(rel), src)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		files++
		all = append(all, sites...)
		return nil
	})
	return all, files, err
}

func TestOnlyTestsImportGitrepo(t *testing.T) {
	sites, files, err := walkImports(moduleRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	if files < guardMinimum {
		t.Fatalf("the walk read %d .go files, want at least %d: wrong root?", files, guardMinimum)
	}
	for _, s := range sites {
		t.Errorf("%s imports internal/testutil/gitrepo from a non-test file: the git harness must not reach "+
			"the dk binary (only _test.go files may)", s)
	}
}

// The detector on sources held in memory: a guard that never fires is worth nothing.
func TestGitrepoGuardDetectorOnSources(t *testing.T) {
	const imp = `import "github.com/anthnel/devdesk/internal/testutil/gitrepo"`
	tests := []struct {
		name string
		file string
		src  string
		want []int
	}{
		{"a non-test file", "internal/git/sync.go", "package git\n\n" + imp + "\n", []int{3}},
		{"an aliased import", "internal/x/x.go", "package x\n\nimport g \"github.com/anthnel/devdesk/internal/testutil/gitrepo\"\n", []int{3}},
		{"a blank import", "internal/x/x.go", "package x\n\nimport _ \"github.com/anthnel/devdesk/internal/testutil/gitrepo\"\n", []int{3}},
		{"inside an import block", "cmd/dk/main.go", "package main\n\nimport (\n\t\"fmt\"\n\t\"github.com/anthnel/devdesk/internal/testutil/gitrepo\"\n)\n", []int{5}},
		{"another helper of the same tree", "internal/testutil/fakecli/fakecli.go", "package fakecli\n\n" + imp + "\n", []int{3}},
		{"a _test.go file", "internal/git/x_test.go", "package git\n\n" + imp + "\n", nil},
		{"an external test file", "internal/git/y_test.go", "package git_test\n\n" + imp + "\n", nil},
		{"a package whose name starts the same", "internal/x/x.go",
			"package x\n\nimport \"github.com/anthnel/devdesk/internal/testutil/gitrepo2\"\n", nil},
		{"no import", "internal/x/x.go", "package x\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sites, err := importSites(tt.file, []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			var lines []int
			for _, s := range sites {
				lines = append(lines, s.Line)
			}
			if !slices.Equal(lines, tt.want) {
				t.Errorf("lines = %v, want %v", lines, tt.want)
			}
		})
	}
}

func moduleRoot(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the working directory")
		}
		dir = parent
	}
}
