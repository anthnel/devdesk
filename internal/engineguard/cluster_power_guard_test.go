package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strings"
	"sync"
	"testing"
)

// OC-70 (DEVDESK-888), guard G14a: a cluster is stopped and started from ONE place. The barrier of a stop and a
// start is the choice the user makes in the modal of `K` (it names the cluster and what stopping keeps). No
// other path may call Stopper.Stop or Stopper.Start, and no other path may ask a backend whether it is a
// cluster.Stopper: not the router, not the MCP server, not a second view, not a helper "for tests". This test is
// the static half; the other half is the type system (confirmedPower is unexported).
//
// The twin of G11a and G12a (cluster_create_guard_test.go, cluster_delete_guard_test.go) and it shares their
// detector (cluster_call_helpers_test.go), which takes the arity of the call as a parameter: here two
// arguments, Stopper.Stop(ctx, name) and Stopper.Start(ctx, name), where G11a and G12a see three. It reads the
// non-test .go files of the module with go/parser and fails, with file, line and function, on
//
//   - a call X.Stop(a, b) or X.Start(a, b) with two arguments, where X is not the name of an imported package;
//   - a type assertion x.(cluster.Stopper), or a case cluster.Stopper in a type switch: the one way to reach
//     Stop and Start from a cluster.Backend value without the guard seeing a call (the view does not hold a
//     Stopper, it asks).
//
// What is not a site: a call with another number of arguments (timer.Stop(), a server's Start(ctx, addr, opts),
// a registry's Start(run)), pkg.Stop(a, b) of an imported package, a method DECLARATION, an assertion to
// another interface, a _test.go file, a file of another language.
//
// Exceptions, each with its reason (key = file + function, Sites exact; one whose code is gone, whose count
// differs or without a reason fails). The runner of the chain has its three sites: the assertion, the call of
// Stop and the call of Start. The conformance suite asks every backend whether it is a Stopper, exactly when
// it declares OpStop and OpStart (clustertest is imported by _test.go files only). The action dispatcher of
// the MCP server has a method called Start with two arguments, which starts a JOB of the registry for an
// action tool, never a cluster: it is the same name by coincidence, like go-github's CreateRepository for G11a.
// No exception covers a call in internal/app or in any other view.
//
// The three sites of the permanent exception are in internal/ui/clusters/power_run.go, function runPowerCmd
// (`stopper, ok := c.backend.(cluster.Stopper)`, then `stopper.Stop(ctx, name)` and `stopper.Start(ctx, name)`).
//
// Limits, written here and in network.md: a call through a function value (f := s.Stop; f(...)), through an
// interface of another method name, through a dot import or through reflection is not seen; a Stopper obtained
// without an assertion (a concrete backend type that is one, as internal/kind's Backend) is not this guard's:
// the import guard of the backends keeps every view from naming one (TestTheViewsDoNotImportABackend).

var stopCallExceptions = []methodCallException{
	{
		File: "internal/ui/clusters/power_run.go", Func: "runPowerCmd", Sites: 1,
		Reason: "permanent: the one call of Stopper.Stop in the application. It runs the stop the choice of K froze, in the goroutine that holds the cluster lane, and nowhere else.",
	},
}

var startCallExceptions = []methodCallException{
	{
		File: "internal/ui/clusters/power_run.go", Func: "runPowerCmd", Sites: 1,
		Reason: "permanent: the one call of Stopper.Start in the application. It runs the start the choice of K froze, in the goroutine that holds the cluster lane, and waits for the API server inside the call.",
	},
	{
		File: "internal/mcp/action_tools.go", Func: "startAction", Sites: 1,
		Reason: "permanent: env.Dispatch.Start(ctx, act) starts a JOB of the registry for an action tool (a scan, a sync, a pull); it has two arguments and the name Start by coincidence. The server has no tool that stops or starts a cluster.",
	},
}

var stopperAssertionExceptions = []methodCallException{
	{
		File: "internal/ui/clusters/power_run.go", Func: "runPowerCmd", Sites: 1,
		Reason: "permanent: the one place the application asks a backend whether it is a Stopper; it fails the item when it is not, so the view never holds one.",
	},
	{
		File: "internal/cluster/clustertest/conformance.go", Func: "checkStopper", Sites: 2,
		Reason: "permanent: the conformance suite every backend runs asks whether it is a Stopper, which it must be exactly when it declares OpStop and OpStart; clustertest is imported by _test.go files only.",
	},
}

