package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"sort"
	"strings"
	"testing"
)

// OC-87d (DEVDESK-984), guard N-W2: no access list is changed through a path. A path can become a
// link between the moment it is judged and the moment it is written, so a change of the access list
// of the kubeconfig (or of the directory it lives in) goes through the handle that was judged, never
// through the name. The same rule the unix layer keeps for modes (TestTheFileLayerChangesNoModeThroughAPath).
//
// A static test in the vein of G4, G6, N1 and N-W1. It reads the non-test .go files of internal/kind
// with go/parser, whatever their build constraint (so it runs in the Linux CI and sees the Windows
// files), and fails, with file, line and function, on:
//
//   - a call of SetNamedSecurityInfo, TreeSetNamedSecurityInfo, SetFileSecurity or SetFileAttributes
//     (any of the packages syscall and golang.org/x/sys/windows), and of os.Chmod: they act on a
//     path;
//   - a call of SetSecurityInfo, SetKernelObjectSecurity or NtSetSecurityObject (a handle) outside the
//     registered writers, or anywhere but `secureCreated`: only it changes the access list of an
//     existing object;
//   - a call of CreateDirectory or CreateDirectoryEx outside the registered writers, or anywhere but
//     `createPrivateDir`, and, in `createPrivateDir`, one whose security attributes argument is the
//     literal nil: a directory is created with its descriptor in the same call, never with the
//     inherited one;
//   - in a file that builds on Windows alone, os.Mkdir, os.MkdirAll and os.MkdirTemp: they would
//     create a directory with the access list it inherits.
//
// What is allowed, on purpose: the registered writers (a debt register like launchExceptions and
// rawOpeners: key = file + function + call, Sites exact, a reason), a _test.go file, any file outside
// internal/kind, the os.Mkdir of the unix layer (a file that builds elsewhere than on Windows).
//
// Limits, stated and not hidden: a call through a function value or a method value is not seen; the
// receiver is resolved through the import name only, so a local variable called `windows` is read as
// the package when the file imports it; the security attributes argument is judged for the literal
// nil only (a variable holding nil, or a descriptor that was built empty, is not seen); an access
// list changed through a call the guard does not name (SetFileInformationByHandle, a raw
// syscall.SyscallN, a driver call) is not seen; an access list changed by an external binary
// (icacls, takeown, PowerShell) is outside, the Windows layer spawns none; a scope other than
// internal/kind is not read.

// aclScope is the one directory whose non-test files the guard reads.
const aclScope = "internal/kind"

// aclPathCalls are the calls that change an access list or an attribute through a path, by the name
// of the function, whichever of the two system packages it is reached through.
var aclPathCalls = []string{"SetNamedSecurityInfo", "TreeSetNamedSecurityInfo", "SetFileSecurity", "SetFileAttributes"}

// aclSystemPackages are the imports whose selectors the guard reads.
var aclSystemPackages = map[string]string{
	"os": "os", "syscall": "syscall", "golang.org/x/sys/windows": "windows",
}

// aclHandleCalls are the two calls that are allowed only in a registered writer.
var aclHandleCalls = []string{
	"SetSecurityInfo", "SetKernelObjectSecurity", "NtSetSecurityObject", "CreateDirectory", "CreateDirectoryEx",
}

// aclReserved is the one function each handle call may be in, writer registered or not: a registered
// writer cannot be moved to another function by editing the register alone.
var aclReserved = map[string]string{
	"SetSecurityInfo": "secureCreated", "SetKernelObjectSecurity": "secureCreated", "NtSetSecurityObject": "secureCreated",
	"CreateDirectory": "createPrivateDir", "CreateDirectoryEx": "createPrivateDir",
}

// aclAttributesArg is the position of the security attributes among the arguments of a creation.
var aclAttributesArg = map[string]int{"CreateDirectory": 1, "CreateDirectoryEx": 2}

// aclWriter is a function that may call one of aclHandleCalls, and why.
type aclWriter struct {
	File   string
	Func   string
	Call   string
	Sites  int
	Reason string
}

