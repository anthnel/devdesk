package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// OC-87c (DEVDESK-983), guard N-W1: no handle of the Windows file layer holds a right to the data
// of an object. DevDesk never reads the dedicated kubeconfig, whose content is the cluster
// administrator's client key (D194): the layer that judges it opens an object to read its
// attributes and its security descriptor, to set the delete disposition, and to nothing else.
//
// A static test in the vein of G4, G6 and N1. It reads the non-test .go files of the scopes
// (internal/kind, the home of the file layer, and, since OC-87g, internal/docker, which holds the
// one other Windows reading: the final path of a bind source, opened for its attributes alone, and, since GG-26c,
// internal/fileinuse, the probe that says whether a file is held by another program: DELETE and FILE_READ_ATTRIBUTES,
// never a right to the data, and, since DEVDESK-1059, internal/gitread, the stamp of a path of the work tree:
// FILE_READ_ATTRIBUTES alone) with go/parser, whatever their build constraint (so it runs in the Linux CI and sees the
// `_windows.go` files), and fails, with file, line and function, on:
//
//   - a raw open of the file system (windows.CreateFile, CreateFile2, NtCreateFile, NtOpenFile,
//     ReOpenFile, and the same names under syscall) outside the registered openers, or whose
//     access argument is not the access parameter of an access-taking function: the access word
//     must come from one place the guard can follow;
//   - a call of an access-taking function (openObject, openDedicated, bindFinalPath) whose access argument does
//     not fold to a constant made of READ_CONTROL, FILE_READ_ATTRIBUTES, WRITE_DAC, DELETE and
//     SYNCHRONIZE alone. A word the guard cannot fold (windows.GENERIC_READ, a variable) fails: it
//     cannot be proven. So GENERIC_*, MAXIMUM_ALLOWED, FILE_READ_DATA / FILE_LIST_DIRECTORY,
//     FILE_WRITE_DATA, FILE_APPEND_DATA, FILE_EXECUTE and the others are refused by being outside
//     the list, not by being named in a deny list;
//   - in a file of the Windows layer, any call that opens or reads a file or reaches the system
//     around the guarded open: os.Open, OpenFile, Create, ReadFile, WriteFile, CreateTemp, NewFile;
//     windows.Open, ReadFile, WriteFile and syscall.Open, ReadFile, WriteFile; any Syscall,
//     Syscall6, Syscall9, Syscall12, Syscall15 or SyscallN; and any load of a library or of a
//     procedure (NewProc, NewLazyDLL, NewLazySystemDLL, LoadDLL, MustLoadDLL, LoadLibrary): the layer
//     has no use for a handle to data, and a raw system call would open one out of the guard's
//     sight. The Windows layer is a file that only builds on Windows: its `//go:build` line is
//     true for GOOS=windows and false for every other GOOS (so `windows && amd64` is one and
//     `!unix` is not), or its name ends in `_windows.go`, which the build rules make Windows-only
//     too.
//
// What is allowed, on purpose: the registered opener (a debt register like launchExceptions: key =
// file + function, Sites exact, a reason), a _test.go file, any file outside internal/kind and
// the os calls of the unix file layer; the guard says nothing of a package outside its scopes.
//
// Limits, stated and not hidden: a call through a function value or a method value is not seen
// (NewProc is refused by name on any receiver, but `proc.Call` is not: a Proc cannot be had
// without NewProc or a library loader, both refused); a Windows-only file is read by its
// `//go:build` line or its name, not by a `// +build` line;
// an opener written in a package that is not a scope is not seen (a new one is added to the list
// below); a constant of another package, or one computed by a function, is unfoldable and
// therefore refused; the guard does not know what the system does with a mask, only which words
// DevDesk may pass; the share mode and the flags are the unit tests' (TestOpenFlagsAndShareModes).

// accessAllowed is what a handle of the file layer may ask for, spelled by the guard and not read
// from the code under test: READ_CONTROL, FILE_READ_ATTRIBUTES, WRITE_DAC, DELETE, SYNCHRONIZE.
const accessAllowed uint64 = 0x00020000 | 0x0080 | 0x00040000 | 0x00010000 | 0x00100000

// windowsAccessScopes are the packages whose non-test files the guard reads. The constants a
// mask folds from are those of the same scope.
var windowsAccessScopes = []string{"internal/kind", "internal/docker", "internal/fileinuse", "internal/gitread"}

// scopeOf returns the scope a slash path belongs to, "" when it is in none.
func scopeOf(name string) string {
	for _, scope := range windowsAccessScopes {
		if strings.HasPrefix(name, scope+"/") {
			return scope
		}
	}
	return ""
}

// accessTakers are the functions of the file layer whose parameter at Param is an access mask. The
// first is the one place a handle is opened in internal/kind; the second passes its parameter on; the
// third is the one place a handle is opened in internal/docker; the fourth is the one place a handle is opened in
// internal/fileinuse (GG-26c, DEVDESK-928): the probe of a file another program holds, DELETE and FILE_READ_ATTRIBUTES.
var accessTakers = []accessTaker{
	{Name: "openObject", Param: 1},
	{Name: "openDedicated", Param: 1},
	{Name: "bindFinalPath", Param: 1}, // internal/docker: the final path of a bind source, attributes only
	{Name: "openForProbe", Param: 1},  // internal/fileinuse: is the file held by another program, attributes and delete only
	{Name: "openForStamp", Param: 1},  // internal/gitread: the stamp of a path of the work tree, attributes only (DEVDESK-1059)
}