const powerAdvice = "a cluster is stopped and started from runPowerCmd (internal/ui/clusters/power_run.go), after the choice of K " +
	"froze the cluster and what to do with it (OC-70, DEVDESK-888, G14a); nowhere else"

func scanStopCalls(name string, src []byte) ([]methodCall, error) {
	return scanMethodCalls(name, src, "Stop", 2)
}

func scanStartCalls(name string, src []byte) ([]methodCall, error) {
	return scanMethodCalls(name, src, "Start", 2)
}

// scanStopperAssertions returns the type assertions to, and the type switch cases of, an interface named
// Stopper (cluster.Stopper, or the bare name inside internal/cluster), ordered by line.
func scanStopperAssertions(name string, src []byte) ([]methodCall, error) {
	if strings.HasSuffix(name, "_test.go") {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	isStopper := func(e ast.Expr) bool {
		switch e := e.(type) {
		case *ast.SelectorExpr:
			return e.Sel.Name == "Stopper"
		case *ast.Ident:
			return e.Name == "Stopper"
		}
		return false
	}
	var sites []methodCall
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.TypeAssertExpr:
				if n.Type != nil && isStopper(n.Type) { // n.Type is nil in `x.(type)`
					sites = append(sites, methodCall{File: name, Line: fset.Position(n.Pos()).Line, Func: label, Recv: recvText(n.X), Method: "cluster.Stopper", Assertion: true})
				}
			case *ast.CaseClause:
				for _, expr := range n.List {
					if isStopper(expr) {
						sites = append(sites, methodCall{File: name, Line: fset.Position(expr.Pos()).Line, Func: label, Recv: "<type switch>", Method: "cluster.Stopper", Assertion: true})
					}
				}
			}
			return true
		})
	}
	sort.SliceStable(sites, func(i, j int) bool { return sites[i].Line < sites[j].Line })
	return sites, nil
}

func judgeStopCalls(found []methodCall, exceptions []methodCallException) []string {
	return judgeMethodCalls(found, exceptions, "Stop", "stopCallExceptions", powerAdvice)
}

func judgeStartCalls(found []methodCall, exceptions []methodCallException) []string {
	return judgeMethodCalls(found, exceptions, "Start", "startCallExceptions", powerAdvice)
}

func judgeStopperAssertions(found []methodCall, exceptions []methodCallException) []string {
	return judgeMethodCalls(found, exceptions, "cluster.Stopper", "stopperAssertionExceptions", powerAdvice)
}

// ── The module ───────────────────────────────────────────────────────────────

type powerScan struct {
	stops, starts, assertions []methodCall
}

var (
	powerScanOnce   sync.Once
	powerScanResult powerScan
	powerScanErr    error
)

func scanPowerRepo(t *testing.T) powerScan {
	t.Helper()
	powerScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			powerScanErr = err
			return
		}
		var files int
		powerScanResult.stops, files, powerScanErr = scanDestructiveTree(root, scanStopCalls)
		if powerScanErr != nil {
			return
		}
		if files < launchGuardMinimum {
			powerScanErr = fmt.Errorf("the power guard read %d files, want the whole module (at least %d)", files, launchGuardMinimum)
			return
		}
		if powerScanResult.starts, _, powerScanErr = scanDestructiveTree(root, scanStartCalls); powerScanErr != nil {
			return
		}
		powerScanResult.assertions, _, powerScanErr = scanDestructiveTree(root, scanStopperAssertions)
	})
	if powerScanErr != nil {
		t.Fatalf("scanning the module for the calls of Stop and Start: %v", powerScanErr)
	}
	return powerScanResult
}

// The real module: every call of Stop and Start with two arguments, and every assertion to cluster.Stopper, is
// in an exception, and every exception still has its code.
func TestAClusterIsStoppedAndStartedFromOneCallSite(t *testing.T) {
	scan := scanPowerRepo(t)
	for _, p := range judgeStopCalls(scan.stops, stopCallExceptions) {
		t.Error(p)
	}
	for _, p := range judgeStartCalls(scan.starts, startCallExceptions) {
		t.Error(p)
	}
	for _, p := range judgeStopperAssertions(scan.assertions, stopperAssertionExceptions) {
		t.Error(p)
	}
}

