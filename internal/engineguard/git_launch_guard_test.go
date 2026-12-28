package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// GX-2 (DEVDESK-900), the static half of the guard of the single git executor: git is started from
// internal/gitexec and from nowhere else, bar the named exceptions below. The run-time half is
// internal/gitexec/rootguard (a test that aims git at a repository the harness did not make panics
// with DEVDESK-GG). Same family and same helpers as G2, G3, G6 and G9 (launch_guard_test.go:
// importName, constString, fileConsts, funcLabel, execCallee, launchModuleRoot, scanDestructiveTree):
// every non-test .go file of the module is read with go/parser, no type information, and each site
// is reported with file, line and function.
//
// What counts as a site (each is reported once, the first rule that applies):
//
//	named     exec.Command or exec.CommandContext whose binary argument is, once constants are
//	          folded, git: a string literal, a constant or a variable set to one, a
//	          concatenation, a path whose last element is git or git.exe (any case).
//	variable  exec.Command or exec.CommandContext whose binary argument is a variable, a field or
//	          a call named after git (gitPath, gitBin, cfg.GitBinary, pathToGit): the binary a
//	          LookPath("git") found, started later.
//	lookup    a call named LookPath (exec.LookPath, a method of a runner) given git.
//	field     a composite literal with a key naming a program (Name, Binary, Bin, Path, Cmd,
//	          Command, Program, Exe, Executable, Tool) whose value folds to git: the toolCmd{Name:
//	          "git"} of the scanners and exec.Cmd{Path: "git"}.
//	literal   any other call that is given the string "git" or "git.exe" (lower case) as an argument:
//	          locateBinary("", "git"), a look-up helper, a wrapper that starts what it is given.
//
// Test files are not scanned: a test that starts git on something other than a repository of the
// harness is the run-time guard's (gitexec.Run), and the harness's own launches are listed below
// because the harness starts git itself.
//
// Limits, stated here and not hidden (the neighbouring guards say the same of themselves):
//
//   - A program name built at run time is not seen: a variable that comes from a function, a
//     field, a parameter, a configured path; a constant defined in another file of the package
//     is not folded either. A variable is read by the name it has (gitPath), not by where it
//     came from: the binary returned by a helper under another name is a miss. The look-up helper
//     itself is the usual way it is caught: it was given "git".
//   - Flow is followed inside one top-level declaration, by name and without scopes: a variable
//     set to "git" and passed on is a site where it is passed to exec; a variable that shadows
//     one is read as the tracked one.
//   - An import is resolved by its path, so a renamed os/exec import is seen; a dot import of
//     os/exec, a function value (start := exec.Command), syscall.Exec, os.StartProcess, an
//     exec.Cmd literal with a Path held in another variable, a plugin and cgo are not.
//   - An external binary is not seen at all: a shell line (sh -c "git ..."), a script, a Makefile
//     or mise task, a CI workflow, a hook, an alias, and every program that itself starts git
//     (an editor, a credential helper, the Trivy and Gitleaks scanners, kubeconform's own
//     repository look-ups): they are outside the module's own launches. That includes a
//     program that starts another by name: exec.Command("env", "git", ...), "xargs", "nice",
//     "time" and the like name git as an argument of another program, which is not read.
//   - A call that starts git by a name that is neither a literal nor a constant (the "git" of a
//     configuration value, an argument read from a file) is not seen.
//   - The runner is exempt as a whole: the guard does not check what internal/gitexec does with
//     git, only that nothing else starts it. internal/gitexec/rootguard and every sub-package are
//     inside the exempt directory.
//   - A string "git" passed to a call for another reason (a package name, a URL scheme) is
//     reported like a launch; the way out is an exception with a reason, or a constant used
//     elsewhere than as a call argument, as the template kind is.

const (
	gitRunnerDir = "internal/gitexec"
	// gitRunnerFile is the file that must still carry a site: the one place execute starts git.
	gitRunnerFile = "internal/gitexec/run.go"

	gitNamed    = "named"
	gitVariable = "variable"
	gitLookup   = "lookup"
	gitField    = "field"
	gitLiteral  = "literal"
)

// gitLaunch is one site: a place that starts git, looks it up or prepares to.
type gitLaunch struct {
	File string // slash path from the module root
	Line int
	Func string
	Kind string
	What string
}

func (l gitLaunch) String() string {
	return fmt.Sprintf("%s:%d: %s (in %s)", l.File, l.Line, l.What, l.Func)
}

// gitException is a function outside internal/gitexec that may start git, and why. Same rules as
// launchException and killException: keyed by file and function (not by line), Sites is the exact
// count, an entry whose code is gone or whose count differs fails, a new entry needs a reason a
// reviewer can disagree with. Until names the story that removes a temporary entry; a permanent one
// leaves it empty.
type gitException struct {
	File   string
	Func   string
	Sites  int
	Reason string
	Until  string
}

