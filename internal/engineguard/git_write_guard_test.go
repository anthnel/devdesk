package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// GG-11 (DEVDESK-915), the guard of the one call site of a write of the git view. The registry is the
// only lock between a write of the view, `F` of `ws`, a scan and a delete, and it is one only if every
// write is a run of kind git-write on the path of the repository, admitted as an exclusive run and
// numbered by the view: so the places that build such a run, number an operation and ask the router for
// an exclusive admission are ONE, startWrite (internal/ui/gitgraph/gitview/write.go), which also
// does the check of the repository (GG-10) before the command. A story that delivers an action calls
// startWrite and nothing else; a second place that builds the run, calls beginOperation or StartExclusive
// would be a write that skips the check, the platform, the audit or the registry.
//
// Like G11a, G12a and G14a it reads the non-test .go files of the module with go/parser and fails, with
// file, line and function, on:
//
//   - a call of NewRun, NewImmediateRun or NewOpenRun whose first argument is the kind of a git write
//     (jobs.KindGitWrite, jobs.Kind("git-write") or the string "git-write"), and a literal jobs.Run whose
//     Kind field is;
//   - any use of beginOperation, which numbers the operation of the view, of StartExclusive, which asks
//     the router for an exclusive run, and of writeCmd and doWrite, which build and run the Cmd of a
//     write: a call, and also a method value that is not called yet (`f := m.beginOperation`,
//     `s := jobs.StartExclusive`), which would be a call tomorrow;
//   - a use of StartWriteForTest or SwapPlatformForTest, the two doors of the tests of the router, which
//     panic outside a test binary: they are not for production code either.
//
// A second test, TestAWriteProfileIsStartedOnlyWhereTheWritesAre, is the wider one: a use of
// gitexec.WriteLocal, gitexec.Commit or gitexec.Network, the profiles that change a repository, is
// allowed in the executor itself, in `F` of `ws` (internal/git/sync.go), in the declaration of what
// each action runs (internal/ui/gitgraph/actions.go, which starts nothing) and in the git view's
// package, where the commands of a Write live; anywhere else it fails.
//
// Exceptions are keyed by file + function with the exact number of sites and a reason; a function whose
// code is gone, whose count differs or without a reason fails. internal/jobs, which declares the kind,
// is not scanned.
//
// Limits, written here and in git-graph.md: a kind held in a variable (k := jobs.KindGitWrite; NewRun(k))
// or built at run time, a run assembled field by field after var r jobs.Run, a call through a function
// value and reflection are not seen; the guard counts the places that START a write, it does not judge the
// command a story gives it (the executor's closed lists do).

type gitWriteSite struct {
	File string
	Line int
	Func string
	What string
}

func (s gitWriteSite) String() string {
	return fmt.Sprintf("%s:%d: %s (in %s)", s.File, s.Line, s.What, s.Func)
}

type gitWriteException struct {
	File   string
	Func   string
	Sites  int
	Reason string
}

var gitWriteExceptions = []gitWriteException{
	{
		File: "internal/ui/gitgraph/gitview/write.go", Func: "(Model).startWrite", Sites: 4,
		Reason: "permanent: the one place a write of the git view begins. It numbers the operation (beginOperation), builds the run of kind git-write on the path of the repository, asks the router to admit it as an exclusive run (StartExclusive) and builds the Cmd (writeCmd), after the platform, the registry copy and the display have been read.",
	},
	{
		File: "internal/ui/gitgraph/gitview/write.go", Func: "writeCmd", Sites: 1,
		Reason: "permanent: the Cmd of a write, which settles a panic of the story's command into a failed result and calls the body (doWrite): the check of the repository and then the story's command.",
	},
}

// isGitWriteKind reports whether e names the kind of a git write.
func isGitWriteKind(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.SelectorExpr:
		return e.Sel.Name == "KindGitWrite"
	case *ast.BasicLit:
		s, err := strconv.Unquote(e.Value)
		return err == nil && s == "git-write"
	case *ast.CallExpr:
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Kind" && len(e.Args) == 1 {
			return isGitWriteKind(e.Args[0])
		}
	}
	return false
}

// guardedNames are the functions and methods that start a write, with what a use of each says.
var guardedNames = map[string]string{
	"beginOperation":      "an operation of the git view is numbered",
	"StartExclusive":      "an exclusive run is asked of the router",
	"writeCmd":            "the Cmd of a write is built",
	"doWrite":             "the body of a write is run",
	"StartWriteForTest":   "the test door StartWriteForTest is used by production code",
	"SwapPlatformForTest": "the test door SwapPlatformForTest is used by production code",
	// the other half of SwapPlatformForTest (DEVDESK-1057): the probe of the hooks would run where D211 greys the writes
	"SwapHooksPlatformForTest": "the test door SwapHooksPlatformForTest is used by production code",
}

