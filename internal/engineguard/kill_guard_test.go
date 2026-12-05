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
// Since OC-87f (DEVDESK-985) the guard also reads the Windows job object that stops the tool's
// descendants. Under Windows exec.CommandContext ends the tool only, so the runner starts it in a job
// object whose closing ends the whole tree (runner_windows.go). The guard sees, under the name the
// file imports golang.org/x/sys/windows or syscall by, every use (a call or a function value) of
// TerminateJobObject, TerminateProcess, CreateJobObject, SetInformationJobObject,
// AssignProcessToJobObject, ResumeThread, SuspendThread and CREATE_SUSPENDED, an assignment to a
// SysProcAttr field, an assignment to or a literal key named CreationFlags or LimitFlags (so an alias
// `a := cmd.SysProcAttr; a.CreationFlags = ...` is seen too) and a SysProcAttr key in an exec.Cmd literal,
// and accepts them only in the two named functions of killExceptions: startInJob (create, place, resume) and
// closeJob (the one that terminates and closes the object). CREATE_BREAKAWAY_FROM_JOB,
// JOB_OBJECT_LIMIT_BREAKAWAY_OK and JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK are refused everywhere, with no
// exception: a descendant that could leave the object would outlive what DevDesk believes it stopped. The file is a `_windows.go` one: go/parser ignores build
// constraints, so the Linux CI reads it (killMustSee has a source named so).
//
// What is allowed, on purpose: exec.CommandContext, cmd.WaitDelay (it bounds how long Wait waits
// for the pipes after the kill, it signals nothing), reading cmd.Cancel, cancel functions of a
// context (cancel()), a _test.go file, and any file outside killScopes.
//
// killScopes holds internal/kind (its runner is internal/kind/runner.go, guard G2) and, since GX-3
// (DEVDESK-901), internal/gitexec, whose git commands run in a process group of their own with no
// terminal (Setsid), stopped as a group on Unix (confine and signalGroup of process_unix.go) and through
// the same job object on Windows (startInJob and closeJob of process_windows.go, one more home of it:
// jobHomes). The decision was to extend this guard rather than write another: one vocabulary of what
// signals a process, one list of the places that may, and a third home has to be added here, where the
// others are. OC-76a will add internal/docker with its runner as a named exception once it streams stderr. A Required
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
	{Dir: "internal/gitexec", Required: true},
}

// killException is a function inside a scope that may signal or cancel by hand, and why. Same
// rules as launchException and composeException: keyed by file and function, Sites is the exact
// count, a debt register that shrinks, an entry whose code is gone fails. Two today, both permanent,
// both in the file of the Windows job object (OC-87f, DEVDESK-985).
type killException struct {
	File   string
	Func   string
	Sites  int
	Reason string
}

// jobFile is the file of the Windows job object of the cluster tool, and gitJobFile and gitSignalFile
// the two files of internal/gitexec (GX-3, DEVDESK-901): the same job object for the git commands, and
// the Unix process group. Each home names its functions; nothing else spells them.
const (
	jobFile       = "internal/kind/runner_windows.go"
	gitJobFile    = "internal/gitexec/process_windows.go"
	gitSignalFile = "internal/gitexec/process_unix.go"
)

// jobHomes are the files that may create and terminate a job object, each with exactly one terminating
// site (TerminateJobObject in closeJob). A third home is a decision, so the list is closed.
var jobHomes = []string{jobFile, gitJobFile}