var aclWriters = []aclWriter{
	{File: "internal/kind/kubeconfig_private_windows.go", Func: "secureCreated", Call: "SetSecurityInfo", Sites: 1,
		Reason: "the one place the access list of an existing object is changed: through the handle that was opened without following a link and judged (a regular file of the user with one name), then read back and judged again"},
	{File: "internal/kind/kubeconfig_private_windows.go", Func: "createPrivateDir", Call: "CreateDirectory", Sites: 1,
		Reason: "the one place a directory is made: the descriptor is given in the same call, so it is never visible with the access list it would inherit; the directory is then opened by handle and judged"},
}

type aclSite struct {
	File string
	Line int
	Func string
	Call string
	Bad  string // why the site fails on its own, "" when it only needs a writer
}

func (s aclSite) String() string {
	return fmt.Sprintf("%s:%d: %s (in %s)", s.File, s.Line, s.Call, s.Func)
}

// aclResult is what a scan found: the sites that fail on their own and the calls to be judged
// against the registered writers.
type aclResult struct {
	Bad     []aclSite
	Handles []aclSite
}

// scanACLWrites parses src as the file name (a slash path from the module root). A file outside
// the scope or a _test.go file has no site.
func scanACLWrites(name string, src []byte) (aclResult, error) {
	var res aclResult
	if !strings.HasPrefix(name, aclScope+"/") || strings.HasSuffix(name, "_test.go") {
		return res, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return res, err
	}
	windowsLayer := windowsOnly(name, f)
	pkgs := map[string]string{} // local name -> "os", "syscall" or "windows"
	for path, def := range aclSystemPackages {
		if n := importName(f, path, path[strings.LastIndex(path, "/")+1:]); n != "" {
			pkgs[n] = def
		}
	}
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		ast.Inspect(decl, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			recv, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			pkg, known := pkgs[recv.Name]
			if !known {
				return true
			}
			fn := sel.Sel.Name
			site := aclSite{File: name, Line: fset.Position(call.Pos()).Line, Func: label, Call: recv.Name + "." + fn}
			switch {
			case pkg == "os" && fn == "Chmod":
				site.Bad = "os.Chmod changes a mode through a path that can become a link"
				res.Bad = append(res.Bad, site)
			case pkg != "os" && slices.Contains(aclPathCalls, fn):
				site.Bad = fn + " changes an access list or an attribute through a path that can become a link: use the handle that was judged"
				res.Bad = append(res.Bad, site)
			case pkg == "os" && windowsLayer && slices.Contains([]string{"Mkdir", "MkdirAll", "MkdirTemp"}, fn):
				site.Bad = "os." + fn + " creates a directory with the access list it inherits: the Windows layer creates it with its descriptor (createPrivateDir)"
				res.Bad = append(res.Bad, site)
			case pkg != "os" && slices.Contains(aclHandleCalls, fn):
				if i, creates := aclAttributesArg[fn]; creates && label == "createPrivateDir" && nilArgument(call, i) {
					site.Bad = "CreateDirectory with no security attributes creates the directory with the access list it inherits"
					res.Bad = append(res.Bad, site)
				}
				res.Handles = append(res.Handles, site)
			}
			return true
		})
	}
	return res, nil
}

// nilArgument reports whether the i-th argument of call is the literal nil, or missing.
func nilArgument(call *ast.CallExpr, i int) bool {
	if len(call.Args) <= i {
		return true
	}
	id, ok := call.Args[i].(*ast.Ident)
	return ok && id.Name == "nil"
}

