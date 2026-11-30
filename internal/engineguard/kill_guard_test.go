package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
)

// OC-59b1 (DEVDESK-970), guard G6, criterion 4: a process DevDesk starts is stopped by the
// context it was started with and by nothing else. The cluster tool runs for 70 to 100 seconds
// and a cancel kills it (SIGKILL, the case measured by OC-58, section 3); the one mechanism is
// exec.CommandContext. Nobody signals a process by hand, and nobody replaces the way a command
// is cancelled, because a second mechanism is a second place where the process is not
// really stopped (a Cancel that returns nil leaves it running; a Signal to a recycled pid
// reaches another process).
//
// A static test in the vein of G2, G3, G8 and G9 (launch_guard_test.go, destructive_guard_test.go,
// whose helpers it reuses: importName, execCallee, funcLabel, launchModuleRoot,
// scanDestructiveTree, launchGuardMinimum). It reads the non-test .go files of the packages of
// killScopes with go/parser and fails, with file, line and function, on:
//
//   - a call to a method named Kill or Signal, whatever the receiver (cmd.Process.Kill(),
//     p.Signal(os.Interrupt)); the conversion os.Signal(x) is a type, not a call, and is not one;
//   - syscall.Kill, unix.Kill (golang.org/x/sys/unix) and os.FindProcess, under the name the
//     file imports them by;
//   - an assignment to a field named Cancel (cmd.Cancel = func() error { ... }) and a Cancel key
//     in an exec.Cmd literal: the cancellation of exec.CommandContext is the default one;
//   - exec.Command(...) with no context (a command nobody can cancel).
//
// What is allowed, on purpose: exec.CommandContext, cmd.WaitDelay (it bounds how long Wait waits
// for the pipes after the kill, it signals nothing), reading cmd.Cancel, cancel functions of a
// context (cancel()), a _test.go file, and any file outside killScopes.
//
// killScopes starts with internal/kind (its runner is internal/kind/runner.go, guard G2). OC-76a
// will add internal/docker with its runner as a named exception once it streams stderr. A Required
// scope must exist, hold at least one non-test .go file and at least one exec.CommandContext
// call: a scope that reads nothing would pass for the wrong reason.
//
// Limits, stated here and not hidden (the other guards say the same of themselves):
//
//   - A signal sent from another package, by an external binary (kill, pkill, taskkill), by
//     syscall.Exec or by a function value (kill := syscall.Kill) is not seen.
//   - A method named Kill or Signal on a type of the package itself is reported like the others:
//     name it otherwise.
//   - An aliased dot import of syscall or unix is not followed; importName reads the usual forms.
//   - The scopes are directories: a file moved out of them is out of the guard.

// killScope is a directory whose non-test files the guard reads.
type killScope struct {
	Dir      string // slash path from the module root, no trailing slash
	Required bool   // the directory must exist and hold a runner (an exec.CommandContext site)
}

var killScopes = []killScope{
	{Dir: "internal/kind", Required: true},
}

// killException is a function inside a scope that may signal or cancel by hand, and why. Same
// rules as launchException and composeException: keyed by file and function, Sites is the exact
// count, a debt register that shrinks, an entry whose code is gone fails. None today.
type killException struct {
	File   string
	Func   string
	Sites  int
	Reason string
}

var killExceptions []killException

// killWords name what a site is.
const (
	killWordKill        = "Kill"
	killWordSignal      = "Signal"
	killWordSyscallKill = "syscall.Kill"
	killWordUnixKill    = "unix.Kill"
	killWordFindProcess = "os.FindProcess"
	killWordCancel      = "Cancel"
	killWordNoContext   = "exec.Command"
)

// killSite is one place that signals a process by hand or cancels a command in its own way.
type killSite struct {
	File string
	Line int
	Func string
	Word string
	What string
}

func (s killSite) String() string {
	return fmt.Sprintf("%s:%d: %s (in %s)", s.File, s.Line, s.What, s.Func)
}

// killScopeOf returns the scope that holds the file, if any. A _test.go file has none.
func killScopeOf(file string) (killScope, bool) {
	if strings.HasSuffix(file, "_test.go") {
		return killScope{}, false
	}
	for _, s := range killScopes {
		if strings.HasPrefix(file, s.Dir+"/") {
			return s, true
		}
	}
	return killScope{}, false
}