type accessTaker struct {
	Name  string
	Param int
}

// rawOpener is a function that may call the file system's open directly, and why. Same rules as
// launchException: keyed by file and function, Sites is the exact count, an entry whose code is gone
// fails.
type rawOpener struct {
	File   string
	Func   string
	Sites  int
	Reason string
}

var rawOpeners = []rawOpener{
	{File: "internal/kind/kubeconfig_windows.go", Func: "openObject", Sites: 1,
		Reason: "the one open of the Windows file layer: it refuses a mask outside handleRightsAllowed and every caller's mask is read by this guard"},
	{File: "internal/docker/launch_mounts_resolve_windows.go", Func: "bindFinalPath", Sites: 1,
		Reason: "the one open of the bind-source reading (OC-87g): it opens a path to ask the system for its final path, and its one caller passes FILE_READ_ATTRIBUTES alone, which this guard folds"},
	{File: "internal/fileinuse/fileinuse_windows.go", Func: "openForProbe", Sites: 1,
		Reason: "the one open of the probe of a file another program holds (GG-26c, DEVDESK-928): it opens a file to see whether the system refuses it with a sharing violation, its one caller passes DELETE and FILE_READ_ATTRIBUTES, which this guard folds, and the handle is closed at once, nothing is read"},
	{File: "internal/gitread/fstat_windows.go", Func: "openForStamp", Sites: 1,
		Reason: "the one open of the stamp of a path of the work tree on Windows (DEVDESK-1059): the file identifier and the change time `lstat` lacks there; its one caller passes FILE_READ_ATTRIBUTES alone, which this guard folds, a link is opened as itself, and the handle is closed before the stamp returns, nothing is read"},
}

// rawOpenNames are the names that open a handle, under the windows and syscall packages.
var rawOpenNames = []string{"CreateFile", "CreateFile2", "NtCreateFile", "NtOpenFile", "ReOpenFile"}

// rawSyscallNames are the system-call entry points of syscall and x/sys/windows.
var rawSyscallNames = []string{"Syscall", "Syscall6", "Syscall9", "Syscall12", "Syscall15", "SyscallN"}

// libraryNames load a library or a procedure to call outside the typed wrappers.
var libraryNames = []string{"NewLazyDLL", "NewLazySystemDLL", "LoadDLL", "MustLoadDLL", "LoadLibrary", "LoadLibraryEx"}

// systemNames are what syscall and x/sys/windows offer to open, read or call around the guarded open.
var systemNames = slices.Concat([]string{"Open", "ReadFile", "WriteFile"}, rawSyscallNames, libraryNames)

// dataOpenNames are the calls the Windows layer has no use for, by package.
var dataOpenNames = map[string][]string{
	"os":                       {"Open", "OpenFile", "Create", "ReadFile", "WriteFile", "CreateTemp", "NewFile"},
	"syscall":                  systemNames,
	"golang.org/x/sys/windows": systemNames,
}

// goosValues are the operating systems a file is evaluated for to tell whether it builds on Windows
// alone; the value says whether the GOOS carries the `unix` build tag.
var goosValues = map[string]bool{
	"linux": true, "darwin": true, "freebsd": true, "openbsd": true, "netbsd": true, "dragonfly": true,
	"solaris": true, "illumos": true, "aix": true, "android": true, "ios": true,
	"plan9": false, "js": false, "wasip1": false,
}

// buildsOn evaluates a constraint for one GOOS: that GOOS is true, the `unix` tag is true for the unix
// ones, every other operating system is false and any other tag (an architecture, cgo, a release) is
// true, so `windows && amd64` is read as "windows".
func buildsOn(expr constraint.Expr, goos string) bool {
	return expr.Eval(func(tag string) bool {
		if tag == "windows" || tag == "unix" {
			return tag == goos || (tag == "unix" && goosValues[goos])
		}
		if _, isOS := goosValues[tag]; isOS {
			return tag == goos
		}
		return true
	})
}

// windowsOnly reports whether a file builds on Windows and on no other GOOS: its `//go:build`
// constraint is true for windows and false for each other GOOS, or its name ends in `_windows.go`.
func windowsOnly(name string, f *ast.File) bool {
	if strings.HasSuffix(name, "_windows.go") {
		return true
	}
	for _, group := range f.Comments {
		if group.Pos() >= f.Package {
			break
		}
		for _, c := range group.List {
			if !constraint.IsGoBuild(c.Text) {
				continue
			}
			expr, err := constraint.Parse(c.Text)
			if err != nil {
				return false
			}
			if !buildsOn(expr, "windows") {
				return false
			}
			for goos := range goosValues {
				if buildsOn(expr, goos) {
					return false
				}
			}
			return true
		}
	}
	return false
}

type accessSite struct {
	File string
	Line int
	Func string
	What string
}

func (s accessSite) String() string {
	return fmt.Sprintf("%s:%d: %s (in %s)", s.File, s.Line, s.What, s.Func)
}

