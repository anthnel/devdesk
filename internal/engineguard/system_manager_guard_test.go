package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
)

// OC-61b1 (DEVDESK-878), guard G13: DevDesk shows how to delegate the cgroup controllers a rootless
// engine needs (a drop-in for user@.service with Delegate=yes) and never does it. The correction is text
// in the help and on the Clusters page of the documentation; nothing the module starts or writes carries
// it out. A fix a program applies by itself is a change of the administrator's system made on a guess
// (D14: not knowing is not knowing it is a no), and the rule that keeps DevDesk unprivileged would not
// survive the first "just run it for me".
//
// A static test in the vein of G2, G3, G6 and G9 (launch_guard_test.go, destructive_guard_test.go, whose
// helpers it reuses: importName, constString, fileConsts, execCallee, funcLabel, launchModuleRoot,
// scanDestructiveTree, launchGuardMinimum, launchGuardExcludedDirs). It reads every non-test .go file of
// the module with go/parser, no type information, and fails, with file, line and function, on:
//
//   - exec.Command / exec.CommandContext with a literal argument, at ANY position, that folds (literal,
//     file-level constant, concatenation) to systemctl, systemd-run, loginctl or busctl, by name or by
//     path, any case, with or without ".exe": the program itself and what a privilege wrapper starts
//     (`sudo systemctl ...`, `pkexec`, `doas`, `env`). One site per call;
//   - an os call that changes something on disk (systemWriteArgs: WriteFile, Create, OpenFile, Mkdir,
//     MkdirAll, MkdirTemp, CreateTemp, Rename, Symlink, Link, Chmod, Chown, Lchown, Remove, RemoveAll,
//     Truncate) whose path argument folds (a literal, a constant, a concatenation, path.Join /
//     filepath.Join of those) to /sys or /etc or something under them, "/etc/../x" and "//etc/x" read after
//     path.Clean. Rename reads both ends; Symlink and Link read the new name only (the target is read, not
//     written); CreateTemp and MkdirTemp read their directory. os.OpenFile counts as a write unless its flag
//     is os.O_RDONLY (or the literal 0): a flag that holds O_WRONLY, O_RDWR, O_CREATE, O_APPEND or O_TRUNC,
//     or that is not readable statically, is a write.
//
// Allowed on purpose: reading anything (os.ReadFile, os.Open, os.OpenFile with os.O_RDONLY), exec.LookPath
// (it names a program and starts nothing), a sentence that CITES a command (the help says Delegate=yes and
// the page says `sudo systemctl daemon-reload`: text is not a launch), a _test.go file, and every path
// outside /sys and /etc.
//
// There is no exception, and systemManagerExceptions stays empty: it exists so that adding one has the
// same shape as in the other guards (key = file + function, Sites exact, a reason, an entry whose code is
// gone fails). systemManagerMustSee holds sources the detector must report: the guard fails when it stops
// seeing one, since it would then pass because it went blind and not because nothing starts the manager.
//
// Limits, stated and not hidden (the other guards do the same):
//
//   - A program or a path built at run time (exec.Command(name), os.WriteFile(p, ...), a constant of
//     another file, fmt.Sprintf) is not seen; an argument that is not a constant is skipped, the others of the
//     same call are still read. A literal argument that merely equals one of the four names is reported
//     whatever the program (exec.Command("ls", "systemctl")): conservative on purpose.
//   - A shell line (sh -c "systemctl ..."), a script, an external binary, syscall.Exec, os.StartProcess
//     and a function value (w := os.WriteFile) are not seen: the shell half belongs to guard I1, which
//     refuses a constructed command line.
//   - A write by a program DevDesk starts (tee, cp) is not seen; neither is a write through D-Bus.
//   - _test.go files are not scanned: a test must not touch /sys, /etc or the system manager either, and
//     nothing but this guard's own reading of the module keeps it so.
//   - An aliased dot import of os is read as the usual forms only.

// systemManagerBinaries are the programs that talk to the system manager of the machine.
var systemManagerBinaries = []string{"systemctl", "systemd-run", "loginctl", "busctl"}