// isNilNode reports a nil *ast.FieldList (a function with no receiver), which the interface hides.
func isNilNode(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.FieldList:
		return n == nil
	case *ast.BlockStmt:
		return n == nil
	}
	return false
}

func scanGitWriteSites(name string, src []byte) ([]gitWriteSite, error) {
	if strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "internal/jobs/") {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var sites []gitWriteSite
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		add := func(n ast.Node, what string) {
			sites = append(sites, gitWriteSite{File: name, Line: fset.Position(n.Pos()).Line, Func: label, What: what})
		}
		skip := map[*ast.Ident]bool{}
		inspect := func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				fn := gitWriteName(n.Fun)
				if (fn == "NewRun" || fn == "NewImmediateRun" || fn == "NewOpenRun") && len(n.Args) > 0 && isGitWriteKind(n.Args[0]) {
					add(n, "a run of the kind git-write is built")
				}
			case *ast.CompositeLit:
				if t := gitWriteName(n.Type); t == "Run" {
					for _, el := range n.Elts {
						if kv, ok := el.(*ast.KeyValueExpr); ok {
							if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Kind" && isGitWriteKind(kv.Value) {
								add(n, "a jobs.Run literal of the kind git-write")
							}
						}
					}
				}
			case *ast.SelectorExpr:
				// a method or a function named by a selector, called or not
				skip[n.Sel] = true
				if what, ok := guardedNames[n.Sel.Name]; ok {
					add(n, what)
				}
			case *ast.Ident:
				if what, ok := guardedNames[n.Name]; ok && !skip[n] {
					add(n, what)
				}
			}
			return true
		}
		// the name a function is declared with is not a use of it
		if fn, ok := decl.(*ast.FuncDecl); ok {
			for _, part := range []ast.Node{fn.Recv, fn.Type, fn.Body} {
				if part != nil && !isNilNode(part) {
					ast.Inspect(part, inspect)
				}
			}
		} else {
			ast.Inspect(decl, inspect)
		}
	}
	sort.SliceStable(sites, func(i, j int) bool { return sites[i].Line < sites[j].Line })
	return sites, nil
}

// gitWriteName is the name a call or a type goes by: the identifier, or the selector's last element.
func gitWriteName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	}
	return ""
}

func judgeGitWriteSites(found []gitWriteSite, exceptions []gitWriteException) []string {
	var problems []string
	byFunc := map[string][]gitWriteSite{}
	for _, s := range found {
		key := s.File + "\x00" + s.Func
		byFunc[key] = append(byFunc[key], s)
	}
	covered := map[string]bool{}
	for _, e := range exceptions {
		key := e.File + "\x00" + e.Func
		covered[key] = true
		switch sites := byFunc[key]; {
		case strings.TrimSpace(e.Reason) == "":
			problems = append(problems, fmt.Sprintf("exception %s %s has no reason: say why it may start a git write", e.File, e.Func))
		case len(sites) == 0:
			problems = append(problems, fmt.Sprintf("the exception still exists but its code is gone: %s %s starts no write; delete it from gitWriteExceptions", e.File, e.Func))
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
			problems = append(problems, fmt.Sprintf("%s: a write of the git view begins in startWrite (internal/ui/gitgraph/gitview/write.go), which "+
				"checks the platform, the registry and the display, and whose Cmd checks the repository again right before the command (GG-10, GG-11); nowhere else", s))
		}
	}
	return problems
}

// ── The module ───────────────────────────────────────────────────────────────

var (
	gitWriteScanOnce   sync.Once
	gitWriteScanSites  []gitWriteSite
	gitWriteScanFiles  int
	gitWriteScanErrVal error
)

func scanGitWriteRepo(t *testing.T) ([]gitWriteSite, int) {
	t.Helper()
	gitWriteScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			gitWriteScanErrVal = err
			return
		}
		gitWriteScanSites, gitWriteScanFiles, gitWriteScanErrVal = scanDestructiveTree(root, scanGitWriteSites)
	})
	if gitWriteScanErrVal != nil {
		t.Fatalf("scanning the module for the start of a git write: %v", gitWriteScanErrVal)
	}
	if gitWriteScanFiles < launchGuardMinimum {
		t.Fatalf("the git write guard read %d files, want the whole module (at least %d)", gitWriteScanFiles, launchGuardMinimum)
	}
	return gitWriteScanSites, gitWriteScanFiles
}