var killExceptions = []killException{
	{
		File: jobFile, Func: "startInJob", Sites: 8,
		Reason: "starts the tool suspended (CREATE_SUSPENDED in SysProcAttr), puts it in a job object whose closing ends the " +
			"whole tree (CreateJobObject, SetInformationJobObject, AssignProcessToJobObject) and resumes its one thread " +
			"(ResumeThread), by the flags it sets (SysProcAttr, CreationFlags, LimitFlags): under Windows exec.CommandContext ends the tool alone and its children outlive it (measurement " +
			"2026-12-02-cluster-windows.md); a failure here ends the process through the context, never by hand",
	},
	{
		File: jobFile, Func: "closeJob", Sites: 1,
		Reason: "the one place that terminates the job object (TerminateJobObject) before it closes the handle: it is how " +
			"the cancellation of a creation reaches the descendants of the tool; Process.Kill and Cancel stay forbidden",
	},
	{
		File: gitJobFile, Func: "startInJob", Sites: 8,
		Reason: "the same job object for a git command (GX-3, DEVDESK-901): git starts hooks, ssh and credential helpers, and under " +
			"Windows exec.CommandContext ends git alone. The command starts suspended (CREATE_SUSPENDED and CREATE_NO_WINDOW in " +
			"SysProcAttr), is placed in a job that kills on close, and its one thread is resumed; a failure ends the process " +
			"through the context of the command, never by hand",
	},
	{
		File: gitJobFile, Func: "closeJob", Sites: 1,
		Reason: "the one place of the package that terminates the job object (TerminateJobObject) before it closes the handle: the end " +
			"of a context, and the end of a command, reach the descendants of git through it",
	},
	{
		File: gitSignalFile, Func: "confine", Sites: 2,
		Reason: "Unix counterpart of the job object (GX-3, DEVDESK-901): puts git in a session of its own (SysProcAttr.Setsid: a " +
			"process group that is the command's own, and no controlling terminal) and replaces the cancellation of " +
			"exec.CommandContext, which would signal git alone, by one that ends the whole group (Cancel -> terminateGroup)",
	},
	{
		File: gitSignalFile, Func: "signalGroup", Sites: 1,
		Reason: "the one place of the package that signals (syscall.Kill with a negative pid: the group of a command it started): " +
			"SIGTERM so git removes its lock files, signal 0 to see the group empty, SIGKILL after the grace. It refuses pid 1 and " +
			"below, DevDesk and its own group, and panics with DEVDESK-GG in a test binary",
	},
}

// killWords name what a site is.
const (
	killWordKill        = "Kill"
	killWordSignal      = "Signal"
	killWordSyscallKill = "syscall.Kill"
	killWordUnixKill    = "unix.Kill"
	killWordFindProcess = "os.FindProcess"
	killWordCancel      = "Cancel"
	killWordNoContext   = "exec.Command"
	killWordSysProcAttr = "SysProcAttr"
)

// jobFields are the fields whose assignment, or key in a literal, says how a process is created or how a job object
// behaves. They count as sites of the named function that sets them.
var jobFields = []string{"CreationFlags", "LimitFlags"}

// breakawayWords let a descendant leave the job object. They are refused everywhere, with no exception.
var breakawayWords = []string{"CREATE_BREAKAWAY_FROM_JOB", "JOB_OBJECT_LIMIT_BREAKAWAY_OK", "JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK"}

// jobWords are the names of golang.org/x/sys/windows (and syscall) that create, fill, resume or end a job
// object or a process, and the creation flag that starts one suspended. The Word of a site is the name.
var jobWords = []string{
	"TerminateJobObject", "TerminateProcess", "CreateJobObject", "SetInformationJobObject",
	"AssignProcessToJobObject", "ResumeThread", "SuspendThread", "CREATE_SUSPENDED",
}

// killsJob are the words that end processes: the one that terminates is a single site in the module.
var killsJob = []string{"TerminateJobObject", "TerminateProcess"}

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
	windowsName := importName(f, "golang.org/x/sys/windows", "windows")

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
			case *ast.SelectorExpr:
				// A use, call or function value, of a job object API under the name the file imports its package by.
				recv, ok := n.X.(*ast.Ident)
				if ok && (slices.Contains(jobWords, n.Sel.Name) || slices.Contains(breakawayWords, n.Sel.Name)) &&
					((windowsName != "" && recv.Name == windowsName) || (syscallName != "" && recv.Name == syscallName)) {
					add(n.Pos(), n.Sel.Name, "a use of "+recv.Name+"."+n.Sel.Name+": the job object has one home (killExceptions)")
				}
			case *ast.AssignStmt:
				for _, lhs := range n.Lhs {
					if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "Cancel" {
						add(n.Pos(), killWordCancel, "an assignment to a Cancel field: the cancellation of exec.CommandContext is the default one")
					}
					if selectsField(lhs, "SysProcAttr") {
						add(n.Pos(), killWordSysProcAttr, "an assignment to a SysProcAttr field: how a process is started belongs to the job object's home")
					}
					for _, field := range jobFields {
						if selectsField(lhs, field) {
							add(n.Pos(), field, "an assignment to a "+field+" field: how a process is created or a job behaves belongs to the job object's home")
						}
					}
				}
			case *ast.CompositeLit:
				sel, isCmd := n.Type.(*ast.SelectorExpr)
				isCmd = isCmd && sel.Sel.Name == "Cmd"
				for _, elt := range n.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					key, ok := kv.Key.(*ast.Ident)
					if !ok {
						continue
					}
					switch {
					case isCmd && key.Name == "Cancel":
						add(kv.Pos(), killWordCancel, "a Cancel key in an exec.Cmd literal")
					case isCmd && key.Name == "SysProcAttr":
						add(kv.Pos(), killWordSysProcAttr, "a SysProcAttr key in an exec.Cmd literal")
					case slices.Contains(jobFields, key.Name):
						add(kv.Pos(), key.Name, "a "+key.Name+" key in a literal")
					}
				}
			}
			return true
		})
	}
	sort.SliceStable(sites, func(i, j int) bool { return sites[i].Line < sites[j].Line })
	return sites, contextRunners, nil
}