type accessResult struct {
	Raw     []accessSite // raw opens, judged against rawOpeners
	Bad     []accessSite // a site that fails on its own
	Checked int          // calls of an access-taker whose mask folded and was accepted
}

// constExprs are the package-level constants of the scope, by name.
type constExprs map[string]ast.Expr

func collectConsts(fset *token.FileSet, files map[string][]byte) (constExprs, error) {
	out := constExprs{}
	for name, src := range files {
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				if len(vs.Names) != len(vs.Values) {
					continue // an implicit repetition (iota): not used for masks
				}
				for i, n := range vs.Names {
					out[n.Name] = vs.Values[i]
				}
			}
		}
	}
	return out, nil
}

// fold evaluates an integer constant expression made of literals, constants of the scope, the
// operators | & &^ + << and conversions to a named type.
func (c constExprs) fold(e ast.Expr, depth int) (uint64, bool) {
	if depth > 32 {
		return 0, false
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return c.fold(e.X, depth+1)
	case *ast.BasicLit:
		if e.Kind != token.INT {
			return 0, false
		}
		v, err := strconv.ParseUint(e.Value, 0, 64)
		return v, err == nil
	case *ast.Ident:
		def, ok := c[e.Name]
		if !ok {
			return 0, false
		}
		return c.fold(def, depth+1)
	case *ast.CallExpr:
		if _, ok := e.Fun.(*ast.Ident); ok && len(e.Args) == 1 { // uint32(x)
			return c.fold(e.Args[0], depth+1)
		}
	case *ast.BinaryExpr:
		x, okx := c.fold(e.X, depth+1)
		y, oky := c.fold(e.Y, depth+1)
		if !okx || !oky {
			return 0, false
		}
		switch e.Op {
		case token.OR:
			return x | y, true
		case token.AND:
			return x & y, true
		case token.AND_NOT:
			return x &^ y, true
		case token.ADD:
			return x + y, true
		case token.SHL:
			return x << y, true
		}
	}
	return 0, false
}

// paramName is the name of the parameter at index i of a function.
func paramName(fn *ast.FuncDecl, i int) string {
	n := 0
	for _, field := range fn.Type.Params.List {
		for _, id := range field.Names {
			if n == i {
				return id.Name
			}
			n++
		}
		if len(field.Names) == 0 {
			n++
		}
	}
	return ""
}

func takerOf(name string) (accessTaker, bool) {
	for _, t := range accessTakers {
		if t.Name == name {
			return t, true
		}
	}
	return accessTaker{}, false
}

// scanWindowsAccess parses src as the file name (a slash path from the module root). A file outside
// the scope or a _test.go file has no site.
func scanWindowsAccess(name string, src []byte, consts constExprs) (accessResult, error) {
	var res accessResult
	if scopeOf(name) == "" || strings.HasSuffix(name, "_test.go") {
		return res, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return res, err
	}
	windowsLayer := windowsOnly(name, f)
	pkgs := map[string]string{} // local name -> import path, for the packages the guard reads
	for _, path := range []string{"os", "syscall", "golang.org/x/sys/windows"} {
		def := path[strings.LastIndex(path, "/")+1:]
		if n := importName(f, path, def); n != "" {
			pkgs[n] = path
		}
	}
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		fn, _ := decl.(*ast.FuncDecl)
		ownParam := ""
		if fn != nil {
			if t, ok := takerOf(fn.Name.Name); ok && fn.Recv == nil {
				ownParam = paramName(fn, t.Param)
			}
		}
		site := func(pos token.Pos, what string) accessSite {
			return accessSite{File: name, Line: fset.Position(pos).Line, Func: label, What: what}
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.SelectorExpr:
				if windowsLayer && fun.Sel.Name == "NewProc" {
					res.Bad = append(res.Bad, site(call.Pos(), "NewProc loads a procedure to call outside the guarded open: the Windows layer uses the typed wrappers"))
					return true
				}
				recv, ok := fun.X.(*ast.Ident)
				if !ok {
					return true
				}
				path := pkgs[recv.Name]
				switch {
				case (path == "syscall" || path == "golang.org/x/sys/windows") && slices.Contains(rawOpenNames, fun.Sel.Name):
					res.Raw = append(res.Raw, site(call.Pos(), "a raw open of the file system: "+recv.Name+"."+fun.Sel.Name))
					if len(call.Args) < 2 {
						res.Bad = append(res.Bad, site(call.Pos(), "a raw open with no access argument"))
					} else if id, ok := call.Args[1].(*ast.Ident); !ok || ownParam == "" || id.Name != ownParam {
						res.Bad = append(res.Bad, site(call.Pos(), "the access of a raw open must be the access parameter of an access-taking function, so every mask is read at its callers"))
					}
				case windowsLayer && slices.Contains(dataOpenNames[path], fun.Sel.Name):
					res.Bad = append(res.Bad, site(call.Pos(), "a call that opens or reads a file by data, or a raw system call ("+recv.Name+"."+fun.Sel.Name+"): the Windows layer never reads"))
				}
			case *ast.Ident:
				t, ok := takerOf(fun.Name)
				if !ok {
					return true
				}
				if len(call.Args) <= t.Param {
					res.Bad = append(res.Bad, site(call.Pos(), "a call of "+fun.Name+" with no access argument"))
					return true
				}
				arg := call.Args[t.Param]
				if id, ok := arg.(*ast.Ident); ok && ownParam != "" && id.Name == ownParam {
					return true // passed on: the callers of this function are judged
				}
				mask, ok := consts.fold(arg, 0)
				switch {
				case !ok:
					res.Bad = append(res.Bad, site(arg.Pos(), "the access mask passed to "+fun.Name+" cannot be folded to a constant: it cannot be proven to hold no right to data"))
				case mask&^accessAllowed != 0:
					res.Bad = append(res.Bad, site(arg.Pos(), fmt.Sprintf("the access mask passed to %s is %#x: %#x is outside READ_CONTROL, FILE_READ_ATTRIBUTES, WRITE_DAC, DELETE and SYNCHRONIZE", fun.Name, mask, mask&^accessAllowed)))
				default:
					res.Checked++
				}
			}
			return true
		})
	}
	return res, nil
}