// judgeACLWrites turns a scan into the problems to report. A registered writer whose code is gone,
// or whose count differs, is NOT a problem here: that is the job of judgeACLWritersAreAlive, so the
// guard can pass on a tree that does not hold a writer yet and fail the day one appears elsewhere.
func judgeACLWrites(res aclResult, writers []aclWriter) []string {
	var problems []string
	for _, s := range res.Bad {
		problems = append(problems, s.String()+": "+s.Bad+" (OC-87d, DEVDESK-984, N-W2)")
	}
	count := map[string]int{}
	for _, s := range res.Handles {
		fn := s.Call[strings.LastIndex(s.Call, ".")+1:]
		count[s.File+"\x00"+s.Func+"\x00"+fn]++
	}
	registered := map[string]aclWriter{}
	for _, w := range writers {
		registered[w.File+"\x00"+w.Func+"\x00"+w.Call] = w
	}
	for _, s := range res.Handles {
		fn := s.Call[strings.LastIndex(s.Call, ".")+1:]
		key := s.File + "\x00" + s.Func + "\x00" + fn
		w, ok := registered[key]
		if reserved := aclReserved[fn]; reserved != s.Func {
			problems = append(problems, s.String()+": "+fn+" is reserved to "+reserved+" (OC-87d, DEVDESK-984, N-W2)")
		}
		switch {
		case !ok:
			problems = append(problems, s.String()+": "+fn+" is called in a registered writer only (OC-87d, DEVDESK-984, N-W2)")
		case count[key] > w.Sites:
			problems = append(problems, fmt.Sprintf("%s: %s is called %d time(s) in %s %s, which is registered for %d", s, fn, count[key], w.File, w.Func, w.Sites))
		}
	}
	for _, w := range writers {
		if strings.TrimSpace(w.Reason) == "" {
			problems = append(problems, fmt.Sprintf("writer %s %s %s has no reason", w.File, w.Func, w.Call))
		}
	}
	sort.Strings(problems)
	return slices.Compact(problems)
}

// judgeACLWritersAreAlive is the other half: every registered writer is still there with the count
// it declares (an entry whose code is gone fails, like the other registers).
func judgeACLWritersAreAlive(res aclResult, writers []aclWriter) []string {
	var problems []string
	for _, w := range writers {
		n := 0
		for _, s := range res.Handles {
			if s.File == w.File && s.Func == w.Func && strings.HasSuffix(s.Call, "."+w.Call) {
				n++
			}
		}
		switch {
		case n == 0:
			problems = append(problems, fmt.Sprintf("the writer still exists but its code is gone: %s %s has no %s left; delete it from aclWriters", w.File, w.Func, w.Call))
		case n != w.Sites:
			problems = append(problems, fmt.Sprintf("writer %s %s covers %d %s site(s) but the function has %d", w.File, w.Func, w.Sites, w.Call, n))
		}
	}
	return problems
}

func scanACLScope(t *testing.T) aclResult {
	t.Helper()
	var all aclResult
	for name, src := range readScope(t, aclScope) {
		res, err := scanACLWrites(name, src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		all.Bad = append(all.Bad, res.Bad...)
		all.Handles = append(all.Handles, res.Handles...)
	}
	return all
}

// Guard N-W2 on the real module: no access list is changed through a path.
func TestNoACLIsChangedThroughAPath(t *testing.T) {
	for _, p := range judgeACLWrites(scanACLScope(t), aclWriters) {
		t.Error(p)
	}
}

// The guard fails when the detector goes blind or a writer disappears: the real tree holds the one
// SetSecurityInfo of secureCreated and the one CreateDirectory of createPrivateDir.
func TestACLGuardSeesTheRealSites(t *testing.T) {
	for _, p := range judgeACLWritersAreAlive(scanACLScope(t), aclWriters) {
		t.Error(p)
	}
}

func TestACLWritersAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, w := range aclWriters {
		key := w.File + " " + w.Func + " " + w.Call
		switch {
		case strings.TrimSpace(w.Reason) == "":
			t.Errorf("writer %s has no reason", key)
		case w.Sites < 1:
			t.Errorf("writer %s covers %d sites; delete it instead", key, w.Sites)
		case !strings.HasPrefix(w.File, aclScope+"/") || !strings.HasSuffix(w.File, ".go") || strings.HasSuffix(w.File, "_test.go"):
			t.Errorf("writer %s names %s, which the guard does not scan", key, w.File)
		case !slices.Contains(aclHandleCalls, w.Call):
			t.Errorf("writer %s names %s, which is not one of %v", key, w.Call, aclHandleCalls)
		case seen[key]:
			t.Errorf("writer %s is declared twice", key)
		}
		seen[key] = true
	}
	// The two writers are the two functions the story names, and nothing else.
	if got := len(aclWriters); got != 2 {
		t.Errorf("%d writers registered, want the two of OC-87d (secureCreated, createPrivateDir)", got)
	}
}