// The detector sees the sites of every exception and nothing more: one that went blind would pass because
// there is nothing to see, not because nothing calls.
func TestThePowerDetectorStillSeesWhatItMustSee(t *testing.T) {
	scan := scanPowerRepo(t)
	for _, tc := range []struct {
		what       string
		found      []methodCall
		exceptions []methodCallException
	}{
		{"Stop", scan.stops, stopCallExceptions},
		{"Start", scan.starts, startCallExceptions},
		{"the assertion to cluster.Stopper", scan.assertions, stopperAssertionExceptions},
	} {
		want := 0
		for _, e := range tc.exceptions {
			n := 0
			for _, s := range tc.found {
				if s.File == e.File && s.Func == e.Func {
					n++
				}
			}
			if n != e.Sites {
				t.Errorf("the detector found %d site(s) of %s in %s %s, want %d: it is blind, or the code moved", n, tc.what, e.File, e.Func, e.Sites)
			}
			want += e.Sites
		}
		if len(tc.found) != want {
			t.Errorf("the module holds %d site(s) of %s, want the %d of the exceptions: %v", len(tc.found), tc.what, want, tc.found)
		}
	}
}

// Nobody but the Clusters runner reaches a cluster: the router, the MCP server and every other view hold no
// call of Stop, no call of Start that is not the action dispatcher, and no assertion.
func TestAClusterIsStoppedByTheRunnerOfTheViewAndNobodyElse(t *testing.T) {
	scan := scanPowerRepo(t)
	for _, group := range [][]methodCall{scan.stops, scan.starts, scan.assertions} {
		for _, s := range group {
			switch {
			case strings.HasPrefix(s.File, "internal/app/"):
				t.Errorf("%s: the router never stops or starts a cluster", s)
			case strings.HasPrefix(s.File, "internal/mcp/") && s.File != "internal/mcp/action_tools.go":
				t.Errorf("%s: the MCP server never stops or starts a cluster", s)
			case strings.HasPrefix(s.File, "internal/ui/") && s.File != "internal/ui/clusters/power_run.go":
				t.Errorf("%s: a view other than the Clusters power chain stops or starts a cluster", s)
			}
		}
	}
	// The MCP server has no site that asks for a Stopper, whatever it calls Start.
	for _, s := range scan.assertions {
		if strings.HasPrefix(s.File, "internal/mcp/") {
			t.Errorf("%s: the MCP server asks a backend whether it can stop", s)
		}
	}
}

// ── The detector on sources ──────────────────────────────────────────────────

func TestPowerCallDetectorOnSources(t *testing.T) {
	for _, tc := range []struct {
		name   string
		file   string
		src    string
		stops  []string // receivers of the sites of Stop
		starts []string // receivers of the sites of Start
	}{
		{"a method of a variable", "internal/x/a.go", `package x
func f(s stopper) { _ = s.Stop(ctx, name); _ = s.Start(ctx, name) }
`, []string{"s"}, []string{"s"}},
		{"a method of a field", "internal/x/a.go", `package x
func (m model) f() { _ = m.backend.Stop(ctx, name) }
`, []string{"m.backend"}, nil},
		{"a method of a deeper field", "internal/x/a.go", `package x
func f(c confirmed) { _ = c.power.backend.Start(ctx, name) }
`, nil, []string{"c.power.backend"}},
		{"inside a function literal", "internal/x/a.go", `package x
func f(s stopper) tea.Cmd { return func() tea.Msg { _ = s.Stop(ctx, n); return nil } }
`, []string{"s"}, nil},
		{"the result of a call", "internal/x/a.go", `package x
func f() { _ = open().Start(ctx, n) }
`, nil, []string{"open(...)"}},
		{"a call of an imported package is not seen", "internal/x/a.go", `package x
import "mypkg"
func f() { _ = mypkg.Stop(a, b); _ = mypkg.Start(a, b) }
`, nil, nil},
		{"an imported package under an alias is not seen", "internal/x/a.go", `package x
import m "mypkg"
func f() { _ = m.Stop(a, b) }
`, nil, nil},
		{"no argument is not seen", "internal/x/a.go", `package x
func f(t timer, c cmd) { t.Stop(); _ = c.Start() }
`, nil, nil},
		{"one argument is not seen", "internal/x/a.go", `package x
func f(r registry) { r.Start(run); r.Stop(run) }
`, nil, nil},
		{"three arguments are not seen", "internal/x/a.go", `package x
func f(b backend) { _ = b.Stop(ctx, name, force); _ = b.Start(ctx, name, wait) }
`, nil, nil},
		{"a method declaration is not a call", "internal/x/a.go", `package x
func (b *Backend) Stop(ctx context.Context, name cluster.Name) error { return nil }
func (b *Backend) Start(ctx context.Context, name cluster.Name) error { return nil }
`, nil, nil},
		{"another method name is not seen", "internal/x/a.go", `package x
func f(b backend) { _ = b.Pause(ctx, name); _ = b.Restart(ctx, name) }
`, nil, nil},
		{"a test file is not read", "internal/x/a_test.go", `package x
func f(s stopper) { _ = s.Stop(ctx, name); _ = s.Start(ctx, name) }
`, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for what, want := range map[string][]string{"Stop": tc.stops, "Start": tc.starts} {
				scan := scanStopCalls
				if what == "Start" {
					scan = scanStartCalls
				}
				sites, err := scan(tc.file, []byte(tc.src))
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, s := range sites {
					got = append(got, s.Recv)
				}
				if strings.Join(got, ",") != strings.Join(want, ",") {
					t.Errorf("%s receivers = %v, want %v", what, got, want)
				}
			}
		})
	}
}