// gitExceptions is the debt register of the guard. Three entries are the declared permanent
// ones of the story (a neutral directory, a sandboxed fixture check, a container mount), the
// others are the harness (permanent: it is the thing that makes a repository), the detection of
// the version (permanent until the executor owns it). internal/git was a temporary entry until GX-5
// (DEVDESK-906) moved it behind the executor; no entry of the register is temporary now.
var gitExceptions = []gitException{
	{
		File: "internal/credentials/git_exec.go", Func: "gitCommand", Sites: 1,
		Reason: "permanent: starts git from an empty directory made for the call, with GIT_CEILING_DIRECTORIES on its parent, " +
			"to probe and drive the credential helper of the user's own configuration (DEVDESK-745); it must find no repository " +
			"at all, which the executor (it requires the top of one) cannot do.",
	},
	{
		File: "internal/nexusbench/secrets.go", Func: "<package level>", Sites: 1,
		Reason: "permanent: the disposable Nexus bench asks `git check-ignore -q` whether a secret file the operator " +
			"points at is ignored by the repository that holds it. A development tool outside `mise run ci`, one read, no write.",
	},
	{
		File: "internal/scan/kubeconform_render.go", Func: "resolveRenderScope", Sites: 1,
		Reason: "permanent: asks git, in the directory a scan targets, which repository holds it (`rev-parse --show-toplevel`, " +
			"`config --get core.worktree`) to decide how much of it a renderer container may mount. It runs through the scanners' " +
			"own runner (toolCmd) WITHOUT the profiles of gitexec: no hook or filter of the target is switched off (`rev-parse` and " +
			"`config` run none, and gitEnviron drops GIT_DIR, GIT_WORK_TREE and GIT_CONFIG*), but it is not the hardened path.",
	},
	{
		File: "internal/scan/toolbox.go", Func: "Detect", Sites: 1,
		Reason: "permanent for now: the one detection of the git binary and its version (Report.GitAvailable, Report.GitVersion), " +
			"read by the configuration screen. GG-7 reads this answer and does not write another. The probe is `git --version`, " +
			"which opens no repository, so the hardening of the executor has nothing to act on; it runs with DevDesk's own " +
			"environment (nothing in it reaches a program of a repository) and is bounded by versionTimeout (5 s). Moving it behind " +
			"the executor is a decision for the story that needs the version inside the view.",
	},
	{
		File: "internal/testutil/gitrepo/repo.go", Func: "(*world).runWith", Sites: 1,
		Reason: "permanent: the harness starts git itself to build the repositories every test runs on (the executor cannot, " +
			"since its own tests import the harness); each command carries an isolated environment and the harness commands " +
			"switch hooks, monitor and signing off.",
	},
	{
		File: "internal/testutil/gitrepo/http.go", Func: "HTTPHandler", Sites: 1,
		Reason: "permanent: serves a bare repository of a test over smart HTTP through `git http-backend` behind net/http/cgi, so that " +
			"a push in a test goes to another process and not to a path of this machine (git starts receive-pack here for a path, " +
			"and the receiving repository's hooks run on this machine). The program is the harness's own, runs on the loopback with " +
			"the isolated environment of the bare repository and ends with the test. HTTPRemote serves it; HTTPHandler is " +
			"split out so a test can see the headers a request carried (DEVDESK-1031).",
	},
	{
		File: "internal/testutil/gitrepo/version.go", Func: "<package level>", Sites: 1,
		Reason: "permanent: the harness asks `git --version` once per test binary to skip, with a reason, on a machine it cannot run on.",
	},
}

// ── Detector ─────────────────────────────────────────────────────────────────

// namesGit reports whether name, a program a call is about to start or look up, is git: the base of
// a path, without ".exe", any case.
func namesGit(name string) bool {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	return strings.TrimSuffix(strings.ToLower(name), ".exe") == "git"
}

// gitVariableName matches an identifier named after git as a word: gitPath, gitBin, git_path,
// GitBinary, pathToGit. It does not match digit, legitimate or a name that merely holds the three letters.
var gitVariableName = regexp.MustCompile(`^(git($|[A-Z_0-9])|[A-Za-z0-9_]*Git($|[A-Z_0-9]))`)

// gitProgramKeys are the keys of a composite literal that name the program it describes.
var gitProgramKeys = []string{"Name", "Binary", "Bin", "Path", "Cmd", "Command", "Program", "Exe", "Executable", "Tool"}

// isGitWord reports whether a string literal is exactly git or git.exe, in lower case: the word a
// look-up helper is given. A label such as "Git" shown on a screen is not one.
func isGitWord(lit *ast.BasicLit) bool {
	s, err := strconv.Unquote(lit.Value)
	return err == nil && (s == "git" || s == "git.exe")
}