// judgeWindowsAccess turns a scan into the problems to report.
func judgeWindowsAccess(res accessResult, openers []rawOpener) []string {
	var problems []string
	for _, s := range res.Bad {
		problems = append(problems, s.String()+" (OC-87c, DEVDESK-983, N-W1)")
	}
	byFunc := map[string][]accessSite{}
	for _, s := range res.Raw {
		byFunc[s.File+"\x00"+s.Func] = append(byFunc[s.File+"\x00"+s.Func], s)
	}
	covered := map[string]bool{}
	for _, e := range openers {
		key := e.File + "\x00" + e.Func
		covered[key] = true
		switch sites := byFunc[key]; {
		case strings.TrimSpace(e.Reason) == "":
			problems = append(problems, fmt.Sprintf("opener %s %s has no reason", e.File, e.Func))
		case len(sites) == 0:
			problems = append(problems, fmt.Sprintf("the opener still exists but its code is gone: %s %s has no raw open left; delete it from rawOpeners", e.File, e.Func))
		case len(sites) != e.Sites:
			problems = append(problems, fmt.Sprintf("opener %s %s covers %d site(s) but the function has %d", e.File, e.Func, e.Sites, len(sites)))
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
			problems = append(problems, s.String()+": a handle is opened in a registered opener only (OC-87c, DEVDESK-983, N-W1)")
		}
	}
	return problems
}

// ── The module ───────────────────────────────────────────────────────────────

// readScope reads the non-test .go files of one scope, by slash path from the module root.
func readScope(t *testing.T, scope string) map[string][]byte {
	t.Helper()
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, filepath.FromSlash(scope))
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[scope+"/"+e.Name()] = src
	}
	return files
}

// scanWindowsScope scans every scope, each against its own constants; it returns the merged
// result and the constants of each scope.
func scanWindowsScope(t *testing.T) (accessResult, map[string]constExprs) {
	t.Helper()
	var all accessResult
	allConsts := map[string]constExprs{}
	for _, scope := range windowsAccessScopes {
		files := readScope(t, scope)
		consts, err := collectConsts(token.NewFileSet(), files)
		if err != nil {
			t.Fatal(err)
		}
		allConsts[scope] = consts
		for name, src := range files {
			res, err := scanWindowsAccess(name, src, consts)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			all.Raw = append(all.Raw, res.Raw...)
			all.Bad = append(all.Bad, res.Bad...)
			all.Checked += res.Checked
		}
	}
	return all, allConsts
}

// Guard N-W1 on the real module: no handle of the Windows layer carries a right to data.
func TestNoHandleOfTheWindowsLayerCarriesADataRight(t *testing.T) {
	res, _ := scanWindowsScope(t)
	for _, p := range judgeWindowsAccess(res, rawOpeners) {
		t.Error(p)
	}
}

// The guard fails when the detector goes blind: the real tree holds the one opener and the callers
// whose masks it folds.
func TestWindowsAccessGuardSeesTheRealSites(t *testing.T) {
	res, _ := scanWindowsScope(t)
	if len(res.Raw) != 4 {
		t.Errorf("raw opens seen = %d (%v), want the one of openObject (internal/kind), the one of bindFinalPath (internal/docker), the one of openForProbe (internal/fileinuse) and the one of openForStamp (internal/gitread)", len(res.Raw), res.Raw)
	}
	// Seven in internal/kind (judge a directory, hold ~\.kube twice (opened again after createPrivateDir), judge
	// the file, remove it, the read-back of the directory createPrivateDir makes, the handle secureCreated
	// protects through), the one of bindFinalPath, the one of the probe of a file in use (GG-26c) and the one of the stamp
	// of a path (DEVDESK-1059).
	if res.Checked < 10 {
		t.Errorf("masks folded and accepted = %d, want at least the seven callers of the Windows layer, the one of bindFinalPath, the one of the file-in-use probe and the one of the stamp", res.Checked)
	}
}