// selectsField reports whether e is a selector chain that goes through a field named name
// (cmd.SysProcAttr, cmd.SysProcAttr.CreationFlags).
func selectsField(e ast.Expr, name string) bool {
	for {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		if sel.Sel.Name == name {
			return true
		}
		e = sel.X
	}
}

// judgeKill turns the sites found into the problems to report.
func judgeKill(found []killSite, exceptions []killException) []string {
	var problems []string
	byFunc := map[string][]killSite{}
	for _, s := range found {
		if slices.Contains(breakawayWords, s.Word) {
			// Refused everywhere: no exception covers it, and it is not counted against one.
			problems = append(problems, fmt.Sprintf("%s: %s lets a descendant leave the job object: refused with no exception (OC-87f, DEVDESK-985, G6)", s, s.Word))
			continue
		}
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
				"%s: a process is stopped by the context of exec.CommandContext and by nothing else (and, on Windows, by the one "+
					"job object of runner_windows.go), WaitDelay bounds the wait (OC-59b, DEVDESK-970, OC-87f, DEVDESK-985, G6)", s))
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
		// GX-3: internal/gitexec is a scope too, and its one signalling function is named
		"internal/gitexec/cancel.go": `package gitexec
import "os/exec"
func stop(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
`,
		"internal/gitexec/second.go": `package gitexec
import "syscall"
func more(pid int) { _ = syscall.Kill(-pid, 9) }
`,
		gitSignalFile: `package gitexec
import "syscall"
func another(pid int) { _ = syscall.Kill(-pid, 15) }
`,
		"internal/gitexec/second_windows.go": `package gitexec
import "golang.org/x/sys/windows"
func closeJob2(h windows.Handle) { _ = windows.TerminateJobObject(h, 1) }
`,
		"internal/gitexec/nocontext.go": `package gitexec
import "os/exec"
func run() { _ = exec.Command("git", "status") }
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
	hasKind, hasGit := false, false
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
		if s.Dir == "internal/gitexec" {
			hasGit = s.Required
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
	if !hasGit {
		t.Error("internal/gitexec must be a Required scope of the kill guard (GX-3, DEVDESK-901)")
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
	{"a SysProcAttr assignment", killWordSysProcAttr, `package kind
import ("os/exec"; "syscall")
func f(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{} }
`},
	{"a SysProcAttr field written through the chain", killWordSysProcAttr, `package kind
import "os/exec"
func f(cmd *exec.Cmd) { cmd.SysProcAttr.CreationFlags = 4 }
`},
	{"a SysProcAttr key in a literal", killWordSysProcAttr, `package kind
import ("os/exec"; "syscall")
func f() *exec.Cmd { return &exec.Cmd{SysProcAttr: &syscall.SysProcAttr{}} }
`},
}

// jobSource is a source of the job object's file that spells one API as a call under the import name the
// real file uses, and one as a function value.
func jobSource(word string) string {
	return "package kind\nimport \"golang.org/x/sys/windows\"\nfunc f() { _ = windows." + word + " }\n"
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

// OC-87f (DEVDESK-985): the detector sees every API that creates, fills, resumes or ends a job object, as a
// call and as a function value, in a file named `_windows.go` (go/parser ignores build constraints, so the
// Linux CI reads it), under the import name of golang.org/x/sys/windows and of syscall. A guard that stopped
// seeing them would let a second terminate site in unnoticed.
func TestKillGuardSeesTheJobAPIs(t *testing.T) {
	for _, word := range jobWords {
		t.Run(word, func(t *testing.T) {
			sites, err := scanKill(jobFile, []byte(jobSource(word)))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(sites, func(s killSite) bool { return s.Word == word && s.File == jobFile }) {
				t.Fatalf("the detector no longer sees windows.%s in a _windows.go file: %v", word, sites)
			}
		})
	}
	t.Run("a call, a renamed import and syscall", func(t *testing.T) {
		for _, src := range []string{
			"package kind\nimport w \"golang.org/x/sys/windows\"\nfunc f(h w.Handle) { _ = w.TerminateJobObject(h, 1) }\n",
			"package kind\nimport \"syscall\"\nfunc f(h syscall.Handle) { _ = syscall.TerminateProcess(h, 1) }\n",
			"package kind\nimport \"golang.org/x/sys/windows\"\nvar assign = windows.AssignProcessToJobObject\n",
		} {
			sites, err := scanKill("internal/kind/x_windows.go", []byte(src))
			if err != nil || len(sites) != 1 {
				t.Errorf("sites of %q = (%v, %v), want exactly one", src, sites, err)
			}
		}
	})
	t.Run("other names of the package are not job APIs", func(t *testing.T) {
		sites, err := scanKill("internal/kind/x_windows.go", []byte(`package kind