func TestAGitWriteIsStartedFromOneCallSite(t *testing.T) {
	sites, _ := scanGitWriteRepo(t)
	for _, p := range judgeGitWriteSites(sites, gitWriteExceptions) {
		t.Error(p)
	}
}

// The guard sees startWrite: a detector that went blind would pass because there is nothing to see.
func TestTheGitWriteDetectorStillSeesTheRealSite(t *testing.T) {
	sites, _ := scanGitWriteRepo(t)
	what := map[string]bool{}
	for _, s := range sites {
		if s.File == "internal/ui/gitgraph/gitview/write.go" && s.Func == "(Model).startWrite" {
			what[s.What] = true
		}
	}
	for _, want := range []string{"a run of the kind git-write is built", "an operation of the git view is numbered", "an exclusive run is asked of the router", "the Cmd of a write is built"} {
		if !what[want] {
			t.Errorf("the detector does not see %q in startWrite: it is blind, or the code moved", want)
		}
	}
	body := false
	for _, s := range sites {
		body = body || (s.File == "internal/ui/gitgraph/gitview/write.go" && s.Func == "writeCmd" && s.What == "the body of a write is run")
	}
	if !body {
		t.Error("the detector does not see the body of a write run by writeCmd: it is blind, or the code moved")
	}
	if len(sites) != 5 {
		t.Errorf("the module holds %d site(s) that start a git write, want the 4 of startWrite and the 1 of writeCmd: %v", len(sites), sites)
	}
}

func TestTheGitWriteExceptionsAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range gitWriteExceptions {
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
	if len(gitWriteExceptions) != 2 {
		t.Errorf("%d exceptions, want startWrite and writeCmd: a second place that starts a write is a write that skips the check", len(gitWriteExceptions))
	}
}

// ── The detector on sources ──────────────────────────────────────────────────