// scanKill parses src as the file name (a slash path from the module root) and returns its sites
// ordered by line, none for a test file or a file outside the scopes. contextRunners counts the
// exec.CommandContext calls, which a Required scope needs.
func scanKill(name string, src []byte) ([]killSite, error) {
	sites, _, err := scanKillRunners(name, src)
	return sites, err
}

func scanKillRunners(name string, src []byte) (sites []killSite, contextRunners int, err error) {
	if _, ok := killScopeOf(name); !ok {
		return nil, 0, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, 0, err
	}
	execName := importName(f, "os/exec", "exec")
	osName := importName(f, "os", "os")
	syscallName := importName(f, "syscall", "syscall")
	unixName := importName(f, "golang.org/x/sys/unix", "unix")

	for _, decl := range f.Decls {
		label := funcLabel(decl)
		add := func(pos token.Pos, word, what string) {
			sites = append(sites, killSite{File: name, Line: fset.Position(pos).Line, Func: label, Word: word, What: what})
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if fn, _ := execCallee(n.Fun, execName); fn == "Command" {
					add(n.Pos(), killWordNoContext, "exec.Command with no context: use exec.CommandContext")
				} else if fn == "CommandContext" {
					contextRunners++
				}
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				recv, _ := sel.X.(*ast.Ident)
				switch {
				case sel.Sel.Name == "Kill" && recv != nil && syscallName != "" && recv.Name == syscallName:
					add(n.Pos(), killWordSyscallKill, "a call to syscall.Kill")
				case sel.Sel.Name == "Kill" && recv != nil && unixName != "" && recv.Name == unixName:
					add(n.Pos(), killWordUnixKill, "a call to unix.Kill")
				case sel.Sel.Name == "Kill":
					add(n.Pos(), killWordKill, "a call to a Kill method")
				case sel.Sel.Name == "Signal" && recv != nil && osName != "" && recv.Name == osName:
					// os.Signal(x) is a conversion to a type, not a signal sent.
				case sel.Sel.Name == "Signal":
					add(n.Pos(), killWordSignal, "a call to a Signal method")
				case sel.Sel.Name == "FindProcess" && recv != nil && osName != "" && recv.Name == osName:
					add(n.Pos(), killWordFindProcess, "a call to os.FindProcess")
				}
			case *ast.AssignStmt:
				for _, lhs := range n.Lhs {
					if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "Cancel" {
						add(n.Pos(), killWordCancel, "an assignment to a Cancel field: the cancellation of exec.CommandContext is the default one")
					}
				}
			case *ast.CompositeLit:
				sel, ok := n.Type.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Cmd" {
					return true
				}
				for _, elt := range n.Elts {
					if kv, ok := elt.(*ast.KeyValueExpr); ok {
						if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Cancel" {
							add(kv.Pos(), killWordCancel, "a Cancel key in an exec.Cmd literal")
						}
					}
				}
			}
			return true
		})
	}
	sort.SliceStable(sites, func(i, j int) bool { return sites[i].Line < sites[j].Line })
	return sites, contextRunners, nil
}

// judgeKill turns the sites found into the problems to report.
func judgeKill(found []killSite, exceptions []killException) []string {
	var problems []string
	byFunc := map[string][]killSite{}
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
			problems = append(problems, fmt.Sprintf("exception %s %s has no reason: say why it may stop a process by hand", e.File, e.Func))
		case len(sites) == 0:
			problems = append(problems, fmt.Sprintf(
				"the exception still exists but its code is gone: %s %s has no site left; delete it from killExceptions", e.File, e.Func))
		case len(sites) != e.Sites:
			problems = append(problems, fmt.Sprintf("exception %s %s covers %d site(s) but the function has %d", e.File, e.Func, e.Sites, len(sites)))
		}
	}
	keys := make([]string, 0, len(byFunc))
	for k := range byFunc {
		if !covered[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, s := range byFunc[k] {
			problems = append(problems, fmt.Sprintf(
				"%s: a process is stopped by the context of exec.CommandContext and by nothing else, WaitDelay bounds the wait "+
					"(OC-59b, DEVDESK-970, G6)", s))
		}
	}
	return problems
}

// ── The module ───────────────────────────────────────────────────────────────

type killScan struct {
	sites   []killSite
	files   int
	runners map[string]int // per scope dir: exec.CommandContext calls
	inScope map[string]int // per scope dir: non-test files read
}

var (
	killScanOnce   sync.Once
	killScanResult killScan
	killScanErr    error
)