// The words the unit tests call safe are the words the guard allows, and the rights a handle may
// carry are the guard's list: one is not looser than the other.
func TestTheDeclaredAccessWordsAreWithinTheGuardsList(t *testing.T) {
	_, allConsts := scanWindowsScope(t)
	consts := allConsts["internal/kind"]
	for _, name := range []string{"accessJudge", "accessHold", "accessSecure", "accessRemove", "handleRightsAllowed"} {
		mask, ok := consts.fold(&ast.Ident{Name: name}, 0)
		if !ok {
			t.Errorf("%s cannot be folded: the guard cannot read it", name)
			continue
		}
		if mask&^accessAllowed != 0 {
			t.Errorf("%s = %#x holds %#x outside the rights a handle may carry", name, mask, mask&^accessAllowed)
		}
	}
	if mask, _ := consts.fold(&ast.Ident{Name: "handleRightsAllowed"}, 0); mask != accessAllowed {
		t.Errorf("handleRightsAllowed = %#x, the guard's list is %#x: keep them equal", mask, accessAllowed)
	}
	// The bind-source reading asks for the attributes of a path and nothing else.
	if mask, ok := allConsts["internal/docker"].fold(&ast.Ident{Name: "attributesOnly"}, 0); !ok || mask != 0x0080 {
		t.Errorf("internal/docker attributesOnly = %#x (folded %v), want FILE_READ_ATTRIBUTES (0x80) alone", mask, ok)
	}
	// The probe of a file another program holds asks to delete the file (the right whose request the system refuses
	// while another handle shares no DELETE: that refusal is the proof) and to read its attributes, and nothing else:
	// no right to the data, so that it can be asked about a file DevDesk has no right to read (GG-26c, DEVDESK-928).
	const probeWant uint64 = 0x00010000 | 0x0080 // DELETE | FILE_READ_ATTRIBUTES
	mask, ok := allConsts["internal/fileinuse"].fold(&ast.Ident{Name: "probeAccess"}, 0)
	switch {
	case !ok:
		t.Error("internal/fileinuse probeAccess cannot be folded: the guard cannot read it")
	case mask&^accessAllowed != 0:
		t.Errorf("internal/fileinuse probeAccess = %#x holds %#x outside the rights a handle may carry", mask, mask&^accessAllowed)
	case mask != probeWant:
		t.Errorf("internal/fileinuse probeAccess = %#x, want DELETE|FILE_READ_ATTRIBUTES = %#x exactly (the proof needs DELETE, and nothing else is asked)", mask, probeWant)
	}
	// The stamp of a path of the work tree reads its attributes and nothing else (DEVDESK-1059).
	if mask, ok := allConsts["internal/gitread"].fold(&ast.Ident{Name: "stampAccess"}, 0); !ok || mask != 0x0080 {
		t.Errorf("internal/gitread stampAccess = %#x (folded %v), want FILE_READ_ATTRIBUTES (0x80) alone", mask, ok)
	}
}