// identName returns the name an operand is spelled with: an identifier, the last element of a
// selector chain, or the name of the function a call-valued operand calls.
func identName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.CallExpr:
		return identName(e.Fun)
	case *ast.ParenExpr:
		return identName(e.X)
	case *ast.StarExpr:
		return identName(e.X)
	case *ast.IndexExpr:
		return identName(e.X)
	}
	return ""
}

// gitCalleeName is the name a call is made by.
func gitCalleeName(fun ast.Expr) string {
	switch fun := fun.(type) {
	case *ast.Ident:
		return fun.Name
	case *ast.SelectorExpr:
		return fun.Sel.Name
	}
	return ""
}

// localStrings collects, inside one top-level declaration, the names that are set to a string that
// folds (by `:=`, `=` or `var`), in source order so that `bin := "git"` then `exe := bin` folds.
func localStrings(decl ast.Decl, consts map[string]string) map[string]string {
	out := map[string]string{}
	fold := func(e ast.Expr) (string, bool) {
		merged := make(map[string]string, len(consts)+len(out))
		for k, v := range consts {
			merged[k] = v
		}
		for k, v := range out {
			merged[k] = v
		}
		return constString(e, merged, nil)
	}
	bind := func(lhs []ast.Expr, rhs []ast.Expr) {
		if len(lhs) != len(rhs) {
			return
		}
		for i, l := range lhs {
			id, ok := l.(*ast.Ident)
			if !ok {
				continue
			}
			if s, ok := fold(rhs[i]); ok {
				out[id.Name] = s
			}
		}
	}
	ast.Inspect(decl, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			bind(n.Lhs, n.Rhs)
		case *ast.ValueSpec:
			lhs := make([]ast.Expr, len(n.Names))
			for i, id := range n.Names {
				lhs[i] = id
			}
			bind(lhs, n.Values)
		}
		return true
	})
	return out
}

// fileStrings collects the string constants declared at file level, and the variables initialised
// to a string that folds: `var gitBin = "git"` is read like a constant.
func fileStrings(f *ast.File) map[string]string {
	out := fileConsts(f, nil)
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					break
				}
				if s, ok := constString(vs.Values[i], out, nil); ok {
					out[name.Name] = s
				}
			}
		}
	}
	return out
}

// inGitRunner reports whether a file is inside the directory of the executor.
func inGitRunner(file string) bool {
	return strings.HasPrefix(file, gitRunnerDir+"/")
}

// scanGitLaunches parses src as the file name (a slash path from the module root) and returns its
// sites ordered by line. A _test.go file has none: see the header.
func scanGitLaunches(name string, src []byte) ([]gitLaunch, error) {
	if strings.HasSuffix(name, "_test.go") {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	execName := importName(f, "os/exec", "exec")
	fileLevel := fileStrings(f)

	var out []gitLaunch
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		consts := fileLevel
		if locals := localStrings(decl, fileLevel); len(locals) > 0 {
			consts = make(map[string]string, len(fileLevel)+len(locals))
			for k, v := range fileLevel {
				consts[k] = v
			}
			for k, v := range locals {
				consts[k] = v
			}
		}
		folds := func(e ast.Expr) bool {
			s, ok := constString(e, consts, nil)
			return ok && namesGit(s)
		}
		add := func(pos token.Pos, kind, what string) {
			out = append(out, gitLaunch{File: name, Line: fset.Position(pos).Line, Func: label, Kind: kind, What: what})
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if fn, idx := execCallee(n.Fun, execName); fn != "" && idx < len(n.Args) {
					switch operand := n.Args[idx]; {
					case folds(operand):
						add(n.Pos(), gitNamed, fmt.Sprintf("exec.%s of git", fn))
					case gitVariableName.MatchString(identName(operand)):
						add(n.Pos(), gitVariable, fmt.Sprintf("exec.%s of %s, a name that says git", fn, identName(operand)))
					}
					return true
				}
				if gitCalleeName(n.Fun) == "LookPath" && len(n.Args) > 0 && folds(n.Args[0]) {
					add(n.Pos(), gitLookup, "a LookPath of git")
					return true
				}
				for _, arg := range n.Args {
					if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING && isGitWord(lit) {
						add(n.Pos(), gitLiteral, fmt.Sprintf("%s is given the program name git", calleeOrAnon(n.Fun)))
						break
					}
				}
			case *ast.CompositeLit:
				// a CGI handler starts a program for every request: git-http-backend, which runs the
				// receiving repository's hooks, is how the harness serves a remote over HTTP
				if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Handler" {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "cgi" {
						add(n.Pos(), gitNamed, "a cgi.Handler, which starts a program (git http-backend) for each request")
					}
				}
				for _, elt := range n.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					if key, ok := kv.Key.(*ast.Ident); ok && slices.Contains(gitProgramKeys, key.Name) && folds(kv.Value) {
						add(kv.Pos(), gitField, fmt.Sprintf("a %s: git key in a literal", key.Name))
					}
				}
			}
			return true
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out, nil
}