// ── The detector on sources ──────────────────────────────────────────────────

func TestACLDetectorOnSources(t *testing.T) {
	const (
		winFile  = "internal/kind/kubeconfig_private_windows.go"
		otherWin = "internal/kind/other_windows.go"
		unixFile = "internal/kind/kubeconfig_unix.go"
	)
	tests := []struct {
		name        string
		file        string
		src         string
		wantBad     int
		wantHandles int
	}{
		// ── forbidden anywhere in the scope
		{"os.Chmod in a unix file", unixFile, `package kind
import "os"
func f() { _ = os.Chmod("p", 0o600) }
`, 1, 0},
		{"os.Chmod in a Windows file", winFile, `package kind
import "os"
func f() { _ = os.Chmod("p", 0o600) }
`, 1, 0},
		{"SetNamedSecurityInfo", winFile, `package kind
import "golang.org/x/sys/windows"
func secureCreated() { _ = windows.SetNamedSecurityInfo("p", 1, 4, nil, nil, nil, nil) }
`, 1, 0},
		{"SetFileAttributes through windows", otherWin, `package kind
import "golang.org/x/sys/windows"
func f() { _ = windows.SetFileAttributes(nil, 0) }
`, 1, 0},
		{"SetFileAttributes through syscall", otherWin, `package kind
import "syscall"
func f() { _ = syscall.SetFileAttributes(nil, 0) }
`, 1, 0},
		{"SetFileSecurity", otherWin, `package kind
import "golang.org/x/sys/windows"
func f() { _ = windows.SetFileSecurity(nil, 4, nil) }
`, 1, 0},
		{"an aliased import is followed", otherWin, `package kind
import w "golang.org/x/sys/windows"
func f() { _ = w.SetNamedSecurityInfo("p", 1, 4, nil, nil, nil, nil) }
`, 1, 0},
		{"SetNamedSecurityInfo even in a registered function", winFile, `package kind
import "golang.org/x/sys/windows"
func createPrivateDir() { _ = windows.SetNamedSecurityInfo("p", 1, 4, nil, nil, nil, nil) }
`, 1, 0},

		// ── the handle calls are collected, to be judged against the writers
		{"SetSecurityInfo is collected", winFile, `package kind
import "golang.org/x/sys/windows"
func secureCreated() { _ = windows.SetSecurityInfo(0, 1, 4, nil, nil, nil, nil) }
`, 0, 1},
		{"CreateDirectory with its descriptor is collected", winFile, `package kind
import "golang.org/x/sys/windows"
func createPrivateDir() { _ = windows.CreateDirectory(nil, &windows.SecurityAttributes{}) }
`, 0, 1},
		{"CreateDirectory with a descriptor held in a variable", winFile, `package kind
import "golang.org/x/sys/windows"
func createPrivateDir() { sa := &windows.SecurityAttributes{}; _ = windows.CreateDirectory(nil, sa) }
`, 0, 1},
		{"SetKernelObjectSecurity is collected", winFile, `package kind
import "golang.org/x/sys/windows"
func secureCreated() { _ = windows.SetKernelObjectSecurity(0, 4, nil) }
`, 0, 1},
		{"NtSetSecurityObject is collected", winFile, `package kind
import "golang.org/x/sys/windows"
func secureCreated() { _ = windows.NtSetSecurityObject(0, 4, nil) }
`, 0, 1},
		{"SetKernelObjectSecurity in another function is collected", otherWin, `package kind
import "golang.org/x/sys/windows"
func other() { _ = windows.SetKernelObjectSecurity(0, 4, nil) }
`, 0, 1},
		{"CreateDirectoryEx with its descriptor is collected", winFile, `package kind
import "golang.org/x/sys/windows"
func createPrivateDir() { _ = windows.CreateDirectoryEx(nil, nil, &windows.SecurityAttributes{}) }
`, 0, 1},
		{"CreateDirectoryEx with nil attributes in createPrivateDir", winFile, `package kind
import "golang.org/x/sys/windows"
func createPrivateDir() { _ = windows.CreateDirectoryEx(nil, nil, nil) }
`, 1, 1},
		{"CreateDirectoryEx with no third argument", winFile, `package kind
import "golang.org/x/sys/windows"
func createPrivateDir() { _ = windows.CreateDirectoryEx(nil, nil) }
`, 1, 1},
		{"CreateDirectoryEx through syscall is followed", otherWin, `package kind
import "syscall"
func f() { _ = syscall.CreateDirectoryEx(nil, nil, nil) }
`, 0, 1},
		{"CreateDirectory with nil in createPrivateDir", winFile, `package kind
import "golang.org/x/sys/windows"
func createPrivateDir() { _ = windows.CreateDirectory(nil, nil) }
`, 1, 1},
		{"CreateDirectory with no second argument", winFile, `package kind
import "golang.org/x/sys/windows"
func createPrivateDir() { _ = windows.CreateDirectory(nil) }
`, 1, 1},
		{"a Windows file uses os.Mkdir", otherWin, `package kind
import "os"
func f() { _ = os.Mkdir("p", 0o700) }
`, 1, 0},
		{"a Windows file uses os.MkdirAll", otherWin, `package kind
import "os"
func f() { _ = os.MkdirAll("p", 0o700) }
`, 1, 0},
		{"a Windows file uses os.MkdirTemp", otherWin, `package kind
import "os"
func f() { _, _ = os.MkdirTemp("", "x") }
`, 1, 0},
		{"a Windows-only constraint is read", "internal/kind/layer.go", `//go:build windows

package kind
import "os"
func f() { _ = os.Mkdir("p", 0o700) }
`, 1, 0},

		// ── allowed
		{"os.Mkdir in a unix file", unixFile, `//go:build unix

package kind
import "os"
func createPrivateDir() { _ = os.Mkdir("p", 0o700) }
`, 0, 0},
		{"os.Mkdir in a file that builds on Windows and elsewhere", "internal/kind/kubeconfig_other.go", `//go:build !unix

package kind
import "os"
func f() { _ = os.Mkdir("p", 0o700) }
`, 0, 0},
		{"os.Mkdir in a file with no constraint", "internal/kind/x.go", `package kind
import "os"
func f() { _ = os.Mkdir("p", 0o700) }
`, 0, 0},
		{"a test file", "internal/kind/x_test.go", `package kind
import "os"
func f() { _ = os.Chmod("p", 0o600) }
`, 0, 0},
		{"a file outside the scope", "internal/docker/x.go", `package docker
import "os"
func f() { _ = os.Chmod("p", 0o600) }
`, 0, 0},
		{"a method named SetSecurityInfo on a local value is not the package", otherWin, `package kind
type t struct{}
func (t) SetSecurityInfo() {}
func f(x t) { x.SetSecurityInfo() }
`, 0, 0},
		{"os.Chmod when os is not imported (a local name)", unixFile, `package kind
func f(os fake) { os.Chmod("p") }
`, 0, 0},
		{"the unix file layer reads and changes by descriptor", unixFile, `//go:build unix

package kind
import "os"
func secureCreated() { f, _ := os.OpenFile("p", os.O_RDONLY, 0); _ = f.Chmod(0o600) }
`, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := scanACLWrites(tt.file, []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Bad) != tt.wantBad || len(res.Handles) != tt.wantHandles {
				t.Errorf("bad = %d %v, handles = %d %v; want %d, %d", len(res.Bad), res.Bad, len(res.Handles), res.Handles, tt.wantBad, tt.wantHandles)
			}
		})
	}
}