// GG-26c (DEVDESK-928): the probe of a file in use is a scope of the guard, and the one handle it opens is the
// registered opener: a second open there, or an open outside the registered function, fails the guard like it does
// in internal/kind. The scope is read from the real directory, so a package that goes missing, or an opener that
// moves, is a failure of this test and not a silence.
func TestTheFileInUseProbeIsInTheScopeAndHasOneOpener(t *testing.T) {
	if scopeOf("internal/fileinuse/fileinuse_windows.go") != "internal/fileinuse" {
		t.Fatal("internal/fileinuse is not a scope of guard N-W1")
	}
	files := readScope(t, "internal/fileinuse")
	if _, ok := files["internal/fileinuse/fileinuse_windows.go"]; !ok {
		t.Fatalf("internal/fileinuse has no fileinuse_windows.go among %v", mapKeys(files))
	}
	consts, err := collectConsts(token.NewFileSet(), files)
	if err != nil {
		t.Fatal(err)
	}
	var raw, checked int
	for name, src := range files {
		res, err := scanWindowsAccess(name, src, consts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, bad := range res.Bad {
			t.Errorf("%s (GG-26c, N-W1)", bad)
		}
		for _, site := range res.Raw {
			raw++
			if site.File != "internal/fileinuse/fileinuse_windows.go" || site.Func != "openForProbe" {
				t.Errorf("%s: a handle is opened outside openForProbe", site)
			}
		}
		checked += res.Checked
	}
	if raw != 1 {
		t.Errorf("internal/fileinuse opens %d handles, want the one of openForProbe", raw)
	}
	if checked < 1 {
		t.Errorf("no call of openForProbe with a folded mask in internal/fileinuse: the probe's caller is not seen")
	}
	if !slices.ContainsFunc(accessTakers, func(a accessTaker) bool { return a.Name == "openForProbe" && a.Param == 1 }) {
		t.Error("openForProbe must be an access-taker of the guard, its access at the parameter 1")
	}
}

func mapKeys(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func TestRawOpenersAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range rawOpeners {
		key := e.File + " " + e.Func
		switch {
		case strings.TrimSpace(e.Reason) == "":
			t.Errorf("opener %s has no reason", key)
		case e.Sites < 1:
			t.Errorf("opener %s covers %d sites; delete it instead", key, e.Sites)
		case scopeOf(e.File) == "" || !strings.HasSuffix(e.File, ".go") || strings.HasSuffix(e.File, "_test.go"):
			t.Errorf("opener %s names %s, which the guard does not scan", key, e.File)
		case seen[key]:
			t.Errorf("opener %s is declared twice", key)
		}
		seen[key] = true
	}
	if !slices.ContainsFunc(accessTakers, func(a accessTaker) bool { return a.Name == "openObject" }) {
		t.Error("openObject must be an access-taker of the guard")
	}
}

// ── The detector on sources ──────────────────────────────────────────────────

const testConsts = `package kind
const (
	rightDelete uint32 = 0x00010000
	rightReadControl uint32 = 0x00020000
	rightWriteDAC uint32 = 0x00040000
	rightSynchronize uint32 = 0x00100000
	fileReadAttributes uint32 = 0x0080
	fileReadData uint32 = 0x0001
	fileWriteData uint32 = 0x0002
	maskMaximumAllowed uint32 = 0x02000000
	maskGenericRead uint32 = 0x80000000
	accessJudge = rightReadControl | fileReadAttributes
	accessSecure = accessJudge | rightWriteDAC
	accessData  = accessJudge | fileReadData
	accessWider = rightReadControl | maskGenericRead
)
`

func testConstExprs(t *testing.T) constExprs {
	t.Helper()
	c, err := collectConsts(token.NewFileSet(), map[string][]byte{"internal/kind/c.go": []byte(testConsts)})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestWindowsAccessDetectorOnSources(t *testing.T) {
	const win = "internal/kind/x_windows.go"
	const dockerWin = "internal/docker/x_windows.go"
	const probeWin = "internal/fileinuse/x_windows.go"
	tests := []struct {
		name    string
		file    string
		src     string
		wantBad int
		wantRaw int
		checked int
	}{
		// ── allowed
		{"a safe mask folded from constants", win, `package kind
func f() { _, _ = openObject("p", accessJudge, 7, false) }
`, 0, 0, 1},
		{"a mask written as an expression of safe constants", win, `package kind
func f() { _, _ = openObject("p", rightDelete|fileReadAttributes|rightReadControl, 7, false) }
`, 0, 0, 1},
		// OC-87d: secureCreated opens its handle with WRITE_DAC to protect the DACL. The right is in the
		// list (it changes the access list, not the data); a data right next to it is still refused.
		{"the handle of secureCreated: READ_CONTROL, FILE_READ_ATTRIBUTES and WRITE_DAC", win, `package kind
func f() { _, _ = openDedicated("p", accessSecure, 7) }
`, 0, 0, 1},
		{"WRITE_DAC written as an expression", win, `package kind
func f() { _, _ = openObject("p", rightReadControl|fileReadAttributes|rightWriteDAC, 7, false) }
`, 0, 0, 1},
		{"WRITE_DAC with a right to read the data", win, `package kind
func f() { _, _ = openDedicated("p", accessSecure|fileReadData, 7) }
`, 1, 0, 0},
		{"WRITE_DAC with a right to write the data", win, `package kind
func f() { _, _ = openObject("p", rightWriteDAC|fileWriteData, 7, false) }
`, 1, 0, 0},
		{"WRITE_DAC with a generic right", win, `package kind
func f() { _, _ = openObject("p", rightWriteDAC|maskGenericRead, 7, false) }
`, 1, 0, 0},
		{"the access parameter passed on by an access-taker", win, `package kind
func openDedicated(path string, access, share uint32) { _, _ = openObject(path, access, share, false) }
`, 0, 0, 0},
		{"the registered opener", win, `package kind
import "golang.org/x/sys/windows"
func openObject(path string, access, share uint32, dir bool) { _, _ = windows.CreateFile(nil, access, share, nil, 3, 0, 0) }
`, 0, 1, 0},
		{"os.OpenFile in a file that is not the Windows layer", "internal/kind/kubeconfig_unix.go", `package kind
import "os"
func f() { _, _ = os.OpenFile("p", os.O_RDONLY, 0) }
`, 0, 0, 0},
		{"a _test.go file", "internal/kind/x_test.go", `package kind
import "golang.org/x/sys/windows"
func f() { _, _ = windows.CreateFile(nil, 0x80000000, 7, nil, 3, 0, 0) }
`, 0, 0, 0},
		{"a file outside the scopes", "internal/scan/x_windows.go", `package scan
import "os"
func f() { _, _ = os.Open("p") }
`, 0, 0, 0},
		{"bindFinalPath with a safe mask", dockerWin, `package docker
func f() { _, _ = bindFinalPath("p", fileReadAttributes) }
`, 0, 0, 1},
		{"the registered opener of internal/docker", dockerWin, `package docker
import "golang.org/x/sys/windows"
func bindFinalPath(path string, access uint32) { _, _ = windows.CreateFile(nil, access, 7, nil, 3, 0, 0) }
`, 0, 1, 0},
		{"a docker file that is not the Windows layer may use os", "internal/docker/launch.go", `package docker
import "os"
func f() { _, _ = os.Open("p") }
`, 0, 0, 0},
		{"bindFinalPath with a data right", dockerWin, `package docker
func f() { _, _ = bindFinalPath("p", accessData) }
`, 1, 0, 0},
		{"bindFinalPath with GENERIC_READ", dockerWin, `package docker
import "golang.org/x/sys/windows"
func f() { _, _ = bindFinalPath("p", windows.GENERIC_READ) }
`, 1, 0, 0},
		{"a raw open of the Windows layer of internal/docker with a literal access", dockerWin, `package docker
import "golang.org/x/sys/windows"
func f() { _, _ = windows.CreateFile(nil, 0x80, 7, nil, 3, 0, 0) }
`, 1, 1, 0},
		{"os.Open in the Windows layer of internal/docker", dockerWin, `package docker
import "os"
func f() { _, _ = os.Open("p") }
`, 1, 0, 0},

		// ── the probe of a file in use (GG-26c)
		{"openForProbe with DELETE and FILE_READ_ATTRIBUTES", probeWin, `package fileinuse
func f() { _, _ = openForProbe("p", rightDelete|fileReadAttributes) }
`, 0, 0, 1},
		{"the registered opener of internal/fileinuse", probeWin, `package fileinuse
import "golang.org/x/sys/windows"
func openForProbe(path string, access uint32) { _, _ = windows.CreateFile(nil, access, 7, nil, 3, 0, 0) }
`, 0, 1, 0},
		{"openForProbe with a right to read the data", probeWin, `package fileinuse
func f() { _, _ = openForProbe("p", accessData) }
`, 1, 0, 0},
		{"openForProbe with a right to write the data", probeWin, `package fileinuse
func f() { _, _ = openForProbe("p", rightDelete|fileWriteData) }
`, 1, 0, 0},
		{"openForProbe with GENERIC_READ", probeWin, `package fileinuse
import "golang.org/x/sys/windows"
func f() { _, _ = openForProbe("p", windows.GENERIC_READ) }
`, 1, 0, 0},
		{"openForProbe with MAXIMUM_ALLOWED", probeWin, `package fileinuse
func f() { _, _ = openForProbe("p", maskMaximumAllowed) }
`, 1, 0, 0},
		{"openForProbe with a mask that cannot be folded", probeWin, `package fileinuse
func f(m uint32) { _, _ = openForProbe("p", m) }
`, 1, 0, 0},
		{"a raw open in the probe's package outside the opener", probeWin, `package fileinuse
import "golang.org/x/sys/windows"
func f() { _, _ = windows.CreateFile(nil, 0x10000, 7, nil, 3, 0, 0) }
`, 1, 1, 0},
		{"os.Open in the probe's Windows layer", probeWin, `package fileinuse
import "os"
func f() { _, _ = os.Open("p") }
`, 1, 0, 0},
		{"os.ReadFile in the probe's Windows layer", probeWin, `package fileinuse
import "os"
func f() { _, _ = os.ReadFile("p") }
`, 1, 0, 0},
		{"windows.ReadFile in the probe's Windows layer", probeWin, `package fileinuse
import "golang.org/x/sys/windows"
func f(h windows.Handle) { _ = windows.ReadFile(h, nil, nil, nil) }
`, 1, 0, 0},

		// ── refused
		{"a literal generic right", win, `package kind
func f() { _, _ = openObject("p", 0x80000000, 7, false) }
`, 1, 0, 0},
		{"a data right folded from constants", win, `package kind
func f() { _, _ = openObject("p", accessData, 7, false) }
`, 1, 0, 0},
		{"a generic right in an expression", win, `package kind
func f() { _, _ = openObject("p", accessWider, 7, false) }
`, 1, 0, 0},
		{"MAXIMUM_ALLOWED", win, `package kind
func f() { _, _ = openObject("p", maskMaximumAllowed, 7, false) }
`, 1, 0, 0},
		{"FILE_WRITE_DATA added to a safe word", win, `package kind
func f() { _, _ = openObject("p", accessJudge|fileWriteData, 7, false) }
`, 1, 0, 0},
		{"a constant of another package", win, `package kind
import "golang.org/x/sys/windows"
func f() { _, _ = openObject("p", windows.GENERIC_READ, 7, false) }
`, 1, 0, 0},
		{"a variable", win, `package kind
func f(m uint32) { _, _ = openObject("p", m, 7, false) }
`, 1, 0, 0},
		{"openDedicated is read like openObject", win, `package kind
func f() { _, _ = openDedicated("p", accessData, 7) }
`, 1, 0, 0},
		{"no access argument", win, `package kind
func f() { _, _ = openObject("p") }
`, 1, 0, 0},
		{"a raw open with a literal access", win, `package kind
import "golang.org/x/sys/windows"
func f() { _, _ = windows.CreateFile(nil, 0x1, 7, nil, 3, 0, 0) }
`, 1, 1, 0},
		{"a raw open in a function that takes no access", win, `package kind
import "golang.org/x/sys/windows"
func f(access uint32) { _, _ = windows.CreateFile(nil, access, 7, nil, 3, 0, 0) }
`, 1, 1, 0},
		{"CreateFile2", win, `package kind
import "golang.org/x/sys/windows"
func f() { _ = windows.CreateFile2 }
func g() { _, _ = windows.CreateFile2(nil, 0x1, 3, 3, nil) }
`, 1, 1, 0},
		{"syscall.CreateFile", win, `package kind
import "syscall"
func f() { _, _ = syscall.CreateFile(nil, 0x80000000, 7, nil, 3, 0, 0) }
`, 1, 1, 0},
		{"a renamed windows import", win, `package kind
import w "golang.org/x/sys/windows"
func f() { _, _ = w.CreateFile(nil, 0x80000000, 7, nil, 3, 0, 0) }
`, 1, 1, 0},
		{"os.Open in the Windows layer", win, `package kind
import "os"
func f() { _, _ = os.Open("p") }
`, 1, 0, 0},
		{"os.ReadFile in the Windows layer", win, `package kind
import "os"
func f() { _, _ = os.ReadFile("p") }
`, 1, 0, 0},
		{"os.NewFile", win, `package kind
import "os"
func f() { _ = os.NewFile(3, "x") }
`, 1, 0, 0},
		{"syscall.Syscall6", win, `package kind
import "syscall"
func f() { _, _, _ = syscall.Syscall6(1, 0, 0, 0, 0, 0, 0) }
`, 1, 0, 0},
		{"windows.SyscallN", win, `package kind
import "golang.org/x/sys/windows"
func f() { _, _, _ = windows.SyscallN(1) }
`, 1, 0, 0},
		{"windows.ReadFile", win, `package kind
import "golang.org/x/sys/windows"
func f(h windows.Handle) { _ = windows.ReadFile(h, nil, nil, nil) }
`, 1, 0, 0},
		{"windows.WriteFile", win, `package kind
import "golang.org/x/sys/windows"
func f(h windows.Handle) { _ = windows.WriteFile(h, nil, nil, nil) }
`, 1, 0, 0},
		{"NewLazySystemDLL and NewProc", win, `package kind
import "golang.org/x/sys/windows"
func f() { _ = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReadFile") }
`, 2, 0, 0},
		{"a Windows-only file recognized by its build constraint, not its name", "internal/kind/layer.go", `//go:build windows

package kind
import "os"
func f() { _, _ = os.Open("p") }
`, 1, 0, 0},
		{"a constraint that is windows and something else", "internal/kind/layer.go", `//go:build windows && amd64

package kind
import "os"
func f() { _, _ = os.ReadFile("p") }
`, 1, 0, 0},
		{"a file that builds on Windows and elsewhere is not the Windows layer", "internal/kind/shared.go", `//go:build !unix

package kind
import "os"
func f() { _, _ = os.Open("p") }
`, 0, 0, 0},
		{"a unix file", "internal/kind/u.go", `//go:build unix

package kind
import "os"
func f() { _, _ = os.Open("p") }
`, 0, 0, 0},
		{"a file with no constraint", "internal/kind/n.go", `package kind
import "os"
func f() { _, _ = os.Open("p") }
`, 0, 0, 0},
		{"windows.Open", win, `package kind
import "golang.org/x/sys/windows"
func f() { _, _ = windows.Open("p", 0, 0) }
`, 1, 0, 0},
	}
	consts := testConstExprs(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := scanWindowsAccess(tt.file, []byte(tt.src), consts)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Bad) != tt.wantBad || len(res.Raw) != tt.wantRaw || res.Checked != tt.checked {
				t.Errorf("bad = %d %v, raw = %d, checked = %d; want %d, %d, %d", len(res.Bad), res.Bad, len(res.Raw), res.Checked, tt.wantBad, tt.wantRaw, tt.checked)
			}
		})
	}
}