func calleeOrAnon(fun ast.Expr) string {
	if n := gitCalleeName(fun); n != "" {
		return n
	}
	return "a function value"
}

// ── Judgement ────────────────────────────────────────────────────────────────

// judgeGitLaunches turns the sites found into the problems to report: a site outside the executor
// and without an exception, an exception whose count is not the number of sites, one whose code is
// gone, one that is inside the executor, one without a reason, and an executor that no longer
// starts git.
func judgeGitLaunches(found []gitLaunch, exceptions []gitException) []string {
	var problems []string
	runnerSeen := false
	byFunc := map[string][]gitLaunch{}
	for _, l := range found {
		if l.File == gitRunnerFile {
			runnerSeen = true
		}
		if inGitRunner(l.File) {
			continue
		}
		byFunc[l.File+"\x00"+l.Func] = append(byFunc[l.File+"\x00"+l.Func], l)
	}
	if !runnerSeen {
		problems = append(problems, fmt.Sprintf(
			"%s carries no site: the executor moved or the guard no longer sees it; update gitRunnerFile (GX-2, DEVDESK-900)", gitRunnerFile))
	}

	covered := map[string]bool{}
	for _, e := range exceptions {
		key := e.File + "\x00" + e.Func
		covered[key] = true
		sites := byFunc[key]
		switch {
		case strings.TrimSpace(e.Reason) == "":
			problems = append(problems, fmt.Sprintf("exception %s %s has no reason: say why it may start git", e.File, e.Func))
		case inGitRunner(e.File):
			problems = append(problems, fmt.Sprintf("exception %s %s is inside %s, which needs none: delete it", e.File, e.Func, gitRunnerDir))
		case len(sites) == 0:
			problems = append(problems, fmt.Sprintf(
				"the exception still exists but its code is gone: %s %s has no site left; delete it from gitExceptions", e.File, e.Func))
		case len(sites) != e.Sites:
			problems = append(problems, fmt.Sprintf(
				"exception %s %s covers %d site(s) but the function has %d: %s", e.File, e.Func, e.Sites, len(sites), joinGitSites(sites)))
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
		for _, l := range byFunc[k] {
			problems = append(problems, fmt.Sprintf(
				"%s: starts or looks up git outside internal/gitexec; go through gitexec.Run (GX-2, DEVDESK-900)", l))
		}
	}
	return problems
}

func joinGitSites(sites []gitLaunch) string {
	parts := make([]string, len(sites))
	for i, s := range sites {
		parts[i] = fmt.Sprintf("%s:%d", s.File, s.Line)
	}
	return strings.Join(parts, ", ")
}

// ── The module ───────────────────────────────────────────────────────────────

var (
	gitScanOnce  sync.Once
	gitScanSites []gitLaunch
	gitScanFiles int
	gitScanErr   error
)

func scanGitRepo(t *testing.T) []gitLaunch {
	t.Helper()
	gitScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			gitScanErr = err
			return
		}
		gitScanSites, gitScanFiles, gitScanErr = scanDestructiveTree(root, scanGitLaunches)
	})
	if gitScanErr != nil {
		t.Fatalf("scanning the module for git launches: %v", gitScanErr)
	}
	if gitScanFiles < launchGuardMinimum {
		t.Fatalf("the git launch guard read %d files, want the whole module (at least %d)", gitScanFiles, launchGuardMinimum)
	}
	return gitScanSites
}

// Criteria 1 and 2 on the real module: git is started only from internal/gitexec and from the
// named exceptions, and an exception whose code is gone, or whose count differs, fails the test.
func TestGitExecGuardOnlyTheExecutorStartsGit(t *testing.T) {
	for _, p := range judgeGitLaunches(scanGitRepo(t), gitExceptions) {
		t.Error(p)
	}
}

// Criterion 1: the three exceptions of the story are exactly those, a fourth permanent one is a
// change of the story (the harness and the detection of the version are named below, each with
// its reason).
func TestGitExecGuardTheDeclaredExceptionsAreExactlyThese(t *testing.T) {
	var permanent []string
	for _, e := range gitExceptions {
		if e.Until == "" {
			permanent = append(permanent, e.File)
		}
	}
	want := []string{
		"internal/credentials/git_exec.go",
		"internal/nexusbench/secrets.go",
		"internal/scan/kubeconform_render.go",
		"internal/scan/toolbox.go",
		"internal/testutil/gitrepo/repo.go",
		"internal/testutil/gitrepo/http.go",
		"internal/testutil/gitrepo/version.go",
	}
	if !slices.Equal(permanent, want) {
		t.Errorf("permanent exceptions = %q, want %q: a new permanent site is a decision, not a convenience (GX-2)", permanent, want)
	}
}

