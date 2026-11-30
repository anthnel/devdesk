package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// OC-63a1 (DEVDESK-880), guard G11a, plan B1 and B2: a cluster is created from ONE place. The barrier
// of a creation is the Create button of the form (63a2): after the profile, the name, the image, the
// ports, the mounts, the kubeconfig, the tool and the warnings were shown. No other path may call
// Backend.Create: not the router, not the MCP server, not a second view, not a helper "for tests".
// This test is the static half; the other half is the type system (confirmedCreation is unexported and
// only (*createForm).confirm builds one, guard G11b in 63a2).
//
// A static test in the vein of G2, G3, G6 and G8, whose helpers it reuses (importName, funcLabel,
// scanDestructiveTree, launchModuleRoot, launchGuardMinimum). It reads the non-test .go files of the
// module with go/parser and fails, with file, line and function, on:
//
//   - a call X.Create(a, b, c) with three arguments, where X is not the name of an imported package.
//     The heuristic is the shape of Backend.Create(ctx, req, progress): three arguments, a method.
//     It sees b.Create(ctx, req, nil), m.backend.Create(ctx, req, progress), c.creation.backend.Create(...).
//
// What is not a site: a call with two or four arguments, pkg.Create(a, b, c) of an imported package
// (fsbrowse.Create(dir, name, isDir) is a function of another package), a _test.go file, a file of
// another language.
//
// Four exceptions, all permanent, each with its reason (key = file + function, Sites exact; one whose
// code is gone, whose count differs or without a reason fails). Needs, to go green: the call in
// internal/ui/clusters/create_run.go, function runCreationCmd.
//
// Limits, written here and in network.md: a call through a function value (f := b.Create; f(...)), through
// an interface of another method name, through a dot import or through reflection is not seen; a
// confirmedCreation built by var c confirmedCreation then field by field is not this guard's (it is
// G11b's and the review's: the type has no exported field).

// createCallException is a function that may call Create with three arguments, and why.
type createCallException struct {
	File   string
	Func   string
	Sites  int
	Reason string
}

var createCallExceptions = []createCallException{
	{
		File: "internal/ui/clusters/create_run.go", Func: "runCreationCmd", Sites: 1,
		Reason: "permanent: the one call of Backend.Create in the application. It runs the creation the form's Create button froze, in the goroutine that holds the cluster lane, and nowhere else.",
	},
	{
		File: "internal/cluster/clustertest/conformance.go", Func: "checkEndedContexts", Sites: 1,
		Reason: "permanent: the conformance suite every backend runs; clustertest is imported by _test.go files only.",
	},
	{
		File: "internal/cluster/clustertest/conformance.go", Func: "checkInvalidRequest", Sites: 1,
		Reason: "permanent: the conformance suite hands Create an invalid request to see it refused; imported by _test.go files only.",
	},
	{
		File: "internal/forge/github/write.go", Func: "(*Forge).CreateRepository", Sites: 1,
		Reason: "permanent: go-github's Repositories.Create(ctx, org, repo) creates a repository, not a cluster; it has three arguments by coincidence.",
	},
}

// createCall is one call of X.Create with three arguments.
type createCall struct {
	File string
	Line int
	Func string
	Recv string
}

func (c createCall) String() string {
	return fmt.Sprintf("%s:%d: %s.Create(a, b, c) with three arguments (in %s)", c.File, c.Line, c.Recv, c.Func)
}

// importedNames returns the local names the file gives its imports.
func importedNames(f *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		switch {
		case imp.Name != nil:
			names[imp.Name.Name] = true
		default:
			base := path.Base(p)
			if len(base) > 1 && base[0] == 'v' && strings.Trim(base[1:], "0123456789") == "" {
				base = path.Base(path.Dir(p)) // .../client-go/v2 is client-go
			}
			names[strings.ReplaceAll(base, "-", "")] = true
			names[base] = true
		}
	}
	return names
}

