package security

// DEVDESK-1045, criterion 12: the Remediation diff is the viewer's diff. This package
// declares a KindDiff source and draws, parses and computes no diff of its own.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/viewer"
)

const (
	moduleInternal      = "github.com/anthnel/devdesk/internal/"
	remediationDiffFile = "remediation_diff.go"
)

var (
	bannedDiffImports = []string{
		moduleInternal + "diffview", moduleInternal + "gitread", moduleInternal + "gitexec",
	}
	// bannedInSource are refused in the file of the source alone: the rest of the
	// package asks git about a file it is about to write.
	bannedInSource    = []string{"os/exec", moduleInternal + "git", moduleInternal + "ui/teaexec"}
	bannedDiffSymbols = map[string][]string{
		moduleInternal + "ui/theme": {"ColorDiffAdded", "ColorDiffDeleted", "ColorDiffAddedChanged",
			"ColorDiffDeletedChanged", "ColorSyntaxInserted", "ColorSyntaxDeleted"},
		moduleInternal + "viewer": {"Tokenize", "ClassInserted", "ClassDeleted"},
	}
)

// forbiddenInRemediationDiff names, with its line, everything in a source of this
// package that would be a second diff engine.
func forbiddenInRemediationDiff(filename string, src []byte) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, 0)
	if err != nil {
		return nil, err
	}
	var found []string
	report := func(pos token.Pos, what string) {
		found = append(found, filename+":"+strconv.Itoa(fset.Position(pos).Line)+": "+what)
	}
	imports := map[string]string{} // local name -> path
	for _, spec := range file.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		name := path.Base(p)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imports[name] = p
		banned := slices.Contains(bannedDiffImports, p) || strings.HasPrefix(p, "github.com/alecthomas/chroma")
		if filepath.Base(filename) == remediationDiffFile {
			banned = banned || slices.Contains(bannedInSource, p)
		}
		if banned {
			report(spec.Pos(), "imports "+p)
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.SelectorExpr:
			if pkg, ok := node.X.(*ast.Ident); ok && slices.Contains(bannedDiffSymbols[imports[pkg.Name]], node.Sel.Name) {
				report(node.Pos(), "uses "+pkg.Name+"."+node.Sel.Name)
			}
		case *ast.BasicLit:
			if node.Kind == token.STRING && strings.Contains(node.Value, "@@ -") {
				report(node.Pos(), "writes a hunk header: hunks are internal/patch's")
			}
		}
		return true
	})
	return found, nil
}

func TestTheRemediationDiffIsTheViewersDiff(t *testing.T) {
	var src any = newRemediationDiffSource("", nil)

	source, ok := src.(viewer.Source)
	if !ok {
		t.Fatalf("%T is not a viewer.Source", src)
	}
	if source.Kind() != viewer.KindDiff {
		t.Errorf("Kind = %s, want diff", source.Kind())
	}
	if _, ok := src.(viewer.Annotated); !ok {
		t.Error("the source is not viewer.Annotated: a cut or empty diff would not be said")
	}
	if _, ok := src.(viewer.Cancellable); !ok {
		t.Error("the source is not viewer.Cancellable: esc would not stop its read")
	}
	if folder, ok := src.(viewer.HeaderFoldable); !ok {
		t.Error("the source is not viewer.HeaderFoldable")
	} else if folder.FileHeaders() != viewer.FileHeadersPerFile {
		t.Errorf("FileHeaders = %d, want one separator per file", folder.FileHeaders())
	}
	if _, ok := src.(viewer.Expandable); ok {
		t.Error("the source is viewer.Expandable: there is no whole file to show")
	}

	// the bans of the source's file go silent if it is renamed
	sourceSeen := false
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		sourceSeen = sourceSeen || filepath.Base(p) == remediationDiffFile
		content, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		found, err := forbiddenInRemediationDiff(p, content)
		for _, f := range found {
			t.Error(f)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sourceSeen {
		t.Errorf("the walk did not see %s", remediationDiffFile)
	}
}

func TestTheRemediationDiffGuardSeesWhatItForbids(t *testing.T) {
	planted := []struct{ name, file, src string }{
		{"diffview", "a.go", `import _ "github.com/anthnel/devdesk/internal/diffview"`},
		{"chroma", "a.go", `import _ "github.com/alecthomas/chroma/v2/lexers"`},
		{"gitread", "a.go", `import _ "github.com/anthnel/devdesk/internal/gitread"`},
		{"gitexec", "a.go", `import _ "github.com/anthnel/devdesk/internal/gitexec"`},
		{"diff colour", "a.go", `import "github.com/anthnel/devdesk/internal/ui/theme"; var _ = theme.ColorDiffAdded`},
		{"syntax colour under an alias", "a.go", `import th "github.com/anthnel/devdesk/internal/ui/theme"; var _ = th.ColorSyntaxDeleted`},
		{"tokenizer", "a.go", `import "github.com/anthnel/devdesk/internal/viewer"; var _ = viewer.Tokenize`},
		{"diff class", "a.go", `import "github.com/anthnel/devdesk/internal/viewer"; var _ = viewer.ClassInserted`},
		{"hunk header", "a.go", `var _ = "@@ -%d +%d @@"`},
		{"exec in the source", "remediation_diff.go", `import _ "os/exec"`},
		{"git in the source", "remediation_diff.go", `import _ "github.com/anthnel/devdesk/internal/git"`},
		{"teaexec in the source", "remediation_diff.go", `import _ "github.com/anthnel/devdesk/internal/ui/teaexec"`},
	}
	for _, p := range planted {
		found, err := forbiddenInRemediationDiff(p.file, []byte("package x\n"+p.src+"\n"))
		if err != nil || len(found) != 1 {
			t.Errorf("%s: found %q, err %v; want one report", p.name, found, err)
		}
	}
	for _, p := range []struct{ file, src string }{
		{"remediation_write.go", `import _ "github.com/anthnel/devdesk/internal/git"`},
		{"misconfig_change.go", `import "strings"; func f(l string) bool { return strings.HasPrefix(l, "@@") }`},
	} {
		found, err := forbiddenInRemediationDiff(p.file, []byte("package x\n"+p.src+"\n"))
		if err != nil || len(found) != 0 {
			t.Errorf("%s: found %q, err %v; want nothing", p.file, found, err)
		}
	}
}