// Criterion 2: internal/git has no exception. It was a temporary one until GX-5 (DEVDESK-906) moved
// Sync, ReadStatus, StateOf, the archives and Clone behind the executor; the guard is strict for it,
// and a new site there has to be a decision the register shows, not a convenience.
func TestGitExecGuardInternalGitHasNoException(t *testing.T) {
	for _, e := range gitExceptions {
		if strings.HasPrefix(e.File, "internal/git/") {
			t.Errorf("exception %s %s: internal/git goes through internal/gitexec (GX-5)", e.File, e.Func)
		}
	}
	for _, e := range gitExceptions {
		if e.Until != "" {
			t.Errorf("exception %s %s is temporary (until %s): the register has none left", e.File, e.Func, e.Until)
		}
	}
}

func TestGitExecGuardExceptionsAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range gitExceptions {
		key := e.File + " " + e.Func
		switch {
		case strings.TrimSpace(e.Reason) == "":
			t.Errorf("exception %s has no reason", key)
		case e.Sites < 1:
			t.Errorf("exception %s covers %d sites; delete it instead", key, e.Sites)
		case !strings.HasSuffix(e.File, ".go") || strings.HasSuffix(e.File, "_test.go"):
			t.Errorf("exception %s names %s, which the guard does not scan", key, e.File)
		case inGitRunner(e.File):
			t.Errorf("exception %s is inside %s, which is exempt as a whole", key, gitRunnerDir)
		case seen[key]:
			t.Errorf("exception %s is declared twice", key)
		}
		seen[key] = true
	}
}

// A launch of git added anywhere fails the guard and names where. The added source is judged on its
// own, in memory, against the real exceptions, so a fourth site cannot hide behind the others.
func TestGitExecGuardALaunchAddedElsewhereFails(t *testing.T) {
	scanGitRepo(t)
	added := map[string]string{
		"internal/ui/status/x.go": `package status
import "os/exec"
func f() { _ = exec.Command("git", "status") }
`,
		"internal/scan/extra.go": `package scan
import ("context"; "os/exec")
func g(ctx context.Context) { _ = exec.CommandContext(ctx, "git", "log") }
`,
		"internal/app/lookup.go": `package app
import "os/exec"
func h() { _, _ = exec.LookPath("git") }
`,
		"internal/credentials/second.go": `package credentials
import "os/exec"
func second() { _ = exec.Command("git", "config") }
`,
	}
	for file, src := range added {
		t.Run(file, func(t *testing.T) {
			sites, err := scanGitLaunches(file, []byte(src))
			if err != nil || len(sites) == 0 {
				t.Fatalf("the detector saw nothing in the added source: %v %v", sites, err)
			}
			all := append(append([]gitLaunch(nil), scanGitRepo(t)...), sites...)
			got := strings.Join(judgeGitLaunches(all, gitExceptions), "\n")
			if !strings.Contains(got, file+":") {
				t.Fatalf("a launch added in %s did not fail the guard: %q", file, got)
			}
		})
	}
}

// A second launch added to a function that has an exception is not covered by the first one's reason.
func TestGitExecGuardAFourthSiteInAnExceptionFails(t *testing.T) {
	sites := []gitLaunch{
		{File: gitRunnerFile, Line: 1, Func: "<package level>", Kind: gitNamed},
		{File: "internal/credentials/git_exec.go", Line: 10, Func: "gitCommand", Kind: gitNamed},
		{File: "internal/credentials/git_exec.go", Line: 30, Func: "gitCommand", Kind: gitNamed},
	}
	exceptions := []gitException{{File: "internal/credentials/git_exec.go", Func: "gitCommand", Sites: 1, Reason: "a reason"}}
	got := strings.Join(judgeGitLaunches(sites, exceptions), "\n")
	if !strings.Contains(got, "covers 1 site(s) but the function has 2") {
		t.Errorf("a second site in an excepted function did not fail: %q", got)
	}
}