func TestGitWriteDetectorOnSources(t *testing.T) {
	for _, tc := range []struct {
		name string
		file string
		src  string
		want []string
	}{
		{"the kind by its constant", "internal/x/a.go", `package x
func f() { _ = jobs.NewImmediateRun(jobs.KindGitWrite, view, "", "l", "/r") }
`, []string{"a run of the kind git-write is built"}},
		{"a queued run", "internal/x/a.go", `package x
func f() { _ = jobs.NewRun(jobs.KindGitWrite, view, "", "l", "/r") }
`, []string{"a run of the kind git-write is built"}},
		{"the kind by its value", "internal/x/a.go", `package x
func f() { _ = jobs.NewRun("git-write", view, "", "l", "/r") }
`, []string{"a run of the kind git-write is built"}},
		{"the kind converted from its value", "internal/x/a.go", `package x
func f() { _ = jobs.NewOpenRun(jobs.Kind("git-write"), view, "", "l") }
`, []string{"a run of the kind git-write is built"}},
		{"a literal", "internal/x/a.go", `package x
func f() { _ = jobs.Run{Kind: jobs.KindGitWrite, Label: "l"} }
`, []string{"a jobs.Run literal of the kind git-write"}},
		{"an operation numbered", "internal/x/a.go", `package x
func (m *Model) f() { m.beginOperation(op) }
`, []string{"an operation of the git view is numbered"}},
		{"an exclusive run", "internal/x/a.go", `package x
func f() { _ = jobs.StartExclusive(run, work, busy) }
`, []string{"an exclusive run is asked of the router"}},
		{"a method value that is not called", "internal/x/a.go", `package x
func (m *Model) f() { g := m.beginOperation; _ = g }
`, []string{"an operation of the git view is numbered"}},
		{"a function value that is not called", "internal/x/a.go", `package x
func f() { s := jobs.StartExclusive; _ = s }
`, []string{"an exclusive run is asked of the router"}},
		{"the Cmd of a write", "internal/x/a.go", `package x
func f() { _ = writeCmd(ctx, 1, "/r", w, b, r) }
`, []string{"the Cmd of a write is built"}},
		{"the body of a write", "internal/x/a.go", `package x
func f() { _ = doWrite(ctx, 1, "/r", w, b, r) }
`, []string{"the body of a write is run"}},
		{"the declaration of a guarded function is not a use", "internal/x/a.go", `package x
func (m *Model) beginOperation(op int) {}
func writeCmd() {}
func doWrite() {}
`, nil},
		{"a test door", "internal/x/a.go", `package x
func f() { _, _ = gitview.StartWriteForTest(m, w) }
`, []string{"the test door StartWriteForTest is used by production code"}},
		{"the other test door", "internal/x/a.go", `package x
func f() { _ = gitview.SwapPlatformForTest() }
`, []string{"the test door SwapPlatformForTest is used by production code"}},
		{"the door of the probe of the hooks", "internal/x/a.go", `package x
func f() { _ = gitread.SwapHooksPlatformForTest() }
`, []string{"the test door SwapHooksPlatformForTest is used by production code"}},
		{"a run of another kind is not seen", "internal/x/a.go", `package x
func f() { _ = jobs.NewImmediateRun(jobs.KindSync, view, "", "l", "/r"); _ = jobs.Run{Kind: jobs.KindScan} }
`, nil},
		{"a read of the kind is not seen", "internal/x/a.go", `package x
func f() bool { return jobs.ActiveOn(runs, ctx, p, jobs.KindGitWrite) != nil && k == jobs.KindGitWrite }
`, nil},
		{"a report of the kind is not seen", "internal/x/a.go", `package x
func f() jobs.Transition { return jobs.Transition{Kind: jobs.KindGitWrite, Target: p} }
`, nil},
		{"a test file is not read", "internal/x/a_test.go", `package x
func f() { _ = jobs.NewImmediateRun(jobs.KindGitWrite, view, "", "l", "/r") }
`, nil},
		{"the package of the kind is not read", "internal/jobs/a.go", `package jobs
func f() { _ = NewImmediateRun(KindGitWrite, view, "", "l", "/r") }
`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sites, err := scanGitWriteSites(tc.file, []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range sites {
				got = append(got, s.What)
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Errorf("sites = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGitWriteDetectorReportsASourceItCannotParse(t *testing.T) {
	if _, err := scanGitWriteSites("internal/x/broken.go", []byte("package x\nfunc f( {")); err == nil {
		t.Error("a file that does not compile was read without an error: the guard would pass on a file it never saw")
	}
}

// A start added anywhere else fails the guard and names file, line and function; a second one inside
// startWrite is a site too many.
func TestAGitWriteStartedElsewhereFailsTheGuard(t *testing.T) {
	scanGitWriteRepo(t)
	added := map[string]string{
		"internal/app/cheat.go": `package app
func (a *App) quick() { _ = jobs.NewImmediateRun(jobs.KindGitWrite, view, "", "l", "/r") }
`,
		"internal/ui/gitgraph/gitview/other.go": `package gitview
func (m Model) sneaky(w Write) { m.beginOperation(w.Op); _ = jobs.StartExclusive(run, work, busy) }
`,
		"internal/ui/workspaces/sync.go": `package workspaces
func (m Model) f() { _ = jobs.Run{Kind: jobs.KindGitWrite} }
`,
		"internal/ui/gitgraph/gitview/write.go": `package gitview
func somethingElse() { _ = jobs.NewImmediateRun(jobs.KindGitWrite, view, "", "l", "/r") }
`,
		"internal/ui/gitgraph/gitview/other_run.go": `package gitview
func (m Model) viaAValue() { f := m.beginOperation; _ = f }
`,
	}
	for file, src := range added {
		t.Run(file, func(t *testing.T) {
			sites, err := scanGitWriteSites(file, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) == 0 {
				t.Fatal("the detector saw nothing in the added source")
			}
			got := strings.Join(judgeGitWriteSites(sites, gitWriteExceptions), "\n")
			if !strings.Contains(got, file+":") || !strings.Contains(got, "startWrite") {
				t.Fatalf("a start added in %s did not fail the guard with its place: %q", file, got)
			}
		})
	}
	twice := `package gitview
func (m Model) startWrite(w Write) {
	m.beginOperation(w.Op)
	m.beginOperation(w.Op)
	_ = jobs.NewImmediateRun(jobs.KindGitWrite, view, "", "l", "/r")
	_ = jobs.StartExclusive(run, work, busy)
	_ = writeCmd(ctx, gen, repo, w, basis, r)
}
`
	sites, err := scanGitWriteSites("internal/ui/gitgraph/gitview/write.go", []byte(twice))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(judgeGitWriteSites(sites, gitWriteExceptions), "\n"); !strings.Contains(got, "covers 4 site(s) but the function has 5") {
		t.Errorf("a second start inside startWrite did not fail the count: %q", got)
	}
}

func TestAGitWriteExceptionWhoseCodeIsGoneFails(t *testing.T) {
	if got := strings.Join(judgeGitWriteSites(nil, gitWriteExceptions), "\n"); !strings.Contains(got, "its code is gone") {
		t.Errorf("an exception with no code left was not reported: %q", got)
	}
	noReason := []gitWriteException{{File: "internal/x/a.go", Func: "f", Sites: 1}}
	sites := []gitWriteSite{{File: "internal/x/a.go", Func: "f", Line: 3, What: "an exclusive run is asked of the router"}}
	if got := strings.Join(judgeGitWriteSites(sites, noReason), "\n"); !strings.Contains(got, "has no reason") {
		t.Errorf("an exception with no reason was not reported: %q", got)
	}
}

// ── The wider guard: where a profile that changes a repository is named ─────

// writeProfileHomes are the places a profile that changes a repository may be named in non-test code: a
// file or a directory (with a trailing slash), and why.
var writeProfileHomes = []struct{ Path, Reason string }{
	{"internal/gitexec/", "the executor: it defines the profiles and their closed lists"},
	{"internal/git/sync.go", "F of ws, which fetches and fast-forwards through the executor under the Network and WriteLocal profiles (D209)"},
	{"internal/ui/gitgraph/actions.go", "the declaration of the commands each action starts, which starts none"},
	{"internal/ui/gitgraph/gitview/", "the git view: the commands of a Write live here, and the one place that starts a Write is startWrite"},
}

type profileSite struct {
	File string
	Line int
	Name string
}

func scanWriteProfiles(name string, src []byte) ([]profileSite, error) {
	if strings.HasSuffix(name, "_test.go") {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var sites []profileSite
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "gitexec" && (sel.Sel.Name == "WriteLocal" || sel.Sel.Name == "Commit" || sel.Sel.Name == "Network") {
			sites = append(sites, profileSite{File: name, Line: fset.Position(sel.Pos()).Line, Name: sel.Sel.Name})
		}
		return true
	})
	return sites, nil
}

func judgeWriteProfiles(sites []profileSite) []string {
	var problems []string
	for _, s := range sites {
		allowed := false
		for _, h := range writeProfileHomes {
			if s.File == h.Path || (strings.HasSuffix(h.Path, "/") && strings.HasPrefix(s.File, h.Path)) {
				allowed = true
			}
		}
		if !allowed {
			problems = append(problems, fmt.Sprintf("%s:%d: the profile gitexec.%s changes a repository and is named outside the executor, `F` of `ws`, the declaration of the actions and the git view's package: a write of the view is a Write run by startWrite (GG-10, GG-11)", s.File, s.Line, s.Name))
		}
	}
	return problems
}

func TestAWriteProfileIsStartedOnlyWhereTheWritesAre(t *testing.T) {
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	sites, files, err := scanDestructiveTree(root, scanWriteProfiles)
	if err != nil {
		t.Fatal(err)
	}
	if files < launchGuardMinimum {
		t.Fatalf("the guard read %d files, want the whole module (at least %d)", files, launchGuardMinimum)
	}
	for _, p := range judgeWriteProfiles(sites) {
		t.Error(p)
	}
	// not blind: it sees the three homes it knows
	seen := map[string]bool{}
	for _, s := range sites {
		seen[s.File] = true
	}
	for _, want := range []string{"internal/git/sync.go", "internal/ui/gitgraph/actions.go"} {
		if !seen[want] {
			t.Errorf("the detector does not see %s: it is blind, or the code moved", want)
		}
	}
}

func TestTheWriteProfileDetectorOnSources(t *testing.T) {
	for _, tc := range []struct {
		name, file, src string
		want            int
	}{
		{"a view that starts a write itself", "internal/ui/security/x.go", `package x
var p = gitexec.WriteLocal
`, 1},
		{"the commit profile", "internal/app/x.go", `package app
func f() { _ = gitexec.Spec{Profile: gitexec.Commit} }
`, 1},
		{"the read profile is not one", "internal/app/x.go", `package app
func f() { _ = gitexec.Read }
`, 0},
		{"the git view's package", "internal/ui/gitgraph/gitview/x.go", `package gitview
var p = gitexec.WriteLocal
`, 0},
		{"a test file", "internal/app/x_test.go", `package app
var p = gitexec.WriteLocal
`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sites, err := scanWriteProfiles(tc.file, []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			if got := len(judgeWriteProfiles(sites)); got != tc.want {
				t.Errorf("%d problem(s), want %d", got, tc.want)
			}
		})
	}
}