func TestPowerAssertionDetectorOnSources(t *testing.T) {
	for _, tc := range []struct {
		name string
		file string
		src  string
		want []string // receivers of the sites
	}{
		{"a plain assertion", "internal/x/a.go", `package x
func f(b cluster.Backend) { _ = b.(cluster.Stopper) }
`, []string{"b"}},
		{"a comma-ok assertion", "internal/x/a.go", `package x
func f(c confirmedPower) { s, ok := c.backend.(cluster.Stopper); _, _ = s, ok }
`, []string{"c.backend"}},
		{"inside a function literal", "internal/x/a.go", `package x
func f(b backend) tea.Cmd { return func() tea.Msg { _, _ = b.(cluster.Stopper); return nil } }
`, []string{"b"}},
		{"a case of a type switch", "internal/x/a.go", `package x
func f(b backend) {
	switch b.(type) {
	case cluster.Stopper:
	}
}
`, []string{"<type switch>"}},
		{"the bare name inside the package", "internal/cluster/a.go", `package cluster
func f(b Backend) { _, _ = b.(Stopper) }
`, []string{"b"}},
		{"an assertion to another interface is not seen", "internal/x/a.go", `package x
func f(b backend) { _, _ = b.(cluster.Backend); _, _ = b.(io.Closer) }
`, nil},
		{"a type switch of another type is not seen", "internal/x/a.go", `package x
func f(b backend) {
	switch b.(type) {
	case cluster.Backend, *Fake:
	}
}
`, nil},
		{"a declaration of the interface is not an assertion", "internal/cluster/backend.go", `package cluster
type Stopper interface { Stop(ctx context.Context, name Name) error }
var _ Stopper = (*Backend)(nil)
`, nil},
		{"a test file is not read", "internal/x/a_test.go", `package x
func f(b backend) { _, _ = b.(cluster.Stopper) }
`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sites, err := scanStopperAssertions(tc.file, []byte(tc.src))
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

// The detector reports the function that holds the site, whatever the nesting.
func TestPowerDetectorNamesTheFunction(t *testing.T) {
	src := `package clusters
func runPowerCmd(c confirmedPower, release func()) tea.Cmd {
	return func() tea.Msg {
		s, _ := c.backend.(cluster.Stopper)
		return outcome(s.Stop(ctx, c.name))
	}
}
func (m Model) other(s stopper) { _ = s.Stop(ctx, n) }
func (m *Model) pointer(s stopper) { _ = s.Stop(ctx, n) }
`
	sites, err := scanStopCalls("internal/ui/clusters/power_run.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range sites {
		got = append(got, s.Func)
	}
	if want := "runPowerCmd,(Model).other,(*Model).pointer"; strings.Join(got, ",") != want {
		t.Errorf("functions = %v, want %s", got, want)
	}
	asserted, err := scanStopperAssertions("internal/ui/clusters/power_run.go", []byte(src))
	if err != nil || len(asserted) != 1 || asserted[0].Func != "runPowerCmd" {
		t.Errorf("assertions = %v (%v), want one, in runPowerCmd", asserted, err)
	}
}

func TestPowerDetectorsReportASourceTheyCannotParse(t *testing.T) {
	broken := []byte("package x\nfunc f( {")
	for name, scan := range map[string]func(string, []byte) ([]methodCall, error){
		"Stop": scanStopCalls, "Start": scanStartCalls, "assertions": scanStopperAssertions,
	} {
		if _, err := scan("internal/x/broken.go", broken); err == nil {
			t.Errorf("the %s scan read a file that does not compile without an error: the guard would pass on a file it never saw", name)
		}
	}
}

// A call or an assertion added anywhere, here as a source held in memory, fails the guard and names file, line
// and function, and the sentence says where a cluster is stopped and started.
func TestAPowerCallAddedElsewhereFailsTheGuard(t *testing.T) {
	scanPowerRepo(t)
	type added struct {
		file, src string
		scan      func(string, []byte) ([]methodCall, error)
		judge     func([]methodCall, []methodCallException) []string
		except    []methodCallException
	}
	for _, a := range []added{
		{"internal/app/cheat.go", `package app
func (a *App) quick(s stopper) { _ = s.Stop(ctx, name) }
`, scanStopCalls, judgeStopCalls, stopCallExceptions},
		{"internal/app/cheat.go", `package app
func (a *App) quick(s stopper) { _ = s.Start(ctx, name) }
`, scanStartCalls, judgeStartCalls, startCallExceptions},
		{"internal/mcp/cluster_tool.go", `package mcp
func stop(s stopper, n name) error { return s.Stop(ctx, n) }
`, scanStopCalls, judgeStopCalls, stopCallExceptions},
		{"internal/mcp/cluster_tool.go", `package mcp
func start(b backend) bool { _, ok := b.(cluster.Stopper); return ok }
`, scanStopperAssertions, judgeStopperAssertions, stopperAssertionExceptions},
		{"internal/mcp/action_tools.go", `package mcp
func sneaky(s stopper) { _ = s.Start(ctx, name) }
`, scanStartCalls, judgeStartCalls, startCallExceptions},
		{"internal/ui/clusters/other.go", `package clusters
func (m Model) sneaky() { _ = m.backend.(cluster.Stopper).Stop(ctx, name) }
`, scanStopCalls, judgeStopCalls, stopCallExceptions},
		{"internal/ui/clusters/delete_run.go", `package clusters
func runDeletionCmd(c confirmedDeletion) { s, _ := c.backend.(cluster.Stopper); _ = s }
`, scanStopperAssertions, judgeStopperAssertions, stopperAssertionExceptions},
		{"internal/ui/clusters/power_run.go", `package clusters
func somethingElse(c confirmedPower) { _ = c.stopper.Start(ctx, name) }
`, scanStartCalls, judgeStartCalls, startCallExceptions},
		{"internal/ui/containers/batch.go", `package containers
func (m Model) f(s stopper) { _ = s.Stop(ctx, name) }
`, scanStopCalls, judgeStopCalls, stopCallExceptions},
	} {
		t.Run(a.file, func(t *testing.T) {
			sites, err := a.scan(a.file, []byte(a.src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) == 0 {
				t.Fatal("the detector saw nothing in the added source")
			}
			got := strings.Join(a.judge(sites, a.except), "\n")
			if !strings.Contains(got, a.file+":") {
				t.Fatalf("a site added in %s did not fail the guard: %q", a.file, got)
			}
			if !strings.Contains(got, "runPowerCmd") || !strings.Contains(got, "G14a") {
				t.Errorf("the report does not say where a cluster is stopped and started: %q", got)
			}
		})
	}
}

// A second call inside runPowerCmd itself is one site too many: the exception counts them.
func TestASecondCallInThePowerRunnerFailsTheGuard(t *testing.T) {
	src := `package clusters
func runPowerCmd(c confirmedPower, release func()) tea.Cmd {
	s, _ := c.backend.(cluster.Stopper)
	_ = s.Stop(ctx, c.name)
	_ = s.Stop(ctx, c.name)
	return nil
}
`
	sites, err := scanStopCalls("internal/ui/clusters/power_run.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(judgeStopCalls(sites, stopCallExceptions), "\n"); !strings.Contains(got, "covers 1 site(s) but the function has 2") {
		t.Errorf("two calls in the runner did not fail the exception count: %q", got)
	}
	asserted, err := scanStopperAssertions("internal/ui/clusters/power_run.go", []byte(src+`
func again(c confirmedPower) { _, _ = c.backend.(cluster.Stopper) }
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(judgeStopperAssertions(asserted, stopperAssertionExceptions[:1]), "\n"); !strings.Contains(got, "again") {
		t.Errorf("an assertion in another function of the runner's file was not reported: %q", got)
	}
}

// ── The exceptions ───────────────────────────────────────────────────────────

func TestPowerCallExceptionsAreWellFormed(t *testing.T) {
	for name, exceptions := range map[string][]methodCallException{
		"stopCallExceptions": stopCallExceptions, "startCallExceptions": startCallExceptions, "stopperAssertionExceptions": stopperAssertionExceptions,
	} {
		seen := map[string]bool{}
		for _, e := range exceptions {
			key := e.File + " " + e.Func
			switch {
			case strings.TrimSpace(e.Reason) == "":
				t.Errorf("%s: exception %s has no reason", name, key)
			case e.Sites < 1:
				t.Errorf("%s: exception %s covers %d sites; delete it instead", name, key, e.Sites)
			case !strings.HasSuffix(e.File, ".go") || strings.HasSuffix(e.File, "_test.go"):
				t.Errorf("%s: exception %s names %s, which the guard does not scan", name, key, e.File)
			case seen[key]:
				t.Errorf("%s: exception %s is declared twice", name, key)
			}
			seen[key] = true
		}
	}
	// The runner is the first of each list, and nothing else of the application is in any of them.
	for name, exceptions := range map[string][]methodCallException{
		"stop": stopCallExceptions, "start": startCallExceptions, "assertion": stopperAssertionExceptions,
	} {
		if first := exceptions[0]; first.File != "internal/ui/clusters/power_run.go" || first.Func != "runPowerCmd" {
			t.Errorf("the first %s exception is %s %s, want the runner of the Clusters power chain", name, first.File, first.Func)
		}
		for _, e := range exceptions[1:] {
			if strings.HasPrefix(e.File, "internal/app/") || strings.HasPrefix(e.File, "internal/ui/") {
				t.Errorf("%s exception %s %s is a second place of the application that stops or starts", name, e.File, e.Func)
			}
		}
	}
	// The MCP server's one entry is the action dispatcher, and it is a Start of a job, not of a cluster.
	for _, e := range startCallExceptions[1:] {
		if e.File != "internal/mcp/action_tools.go" || e.Func != "startAction" || !strings.Contains(e.Reason, "JOB") {
			t.Errorf("exception %s %s is not the MCP action dispatcher, whose reason must say it starts a JOB: %q", e.File, e.Func, e.Reason)
		}
	}
	if len(stopCallExceptions) != 1 || len(startCallExceptions) != 2 || len(stopperAssertionExceptions) != 2 {
		t.Errorf("%d, %d and %d exceptions, want 1 (the runner), 2 (the runner and the MCP dispatcher) and 2 (the runner and the conformance suite)",
			len(stopCallExceptions), len(startCallExceptions), len(stopperAssertionExceptions))
	}
}

// An exception whose code is gone fails, and so does one with no reason or one that no longer matches the
// number of sites.
func TestAPowerExceptionWhoseCodeIsGoneFails(t *testing.T) {
	if got := strings.Join(judgeStopCalls(nil, stopCallExceptions), "\n"); !strings.Contains(got, "its code is gone") {
		t.Errorf("an exception with no code left was not reported: %q", got)
	}
	noReason := []methodCallException{{File: "internal/x/a.go", Func: "f", Sites: 1}}
	sites := []methodCall{{File: "internal/x/a.go", Func: "f", Line: 3, Recv: "s", Method: "Stop", Arity: 2}}
	if got := strings.Join(judgeStopCalls(sites, noReason), "\n"); !strings.Contains(got, "has no reason") {
		t.Errorf("an exception with no reason was not reported: %q", got)
	}
}

// G11a and G12a keep their results with the arity as a parameter: the three-argument detector still reads
// Create and Delete, and does not read a two-argument Stop or Start.
func TestTheSharedDetectorKeepsTheArityOfEachGuard(t *testing.T) {
	src := `package x
func f(b backend) {
	_ = b.Create(ctx, req, nil)
	_ = b.Delete(ctx, name, path)
	_ = b.Stop(ctx, name)
}
`
	for _, tc := range []struct {
		method string
		arity  int
		want   int
	}{
		{"Create", 3, 1}, {"Delete", 3, 1}, {"Stop", 2, 1}, {"Stop", 3, 0}, {"Create", 2, 0}, {"Delete", 2, 0},
	} {
		sites, err := scanMethodCalls("internal/x/a.go", []byte(src), tc.method, tc.arity)
		if err != nil {
			t.Fatal(err)
		}
		if len(sites) != tc.want {
			t.Errorf("%s with %d arguments: %d site(s), want %d", tc.method, tc.arity, len(sites), tc.want)
		}
	}
}