// Mutation, on a tree: a module held in a temporary directory that has the executor and a
// violating file fails, and the same tree without the violation passes. This is the proof that the
// walk reports what it reads, outside the real module.
func TestGitExecGuardFailsOnALaunchAddedToATree(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("internal/gitexec/run.go", "package gitexec\nimport \"os/exec\"\nfunc execute() { _ = exec.Command(\"git\") }\n")
	write("internal/ui/clean.go", "package ui\nfunc f() {}\n")

	sites, _, err := scanDestructiveTree(root, scanGitLaunches)
	if err != nil {
		t.Fatal(err)
	}
	if got := judgeGitLaunches(sites, nil); len(got) != 0 {
		t.Fatalf("a tree with the executor alone failed: %q", got)
	}

	write("internal/ui/violation.go", "package ui\nimport \"os/exec\"\nfunc g() { _ = exec.Command(\"git\", \"push\") }\n")
	sites, _, err = scanDestructiveTree(root, scanGitLaunches)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(judgeGitLaunches(sites, nil), "\n")
	if !strings.Contains(got, "internal/ui/violation.go:3") {
		t.Fatalf("a launch added to the tree did not fail: %q", got)
	}
}

// The executor must carry a site: a guard that reads a tree where it is gone would pass for the wrong reason.
func TestGitExecGuardTheExecutorMustStillStartGit(t *testing.T) {
	got := strings.Join(judgeGitLaunches(nil, nil), "\n")
	if !strings.Contains(got, gitRunnerFile) {
		t.Errorf("no site in the executor was not reported: %q", got)
	}
}

// An exception that is inside the executor, or has no reason, or whose code is gone, is a problem.
func TestGitExecGuardJudgement(t *testing.T) {
	runner := gitLaunch{File: gitRunnerFile, Line: 1, Func: "<package level>", Kind: gitNamed}
	site := gitLaunch{File: "internal/x/x.go", Line: 5, Func: "f", Kind: gitNamed}
	tests := []struct {
		name       string
		found      []gitLaunch
		exceptions []gitException
		want       string // "" for no problem
	}{
		{"covered", []gitLaunch{runner, site}, []gitException{{File: site.File, Func: "f", Sites: 1, Reason: "r"}}, ""},
		{"uncovered", []gitLaunch{runner, site}, nil, "internal/x/x.go:5"},
		{"no reason", []gitLaunch{runner, site}, []gitException{{File: site.File, Func: "f", Sites: 1}}, "has no reason"},
		{"gone", []gitLaunch{runner}, []gitException{{File: site.File, Func: "f", Sites: 1, Reason: "r"}}, "its code is gone"},
		{"wrong count", []gitLaunch{runner, site, site}, []gitException{{File: site.File, Func: "f", Sites: 1, Reason: "r"}}, "covers 1 site(s) but the function has 2"},
		{"inside the executor", []gitLaunch{runner}, []gitException{{File: "internal/gitexec/x.go", Func: "f", Sites: 1, Reason: "r"}}, "inside internal/gitexec"},
		{"a site inside the executor is free", []gitLaunch{runner, {File: "internal/gitexec/rootguard/x.go", Line: 1, Func: "f", Kind: gitNamed}}, nil, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Join(judgeGitLaunches(tc.found, tc.exceptions), "\n")
			if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
				t.Errorf("problems = %q, want %q", got, tc.want)
			}
		})
	}
}

// ── The detector on sources ──────────────────────────────────────────────────

