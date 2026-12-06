package diffview

import (
	goparser "go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The layout is pure: text in, rows and plain segments out. It imports nothing of the UI, of git or
// of the operating system, so a diff can be laid out (and fuzzed) with strings alone, and nothing in
// it can start a process, read a file or write to a terminal. The list is closed: a new import is a
// decision to write here, with its reason.
func TestTheLayoutImportsNothingButTextPackages(t *testing.T) {
	allowed := map[string]string{
		"strconv":                         "line numbers",
		"strings":                         "text",
		"unicode":                         "the classes of a character that a terminal would act on",
		"unicode/utf8":                    "the first rune of a cluster",
		"github.com/charmbracelet/x/ansi": "grapheme clusters and their width, the measure the tables use",
	}
	fset := token.NewFileSet()
	checked := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, perr := goparser.ParseFile(fset, path, nil, goparser.ImportsOnly)
		if perr != nil {
			return perr
		}
		checked++
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if _, ok := allowed[p]; !ok {
				t.Errorf("%s imports %s: the layout may import only %v", path, p, keys(allowed))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 3 {
		t.Errorf("only %d files read: the guard went blind", checked)
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