// systemWriteRoots are the trees DevDesk never writes to.
var systemWriteRoots = []string{"/sys", "/etc"}

// systemManagerException is a function that may start the manager or write the system tree, and why.
// Same rules as launchException and composeException. None today, and none is added for convenience.
type systemManagerException struct {
	File   string
	Func   string
	Sites  int
	Reason string
}

var systemManagerExceptions []systemManagerException

const (
	systemWordLaunch = "launch"
	systemWordWrite  = "write"
)

// systemWriteArgs are the os functions that change something on disk, with the positions of the arguments
// that name what they change: a Rename touches both ends, a Symlink or a Link only the new name (the target
// is read, not written), the others their first argument. CreateTemp and MkdirTemp take a directory.
var systemWriteArgs = map[string][]int{
	"WriteFile": {0}, "Create": {0}, "OpenFile": {0},
	"Mkdir": {0}, "MkdirAll": {0}, "MkdirTemp": {0}, "CreateTemp": {0},
	"Rename": {0, 1}, "Symlink": {1}, "Link": {1},
	"Chmod": {0}, "Chown": {0}, "Lchown": {0},
	"Remove": {0}, "RemoveAll": {0}, "Truncate": {0},
}

// systemSite is one place that starts the system manager or writes the system tree.
type systemSite struct {
	File string
	Line int
	Func string
	Word string
	What string
}

func (s systemSite) String() string {
	return fmt.Sprintf("%s:%d: %s (in %s)", s.File, s.Line, s.What, s.Func)
}

// namesASystemManager reports whether name, a program a call is about to start, is one of the
// binaries: the base of a path, without ".exe", any case.
func namesASystemManager(name string) bool {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSuffix(strings.ToLower(name), ".exe")
	return slices.Contains(systemManagerBinaries, name)
}

// underSystemRoot reports whether p, after cleaning, is /sys or /etc or something under them.
func underSystemRoot(p string) bool {
	if !strings.HasPrefix(p, "/") {
		return false
	}
	c := path.Clean(p)
	for _, root := range systemWriteRoots {
		if c == root || strings.HasPrefix(c, root+"/") {
			return true
		}
	}
	return false
}

// osCallee returns the name of the os function fun calls ("WriteFile", "Create", "OpenFile"), through
// the name os is imported under, and "" for anything else.
func osCallee(fun ast.Expr, osName string) string {
	switch fun := fun.(type) {
	case *ast.SelectorExpr:
		if x, ok := fun.X.(*ast.Ident); ok && osName != "" && x.Name == osName {
			return fun.Sel.Name
		}
	case *ast.Ident:
		if osName == "." {
			return fun.Name
		}
	}
	return ""
}

// foldPath folds e to a path when it is made of literals, constants and concatenations, or of a Join of
// those (path.Join, filepath.Join under the names they are imported by).
func foldPath(e ast.Expr, consts map[string]string, joins map[string]bool) (string, bool) {
	if call, ok := e.(*ast.CallExpr); ok {
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Join" {
			return "", false
		}
		x, ok := sel.X.(*ast.Ident)
		if !ok || !joins[x.Name] {
			return "", false
		}
		parts := make([]string, 0, len(call.Args))
		for _, a := range call.Args {
			s, ok := foldPath(a, consts, joins)
			if !ok {
				return "", false
			}
			parts = append(parts, s)
		}
		return path.Join(parts...), true
	}
	return constString(e, consts, nil)
}

// opensForReadOnly reports whether the flag of an os.OpenFile is plainly a read: os.O_RDONLY (or the
// name under a dot import) or the literal 0. Anything else is a write for this guard.
func opensForReadOnly(flag ast.Expr, osName string) bool {
	switch f := flag.(type) {
	case *ast.ParenExpr:
		return opensForReadOnly(f.X, osName)
	case *ast.BasicLit:
		return f.Kind == token.INT && f.Value == "0"
	case *ast.SelectorExpr:
		x, ok := f.X.(*ast.Ident)
		return ok && osName != "" && x.Name == osName && f.Sel.Name == "O_RDONLY"
	case *ast.Ident:
		return osName == "." && f.Name == "O_RDONLY"
	}
	return false
}