// gitMustSee are sources the detector must report: the guard fails when it stops seeing one, since it
// would be passing because it went blind and not because nothing starts git.
var gitMustSee = []struct {
	Name string
	Kind string
	Src  string
}{
	{"Command with a literal", gitNamed, "package p\nimport \"os/exec\"\nfunc f() { _ = exec.Command(\"git\", \"status\") }\n"},
	{"CommandContext reads its second argument", gitNamed,
		"package p\nimport (\"context\"; \"os/exec\")\nfunc f(ctx context.Context) { _ = exec.CommandContext(ctx, \"git\") }\n"},
	{"a path", gitNamed, "package p\nimport \"os/exec\"\nfunc f() { _ = exec.Command(\"/usr/bin/git\") }\n"},
	{"a Windows path with its extension", gitNamed, "package p\nimport \"os/exec\"\nfunc f() { _ = exec.Command(`C:\\Program Files\\Git\\cmd\\GIT.EXE`) }\n"},
	{"a file-level constant", gitNamed, "package p\nimport \"os/exec\"\nconst bin = \"git\"\nfunc f() { _ = exec.Command(bin) }\n"},
	{"a file-level variable", gitNamed, "package p\nimport \"os/exec\"\nvar bin = \"git\"\nfunc f() { _ = exec.Command(bin) }\n"},
	{"a local variable", gitNamed, "package p\nimport \"os/exec\"\nfunc f() { bin := \"git\"; _ = exec.Command(bin) }\n"},
	{"a local variable set from another", gitNamed, "package p\nimport \"os/exec\"\nfunc f() { a := \"git\"; b := a; _ = exec.Command(b) }\n"},
	{"a concatenation", gitNamed, "package p\nimport \"os/exec\"\nconst p = \"gi\"\nfunc f() { _ = exec.Command(p + \"t\") }\n"},
	{"a renamed import", gitNamed, "package p\nimport ex \"os/exec\"\nfunc f() { _ = ex.Command(\"git\") }\n"},
	{"a variable named after git", gitVariable, "package p\nimport \"os/exec\"\nfunc f(gitPath string) { _ = exec.Command(gitPath, \"log\") }\n"},
	{"a field named after git", gitVariable, "package p\nimport \"os/exec\"\ntype c struct{ GitBinary string }\nfunc f(x c) { _ = exec.Command(x.GitBinary) }\n"},
	{"a name that ends in Git", gitVariable, "package p\nimport \"os/exec\"\nfunc f(pathToGit string) { _ = exec.Command(pathToGit) }\n"},
	{"LookPath", gitLookup, "package p\nimport \"os/exec\"\nfunc f() { _, _ = exec.LookPath(\"git\") }\n"},
	{"LookPath of a path", gitLookup, "package p\nimport \"os/exec\"\nfunc f() { _, _ = exec.LookPath(\"git.exe\") }\n"},
	{"LookPath of a method of a runner", gitLookup, "package p\nfunc f(r interface{ LookPath(string) (string, error) }) { _, _ = r.LookPath(\"git\") }\n"},
	{"a field of a literal", gitField, "package p\ntype toolCmd struct{ Name string }\nfunc f() toolCmd { return toolCmd{Name: \"git\"} }\n"},
	{"a Path field", gitField, "package p\nimport \"os/exec\"\nfunc f() *exec.Cmd { return &exec.Cmd{Path: \"git\"} }\n"},
	{"a field set from a constant", gitField, "package p\ntype t struct{ Binary string }\nconst g = \"git\"\nfunc f() t { return t{Binary: g} }\n"},
	{"a look-up helper", gitLiteral, "package p\nfunc locateBinary(a, b string) (string, bool) { return \"\", false }\nfunc f() { _, _ = locateBinary(\"\", \"git\") }\n"},
	{"a wrapper that starts what it is given", gitLiteral, "package p\nfunc start(name string) {}\nfunc f() { start(\"git\") }\n"},
}

// gitNotASite are sources that look like a breach and are not: the detector must stay silent on them.
var gitNotASite = []struct {
	Name string
	Src  string
}{
	{"another program", "package p\nimport \"os/exec\"\nfunc f() { _ = exec.Command(\"gitleaks\") }\n"},
	{"a program whose name merely holds git", "package p\nimport \"os/exec\"\nfunc f() { _ = exec.Command(\"digit\") }\n"},
	{"a variable that holds git in a word", "package p\nimport \"os/exec\"\nfunc f(digitPath, legitimate string) { _ = exec.Command(digitPath); _ = exec.Command(legitimate) }\n"},
	{"git as a subcommand of docker", "package p\nimport \"os/exec\"\nfunc f() { _ = exec.Command(\"docker\", \"git\") }\n"},
	{"CommandContext does not read its context as the binary", "package p\nimport (\"context\"; \"os/exec\")\nfunc f() { _ = exec.CommandContext(context.Background(), \"sh\") }\n"},
	{"a constant used as a value, not an argument", "package p\ntype Kind string\nconst KindGit Kind = \"git\"\nfunc f(k Kind) bool { return k == KindGit }\n"},
	{"a switch case", "package p\nfunc f(s string) bool { switch s { case \"http\", \"git\": return true }; return false }\n"},
	{"a label shown on a screen", "package p\nfunc row(label, which string) {}\nfunc f() { row(\"Git\", \"platform\") }\n"},
	{"a key that does not name a program", "package p\ntype t struct{ Scheme string }\nfunc f() t { return t{Scheme: \"git\"} }\n"},
	{"the word in a longer string", "package p\nfunc f() { println(\"git clone failed\") }\n"},
	{"LookPath of another program", "package p\nimport \"os/exec\"\nfunc f() { _, _ = exec.LookPath(\"gitleaks\") }\n"},
	{"a _test.go file", ""},
}