func scanKillRepo(t *testing.T) killScan {
	t.Helper()
	killScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			killScanErr = err
			return
		}
		killScanResult.runners, killScanResult.inScope = map[string]int{}, map[string]int{}
		scan := func(name string, src []byte) ([]killSite, error) {
			sites, runners, err := scanKillRunners(name, src)
			if scope, ok := killScopeOf(name); ok {
				killScanResult.inScope[scope.Dir]++
				killScanResult.runners[scope.Dir] += runners
			}
			return sites, err
		}
		killScanResult.sites, killScanResult.files, killScanErr = scanDestructiveTree(root, scan)
	})
	if killScanErr != nil {
		t.Fatalf("scanning the module for hand-made signals: %v", killScanErr)
	}
	if killScanResult.files < launchGuardMinimum {
		t.Fatalf("the kill guard read %d files, want the whole module (at least %d)", killScanResult.files, launchGuardMinimum)
	}
	return killScanResult
}

// Criterion 4 on the real module: nothing in the scopes signals a process by hand, replaces the
// Cancel of a command or starts one with no context.
func TestNoProcessIsKilledByHand(t *testing.T) {
	scan := scanKillRepo(t)
	for _, p := range judgeKill(scan.sites, killExceptions) {
		t.Error(p)
	}
}

// A signal added anywhere in a scope, here as a source held in memory, fails the guard and names
// where. The added source is judged on its own.
func TestAKillAddedInAScopeFailsTheGuard(t *testing.T) {
	scanKillRepo(t)
	added := map[string]string{
		"internal/kind/cancel.go": `package kind
import "os/exec"
func stop(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
`,
		"internal/kind/signal.go": `package kind
import "syscall"
func stop(pid int) { _ = syscall.Kill(pid, 15) }
`,
		"internal/kind/cancelfunc.go": `package kind
import "os/exec"
func run(cmd *exec.Cmd) { cmd.Cancel = func() error { return nil } }
`,
		"internal/kind/nocontext.go": `package kind
import "os/exec"
func run() { _ = exec.Command("kind", "version") }
`,
	}
	for file, src := range added {
		t.Run(file, func(t *testing.T) {
			sites, err := scanKill(file, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) == 0 {
				t.Fatal("the detector saw nothing in the added source")
			}
			got := judgeKill(sites, killExceptions)
			if !strings.Contains(strings.Join(got, "\n"), file+":") {
				t.Fatalf("a hand-made stop added in %s did not fail the guard: %q", file, got)
			}
		})
	}
}

// ── The scopes ───────────────────────────────────────────────────────────────

