package gitaudit

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The audit starts git through the executor and nothing else: no process of its own, and
// no import of DevDesk but gitexec (the command of the sample adds the package itself).
// The guard of the single git executor is static over the whole module; this one is the
// package's own and also holds the second half, which that guard cannot: no other
// DevDesk package comes in, so the audit stays a leaf above the executor.
func TestTheAuditStartsNothingItself(t *testing.T) {
	allowed := map[string]bool{
		"github.com/anthnel/devdesk/internal/gitexec":  true,
		"github.com/anthnel/devdesk/internal/gitaudit": true,
	}
	fset := token.NewFileSet()
	checked := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if perr != nil {
			return perr
		}
		checked++
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			switch {
			case p == "os/exec", p == "syscall", p == "golang.org/x/sys/unix":
				t.Errorf("%s imports %s: git is started by gitexec alone", path, p)
			case strings.HasPrefix(p, "github.com/anthnel/devdesk/") && !allowed[p]:
				t.Errorf("%s imports %s", path, p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 5 {
		t.Errorf("only %d files read: the guard went blind", checked)
	}
}