// recvText renders the receiver of a call for the report.
func recvText(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return recvText(e.X) + "." + e.Sel.Name
	case *ast.CallExpr:
		return recvText(e.Fun) + "(...)"
	case *ast.IndexExpr:
		return recvText(e.X) + "[...]"
	case *ast.ParenExpr:
		return recvText(e.X)
	case *ast.StarExpr:
		return "*" + recvText(e.X)
	}
	return "<expr>"
}

// scanCreateCalls parses src as the file name (a slash path from the module root) and returns its
// sites, ordered by line. A _test.go file is not read.
func scanCreateCalls(name string, src []byte) ([]createCall, error) {
	if strings.HasSuffix(name, "_test.go") {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	imported := importedNames(f)
	var sites []createCall
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		ast.Inspect(decl, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 3 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Create" {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && imported[id.Name] {
				return true // pkg.Create(a, b, c): a function of another package
			}
			sites = append(sites, createCall{File: name, Line: fset.Position(call.Pos()).Line, Func: label, Recv: recvText(sel.X)})
			return true
		})
	}
	sort.SliceStable(sites, func(i, j int) bool { return sites[i].Line < sites[j].Line })
	return sites, nil
}

// judgeCreateCalls turns the sites found into the problems to report.
func judgeCreateCalls(found []createCall, exceptions []createCallException) []string {
	var problems []string
	byFunc := map[string][]createCall{}
	for _, s := range found {
		key := s.File + "\x00" + s.Func
		byFunc[key] = append(byFunc[key], s)
	}
	covered := map[string]bool{}
	for _, e := range exceptions {
		key := e.File + "\x00" + e.Func
		covered[key] = true
		sites := byFunc[key]
		switch {
		case strings.TrimSpace(e.Reason) == "":
			problems = append(problems, fmt.Sprintf("exception %s %s has no reason: say why it may call Create", e.File, e.Func))
		case len(sites) == 0:
			problems = append(problems, fmt.Sprintf(
				"the exception still exists but its code is gone: %s %s has no call left; delete it from createCallExceptions", e.File, e.Func))
		case len(sites) != e.Sites:
			problems = append(problems, fmt.Sprintf("exception %s %s covers %d site(s) but the function has %d", e.File, e.Func, e.Sites, len(sites)))
		}
	}
	var keys []string
	for k := range byFunc {
		if !covered[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, s := range byFunc[k] {
			problems = append(problems, fmt.Sprintf(
				"%s: a cluster is created from runCreationCmd (internal/ui/clusters/create_run.go) and nowhere else, after the Create button "+
					"of the form showed what will be created (OC-63a, DEVDESK-880, G11a)", s))
		}
	}
	return problems
}

// ── The module ───────────────────────────────────────────────────────────────

type createScan struct {
	sites []createCall
	files int
}

var (
	createScanOnce   sync.Once
	createScanResult createScan
	createScanErr    error
)

func scanCreateRepo(t *testing.T) createScan {
	t.Helper()
	createScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			createScanErr = err
			return
		}
		createScanResult.sites, createScanResult.files, createScanErr = scanDestructiveTree(root, scanCreateCalls)
	})
	if createScanErr != nil {
		t.Fatalf("scanning the module for calls of Create: %v", createScanErr)
	}
	if createScanResult.files < launchGuardMinimum {
		t.Fatalf("the create guard read %d files, want the whole module (at least %d)", createScanResult.files, launchGuardMinimum)
	}
	return createScanResult
}

// The real module: every call of Create with three arguments is in an exception, and every exception
// still has its code. Red while internal/ui/clusters/create_run.go has no runCreationCmd.
func TestAClusterIsCreatedFromOneCallSite(t *testing.T) {
	scan := scanCreateRepo(t)
	for _, p := range judgeCreateCalls(scan.sites, createCallExceptions) {
		t.Error(p)
	}
}