func TestACLJudgement(t *testing.T) {
	const file = "internal/kind/kubeconfig_private_windows.go"
	scan := func(t *testing.T, src string) aclResult {
		t.Helper()
		res, err := scanACLWrites(file, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	const both = `package kind
import "golang.org/x/sys/windows"
func secureCreated() { _ = windows.SetSecurityInfo(0, 1, 4, nil, nil, nil, nil) }
func createPrivateDir() { _ = windows.CreateDirectory(nil, &windows.SecurityAttributes{}) }
`
	writers := []aclWriter{
		{File: file, Func: "secureCreated", Call: "SetSecurityInfo", Sites: 1, Reason: "r"},
		{File: file, Func: "createPrivateDir", Call: "CreateDirectory", Sites: 1, Reason: "r"},
	}
	t.Run("both writers registered, both present", func(t *testing.T) {
		res := scan(t, both)
		if got := judgeACLWrites(res, writers); len(got) != 0 {
			t.Errorf("problems = %q, want none", got)
		}
		if got := judgeACLWritersAreAlive(res, writers); len(got) != 0 {
			t.Errorf("alive problems = %q, want none", got)
		}
	})
	tests := []struct {
		name     string
		src      string
		writers  []aclWriter
		contains string
		alive    bool // judged by judgeACLWritersAreAlive instead of judgeACLWrites
	}{
		{"SetSecurityInfo in another function", `package kind
import "golang.org/x/sys/windows"
func other() { _ = windows.SetSecurityInfo(0, 1, 4, nil, nil, nil, nil) }
`, writers, "SetSecurityInfo is called in a registered writer only", false},
		{"CreateDirectory in the function of the other writer", `package kind
import "golang.org/x/sys/windows"
func secureCreated() { _ = windows.CreateDirectory(nil, &windows.SecurityAttributes{}) }
`, writers, "CreateDirectory is called in a registered writer only", false},
		{"a second SetSecurityInfo in the writer", `package kind
import "golang.org/x/sys/windows"
func secureCreated() { _ = windows.SetSecurityInfo(0, 1, 4, nil, nil, nil, nil); _ = windows.SetSecurityInfo(0, 1, 4, nil, nil, nil, nil) }
`, writers, "registered for 1", false},
		{"SetKernelObjectSecurity in secureCreated, which is not registered for it", `package kind
import "golang.org/x/sys/windows"
func secureCreated() { _ = windows.SetKernelObjectSecurity(0, 4, nil) }
`, writers, "SetKernelObjectSecurity is called in a registered writer only", false},
		{"NtSetSecurityObject in another function", `package kind
import "golang.org/x/sys/windows"
func other() { _ = windows.NtSetSecurityObject(0, 4, nil) }
`, writers, "NtSetSecurityObject is reserved to secureCreated", false},
		{"CreateDirectoryEx in createPrivateDir, which is not registered for it", `package kind
import "golang.org/x/sys/windows"
func createPrivateDir() { _ = windows.CreateDirectoryEx(nil, nil, &windows.SecurityAttributes{}) }
`, writers, "CreateDirectoryEx is called in a registered writer only", false},
		{"CreateDirectory moved to the other writer's function, even registered there", `package kind
import "golang.org/x/sys/windows"
func secureCreated() { _ = windows.CreateDirectory(nil, &windows.SecurityAttributes{}) }
`, []aclWriter{{File: file, Func: "secureCreated", Call: "CreateDirectory", Sites: 1, Reason: "r"}}, "CreateDirectory is reserved to createPrivateDir", false},
		{"a writer without a reason", both, []aclWriter{{File: file, Func: "secureCreated", Call: "SetSecurityInfo", Sites: 1}}, "has no reason", false},
		{"a writer whose code is gone", `package kind
func secureCreated() {}
`, writers[:1], "its code is gone", true},
		{"a writer whose count is wrong", both, []aclWriter{{File: file, Func: "secureCreated", Call: "SetSecurityInfo", Sites: 2, Reason: "r"}}, "covers 2 SetSecurityInfo site(s) but the function has 1", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := scan(t, tt.src)
			judge := judgeACLWrites
			if tt.alive {
				judge = judgeACLWritersAreAlive
			}
			if got := strings.Join(judge(res, tt.writers), "\n"); !strings.Contains(got, tt.contains) {
				t.Errorf("problems %q do not contain %q", got, tt.contains)
			}
		})
	}
}
