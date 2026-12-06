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
//   - a call of beginOperation, which numbers the operation of the view, and of StartExclusive, which asks
//     the router for an exclusive run;
//   - a use of StartWriteForTest or SwapPlatformForTest, the two doors of the tests of the router, which
//     panic outside a test binary: they are not for production code either.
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
		File: "internal/ui/gitgraph/gitview/write.go", Func: "(Model).startWrite", Sites: 3,
		Reason: "permanent: the one place a write of the git view begins. It numbers the operation (beginOperation), builds the run of kind git-write on the path of the repository, and asks the router to admit it as an exclusive run (StartExclusive), after the platform, the registry copy and the display have been read. Its Cmd does the check of the repository and the story's command.",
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
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				fn := gitWriteName(n.Fun)
				switch {
				case (fn == "NewRun" || fn == "NewImmediateRun" || fn == "NewOpenRun") && len(n.Args) > 0 && isGitWriteKind(n.Args[0]):
					add(n, "a run of the kind git-write is built")
				case fn == "beginOperation":
					add(n, "an operation of the git view is numbered")
				case fn == "StartExclusive":
					add(n, "an exclusive run is asked of the router")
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
				if n.Sel.Name == "StartWriteForTest" || n.Sel.Name == "SwapPlatformForTest" {
					add(n, "the test door "+n.Sel.Name+" is used by production code")
				}
			}
			return true
		})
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
	for _, want := range []string{"a run of the kind git-write is built", "an operation of the git view is numbered", "an exclusive run is asked of the router"} {
		if !what[want] {
			t.Errorf("the detector does not see %q in startWrite: it is blind, or the code moved", want)
		}
	}
	if len(sites) != 3 {
		t.Errorf("the module holds %d site(s) that start a git write, want the 3 of startWrite: %v", len(sites), sites)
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
	if len(gitWriteExceptions) != 1 {
		t.Errorf("%d exceptions, want the one startWrite: a second place that starts a write is a write that skips the check", len(gitWriteExceptions))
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
		{"a test door", "internal/x/a.go", `package x
func f() { _, _ = gitview.StartWriteForTest(m, w) }
`, []string{"the test door StartWriteForTest is used by production code"}},
		{"the other test door", "internal/x/a.go", `package x
func f() { _ = gitview.SwapPlatformForTest() }
`, []string{"the test door SwapPlatformForTest is used by production code"}},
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
}
`
	sites, err := scanGitWriteSites("internal/ui/gitgraph/gitview/write.go", []byte(twice))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(judgeGitWriteSites(sites, gitWriteExceptions), "\n"); !strings.Contains(got, "covers 3 site(s) but the function has 4") {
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