// The guard sees the one place a cluster is created, and the sites of the other three exceptions: a
// detector that went blind would pass because there is nothing to see, not because nothing calls.
func TestCreateCallDetectorStillSeesWhatItMustSee(t *testing.T) {
	scan := scanCreateRepo(t)
	for _, e := range createCallExceptions {
		n := 0
		for _, s := range scan.sites {
			if s.File == e.File && s.Func == e.Func {
				n++
			}
		}
		if n != e.Sites {
			t.Errorf("the detector found %d call(s) in %s %s, want %d: it is blind, or the code moved", n, e.File, e.Func, e.Sites)
		}
	}
	// And only the ones the exceptions name, in the real module.
	if len(scan.sites) != 4 {
		t.Errorf("the module holds %d three-argument calls of Create, want the 4 of the exceptions: %v", len(scan.sites), scan.sites)
	}
}

func TestAClusterIsCreatedByARunnerOfTheViewAndNobodyElse(t *testing.T) {
	scan := scanCreateRepo(t)
	for _, s := range scan.sites {
		if strings.HasPrefix(s.File, "internal/ui/") && s.File != "internal/ui/clusters/create_run.go" {
			t.Errorf("%s: a view other than the Clusters creation chain calls Create", s)
		}
		if strings.HasPrefix(s.File, "internal/app/") || strings.HasPrefix(s.File, "internal/mcp/") {
			t.Errorf("%s: the router and the MCP server never create a cluster (plan B5, D194)", s)
		}
	}
}

// ── The detector on sources ──────────────────────────────────────────────────