import "golang.org/x/sys/windows"
func f(pid uint32) { _, _ = windows.OpenProcess(windows.PROCESS_SET_QUOTA, false, pid); _ = windows.CloseHandle(0) }
`))
		if err != nil || len(sites) != 0 {
			t.Errorf("sites = (%v, %v), want none: OpenProcess and CloseHandle are not the job's", sites, err)
		}
	})
	t.Run("a package that is not windows or syscall", func(t *testing.T) {
		sites, err := scanKill("internal/kind/x.go", []byte("package kind\nfunc f(j jobber) { _ = j.TerminateJobObject }\n"))
		if err != nil || len(sites) != 0 {
			t.Errorf("sites = (%v, %v), want none: a field of a value is not the API", sites, err)
		}
	})
}

// A breakaway flag is refused everywhere, in the named function too, and an alias of SysProcAttr that sets the
// flags, or a LimitFlags, is counted as a site of the function that does it.
func TestTheBreakawayIsRefusedEverywhereAndTheFlagsAreSites(t *testing.T) {
	for _, word := range breakawayWords {
		t.Run(word, func(t *testing.T) {
			src := "package kind\nimport \"golang.org/x/sys/windows\"\nfunc startInJob() uint32 { return windows." + word + " }\n"
			sites, err := scanKill(jobFile, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(sites, func(s killSite) bool { return s.Word == word }) {
				t.Fatalf("the detector no longer sees windows.%s: %v", word, sites)
			}
			// Even with an exception that covers startInJob and its count, the flag is a problem of its own.
			exceptions := []killException{{File: jobFile, Func: "startInJob", Sites: 0 + countNonBreakaway(sites), Reason: "a reason"}}
			got := judgeKill(sites, exceptions)
			if !strings.Contains(strings.Join(got, "\n"), word+" lets a descendant leave the job object") {
				t.Fatalf("%s in the named function did not fail the guard: %q", word, got)
			}
		})
	}
	words := func(src string) []string {
		sites, err := scanKill("internal/kind/x_windows.go", []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range sites {
			got = append(got, s.Word)
		}
		return got
	}
	for name, tc := range map[string]struct {
		src  string
		want []string
	}{
		"an alias of SysProcAttr that sets the flags": {
			"package kind\nimport \"os/exec\"\nfunc f(cmd *exec.Cmd) { a := cmd.SysProcAttr; a.CreationFlags = 8 }\n", []string{"CreationFlags"}},
		"a LimitFlags assignment": {
			"package kind\nfunc f(i *info) { i.BasicLimitInformation.LimitFlags = 1 }\n", []string{"LimitFlags"}},
		"a LimitFlags key in a literal": {
			"package kind\nfunc f() info { return info{LimitFlags: 1} }\n", []string{"LimitFlags"}},
		"a CreationFlags key in a literal": {
			"package kind\nimport \"syscall\"\nfunc f() *syscall.SysProcAttr { return &syscall.SysProcAttr{CreationFlags: 4} }\n", []string{"CreationFlags"}},
		"reading a flags field is no site": {
			"package kind\nfunc f(i info) uint32 { return i.LimitFlags }\n", nil},
	} {
		if got := words(tc.src); !slices.Equal(got, tc.want) {
			t.Errorf("%s: sites = %q, want %q", name, got, tc.want)
		}
	}
}

func countNonBreakaway(sites []killSite) int {
	n := 0
	for _, s := range sites {
		if !slices.Contains(breakawayWords, s.Word) {
			n++
		}
	}
	return n
}

// OC-87f (DEVDESK-985), GX-3 (DEVDESK-901): a job object has ONE place that terminates it per home, named,
// in the one file of that home (the Windows runner of the cluster tool, and the Windows process control of
// git). On the real module: every job API is in a home; every TerminateJobObject or TerminateProcess is
// closeJob's, once per home; every other API is startInJob's; the Unix signals are signalGroup's and the
// Unix start-up is confine's, in the one file of internal/gitexec; the exceptions name those files and no
// other.
func TestTheJobObjectHasOneSite(t *testing.T) {
	scan := scanKillRepo(t)
	terminating := map[string][]killSite{}
	for _, s := range scan.sites {
		inJobWord := slices.Contains(jobWords, s.Word) || slices.Contains(jobFields, s.Word) || s.Word == killWordSysProcAttr
		if inJobWord && !slices.Contains(jobHomes, s.File) && s.File != gitSignalFile {
			t.Errorf("%s: the job object is spelled in %q only (killExceptions)", s, jobHomes)
		}
		if slices.Contains(killsJob, s.Word) {
			terminating[s.File] = append(terminating[s.File], s)
		}
	}
	for _, home := range jobHomes {
		got := terminating[home]
		if len(got) != 1 || got[0].Func != "closeJob" || got[0].Word != "TerminateJobObject" {
			t.Errorf("the sites that terminate a job or a process in %s = %v, want exactly one: TerminateJobObject in closeJob", home, got)
		}
		if _, ok := killScopeOf(home); !ok { // read although it builds on Windows alone: the guard has no constraint of its own
			t.Errorf("%s is outside the scopes of the guard", home)
		}
	}
	if len(terminating) != len(jobHomes) {
		t.Errorf("terminating sites are in %d files, want the %d job homes", len(terminating), len(jobHomes))
	}
	want := map[string]bool{}
	for _, home := range jobHomes {
		want[home+" startInJob"], want[home+" closeJob"] = true, true
	}
	want[gitSignalFile+" confine"], want[gitSignalFile+" signalGroup"] = true, true
	if len(killExceptions) != len(want) {
		t.Fatalf("killExceptions has %d entries, want the %d of the job objects and of the Unix process group", len(killExceptions), len(want))
	}
	for _, e := range killExceptions {
		if !want[e.File+" "+e.Func] {
			t.Errorf("exception %s %s: the only exceptions are startInJob and closeJob of the job homes, confine and signalGroup of %s", e.File, e.Func, gitSignalFile)
		}
	}
}

// A job API in the job's own file but in another function, or the same function name in another file,
// is not covered by the exceptions.
func TestAJobAPIOutsideItsNamedSiteFailsTheGuard(t *testing.T) {
	scanKillRepo(t)
	added := map[string]string{
		jobFile: `package kind