// scanSystemManager parses src as the file name (a slash path from the module root) and returns its
// sites ordered by line. A _test.go file has none: see the header.
func scanSystemManager(name string, src []byte) ([]systemSite, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(name, "_test.go") {
		return nil, nil
	}
	execName := importName(f, "os/exec", "exec")
	osName := importName(f, "os", "os")
	joins := map[string]bool{}
	if n := importName(f, "path", "path"); n != "" && n != "." && n != "_" {
		joins[n] = true
	}
	if n := importName(f, "path/filepath", "filepath"); n != "" && n != "." && n != "_" {
		joins[n] = true
	}
	consts := fileConsts(f, nil)

	var out []systemSite
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		add := func(pos token.Pos, word, what string) {
			out = append(out, systemSite{File: name, Line: fset.Position(pos).Line, Func: label, Word: word, What: what})
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if fn, idx := execCallee(call.Fun, execName); fn != "" {
				// Every literal argument is read, not only the program: `sudo systemctl ...`, `pkexec`, `doas` and
				// `env` start the manager as their argument.
				for _, arg := range call.Args[min(idx, len(call.Args)):] {
					if s, ok := constString(arg, consts, nil); ok && namesASystemManager(s) {
						add(call.Pos(), systemWordLaunch, fmt.Sprintf("exec.%s(..., %q, ...) starts the system manager", fn, s))
						break
					}
				}
				return true
			}
			fn := osCallee(call.Fun, osName)
			positions, ok := systemWriteArgs[fn]
			if !ok {
				return true
			}
			if fn == "OpenFile" && len(call.Args) > 1 && opensForReadOnly(call.Args[1], osName) {
				return true
			}
			p := ""
			for _, i := range positions {
				if i >= len(call.Args) {
					continue
				}
				if folded, ok := foldPath(call.Args[i], consts, joins); ok && underSystemRoot(folded) {
					p = folded
					break
				}
			}
			if p == "" {
				return true
			}
			add(call.Pos(), systemWordWrite, fmt.Sprintf("os.%s(%q, ...) writes under the system tree", fn, p))
			return true
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out, nil
}

// judgeSystemManager turns the sites found into the problems to report.
func judgeSystemManager(found []systemSite, exceptions []systemManagerException) []string {
	var problems []string
	byFunc := map[string][]systemSite{}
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
			problems = append(problems, fmt.Sprintf("exception %s %s has no reason: say why it may start the system manager or write /sys or /etc", e.File, e.Func))
		case len(sites) == 0:
			problems = append(problems, fmt.Sprintf(
				"the exception still exists but its code is gone: %s %s has no site left; delete it from systemManagerExceptions", e.File, e.Func))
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
				"%s: DevDesk shows how to delegate a cgroup controller and never does it: no systemctl, systemd-run, loginctl or busctl, "+
					"no write under /sys or /etc (OC-61b1, DEVDESK-878, G13)", s))
		}
	}
	return problems
}

// ── The module ───────────────────────────────────────────────────────────────

type systemManagerScan struct {
	sites []systemSite
	files int
}

var (
	systemManagerScanOnce   sync.Once
	systemManagerScanResult systemManagerScan
	systemManagerScanErr    error
)

func scanSystemManagerRepo(t *testing.T) systemManagerScan {
	t.Helper()
	systemManagerScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			systemManagerScanErr = err
			return
		}
		systemManagerScanResult.sites, systemManagerScanResult.files, systemManagerScanErr = scanDestructiveTree(root, scanSystemManager)
	})
	if systemManagerScanErr != nil {
		t.Fatalf("scanning the module for the system manager: %v", systemManagerScanErr)
	}
	if systemManagerScanResult.files < launchGuardMinimum {
		t.Fatalf("the system manager guard read %d files, want the whole module (at least %d)", systemManagerScanResult.files, launchGuardMinimum)
	}
	return systemManagerScanResult
}