func TestCreateCallDetectorOnSources(t *testing.T) {
	for _, tc := range []struct {
		name string
		file string
		src  string
		want []string // receivers of the sites
	}{
		{"a method of a variable", "internal/x/a.go", `package x
func f(b backend) { _ = b.Create(ctx, req, nil) }
`, []string{"b"}},
		{"a method of a field", "internal/x/a.go", `package x
func (m model) f() { _ = m.backend.Create(ctx, req, progress) }
`, []string{"m.backend"}},
		{"a method of a deeper field", "internal/x/a.go", `package x
func f(c confirmed) { _ = c.creation.backend.Create(ctx, req, nil) }
`, []string{"c.creation.backend"}},
		{"inside a function literal", "internal/x/a.go", `package x
func f(b backend) tea.Cmd { return func() tea.Msg { _ = b.Create(ctx, req, nil); return nil } }
`, []string{"b"}},
		{"a call of an imported package is not seen", "internal/x/a.go", `package x
import "github.com/anthnel/devdesk/internal/fsbrowse"
func f() { _, _ = fsbrowse.Create(dir, name, isDir) }
`, nil},
		{"an imported package under an alias is not seen", "internal/x/a.go", `package x
import fs "github.com/anthnel/devdesk/internal/fsbrowse"
func f() { _, _ = fs.Create(dir, name, isDir) }
`, nil},
		{"a versioned import is read by its package name", "internal/x/a.go", `package x
import "github.com/google/go-github/v68/github"
func f() { _ = github.Create(a, b, c) }
`, nil},
		{"two arguments are not seen", "internal/x/a.go", `package x
func f(b backend) { _ = b.Create(ctx, req) }
`, nil},
		{"four arguments are not seen", "internal/x/a.go", `package x
func f(b backend) { _ = b.Create(ctx, req, nil, extra) }
`, nil},
		{"another method name is not seen", "internal/x/a.go", `package x
func f(b backend) { _ = b.Make(ctx, req, nil) }
`, nil},
		{"a test file is not read", "internal/x/a_test.go", `package x
func f(b backend) { _ = b.Create(ctx, req, nil) }
`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sites, err := scanCreateCalls(tc.file, []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range sites {
				got = append(got, s.Recv)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("receivers = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCreateCallDetectorReportsASourceItCannotParse(t *testing.T) {
	if _, err := scanCreateCalls("internal/x/broken.go", []byte("package x\nfunc f( {")); err == nil {
		t.Error("a file that does not compile was read without an error: the guard would pass on a file it never saw")
	}
}

// A call added anywhere, here as a source held in memory, fails the guard and names file, line and function.
func TestACreateCallAddedElsewhereFailsTheGuard(t *testing.T) {
	scanCreateRepo(t)
	added := map[string]string{
		"internal/app/cheat.go": `package app
func (a *App) quick(b backend) { _ = b.Create(ctx, req, nil) }
`,
		"internal/mcp/cluster_tool.go": `package mcp
func create(b backend, req request) error { return b.Create(ctx, req, nil) }
`,
		"internal/ui/clusters/other.go": `package clusters
func (m Model) sneaky() { _ = m.backend.Create(ctx, req, nil) }
`,
		"internal/ui/clusters/create_run.go": `package clusters
func somethingElse(c confirmedCreation) { _ = c.backend.Create(ctx, req, nil) }
`,
	}
	for file, src := range added {
		t.Run(file, func(t *testing.T) {
			sites, err := scanCreateCalls(file, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) == 0 {
				t.Fatal("the detector saw nothing in the added source")
			}
			got := strings.Join(judgeCreateCalls(sites, createCallExceptions), "\n")
			if !strings.Contains(got, file+":") {
				t.Fatalf("a call added in %s did not fail the guard: %q", file, got)
			}
		})
	}
}

// A second call inside runCreationCmd itself is one site too many: the exception counts them.
func TestASecondCallInTheRunnerFailsTheGuard(t *testing.T) {
	src := `package clusters
func runCreationCmd(c confirmedCreation, release func()) tea.Cmd {
	_ = c.backend.Create(ctx, req, nil)
	_ = c.backend.Create(ctx, req, nil)
	return nil
}
`
	sites, err := scanCreateCalls("internal/ui/clusters/create_run.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(judgeCreateCalls(sites, createCallExceptions[:1]), "\n")
	if !strings.Contains(got, "covers 1 site(s) but the function has 2") {
		t.Errorf("two calls in the runner did not fail the exception count: %q", got)
	}
}

// ── The exceptions ───────────────────────────────────────────────────────────

func TestCreateCallExceptionsAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range createCallExceptions {
		key := e.File + " " + e.Func
		switch {
		case strings.TrimSpace(e.Reason) == "":
			t.Errorf("exception %s has no reason", key)
		case e.Sites < 1:
			t.Errorf("exception %s covers %d sites; delete it instead", key, e.Sites)
		case !strings.HasSuffix(e.File, ".go") || strings.HasSuffix(e.File, "_test.go"):
			t.Errorf("exception %s names %s, which the guard does not scan", key, e.File)
		case seen[key]:
			t.Errorf("exception %s is declared twice", key)
		}
		seen[key] = true
	}
	// The home of the call is named, and it is the only one of the application.
	if first := createCallExceptions[0]; first.File != "internal/ui/clusters/create_run.go" || first.Func != "runCreationCmd" {
		t.Errorf("the first exception is %s %s, want the runner of the Clusters view", first.File, first.Func)
	}
}

// An exception whose code is gone fails, and so does one that no longer matches the number of sites.
func TestAnExceptionWhoseCodeIsGoneFails(t *testing.T) {
	got := strings.Join(judgeCreateCalls(nil, createCallExceptions[:1]), "\n")
	if !strings.Contains(got, "its code is gone") {
		t.Errorf("an exception with no code left was not reported: %q", got)
	}
	noReason := []createCallException{{File: "internal/x/a.go", Func: "f", Sites: 1}}
	sites := []createCall{{File: "internal/x/a.go", Func: "f", Line: 3, Recv: "b"}}
	if got := strings.Join(judgeCreateCalls(sites, noReason), "\n"); !strings.Contains(got, "has no reason") {
		t.Errorf("an exception with no reason was not reported: %q", got)
	}
}