func TestGitExecGuardDetectorMustSee(t *testing.T) {
	if len(gitMustSee) == 0 {
		t.Fatal("gitMustSee is empty: nothing proves the detector sees anything")
	}
	for _, m := range gitMustSee {
		t.Run(m.Name, func(t *testing.T) {
			sites, err := scanGitLaunches("internal/ui/x/x.go", []byte(m.Src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) != 1 || sites[0].Kind != m.Kind {
				t.Fatalf("sites = %+v, want exactly one of kind %s", sites, m.Kind)
			}
		})
	}
}

func TestGitExecGuardDetectorStaysSilent(t *testing.T) {
	for _, m := range gitNotASite {
		if m.Src == "" {
			continue
		}
		t.Run(m.Name, func(t *testing.T) {
			sites, err := scanGitLaunches("internal/ui/x/x.go", []byte(m.Src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) != 0 {
				t.Fatalf("sites = %+v, want none", sites)
			}
		})
	}
	t.Run("a _test.go file", func(t *testing.T) {
		sites, err := scanGitLaunches("internal/ui/x/x_test.go", []byte("package p\nimport \"os/exec\"\nfunc f() { _ = exec.Command(\"git\") }\n"))
		if err != nil || len(sites) != 0 {
			t.Fatalf("a test file was scanned: %+v %v", sites, err)
		}
	})
}

// A site is attributed to the function it is in, and one function with two launches has two sites.
func TestGitExecGuardDetectorNamesTheFunction(t *testing.T) {
	sites, err := scanGitLaunches("internal/ui/x/x.go", []byte(`package p
import "os/exec"
type T struct{}
func (t *T) a() { _ = exec.Command("git") }
func b() { _ = exec.Command("git"); _ = exec.Command("git") }
var c = func() { _ = exec.Command("git") }
`))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range sites {
		got = append(got, fmt.Sprintf("%d %s", s.Line, s.Func))
	}
	want := []string{"4 (*T).a", "5 b", "5 b", "6 <package level>"}
	if !slices.Equal(got, want) {
		t.Errorf("sites = %q, want %q", got, want)
	}
}

// The real module, once: every exception of the register is seen by the detector (an exception whose
// code the detector cannot see would fail the main test as "gone"), and the executor itself is seen.
func TestGitExecGuardSeesTheRealSites(t *testing.T) {
	found := scanGitRepo(t)
	if !slices.ContainsFunc(found, func(l gitLaunch) bool { return l.File == gitRunnerFile }) {
		t.Errorf("the detector no longer sees the launch of %s (the gitCommand seam)", gitRunnerFile)
	}
	for _, e := range gitExceptions {
		n := 0
		for _, l := range found {
			if l.File == e.File && l.Func == e.Func {
				n++
			}
		}
		if n != e.Sites {
			t.Errorf("%s %s: the detector sees %d site(s), the register says %d", e.File, e.Func, n, e.Sites)
		}
	}
}

// ── The registry of the run-time guard ───────────────────────────────────────

const rootguardPackage = "github.com/anthnel/devdesk/internal/gitexec/rootguard"

// setSourceHomes are the files that may call rootguard.SetSource: the harness, which installs the registry, and
// the tests of rootguard itself. Any other call, a _test.go file included, could disarm the guard that makes a
// test fail on a repository the harness did not make.
var setSourceHomes = []string{
	"internal/testutil/gitrepo/registry.go",
	"internal/gitexec/rootguard/rootguard_test.go",
}

type setSourceSite struct {
	File string
	Line int
}

// scanSetSource reads every .go file, tests included, for a call of SetSource under the name the file imports
// rootguard by.
func scanSetSource(name string, src []byte) ([]setSourceSite, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	local := importName(f, rootguardPackage, "rootguard")
	if local == "" || local == "_" {
		return nil, nil
	}
	var out []setSourceSite
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "SetSource" {
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == local {
				out = append(out, setSourceSite{File: name, Line: fset.Position(sel.Pos()).Line})
			}
		}
		return true
	})
	return out, nil
}

func judgeSetSource(found []setSourceSite) []string {
	var problems []string
	for _, s := range found {
		if !slices.Contains(setSourceHomes, s.File) {
			problems = append(problems, fmt.Sprintf("%s:%d: rootguard.SetSource outside %q: a test could disarm the guard of DEVDESK-GG (GX-2)", s.File, s.Line, setSourceHomes))
		}
	}
	return problems
}

func TestGitExecGuardOnlyTheHarnessInstallsTheRegistry(t *testing.T) {
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	found, _, err := scanDestructiveTree(root, scanSetSource)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range judgeSetSource(found) {
		t.Error(p)
	}
	if !slices.ContainsFunc(found, func(s setSourceSite) bool { return s.File == "internal/testutil/gitrepo/registry.go" }) {
		t.Error("the detector no longer sees the harness installing the registry")
	}
}

func TestGitExecGuardASecondInstallerFails(t *testing.T) {
	for _, file := range []string{"internal/gitexec/x_test.go", "internal/app/y_test.go", "internal/ui/z.go"} {
		src := "package p\nimport rg \"" + rootguardPackage + "\"\nfunc f() { rg.SetSource(func(string) bool { return true }) }\n"
		sites, err := scanSetSource(file, []byte(src))
		if err != nil || len(sites) != 1 {
			t.Fatalf("%s: sites = %v, %v", file, sites, err)
		}
		if got := judgeSetSource(sites); len(got) != 1 {
			t.Errorf("%s: problems = %q, want one", file, got)
		}
	}
}