func TestWindowsAccessJudgement(t *testing.T) {
	const src = `package kind
import "golang.org/x/sys/windows"
func openObject(path string, access, share uint32, dir bool) { _, _ = windows.CreateFile(nil, access, share, nil, 3, 0, 0) }
func other(access uint32) { _, _ = windows.CreateFile(nil, access, 0, nil, 3, 0, 0) }
`
	scanned, err := scanWindowsAccess("internal/kind/a_windows.go", []byte(src), testConstExprs(t))
	if err != nil {
		t.Fatal(err)
	}
	const file = "internal/kind/a_windows.go"
	tests := []struct {
		name     string
		openers  []rawOpener
		contains []string
	}{
		{"a raw open in a function with no entry", nil, []string{"a_windows.go:3", "a_windows.go:4"}},
		{"an entry for one function", []rawOpener{{File: file, Func: "openObject", Sites: 1, Reason: "r"}}, []string{"a_windows.go:4"}},
		{"an entry without a reason", []rawOpener{{File: file, Func: "openObject", Sites: 1}}, []string{"has no reason"}},
		{"an entry whose code is gone", []rawOpener{{File: file, Func: "gone", Sites: 1, Reason: "r"}}, []string{"its code is gone"}},
		{"an entry whose count is wrong", []rawOpener{{File: file, Func: "openObject", Sites: 2, Reason: "r"}}, []string{"covers 2 site(s) but the function has 1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := strings.Join(judgeWindowsAccess(scanned, tt.openers), "\n")
			for _, want := range tt.contains {
				if !strings.Contains(got, want) {
					t.Errorf("problems %q do not contain %q", got, want)
				}
			}
		})
	}
	// An entry for each function and nothing bad: only the access argument of the second remains.
	got := judgeWindowsAccess(scanned, []rawOpener{
		{File: file, Func: "openObject", Sites: 1, Reason: "r"},
		{File: file, Func: "other", Sites: 1, Reason: "r"},
	})
	if len(got) != 1 || !strings.Contains(got[0], "access parameter of an access-taking function") {
		t.Errorf("problems = %q, want the one about the access argument of other()", got)
	}
}
