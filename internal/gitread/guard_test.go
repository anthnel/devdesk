package gitread

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The package reads and does nothing else (GG-8): it starts git only through gitexec and only
// with the Read profile, knows no view, and builds no command from an option that reaches
// outside what a read needs. The checks read the source of the package, not what it does today.

// allowedImports is the whole list: a new import is a decision made here.
var allowedImports = map[string]bool{
	"context": true, "crypto/sha256": true, "errors": true, "os": true, "path/filepath": true, "runtime": true, "slices": true, "strconv": true, "strings": true,
	"sync": true, "sync/atomic": true, "syscall": true, "testing": true, "time": true, "unicode/utf8": true,
	"github.com/anthnel/devdesk/internal/gitexec":    true,
	"github.com/anthnel/devdesk/internal/gitgraph":   true,
	"github.com/anthnel/devdesk/internal/gitlock":    true,
	"github.com/anthnel/devdesk/internal/gitversion": true,
}

// fileImports are the imports one file of the package may add to allowedImports, and no other file: fstat_windows.go
// opens a path for its attributes (guard N-W1 of engineguard holds the one open) and reads FILE_BASIC_INFO into an aligned
// struct through unsafe.Pointer (DEVDESK-1059).
var fileImports = map[string]map[string]bool{
	"fstat_windows.go": {"golang.org/x/sys/windows": true, "unsafe": true},
}

// problems reads one file of the package and lists what the rules above refuse in it.
func problems(name string, src []byte) []string {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		return []string{name + ": " + err.Error()}
	}
	var out []string
	add := func(p token.Pos, msg string) { out = append(out, fset.Position(p).String()+": "+msg) }
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		if !allowedImports[path] && !fileImports[filepath.Base(name)][path] {
			add(imp.Pos(), "imports "+path)
		}
	}
	// the `--all` of the Opts of a Spec whose Sub is `remote get-url`, and no other
	allowedAll := map[token.Pos]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		var isGetURL bool
		var opts ast.Expr
		for _, e := range lit.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, _ := kv.Key.(*ast.Ident)
			val, _ := kv.Value.(*ast.BasicLit)
			switch {
			case key != nil && key.Name == "Sub" && val != nil && val.Value == `"remote get-url"`:
				isGetURL = true
			case key != nil && key.Name == "Opts":
				opts = kv.Value
			}
		}
		if isGetURL && opts != nil {
			ast.Inspect(opts, func(c ast.Node) bool {
				if b, ok := c.(*ast.BasicLit); ok && b.Value == `"--all"` {
					allowedAll[b.Pos()] = true
				}
				return true
			})
		}
		return true
	})
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && id.Name == "gitexec" && (x.Sel.Name == "WriteLocal" || x.Sel.Name == "Network" || x.Sel.Name == "Commit") {
				add(x.Pos(), "uses the profile "+x.Sel.Name+": a read uses Read")
			}
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				v, _ := strconv.Unquote(x.Value)
				for _, bad := range []string{"--all", "--ignore-submodules", "--ext-diff", "--textconv", "--color", "--paginate", "--output", "--recurse-submodules", "--show-signature"} {
					// `--all` is the option that reads every reference, and no read of the package spells it, but for
					// the Opts of a `remote get-url`, where it means every address of a remote
					if bad == "--all" && allowedAll[x.Pos()] {
						continue
					}
					if strings.HasPrefix(v, bad) {
						add(x.Pos(), "spells the option "+bad)
					}
				}
			}
		}
		return true
	})
	return out
}

func TestThePackageStartsGitOnlyThroughTheReadProfile(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source: %v", err)
	}
	sort.Strings(files)
	read := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		read++
		for _, p := range problems(name, src) {
			t.Error(p)
		}
	}
	if read < 8 {
		t.Errorf("only %d source files were read", read)
	}
}

// the detector sees what it is meant to see
func TestTheGuardSeesWhatItForbids(t *testing.T) {
	bad := map[string]string{
		"--all of another read": `package x; import "github.com/anthnel/devdesk/internal/gitexec"; var _ = gitexec.Spec{Sub: "for-each-ref", Opts: []string{"--all"}}`,
		"os/exec":               `package x; import "os/exec"; var _ = exec.Command`,
		"a view":                `package x; import _ "github.com/anthnel/devdesk/internal/ui/components"`,
		"a write":               `package x; import "github.com/anthnel/devdesk/internal/gitexec"; var _ = gitexec.WriteLocal`,
		"the network":           `package x; import "github.com/anthnel/devdesk/internal/gitexec"; var _ = gitexec.Network`,
		"a commit":              `package x; import "github.com/anthnel/devdesk/internal/gitexec"; var _ = gitexec.Commit`,
		"all references":        `package x; var _ = []string{"--all"}`,
		"an ext diff":           `package x; var _ = "--ext-diff"`,
		"a recursion":           `package x; var _ = "--recurse-submodules=yes"`,
		"a color":               `package x; var _ = "--color=always"`,
	}
	for name, src := range bad {
		if len(problems("x.go", []byte(src))) == 0 {
			t.Errorf("%s was not seen", name)
		}
	}
	good := `package x; import "github.com/anthnel/devdesk/internal/gitexec"; var _ = gitexec.Read; var _ = "--no-color"`
	if p := problems("x.go", []byte(good)); len(p) != 0 {
		t.Errorf("a read was refused: %v", p)
	}
}

// a read ends with the context of its caller
func TestAReadStopsWithItsContext(t *testing.T) {
	r := gitrepo.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	reads := map[string]func() error{
		"head":       func() error { _, err := ReadHead(ctx, r.Root); return err },
		"state":      func() error { _, err := ReadState(ctx, r.Root); return err },
		"commits":    func() error { _, err := ReadCommits(ctx, r.Root, CommitsRequest{}); return err },
		"headcommit": func() error { _, err := ReadHeadCommit(ctx, r.Root); return err },
		"status":     func() error { _, err := ReadStatus(ctx, r.Root, StatusRequest{}); return err },
		"refs":       func() error { _, err := ReadRefs(ctx, r.Root, RefsRequest{}); return err },
		"stashes":    func() error { _, err := ReadStashes(ctx, r.Root); return err },
		"worktrees":  func() error { _, err := ReadWorktrees(ctx, r.Root); return err },
		"diff":       func() error { _, err := ReadDiff(ctx, r.Root, DiffRequest{Target: DiffWorktree}); return err },
		"lfs":        func() error { _, err := LFSInUse(ctx, r.Root); return err },
		"recursion":  func() error { _, err := SubmoduleRecursion(ctx, r.Root); return err },
		"files": func() error {
			_, err := ReadCommitFiles(ctx, r.Root, CommitFilesRequest{Commit: r.Head()})
			return err
		},
	}
	for name, read := range reads {
		if err := read(); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v, want context.Canceled", name, err)
		}
	}
}

// The imports of fstat_windows.go are its own: the same import in another file of the package is refused.
func TestTheImportsOfTheWindowsStampAreThatFilesOnly(t *testing.T) {
	src := []byte("package gitread\n\nimport (\n\t\"unsafe\"\n\n\t\"golang.org/x/sys/windows\"\n)\n\nvar _ = unsafe.Sizeof(windows.Handle(0))\n")
	if got := problems("other_windows.go", src); len(got) != 2 {
		t.Errorf("problems of another file = %q, want the two imports refused", got)
	}
	if got := problems("fstat_windows.go", src); len(got) != 0 {
		t.Errorf("problems of fstat_windows.go = %q, want none", got)
	}
}