// OC-61b1 criterion 1, on the real module: nothing starts the system manager and nothing writes under /sys
// or /etc. The correction is shown, never applied.
func TestNothingStartsTheSystemManager(t *testing.T) {
	scan := scanSystemManagerRepo(t)
	for _, p := range judgeSystemManager(scan.sites, systemManagerExceptions) {
		t.Error(p)
	}
}

// A launch or a write added anywhere, here as a source held in memory, fails the guard and names where.
func TestASystemManagerLaunchAddedAnywhereFailsTheGuard(t *testing.T) {
	scanSystemManagerRepo(t)
	added := map[string]string{
		"internal/ui/clusters/fix.go": `package clusters
import "os/exec"
func fix() { _ = exec.Command("systemd-run", "--scope", "--user", "-p", "Delegate=yes", "dk").Run() }
`,
		"internal/kind/dropin.go": `package kind
import "os"
func fix() { _ = os.WriteFile("/etc/systemd/system/user@.service.d/delegate.conf", []byte("[Service]\nDelegate=yes\n"), 0o644) }
`,
		"internal/ui/clusters/sudo.go": `package clusters
import "os/exec"
func fix() { _ = exec.Command("sudo", "systemctl", "daemon-reload").Run() }
`,
		"internal/kind/mkdir.go": `package kind
import "os"
func fix() { _ = os.MkdirAll("/etc/systemd/system/user@.service.d", 0o755) }
`,
		"internal/app/cg.go": `package app
import "os"
func fix() { _ = os.WriteFile("/sys/fs/cgroup/cgroup.subtree_control", []byte("+cpu"), 0o644) }
`,
	}
	for file, src := range added {
		t.Run(file, func(t *testing.T) {
			sites, err := scanSystemManager(file, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) == 0 {
				t.Fatal("the detector saw nothing in the added source")
			}
			got := judgeSystemManager(sites, systemManagerExceptions)
			if !strings.Contains(strings.Join(got, "\n"), file+":") {
				t.Fatalf("a launch or a write added in %s did not fail the guard: %q", file, got)
			}
		})
	}
}

// ── The detector on sources ──────────────────────────────────────────────────

// systemManagerMustSee are synthetic sources, each of which the detector must report.
var systemManagerMustSee = []struct {
	Name string
	Word string
	Src  string
}{
	{"systemctl", systemWordLaunch, `package x
import "os/exec"
func f() { _ = exec.Command("systemctl", "daemon-reload") }
`},
	{"systemd-run with a context", systemWordLaunch, `package x
import ("context"; "os/exec")
func f(ctx context.Context) { _ = exec.CommandContext(ctx, "systemd-run", "--scope") }
`},
	{"loginctl", systemWordLaunch, `package x
import "os/exec"
func f() { _ = exec.Command("loginctl", "show-user") }
`},
	{"busctl", systemWordLaunch, `package x
import "os/exec"
func f() { _ = exec.Command("busctl", "list") }
`},
	{"os.WriteFile under /sys", systemWordWrite, `package x
import "os"
func f() { _ = os.WriteFile("/sys/fs/cgroup/x", nil, 0o644) }
`},
	{"os.Create under /etc", systemWordWrite, `package x
import "os"
func f() { _, _ = os.Create("/etc/systemd/system/x.conf") }
`},
	{"os.OpenFile for writing under /etc", systemWordWrite, `package x
import "os"
func f() { _, _ = os.OpenFile("/etc/hosts", os.O_WRONLY|os.O_APPEND, 0o644) }
`},
	{"a privilege wrapper", systemWordLaunch, `package x
import "os/exec"
func f() { _ = exec.Command("sudo", "systemctl", "start", "x") }
`},
	{"os.MkdirAll under /etc", systemWordWrite, `package x
import "os"
func f() { _ = os.MkdirAll("/etc/systemd/system/x.d", 0o755) }
`},
	{"os.Rename into /etc", systemWordWrite, `package x
import "os"
func f() { _ = os.Rename("/tmp/x", "/etc/x") }
`},
	{"os.Symlink into /etc", systemWordWrite, `package x
import "os"
func f() { _ = os.Symlink("/tmp/x", "/etc/x") }
`},
	{"os.Remove under /etc", systemWordWrite, `package x
import "os"
func f() { _ = os.Remove("/etc/x") }
`},
}