// A scope that reads nothing would pass for the wrong reason: every Required scope exists, holds
// non-test code and a runner (an exec.CommandContext call). internal/kind is Required.
func TestKillScopesAreWellFormed(t *testing.T) {
	scan := scanKillRepo(t)
	seen := map[string]bool{}
	hasKind := false
	for _, s := range killScopes {
		switch {
		case s.Dir == "" || strings.HasSuffix(s.Dir, "/") || strings.Contains(s.Dir, `\`) || filepath.IsAbs(s.Dir):
			t.Errorf("scope %q must be a slash path from the module root with no trailing slash", s.Dir)
		case seen[s.Dir]:
			t.Errorf("scope %q is declared twice", s.Dir)
		}
		seen[s.Dir] = true
		if s.Dir == "internal/kind" {
			hasKind = s.Required
		}
		if !s.Required {
			continue
		}
		if scan.inScope[s.Dir] == 0 {
			t.Errorf("scope %s is Required but holds no non-test .go file: the guard reads nothing there", s.Dir)
		}
		if scan.runners[s.Dir] == 0 {
			t.Errorf("scope %s is Required but holds no exec.CommandContext call: the runner is missing or started another way", s.Dir)
		}
	}
	if !hasKind {
		t.Error("internal/kind must be a Required scope of the kill guard (OC-59b, DEVDESK-970)")
	}
}

func TestKillScopesAreDirectories(t *testing.T) {
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range killScopes {
		if !s.Required {
			continue
		}
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(s.Dir)))
		if err != nil || !info.IsDir() {
			t.Errorf("scope %s is not a directory of the module: %v", s.Dir, err)
		}
	}
}

func TestKillExceptionsAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range killExceptions {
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
}

// ── The detector on sources ──────────────────────────────────────────────────

// killMustSee are synthetic sources, each of which the detector must report: the guard fails when
// it stops seeing one, since it would be passing because the detector went blind and not because
// nothing signals.
var killMustSee = []struct {
	Name string
	Word string
	Src  string
}{
	{"Process.Kill", killWordKill, `package kind
import "os/exec"
func f(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
`},
	{"Signal", killWordSignal, `package kind
import "os"
func f(p *os.Process) { _ = p.Signal(os.Interrupt) }
`},
	{"syscall.Kill", killWordSyscallKill, `package kind
import "syscall"
func f() { _ = syscall.Kill(-1, 9) }
`},
	{"unix.Kill", killWordUnixKill, `package kind
import "golang.org/x/sys/unix"
func f(pid int) { _ = unix.Kill(pid, unix.SIGTERM) }
`},
	{"os.FindProcess", killWordFindProcess, `package kind
import "os"
func f() { _, _ = os.FindProcess(1) }
`},
	{"a Cancel assignment", killWordCancel, `package kind
import "os/exec"
func f(cmd *exec.Cmd) { cmd.Cancel = func() error { return nil } }
`},
	{"exec.Command", killWordNoContext, `package kind
import "os/exec"
func f() { _ = exec.Command("kind") }
`},
}

func TestKillMustSee(t *testing.T) {
	for _, m := range killMustSee {
		t.Run(m.Name, func(t *testing.T) {
			sites, err := scanKill("internal/kind/x.go", []byte(m.Src))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(sites, func(s killSite) bool { return s.Word == m.Word }) {
				t.Fatalf("the detector no longer sees %s: sites %v", m.Name, sites)
			}
		})
	}
}

type killCase struct {
	name string
	file string
	src  string
	want []string // "<line> <word>"
}

func TestKillDetectorOnSources(t *testing.T) {
	const in = "internal/kind/x.go"
	tests := []killCase{
		// ── positives
		{"cmd.Process.Kill()", in, `package kind
import "os/exec"
func f(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
`, []string{"3 Kill"}},
		{"p.Signal(os.Interrupt)", in, `package kind
import "os"
func f(p *os.Process) { _ = p.Signal(os.Interrupt) }
`, []string{"3 Signal"}},
		{"syscall.Kill(-1, 9)", in, `package kind
import "syscall"
func f() { _ = syscall.Kill(-1, 9) }
`, []string{"3 syscall.Kill"}},
		{"unix.Kill(pid, unix.SIGTERM)", in, `package kind
import "golang.org/x/sys/unix"
func f(pid int) { _ = unix.Kill(pid, unix.SIGTERM) }
`, []string{"3 unix.Kill"}},
		{"os.FindProcess(1)", in, `package kind
import "os"
func f() { _, _ = os.FindProcess(1) }
`, []string{"3 os.FindProcess"}},
		{"cmd.Cancel = func() error {...}", in, `package kind
import "os/exec"
func f(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		return cmd.Process.Signal(nil)
	}
}
`, []string{"4 Cancel", "5 Signal"}},
		{"exec.Command(\"kind\")", in, `package kind
import "os/exec"
func f() { _ = exec.Command("kind") }
`, []string{"3 exec.Command"}},
		{"a Cancel key in an exec.Cmd literal", in, `package kind
import "os/exec"
func f() *exec.Cmd { return &exec.Cmd{Path: "x", Cancel: func() error { return nil }} }
`, []string{"3 Cancel"}},
		{"a renamed syscall", in, `package kind
import sc "syscall"
func f() { _ = sc.Kill(1, 9) }
`, []string{"3 syscall.Kill"}},
		{"a renamed os/exec", in, `package kind
import run "os/exec"
func f() { _ = run.Command("kind") }
`, []string{"3 exec.Command"}},
		{"a dot import of os/exec", in, `package kind
import . "os/exec"
func f() { _ = Command("kind") }
`, []string{"3 exec.Command"}},
		{"a Kill method of another type", in, `package kind
type t struct{}
func (t) Kill() error { return nil }
func f(x t) { _ = x.Kill() }
`, []string{"4 Kill"}},
		{"in a subdirectory of the scope", "internal/kind/sub/x.go", `package sub
func f(p interface{ Kill() error }) { _ = p.Kill() }
`, []string{"2 Kill"}},

		// ── allowed
		{"exec.CommandContext(ctx, toolBinary)", in, `package kind
import ("context"; "os/exec")
const toolBinary = "kind"
func f(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, toolBinary, "version") }
`, nil},
		{"cmd.WaitDelay = d", in, `package kind
import ("context"; "os/exec"; "time")
func f(ctx context.Context, d time.Duration) {
	cmd := exec.CommandContext(ctx, "kind")
	cmd.WaitDelay = d
}
`, nil},
		{"reading cmd.Cancel", in, `package kind
import "os/exec"
func f(cmd *exec.Cmd) bool { return cmd.Cancel != nil }
`, nil},
		{"the cancel function of a context", in, `package kind
import "context"
func f() { _, cancel := context.WithCancel(context.Background()); cancel() }
`, nil},
		{"the type conversion os.Signal(x)", in, `package kind
import "os"
func f(x os.Signal) os.Signal { return os.Signal(x) }
`, nil},
		{"KillContainer is another name", in, `package kind
func f() { _ = docker.KillContainer("x") }
`, nil},
		{"a comment and a string", in, `package kind
// cmd.Process.Kill() and syscall.Kill are never called.
func f() string { return "exec.Command(\"kind\") .Kill(" }
`, nil},
		{"a _test.go file", "internal/kind/x_test.go", `package kind
import "os/exec"
func f(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
`, nil},
		{"a file outside the scopes", "internal/docker/exec.go", `package docker
import "os/exec"
func f(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
`, nil},
		{"a sibling directory with the same prefix", "internal/kindly/x.go", `package kindly
import "os/exec"
func f(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sites, err := scanKill(tt.file, []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range sites {
				got = append(got, fmt.Sprintf("%d %s", s.Line, s.Word))
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("sites = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestKillDetectorCountsTheRunners(t *testing.T) {
	_, n, err := scanKillRunners("internal/kind/runner.go", []byte(`package kind
import ("context"; "os/exec")
func a(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "kind") }
func b(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "kind", "x") }
`))
	if err != nil || n != 2 {
		t.Errorf("runners = (%d, %v), want 2", n, err)
	}
	_, n, err = scanKillRunners("internal/kind/other.go", []byte(`package kind
func a() {}
`))
	if err != nil || n != 0 {
		t.Errorf("runners = (%d, %v), want 0", n, err)
	}
}

// ── The judgement ────────────────────────────────────────────────────────────

func TestKillJudgement(t *testing.T) {
	const src = `package kind
import "os/exec"
func stop(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
func other(cmd *exec.Cmd) { _ = cmd.Process.Signal(nil) }
`
	scanned := func(t *testing.T) []killSite {
		t.Helper()
		sites, err := scanKill("internal/kind/a.go", []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		return sites
	}
	tests := []struct {
		name       string
		exceptions []killException
		want       []string
	}{
		{"a site without an exception", nil, []string{"internal/kind/a.go:3", "internal/kind/a.go:4"}},
		{"an exception with its reason and its count", []killException{
			{File: "internal/kind/a.go", Func: "stop", Sites: 1, Reason: "a reason"},
			{File: "internal/kind/a.go", Func: "other", Sites: 1, Reason: "a reason"},
		}, nil},
		{"an exception covers its own function only", []killException{
			{File: "internal/kind/a.go", Func: "stop", Sites: 1, Reason: "a reason"},
		}, []string{"internal/kind/a.go:4"}},
		{"an exception without a reason", []killException{
			{File: "internal/kind/a.go", Func: "stop", Sites: 1},
			{File: "internal/kind/a.go", Func: "other", Sites: 1, Reason: "a reason"},
		}, []string{"has no reason"}},
		{"an exception whose code is gone", []killException{
			{File: "internal/kind/a.go", Func: "stop", Sites: 1, Reason: "a reason"},
			{File: "internal/kind/a.go", Func: "other", Sites: 1, Reason: "a reason"},
			{File: "internal/kind/a.go", Func: "removed", Sites: 1, Reason: "a reason"},
		}, []string{"its code is gone"}},
		{"an exception whose count is too high", []killException{
			{File: "internal/kind/a.go", Func: "stop", Sites: 2, Reason: "a reason"},
			{File: "internal/kind/a.go", Func: "other", Sites: 1, Reason: "a reason"},
		}, []string{"covers 2 site(s) but the function has 1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := judgeKill(scanned(t), tt.exceptions)
			if len(got) != len(tt.want) {
				t.Fatalf("problems = %q, want %d matching %q", got, len(tt.want), tt.want)
			}
			// The judge orders by file then function name, not by line: each expected
			// substring must match a problem of its own.
			remaining := slices.Clone(got)
			for _, want := range tt.want {
				i := slices.IndexFunc(remaining, func(p string) bool { return strings.Contains(p, want) })
				if i < 0 {
					t.Errorf("no problem contains %q: %q", want, got)
					continue
				}
				remaining = slices.Delete(remaining, i, i+1)
			}
		})
	}
}