import "golang.org/x/sys/windows"
func somethingElse(h windows.Handle) { _ = windows.TerminateJobObject(h, 1) }
`,
		"internal/kind/closer_windows.go": `package kind
import "golang.org/x/sys/windows"
func closeJob(h windows.Handle) { _ = windows.TerminateJobObject(h, 1) }
`,
		"internal/kind/terminate_windows.go": `package kind
import "golang.org/x/sys/windows"
func stop(h windows.Handle) { _ = windows.TerminateProcess(h, 1) }
`,
		"internal/kind/attr_windows.go": `package kind
import "os/exec"
func f(cmd *exec.Cmd) { cmd.SysProcAttr = nil }
`,
	}
	for file, src := range added {
		t.Run(file+" "+funcOf(src), func(t *testing.T) {
			sites, err := scanKill(file, []byte(src))
			if err != nil || len(sites) == 0 {
				t.Fatalf("the detector saw nothing in the added source: %v, %v", sites, err)
			}
			got := judgeKill(sites, killExceptions)
			// The exceptions of the real list demand their own code: only the problem about the added line counts.
			found := false
			for _, p := range got {
				if strings.Contains(p, file+":") {
					found = true
				}
			}
			if !found {
				t.Fatalf("an added job API in %s did not fail the guard: %q", file, got)
			}
		})
	}
}

// funcOf names the function of a one-function source, for a subtest name.
func funcOf(src string) string {
	_, after, _ := strings.Cut(src, "func ")
	name, _, _ := strings.Cut(after, "(")
	return name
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