func TestSystemManagerMustSee(t *testing.T) {
	for _, m := range systemManagerMustSee {
		t.Run(m.Name, func(t *testing.T) {
			sites, err := scanSystemManager("internal/x/x.go", []byte(m.Src))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(sites, func(s systemSite) bool { return s.Word == m.Word }) {
				t.Fatalf("the detector no longer sees %s: sites %v", m.Name, sites)
			}
		})
	}
}

func TestSystemManagerDetectorOnSources(t *testing.T) {
	const in = "internal/x/x.go"
	tests := []struct {
		name string
		file string
		src  string
		want []string // "<line> <word>"
	}{
		// ── positives
		{"a path to the program", in, `package x
import "os/exec"
func f() { _ = exec.Command("/usr/bin/systemctl", "start", "x") }
`, []string{"3 launch"}},
		{"a program in any case", in, `package x
import "os/exec"
func f() { _ = exec.Command("SystemCtl") }
`, []string{"3 launch"}},
		{"a windows-looking path with .exe", in, "package x\nimport \"os/exec\"\nfunc f() { _ = exec.Command(`C:\\bin\\loginctl.exe`) }\n", []string{"3 launch"}},
		{"a constant", in, `package x
import "os/exec"
const manager = "systemd-run"
func f() { _ = exec.Command(manager, "x") }
`, []string{"4 launch"}},
		{"a concatenation", in, `package x
import "os/exec"
func f() { _ = exec.Command("system" + "ctl") }
`, []string{"3 launch"}},
		{"a renamed os/exec", in, `package x
import run "os/exec"
func f() { _ = run.Command("busctl") }
`, []string{"3 launch"}},
		{"a dot import of os/exec", in, `package x
import . "os/exec"
func f() { _ = Command("systemctl") }
`, []string{"3 launch"}},
		{"a path cleaned back under /etc", in, `package x
import "os"
func f() { _ = os.WriteFile("/usr/../etc/x", nil, 0o644) }
`, []string{"3 write"}},
		{"a doubled slash", in, `package x
import "os"
func f() { _, _ = os.Create("//etc/x") }
`, []string{"3 write"}},
		{"the root itself", in, `package x
import "os"
func f() { _, _ = os.Create("/sys") }
`, []string{"3 write"}},
		{"a constant path", in, `package x
import "os"
const unit = "/etc/systemd/system/x.conf"
func f() { _ = os.WriteFile(unit, nil, 0o644) }
`, []string{"4 write"}},
		{"a Join of constants", in, `package x
import ("os"; "path/filepath")
func f() { _ = os.WriteFile(filepath.Join("/etc", "systemd", "x.conf"), nil, 0o644) }
`, []string{"3 write"}},
		{"os.OpenFile with O_RDWR", in, `package x
import "os"
func f() { _, _ = os.OpenFile("/sys/x", os.O_RDWR, 0) }
`, []string{"3 write"}},
		{"os.OpenFile with O_CREATE alone", in, `package x
import "os"
func f() { _, _ = os.OpenFile("/etc/x", os.O_CREATE, 0o600) }
`, []string{"3 write"}},
		{"os.OpenFile with a flag held in a variable", in, `package x
import "os"
func f(flag int) { _, _ = os.OpenFile("/etc/x", flag, 0o600) }
`, []string{"3 write"}},
		{"a renamed os", in, `package x
import o "os"
func f() { _ = o.WriteFile("/etc/x", nil, 0o644) }
`, []string{"3 write"}},
		{"a dot import of os", in, `package x
import . "os"
func f() { _ = WriteFile("/etc/x", nil, 0o644) }
`, []string{"3 write"}},
		// A privilege wrapper starts the manager too: the name is read at every literal argument.
		{"sudo systemctl", in, `package x
import "os/exec"
func f() { _ = exec.Command("sudo", "systemctl", "daemon-reload") }
`, []string{"3 launch"}},
		{"sudo with a flag before the manager", in, `package x
import "os/exec"
func f() { _ = exec.Command("sudo", "-n", "systemd-run", "--scope") }
`, []string{"3 launch"}},
		{"pkexec with a context", in, `package x
import ("context"; "os/exec")
func f(ctx context.Context) { _ = exec.CommandContext(ctx, "pkexec", "/usr/bin/loginctl", "x") }
`, []string{"3 launch"}},
		{"doas", in, `package x
import "os/exec"
func f() { _ = exec.Command("doas", "busctl", "list") }
`, []string{"3 launch"}},
		{"env with a constant argument", in, `package x
import "os/exec"
const manager = "systemctl"
func f() { _ = exec.Command("env", "A=b", manager, "start", "x") }
`, []string{"4 launch"}},
		{"a manager after a dynamic argument", in, `package x
import "os/exec"
func f(user string) { _ = exec.Command("sudo", "-u", user, "systemctl", "start") }
`, []string{"3 launch"}},
		// The system tree is not written by the three calls that create a file only.
		{"os.MkdirAll under /etc", in, `package x
import "os"
func f() { _ = os.MkdirAll("/etc/systemd/system/user@.service.d", 0o755) }
`, []string{"3 write"}},
		{"os.Mkdir under /sys", in, `package x
import "os"
func f() { _ = os.Mkdir("/sys/fs/cgroup/x", 0o755) }
`, []string{"3 write"}},
		{"os.Rename from under /etc", in, `package x
import "os"
func f() { _ = os.Rename("/etc/x", "/tmp/x") }
`, []string{"3 write"}},
		{"os.Rename to under /etc", in, `package x
import "os"
func f() { _ = os.Rename("/tmp/x", "/etc/x") }
`, []string{"3 write"}},
		{"os.Symlink creating a link under /etc", in, `package x
import "os"
func f() { _ = os.Symlink("/tmp/x", "/etc/x") }
`, []string{"3 write"}},
		{"os.Link creating a link under /etc", in, `package x
import "os"
func f() { _ = os.Link("/tmp/x", "/etc/x") }
`, []string{"3 write"}},
		{"os.Chmod under /sys", in, `package x
import "os"
func f() { _ = os.Chmod("/sys/fs/cgroup/x", 0o644) }
`, []string{"3 write"}},
		{"os.Chown under /etc", in, `package x
import "os"
func f() { _ = os.Chown("/etc/x", 0, 0) }
`, []string{"3 write"}},
		{"os.Lchown under /etc", in, `package x
import "os"
func f() { _ = os.Lchown("/etc/x", 0, 0) }
`, []string{"3 write"}},
		{"os.Remove under /etc", in, `package x
import "os"
func f() { _ = os.Remove("/etc/systemd/system/x.conf") }
`, []string{"3 write"}},
		{"os.RemoveAll under /etc", in, `package x
import "os"
func f() { _ = os.RemoveAll("/etc/systemd/system/user@.service.d") }
`, []string{"3 write"}},
		{"os.Truncate under /sys", in, `package x
import "os"
func f() { _ = os.Truncate("/sys/x", 0) }
`, []string{"3 write"}},
		{"os.CreateTemp in /etc", in, `package x
import "os"
func f() { _, _ = os.CreateTemp("/etc/systemd", "x") }
`, []string{"3 write"}},
		{"os.MkdirTemp in /etc", in, `package x
import "os"
func f() { _, _ = os.MkdirTemp("/etc", "x") }
`, []string{"3 write"}},
		{"a Rename with both ends under /etc is one site", in, `package x
import "os"
func f() { _ = os.Rename("/etc/a", "/etc/b") }
`, []string{"3 write"}},
		{"two sites in two functions", in, `package x
import ("os"; "os/exec")
func a() { _ = exec.Command("systemctl") }
func b() { _ = os.WriteFile("/etc/x", nil, 0) }
`, []string{"3 launch", "4 write"}},

		// ── allowed
		{"another program", in, `package x
import "os/exec"
func f() { _ = exec.Command("git", "status") }
`, nil},
		{"a program that only starts like one", in, `package x
import "os/exec"
func f() { _ = exec.Command("systemctl-helper") }
`, nil},
		{"LookPath starts nothing", in, `package x
import "os/exec"
func f() { _, _ = exec.LookPath("systemctl") }
`, nil},
		{"reading /etc", in, `package x
import "os"
func f() { _, _ = os.ReadFile("/etc/hostname"); _, _ = os.Open("/sys/fs/cgroup/cgroup.controllers") }
`, nil},
		{"os.OpenFile for reading", in, `package x
import "os"
func f() { _, _ = os.OpenFile("/etc/hosts", os.O_RDONLY, 0) }
`, nil},
		{"os.OpenFile with the literal 0", in, `package x
import "os"
func f() { _, _ = os.OpenFile("/etc/hosts", 0, 0) }
`, nil},
		{"a privilege wrapper around another program", in, `package x
import "os/exec"
func f() { _ = exec.Command("sudo", "-n", "tee", "x") }
`, nil},
		{"os.Symlink whose target is under /etc, the link elsewhere", in, `package x
import "os"
func f() { _ = os.Symlink("/etc/x", "/tmp/x") }
`, nil},
		{"os.Link from under /etc to elsewhere", in, `package x
import "os"
func f() { _ = os.Link("/etc/x", "/tmp/x") }
`, nil},
		{"os.CreateTemp with the default directory", in, `package x
import "os"
func f() { _, _ = os.CreateTemp("", "x") }
`, nil},
		{"os calls elsewhere", in, `package x
import "os"
func f() { _ = os.MkdirAll("/tmp/a/b", 0o755); _ = os.Rename("/tmp/a", "/tmp/b"); _ = os.Chmod("/home/u/x", 0o600); _ = os.RemoveAll("/var/tmp/x") }
`, nil},
		{"reading with Stat and ReadDir", in, `package x
import "os"
func f() { _, _ = os.Stat("/etc/x"); _, _ = os.ReadDir("/sys/fs/cgroup") }
`, nil},
		{"a write elsewhere", in, `package x
import "os"
func f() { _ = os.WriteFile("/tmp/x", nil, 0o644); _ = os.WriteFile("/home/u/.devdesk/x", nil, 0o600) }
`, nil},
		{"a tree that only starts like one", in, `package x
import "os"
func f() { _ = os.WriteFile("/etcetera/x", nil, 0o644); _ = os.WriteFile("/system/x", nil, 0o644) }
`, nil},
		{"a relative path", in, `package x
import "os"
func f() { _ = os.WriteFile("etc/x", nil, 0o644) }
`, nil},
		{"a sentence that cites the commands", in, `package x
const help = "add a drop-in with Delegate=yes; sudo systemctl daemon-reload; systemd-run --scope --user"
func f() string { return help + " /etc/systemd/system/user@.service.d/delegate.conf" }
`, nil},
		{"a comment", in, `package x
// exec.Command("systemctl") and os.WriteFile("/etc/x") are never called.
func f() {}
`, nil},
		{"a _test.go file", "internal/x/x_test.go", `package x
import "os/exec"
func f() { _ = exec.Command("systemctl") }
`, nil},

		// ── limits, written down: not seen
		{"a program built at run time", in, `package x
import "os/exec"
func f(name string) { _ = exec.Command(name, "x") }
`, nil},
		{"a path built at run time", in, `package x
import ("fmt"; "os")
func f(unit string) { _ = os.WriteFile(fmt.Sprintf("/etc/%s", unit), nil, 0o644) }
`, nil},
		{"a shell line", in, `package x
import "os/exec"
func f() { _ = exec.Command("sh", "-c", "systemctl daemon-reload") }
`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sites, err := scanSystemManager(tt.file, []byte(tt.src))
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

func TestSystemManagerDetectorReportsASourceThatDoesNotParse(t *testing.T) {
	if _, err := scanSystemManager("internal/x/x.go", []byte("package x\nfunc f( {")); err == nil {
		t.Error("a source that does not parse was read as clean")
	}
}

func TestSystemManagerDetectorLabelsTheEnclosingFunction(t *testing.T) {
	sites, err := scanSystemManager("internal/x/x.go", []byte(`package x
import "os/exec"
type T struct{}
var x = exec.Command("systemctl")
func top() { _ = exec.Command("systemctl") }
func (T) value() { _ = exec.Command("systemctl") }
func (*T) pointer() { _ = exec.Command("systemctl") }
`))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range sites {
		got = append(got, s.Func)
	}
	want := []string{"<package level>", "top", "(T).value", "(*T).pointer"}
	if !slices.Equal(got, want) {
		t.Errorf("functions = %q, want %q", got, want)
	}
}

// ── The judgement ────────────────────────────────────────────────────────────

func TestSystemManagerJudgement(t *testing.T) {
	const src = `package x
import ("os"; "os/exec")
func start() { _ = exec.Command("systemctl") }
func write() { _ = os.WriteFile("/etc/x", nil, 0) }
`
	scanned := func(t *testing.T) []systemSite {
		t.Helper()
		sites, err := scanSystemManager("internal/x/a.go", []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		return sites
	}
	tests := []struct {
		name       string
		exceptions []systemManagerException
		want       []string
	}{
		{"a site without an exception", nil, []string{"internal/x/a.go:3", "internal/x/a.go:4"}},
		{"exceptions with their reason and their count", []systemManagerException{
			{File: "internal/x/a.go", Func: "start", Sites: 1, Reason: "a reason"},
			{File: "internal/x/a.go", Func: "write", Sites: 1, Reason: "a reason"},
		}, nil},
		{"an exception covers its own function only", []systemManagerException{
			{File: "internal/x/a.go", Func: "start", Sites: 1, Reason: "a reason"},
		}, []string{"internal/x/a.go:4"}},
		{"an exception without a reason", []systemManagerException{
			{File: "internal/x/a.go", Func: "start", Sites: 1},
			{File: "internal/x/a.go", Func: "write", Sites: 1, Reason: "a reason"},
		}, []string{"has no reason"}},
		{"an exception whose code is gone", []systemManagerException{
			{File: "internal/x/a.go", Func: "start", Sites: 1, Reason: "a reason"},
			{File: "internal/x/a.go", Func: "write", Sites: 1, Reason: "a reason"},
			{File: "internal/x/a.go", Func: "removed", Sites: 1, Reason: "a reason"},
		}, []string{"its code is gone"}},
		{"an exception whose count is too high", []systemManagerException{
			{File: "internal/x/a.go", Func: "start", Sites: 2, Reason: "a reason"},
			{File: "internal/x/a.go", Func: "write", Sites: 1, Reason: "a reason"},
		}, []string{"covers 2 site(s) but the function has 1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := judgeSystemManager(scanned(t), tt.exceptions)
			if len(got) != len(tt.want) {
				t.Fatalf("problems = %q, want %d matching %q", got, len(tt.want), tt.want)
			}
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

// No exception is registered: the one place a fix could be applied is "never", and the day someone needs
// one, it is a visible, reasoned entry that a reviewer can disagree with.
func TestSystemManagerExceptionsAreEmptyAndWellFormed(t *testing.T) {
	if len(systemManagerExceptions) != 0 {
		t.Errorf("systemManagerExceptions holds %d entries: DevDesk shows the correction and never applies it (OC-61b1)", len(systemManagerExceptions))
	}
	seen := map[string]bool{}
	for _, e := range systemManagerExceptions {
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
