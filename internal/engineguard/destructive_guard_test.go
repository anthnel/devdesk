package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
)

// OC-06 (DEVDESK-803), guard G3, requirements S1 and S2: the destructive verbs
// stay in their package.
//
// A static test in the vein of guard G2 (launch_guard_test.go, which it reuses:
// importName, constString, fileConsts, funcLabel, execCallee, namesALaunchBinary,
// launchModuleRoot, launchGuardExcludedDirs, launchGuardMinimum): it reads every
// non-test .go file of the module with go/parser, no type information, and
// reports, with file and line, each place that builds the argv of a destructive
// subcommand outside internal/docker and internal/kind. Inside those two packages
// the other half of the story applies, at run time: every function that builds
// such an argv from an identifier validates it first and builds nothing for a
// malformed one (internal/docker/destructive_ids_test.go).
//
// internal/kind does not exist yet and is exempt in advance. The obligation that
// comes with it is pinned by TestAnExemptHomeHasItsRunTimeInvariant: the day the
// package has a non-test file, it must also have a test named
// TestEveryDestructiveFunctionIsCovered, the counterpart of the one in
// internal/docker, or the suite fails and says so.
//
// The destructive subcommands:
//
//	kill, rm, stop, rmi, prune      alone ("docker rm ID")
//	<noun> <verb>                   container, image, volume, network, system,
//	                                builder, pod, machine, compose, buildx, stack,
//	                                service, secret, config, context, manifest,
//	                                plugin followed by kill, rm, remove, stop, prune,
//	                                reset, down, untag or disconnect ("volume rm",
//	                                "network rm", "system prune", "compose down",
//	                                "network disconnect", "image untag")
//	delete cluster, delete clusters kind
//
// What counts as a site (each is reported once):
//
//	literal   a []string composite literal in which one of those starts at ANY
//	          position of the leading run of constant words, so a global option
//	          before the verb ("--context", "x", "rm", or the binary itself) does
//	          not hide it. Constants are folded.
//	call      a call whose callee is exec.Command or exec.CommandContext (the
//	          words after the binary), or one of the helpers that take an argv
//	          (argvCallees: Build, mutate, mutateContext, prune, dockerOutput,
//	          dockerCombined), with a run of string arguments in which one of those
//	          starts at any position.
//
// Test files are not scanned: a test that reaches a real engine is guard G1's.
//
// Limits, stated here and not hidden (G2 says the same of itself):
//
//   - An argv assembled word by word (args = append(args, "rm")), a verb read from
//     a variable, a field or a function result, and a constant defined in another
//     file are not seen. Only a literal that spells the verb is.
//   - A verb in a shell line ("sh", "-c", "docker rm x"), a script or a Makefile
//     is not seen, and neither is a function value (start := exec.Command).
//   - The check is on words, not on the program: a []string{"rm", path} that is
//     the argv of /bin/rm is reported too, because nothing says it is not an
//     engine argv. That is the price of not resolving types, and it errs on the
//     side of the guard.
//   - The words are read only while they are constants: an option whose value is
//     a variable ("--context", ctx, "rm") ends the run and the verb after it is
//     not seen. The "any position" rule also reads a verb that is the plain word
//     of a []string, so a literal such as {"config", "rm"} that is not an engine
//     argv is reported; the real module has none today, and an exception is the
//     way out if one appears.
//   - kubectl delete is not a verb of this guard (it is G2's launch, and
//     internal/nexusbench has its own runner and guard); neither are restart,
//     pause and unpause (they destroy nothing).
//   - Calling docker.RemoveContainer(id) from another package is not a site:
//     that is the intended way in, and the function validates id. No exported
//     function of internal/docker takes an argv (TestNoExportedDockerFunctionTakesAnArgv),
//     which is what makes "the verbs are only built in the package" enough.
//   - A package home is exempt as a whole, file by file: the guard does not check
//     what it builds, only that nothing else does (the run-time invariant test
//     does).

// destructiveHomes are the directories whose files may build a destructive argv.
var destructiveHomes = []string{"internal/docker", "internal/kind"}

// destructiveAlone are the subcommands that are destructive as the first word.
var destructiveAlone = []string{"kill", "rm", "stop", "rmi", "prune"}

// destructiveNouns are the command groups whose destructive verbs are listed in
// destructiveGroupVerbs.
var destructiveNouns = []string{"container", "image", "volume", "network", "system", "builder", "pod", "machine",
	"compose", "buildx", "stack", "service", "secret", "config", "context", "manifest", "plugin"}

// destructiveGroupVerbs follow a destructiveNouns word.
var destructiveGroupVerbs = []string{"kill", "rm", "remove", "stop", "prune", "reset", "down", "untag", "disconnect"}

// argvCallees are the functions, by name, whose string arguments are an argv.
// They are internal/docker's own, so outside it a hit means a copy of them.
var argvCallees = []string{"Build", "mutate", "mutateContext", "prune", "dockerOutput", "dockerCombined"}

// destructiveMustSee are the verbs each home builds today, by home. The guard fails
// when it stops seeing one in its home: it would be passing because the detector
// went blind, not because nothing is built. A verb seen in the other home does not
// count. internal/docker: `kill` is listed since OC-30 (DEVDESK-828, KillContainer);
// the container, image and volume prunes left the list with OC-22 (DEVDESK-820):
// nothing builds them any more, and destroy_previewed_guard_test.go fails on one
// that comes back. internal/kind: `delete cluster` since OC-59b2 (DEVDESK-970,
// deleteArgv); `create cluster` joins it with OC-59b3.
var destructiveMustSee = map[string][]string{
	"internal/docker": {"stop", "kill", "rm", "rmi", "volume rm", "network rm", "network prune"},
	"internal/kind":   {"delete cluster"},
}

// destructiveException is a function outside the homes that builds a destructive
// argv, and why it may. Same rules as launchException: keyed by file and
// function, Sites is the exact count, a debt register that shrinks, an entry
// whose code is gone fails. There is none today, and a new one needs a reason a
// reviewer can disagree with.
type destructiveException struct {
	File   string // slash path from the module root
	Func   string // see funcLabel
	Sites  int
	Reason string
}

var destructiveExceptions []destructiveException

// destructiveSite is one place that builds a destructive argv.
type destructiveSite struct {
	File string // slash path from the module root
	Line int
	Func string
	Verb string // "rm", "volume rm", "delete cluster"...
	What string
}

func (s destructiveSite) String() string {
	return fmt.Sprintf("%s:%d: %s (in %s)", s.File, s.Line, s.What, s.Func)
}

// ── Detector ─────────────────────────────────────────────────────────────────

func contains(list []string, s string) bool { return slices.Contains(list, s) }

// destructiveVerbAt returns the destructive subcommand that words starts with,
// "" when it does not start with one.
func destructiveVerbAt(words []string) string {
	switch {
	case len(words) == 0:
		return ""
	case contains(destructiveAlone, words[0]):
		return words[0]
	case len(words) >= 2 && contains(destructiveNouns, words[0]) && contains(destructiveGroupVerbs, words[1]):
		return words[0] + " " + words[1]
	case len(words) >= 2 && words[0] == "delete" && (words[1] == "cluster" || words[1] == "clusters"):
		return "delete " + words[1]
	}
	return ""
}

// destructiveVerbAnywhere is destructiveVerbAt at every position of words: a
// global option before the verb (`docker --context x rm`, `compose -p x down`)
// does not hide it. Only a run of constants is read, so an option whose value is
// a variable ends the run (a known limit).
func destructiveVerbAnywhere(words []string) string {
	for i := range words {
		if v := destructiveVerbAt(words[i:]); v != "" {
			return v
		}
	}
	return ""
}

// constWords folds the leading run of constant string expressions of exprs.
func constWords(exprs []ast.Expr, consts map[string]string) []string {
	var out []string
	for _, e := range exprs {
		s, ok := constString(e, consts, nil)
		if !ok {
			break
		}
		out = append(out, s)
	}
	return out
}

// isStringSlice reports whether t is the type []string.
func isStringSlice(t ast.Expr) bool {
	at, ok := t.(*ast.ArrayType)
	if !ok || at.Len != nil {
		return false
	}
	id, ok := at.Elt.(*ast.Ident)
	return ok && id.Name == "string"
}

// calleeName is the name a call goes by: "Command" for exec.Command, "mutate"
// for mutate(...).
func calleeName(fun ast.Expr) string {
	switch fun := fun.(type) {
	case *ast.SelectorExpr:
		return fun.Sel.Name
	case *ast.Ident:
		return fun.Name
	}
	return ""
}

// scanDestructive parses src as the file name (a slash path from the module root)
// and returns its sites ordered by line. A _test.go file has none.
func scanDestructive(name string, src []byte) ([]destructiveSite, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(name, "_test.go") {
		return nil, nil
	}

	execName := importName(f, "os/exec", "exec")
	consts := fileConsts(f, nil)

	var out []destructiveSite
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		add := func(pos token.Pos, verb, what string) {
			out = append(out, destructiveSite{File: name, Line: fset.Position(pos).Line, Func: label, Verb: verb, What: what})
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CompositeLit:
				if !isStringSlice(n.Type) {
					return true
				}
				words := constWords(n.Elts, consts)
				if verb := destructiveVerbAnywhere(words); verb != "" {
					add(n.Pos(), verb, fmt.Sprintf("argv literal %q", words))
				}
			case *ast.CallExpr:
				fn, binIdx := execCallee(n.Fun, execName)
				callee := calleeName(n.Fun)
				var starts []int
				switch {
				case fn != "":
					starts = []int{binIdx + 1}
				case contains(argvCallees, callee):
					for i := range n.Args {
						starts = append(starts, i)
					}
				}
				for _, i := range starts {
					if i >= len(n.Args) {
						continue
					}
					words := constWords(n.Args[i:], consts)
					if verb := destructiveVerbAnywhere(words); verb != "" {
						add(n.Pos(), verb, fmt.Sprintf("%s(... %q ...)", callee, words))
						break
					}
				}
			}
			return true
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out, nil
}

// ── Judgement ────────────────────────────────────────────────────────────────

func inDestructiveHome(file string) bool { return contains(destructiveHomes, path.Dir(file)) }

// judgeDestructive turns the sites found into the problems to report: a site
// outside the homes and without an exception, an exception whose count is not the
// number of sites, an exception whose code is gone or that is not well formed,
// and a verb that a home is known to build and that the detector no longer sees
// there (mustSee is by home: a verb seen in the other home does not count).
func judgeDestructive(found []destructiveSite, exceptions []destructiveException, mustSee map[string][]string) []string {
	var problems []string
	seenInHome := map[string]map[string]bool{}
	byFunc := map[string][]destructiveSite{}
	for _, s := range found {
		if inDestructiveHome(s.File) {
			home := path.Dir(s.File)
			if seenInHome[home] == nil {
				seenInHome[home] = map[string]bool{}
			}
			seenInHome[home][s.Verb] = true
			continue
		}
		byFunc[s.File+"\x00"+s.Func] = append(byFunc[s.File+"\x00"+s.Func], s)
	}

	homes := make([]string, 0, len(mustSee))
	for home := range mustSee {
		homes = append(homes, home)
	}
	sort.Strings(homes)
	for _, home := range homes {
		for _, verb := range mustSee[home] {
			if !seenInHome[home][verb] {
				problems = append(problems, fmt.Sprintf(
					"%s builds %q today but the guard no longer sees it there: the detector went blind "+
						"or the verb moved; update destructiveMustSee (OC-06, DEVDESK-803, OC-59b2)", home, verb))
			}
		}
	}

	covered := map[string]bool{}
	for _, e := range exceptions {
		key := e.File + "\x00" + e.Func
		covered[key] = true
		sites := byFunc[key]
		switch {
		case strings.TrimSpace(e.Reason) == "":
			problems = append(problems, fmt.Sprintf("exception %s %s has no reason: say why it may build a destructive argv", e.File, e.Func))
		case inDestructiveHome(e.File):
			problems = append(problems, fmt.Sprintf("exception %s %s is in internal/docker or internal/kind, which need none: delete it", e.File, e.Func))
		case len(sites) == 0:
			problems = append(problems, fmt.Sprintf(
				"the exception still exists but its code is gone: %s %s has no site left; delete it from destructiveExceptions",
				e.File, e.Func))
		case len(sites) != e.Sites:
			problems = append(problems, fmt.Sprintf(
				"exception %s %s covers %d site(s) but the function has %d: %s",
				e.File, e.Func, e.Sites, len(sites), joinDestructive(sites)))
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
				"%s: builds the argv of a destructive subcommand (%s) outside internal/docker and internal/kind; "+
					"call the validating function of internal/docker instead (OC-06, DEVDESK-803, S1/S2)", s, s.Verb))
		}
	}
	return problems
}

func joinDestructive(sites []destructiveSite) string {
	parts := make([]string, len(sites))
	for i, s := range sites {
		parts[i] = fmt.Sprintf("%s:%d", s.File, s.Line)
	}
	return strings.Join(parts, ", ")
}

// ── The module ───────────────────────────────────────────────────────────────

// scanDestructiveTree scans every .go file under root with scan and returns the
// results and the number of files read. The walk is the one of G2.
func scanDestructiveTree[T any](root string, scan func(name string, src []byte) ([]T, error)) ([]T, int, error) {
	var all []T
	files := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || slices.Contains(launchGuardExcludedDirs, d.Name())) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		found, err := scan(rel, src)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		files++
		all = append(all, found...)
		return nil
	})
	return all, files, err
}

var (
	destructiveScanOnce  sync.Once
	destructiveScanSites []destructiveSite
	destructiveScanFiles int
	destructiveScanErr   error
)

// scanDestructiveRepo scans the module that holds this package, once per test
// process.
func scanDestructiveRepo(t *testing.T) []destructiveSite {
	t.Helper()
	destructiveScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			destructiveScanErr = err
			return
		}
		destructiveScanSites, destructiveScanFiles, destructiveScanErr = scanDestructiveTree(root, scanDestructive)
	})
	if destructiveScanErr != nil {
		t.Fatalf("scanning the module for destructive verbs: %v", destructiveScanErr)
	}
	if destructiveScanFiles < launchGuardMinimum {
		t.Fatalf("the destructive verbs guard read %d files, want the whole module (at least %d)", destructiveScanFiles, launchGuardMinimum)
	}
	return destructiveScanSites
}

// Criterion 1 on the real module: the destructive subcommands are built only in
// internal/docker and internal/kind, and an exception whose code is gone fails.
func TestDestructiveVerbsStayInTheirPackage(t *testing.T) {
	for _, p := range judgeDestructive(scanDestructiveRepo(t), destructiveExceptions, destructiveMustSee) {
		t.Error(p)
	}
}

// ── Closing the other door ───────────────────────────────────────────────────

// exportedArgvTakers returns the exported functions of the package files (name to
// source) that take a variadic string parameter, the shape of an argv. Methods of
// an unexported type are not reachable from another package, so they are not
// counted.
func exportedArgvTakers(files map[string][]byte) ([]string, error) {
	var out []string
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, files[name], parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !fn.Name.IsExported() || fn.Type.Params == nil {
				continue
			}
			if fn.Recv != nil && !exportedReceiver(fn.Recv) {
				continue
			}
			for _, field := range fn.Type.Params.List {
				el, ok := field.Type.(*ast.Ellipsis)
				if !ok {
					continue
				}
				if id, ok := el.Elt.(*ast.Ident); ok && id.Name == "string" {
					out = append(out, funcLabel(decl))
				}
			}
		}
	}
	return out, nil
}

func exportedReceiver(recv *ast.FieldList) bool {
	if len(recv.List) != 1 {
		return false
	}
	typ := recv.List[0].Type
	if s, ok := typ.(*ast.StarExpr); ok {
		typ = s.X
	}
	id, ok := typ.(*ast.Ident)
	return ok && id.IsExported()
}

// Criterion 1, the other half: no function of internal/docker that another
// package can call takes an argv. Without that, "built only in the package" would
// not be enough, because a caller elsewhere could hand it {"rm", x}.
func TestNoExportedDockerFunctionTakesAnArgv(t *testing.T) {
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "internal", "docker")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files["internal/docker/"+e.Name()] = src
	}
	if len(files) < 10 {
		t.Fatalf("read %d files of internal/docker, want the package", len(files))
	}
	got, err := exportedArgvTakers(files)
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range got {
		t.Errorf("internal/docker exports %s, which takes a variadic string (an argv): a caller elsewhere could build a destructive command through it", fn)
	}
}

// ── The exempt home that does not exist yet ──────────────────────────────────

// exemptHomeProblem returns what is wrong with the home dir (a slash path under
// root) as far as the run-time invariant goes: "" when the package has no non-test
// .go file (nothing to cover) or has the test that covers its destructive
// functions, else a message that says what to add. The counterpart in
// internal/docker is TestEveryDestructiveFunctionIsCovered
// (destructive_ids_test.go).
func exemptHomeProblem(root, dir string) string {
	entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		return fmt.Sprintf("reading %s: %v", dir, err)
	}
	hasCode, hasInvariant := false, false
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		if !strings.HasSuffix(e.Name(), "_test.go") {
			hasCode = true
			continue
		}
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(dir), e.Name()))
		if err != nil {
			return fmt.Sprintf("reading %s/%s: %v", dir, e.Name(), err)
		}
		if strings.Contains(string(src), "func TestEveryDestructiveFunctionIsCovered(") {
			hasInvariant = true
		}
	}
	if hasCode && !hasInvariant {
		return fmt.Sprintf("%s exists and is exempt from the static guard, but has no TestEveryDestructiveFunctionIsCovered: "+
			"add the run-time counterpart of internal/docker/destructive_ids_test.go (each exported function that builds a "+
			"destructive argv from an identifier refuses a malformed one before building anything) before relying on the exemption "+
			"(OC-06, DEVDESK-803)", dir)
	}
	return ""
}

// internal/kind is exempt as a whole, file by file, and does not exist today. An
// exemption without a counterpart would be a hole, so the package cannot appear
// without the run-time test of internal/docker's own.
func TestAnExemptHomeHasItsRunTimeInvariant(t *testing.T) {
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range destructiveHomes {
		if p := exemptHomeProblem(root, dir); p != "" {
			t.Error(p)
		}
	}
}

func TestExemptHomeProblemOnSources(t *testing.T) {
	write := func(t *testing.T, files map[string]string) string {
		t.Helper()
		root := t.TempDir()
		for name, src := range files {
			full := filepath.Join(root, "internal", "kind", name)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}
	tests := []struct {
		name    string
		files   map[string]string
		wantErr bool
	}{
		{"no package yet", nil, false},
		{"code without the test", map[string]string{"runner.go": "package kind\n"}, true},
		{"code with an unrelated test", map[string]string{"runner.go": "package kind\n", "runner_test.go": "package kind\n"}, true},
		{"code with the test", map[string]string{
			"runner.go":               "package kind\n",
			"destructive_ids_test.go": "package kind\nfunc TestEveryDestructiveFunctionIsCovered(t *testing.T) {}\n",
		}, false},
		{"only a test file", map[string]string{"x_test.go": "package kind\n"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := exemptHomeProblem(write(t, tt.files), "internal/kind")
			if (got != "") != tt.wantErr {
				t.Errorf("problem = %q, want an error: %v", got, tt.wantErr)
			}
		})
	}
}

// ── The detector on sources ──────────────────────────────────────────────────
//
// Criterion 4: the guard is only worth something if it sees a violation. Each
// rule is run on sources that break it and on sources that look like a breach and
// are not.

type destructiveCase struct {
	name string
	file string
	src  string
	want []string // "line verb"
}

func TestDestructiveDetectorOnSources(t *testing.T) {
	const other = "internal/ui/other/x.go"
	tests := []destructiveCase{
		// criterion 4: a destructive call added elsewhere
		{"exec.Command docker rm", other, `package other
import "os/exec"
func f(id string) { _ = exec.Command("docker", "rm", id) }
`, []string{"3 rm"}},
		{"exec.Command podman stop", other, `package other
import "os/exec"
func f(id string) { _ = exec.Command("podman", "stop", id) }
`, []string{"3 stop"}},
		{"exec.Command docker kill", other, `package other
import "os/exec"
func f(id string) { _ = exec.Command("docker", "kill", id) }
`, []string{"3 kill"}},
		{"exec.Command docker rmi", other, `package other
import "os/exec"
func f(id string) { _ = exec.Command("docker", "rmi", "-f", id) }
`, []string{"3 rmi"}},
		{"exec.Command docker prune", other, `package other
import "os/exec"
func f() { _ = exec.Command("docker", "system", "prune", "-f") }
`, []string{"3 system prune"}},
		{"volume rm", other, `package other
import "os/exec"
func f(n string) { _ = exec.Command("docker", "volume", "rm", n) }
`, []string{"3 volume rm"}},
		{"network rm", other, `package other
import "os/exec"
func f(n string) { _ = exec.Command("docker", "network", "rm", n) }
`, []string{"3 network rm"}},
		{"container rm and its alias remove", other, `package other
import "os/exec"
func f(n string) {
	_ = exec.Command("docker", "container", "rm", n)
	_ = exec.Command("docker", "container", "remove", n)
}
`, []string{"4 container rm", "5 container remove"}},
		{"image prune", other, `package other
import "os/exec"
func f() { _ = exec.Command("docker", "image", "prune", "-f") }
`, []string{"3 image prune"}},
		{"kind delete cluster", other, `package other
import "os/exec"
func f(n string) { _ = exec.Command("kind", "delete", "cluster", "--name", n) }
`, []string{"3 delete cluster"}},
		{"kind delete clusters", other, `package other
import "os/exec"
func f() { _ = exec.Command("kind", "delete", "clusters", "--all") }
`, []string{"3 delete clusters"}},
		{"CommandContext", other, `package other
import ("context"; "os/exec")
func f(ctx context.Context, id string) { _ = exec.CommandContext(ctx, "docker", "rm", id) }
`, []string{"3 rm"}},
		{"a binary built at run time still has its words read", other, `package other
import "os/exec"
func f(bin, id string) { _ = exec.Command(bin, "rm", "-f", id) }
`, []string{"3 rm"}},
		{"the same call through a renamed os/exec", other, `package other
import run "os/exec"
func f(id string) { _ = run.Command("docker", "stop", id) }
`, []string{"3 stop"}},

		// the wider vocabulary and the verb after global options
		{"compose down", other, `package other
import "os/exec"
func f() { _ = exec.Command("docker", "compose", "down", "-v") }
`, []string{"3 compose down"}},
		{"compose rm", other, `package other
func f() []string { return []string{"compose", "rm", "-f"} }
`, []string{"2 compose rm"}},
		{"buildx prune", other, `package other
func f() []string { return []string{"buildx", "prune", "-f"} }
`, []string{"2 buildx prune"}},
		{"service rm; an untyped inner literal is not seen (limit)", other, `package other
func f() { _ = [][]string{{"stack", "rm", "x"}}; _ = []string{"service", "rm", "x"} }
`, []string{"2 service rm"}},
		{"secret, config, context, manifest and plugin rm", other, `package other
var a = []string{"secret", "rm", "x"}
var b = []string{"config", "rm", "x"}
var c = []string{"context", "rm", "x"}
var d = []string{"manifest", "rm", "x"}
var e = []string{"plugin", "rm", "x"}
`, []string{"2 secret rm", "3 config rm", "4 context rm", "5 manifest rm", "6 plugin rm"}},
		{"image untag", other, `package other
func f(ref string) []string { return []string{"image", "untag", ref} }
`, []string{"2 image untag"}},
		{"network disconnect", other, `package other
import "os/exec"
func f(n, c string) { _ = exec.Command("docker", "network", "disconnect", n, c) }
`, []string{"3 network disconnect"}},
		{"a global option before the verb, in a call", other, `package other
import "os/exec"
func f(id string) { _ = exec.Command("docker", "--context", "prod", "rm", id) }
`, []string{"3 rm"}},
		{"a global option before the verb, in a literal", other, `package other
func f(id string) []string { return []string{"--host", "tcp://x", "volume", "rm", id} }
`, []string{"2 volume rm"}},
		{"limit: an option between a group word and its verb hides it", other, `package other
func f() []string { return []string{"docker", "-H", "x", "compose", "-p", "y", "down"} }
`, nil},
		{"a verb after a variable option value is not seen", other, `package other
func f(ctx string) []string { return []string{"docker", "--context", ctx, "rm", "x"} }
`, nil},
		{"compose up is not destructive", other, `package other
func f() []string { return []string{"compose", "up", "-d"} }
`, nil},
		{"a noun with a non-destructive verb", other, `package other
func f() []string { return []string{"config", "ls", "context", "inspect"} }
`, nil},

		// an argv literal, however it is run afterwards
		{"an argv literal", other, `package other
func f(id string) []string { return []string{"rm", "-f", id} }
`, []string{"2 rm"}},
		{"an argv literal that starts with the binary", other, `package other
func f(id string) []string { return []string{"docker", "rmi", id} }
`, []string{"2 rmi"}},
		{"a grouped argv literal", other, `package other
var argv = []string{"volume", "rm", "pgdata"}
`, []string{"2 volume rm"}},
		{"a verb held in a file-level constant", other, `package other
const verb = "prune"
func f() []string { return []string{verb, "-f"} }
`, []string{"3 prune"}},
		{"a concatenated verb", other, `package other
func f() []string { return []string{"r" + "m", "x"} }
`, []string{"2 rm"}},

		// the helpers of internal/docker, copied elsewhere
		{"a mutate-like helper, verb after the label", other, `package other
func f(id string) error { return mutate("docker stop", "stop", id) }
`, []string{"2 stop"}},
		{"runner.Build", other, `package other
func f(id string) { _ = runner.Build("kill", id) }
`, []string{"2 kill"}},
		{"dockerOutput", other, `package other
func f(n string) { _, _ = dockerOutput("network", "rm", n) }
`, []string{"2 network rm"}},
		{"a prune helper", other, `package other
func f() { _, _ = prune("docker volume prune", "volume", "prune", "-f") }
`, []string{"2 volume prune"}},
		{"two sites are two reports, in line order", other, `package other
import "os/exec"
func f() { _ = exec.Command("docker", "stop", "a") }
func g() { _ = exec.Command("docker", "rm", "b") }
`, []string{"3 stop", "4 rm"}},

		// not a breach
		{"a read-only subcommand", other, `package other
import "os/exec"
func f() { _ = exec.Command("docker", "ps", "-a"); _ = exec.Command("docker", "volume", "ls") }
`, nil},
		{"restart, pause and create are not destructive verbs of this guard", other, `package other
import "os/exec"
func f(id string) { _ = exec.Command("docker", "restart", id); _ = exec.Command("docker", "network", "create", id) }
`, nil},
		{"kubectl delete is another guard's", other, `package other
import "os/exec"
func f() { _ = exec.Command("kubectl", "delete", "namespace", "bench") }
`, nil},
		{"the verb is a bare word in a message", other, `package other
import "fmt"
func f() error { return fmt.Errorf("rm failed") }
`, nil},
		{"a verb that is not the first word of an unknown call", other, `package other
func f(s string) bool { return strings.HasPrefix(s, "rm") || strings.Contains("stop", s) }
`, nil},
		{"a noun alone", other, `package other
func f() []string { return []string{"volume", "ls"} }
`, nil},
		{"a key binding named like a verb", other, `package other
var keys = map[string]bool{"stop": true, "kill": true}
`, nil},
		{"the binary position is not a verb", other, `package other
import "os/exec"
func f() { _ = exec.Command("rm") }
`, nil},
		{"a test file is not scanned", "internal/ui/other/x_test.go", `package other
import "os/exec"
func f() { _ = exec.Command("docker", "rm", "x") }
`, nil},
		{"internal/docker is read like any file: judgement is not the detector's", "internal/docker/containers.go", `package docker
func StopContainer(id string) error { return mutate("docker stop", "stop", id) }
`, []string{"2 stop"}},

		// the known limits, pinned so that lifting one is a visible change
		{"limit: an argv assembled word by word", other, `package other
func f(id string) []string { args := []string{"docker"}; args = append(args, "rm", id); return args }
`, nil},
		{"limit: a verb read from a variable", other, `package other
import "os/exec"
func f(verb, id string) { _ = exec.Command("docker", verb, id) }
`, nil},
		{"limit: a shell line", other, `package other
import "os/exec"
func f(id string) { _ = exec.Command("sh", "-c", "docker rm "+id) }
`, nil},
		{"limit: a function value", other, `package other
import "os/exec"
var start = exec.Command
func f(id string) { _ = start("docker", "rm", id) }
`, nil},
		{"limit: a constant from another file", other, `package other
func f(id string) []string { return []string{verbRemove, id} }
`, nil},
		{"limit: an argv of /bin/rm is reported (words, not programs)", other, `package other
func f(p string) []string { return []string{"rm", "-rf", p} }
`, []string{"2 rm"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sites, err := scanDestructive(tt.file, []byte(tt.src))
			if err != nil {
				t.Fatalf("parsing the case: %v", err)
			}
			var got []string
			for _, s := range sites {
				got = append(got, fmt.Sprintf("%d %s", s.Line, s.Verb))
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("sites = %v, want %v", got, tt.want)
			}
		})
	}
}

// A source that does not parse is an error, not a silent pass.
func TestDestructiveDetectorReportsASourceThatDoesNotParse(t *testing.T) {
	if _, err := scanDestructive("internal/x/x.go", []byte("package x\nfunc (")); err == nil {
		t.Error("scanDestructive accepted a source that does not parse")
	}
}

// The func label an exception is keyed by is the one of G2.
func TestDestructiveDetectorLabelsTheEnclosingFunction(t *testing.T) {
	src := `package p
type T struct{}
var x = []string{"rm", "a"}
func top() []string { return []string{"stop", "a"} }
func (T) value() []string { return []string{"kill", "a"} }
func (*T) pointer() []string { return []string{"rmi", "a"} }
`
	sites, err := scanDestructive("internal/p/p.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range sites {
		got = append(got, s.Func)
	}
	want := []string{"<package level>", "top", "(T).value", "(*T).pointer"}
	if !slices.Equal(got, want) {
		t.Errorf("labels = %v, want %v", got, want)
	}
}

// ── The judgement on in-memory modules ───────────────────────────────────────

// judgeDestructiveSources runs the detector and the judgement over a module given
// as sources, the way TestDestructiveVerbsStayInTheirPackage does over the
// repository.
func judgeDestructiveSources(t *testing.T, files map[string]string, exceptions []destructiveException, mustSee map[string][]string) []string {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var found []destructiveSite
	for _, name := range names {
		sites, err := scanDestructive(name, []byte(files[name]))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		found = append(found, sites...)
	}
	return judgeDestructive(found, exceptions, mustSee)
}

func TestDestructiveJudgement(t *testing.T) {
	const stopCall = "package p\nimport \"os/exec\"\nfunc run(id string) { _ = exec.Command(\"docker\", \"stop\", id) }\n"
	const rmCall = "package p\nimport \"os/exec\"\nfunc run(id string) { _ = exec.Command(\"docker\", \"rm\", id) }\n"
	const kindDelete = "package p\nimport \"os/exec\"\nfunc run(n string) { _ = exec.Command(\"kind\", \"delete\", \"cluster\", \"--name\", n) }\n"
	const noCall = "package p\nfunc run() {}\n"
	exc := func(file, fn string, sites int) destructiveException {
		return destructiveException{File: file, Func: fn, Sites: sites, Reason: "because"}
	}

	tests := []struct {
		name       string
		files      map[string]string
		exceptions []destructiveException
		mustSee    map[string][]string
		// wantAll are the fragments each of which some problem must contain;
		// wantNone, when set, requires there to be no problem at all.
		wantAll  []string
		wantNone bool
	}{
		{
			name:     "internal/docker may build them",
			files:    map[string]string{"internal/docker/containers.go": stopCall},
			wantNone: true,
		},
		{
			name:     "internal/kind may build them, in any of its files",
			files:    map[string]string{"internal/kind/cluster.go": kindDelete, "internal/docker/containers.go": stopCall},
			wantNone: true,
		},
		{
			// criterion 4: the report cites file and line
			name: "a destructive call added elsewhere fails with its file and line",
			files: map[string]string{
				"internal/docker/containers.go": stopCall,
				"internal/ui/other/open.go":     rmCall,
			},
			wantAll: []string{"internal/ui/other/open.go:3", "rm"},
		},
		{
			name: "kind delete is refused outside internal/kind although the package does not exist",
			files: map[string]string{
				"internal/docker/containers.go": stopCall,
				"internal/ui/other/open.go":     kindDelete,
			},
			wantAll: []string{"internal/ui/other/open.go:3", "delete cluster"},
		},
		{
			name: "a subpackage of internal/docker is not internal/docker",
			files: map[string]string{
				"internal/docker/containers.go":   stopCall,
				"internal/docker/engine/other.go": rmCall,
			},
			wantAll: []string{"internal/docker/engine/other.go:3"},
		},
		{
			name: "a sibling package with a similar name is not a home",
			files: map[string]string{
				"internal/docker/containers.go": stopCall,
				"internal/dockerish/x.go":       rmCall,
			},
			wantAll: []string{"internal/dockerish/x.go:3"},
		},
		{
			name: "a named exception lets its function through",
			files: map[string]string{
				"internal/docker/containers.go": stopCall,
				"internal/ui/other/open.go":     rmCall,
			},
			exceptions: []destructiveException{exc("internal/ui/other/open.go", "run", 1)},
			wantNone:   true,
		},
		{
			name: "an exception covers its function, not the file",
			files: map[string]string{
				"internal/docker/containers.go": stopCall,
				"internal/ui/other/open.go":     rmCall + "func second() { _ = exec.Command(\"docker\", \"kill\", \"x\") }\n",
			},
			exceptions: []destructiveException{exc("internal/ui/other/open.go", "run", 1)},
			wantAll:    []string{"internal/ui/other/open.go:4"},
		},
		{
			name: "a second site in an excepted function is not covered by the first one's reason",
			files: map[string]string{
				"internal/docker/containers.go": stopCall,
				"internal/ui/other/open.go": "package p\nimport \"os/exec\"\n" +
					"func run() { _ = exec.Command(\"docker\", \"rm\", \"a\"); _ = exec.Command(\"docker\", \"stop\", \"b\") }\n",
			},
			exceptions: []destructiveException{exc("internal/ui/other/open.go", "run", 1)},
			wantAll:    []string{"covers 1 site(s) but the function has 2", "internal/ui/other/open.go:3"},
		},
		{
			name: "an exception whose code is gone fails and is named",
			files: map[string]string{
				"internal/docker/containers.go": stopCall,
				"internal/ui/other/open.go":     noCall,
			},
			exceptions: []destructiveException{exc("internal/ui/other/open.go", "run", 1)},
			wantAll:    []string{"the exception still exists", "internal/ui/other/open.go run"},
		},
		{
			name:       "an exception for a file that is gone fails too",
			files:      map[string]string{"internal/docker/containers.go": stopCall},
			exceptions: []destructiveException{exc("internal/ui/gone/gone.go", "run", 1)},
			wantAll:    []string{"the exception still exists", "internal/ui/gone/gone.go run"},
		},
		{
			name: "an exception without a reason fails",
			files: map[string]string{
				"internal/docker/containers.go": stopCall,
				"internal/ui/other/open.go":     rmCall,
			},
			exceptions: []destructiveException{{File: "internal/ui/other/open.go", Func: "run", Sites: 1, Reason: "  "}},
			wantAll:    []string{"has no reason"},
		},
		{
			name:       "an exception for a home is dead weight",
			files:      map[string]string{"internal/docker/containers.go": stopCall},
			exceptions: []destructiveException{exc("internal/docker/containers.go", "run", 1)},
			wantAll:    []string{"need none"},
		},
		{
			name:    "a verb internal/docker is known to build but the guard no longer sees fails",
			files:   map[string]string{"internal/docker/containers.go": noCall},
			mustSee: map[string][]string{"internal/docker": {"stop"}},
			wantAll: []string{`internal/docker builds "stop" today`},
		},
		{
			name:     "a must-see verb seen in internal/docker passes",
			files:    map[string]string{"internal/docker/containers.go": stopCall},
			mustSee:  map[string][]string{"internal/docker": {"stop"}},
			wantNone: true,
		},
		{
			name:    "a must-see verb seen only in internal/kind does not count for internal/docker",
			files:   map[string]string{"internal/kind/cluster.go": "package p\nfunc run() []string { return []string{\"stop\", \"x\"} }\n"},
			mustSee: map[string][]string{"internal/docker": {"stop"}},
			wantAll: []string{`internal/docker builds "stop" today`},
		},
		// OC-59b2 (DEVDESK-970): the table is by home.
		{
			name:     "a must-see verb of internal/kind seen in internal/kind passes",
			files:    map[string]string{"internal/kind/argv.go": kindDelete, "internal/docker/containers.go": stopCall},
			mustSee:  map[string][]string{"internal/docker": {"stop"}, "internal/kind": {"delete cluster"}},
			wantNone: true,
		},
		{
			name:    "a must-see verb of internal/kind that internal/kind no longer builds fails and names the home",
			files:   map[string]string{"internal/kind/argv.go": noCall, "internal/docker/containers.go": stopCall},
			mustSee: map[string][]string{"internal/docker": {"stop"}, "internal/kind": {"delete cluster"}},
			wantAll: []string{`internal/kind builds "delete cluster" today`},
		},
		{
			name:    "a verb of internal/kind seen only in internal/docker does not count for internal/kind",
			files:   map[string]string{"internal/docker/containers.go": "package p\nfunc run() []string { return []string{\"delete\", \"cluster\"} }\n"},
			mustSee: map[string][]string{"internal/kind": {"delete cluster"}},
			wantAll: []string{`internal/kind builds "delete cluster" today`},
		},
		{
			name:    "a verb of internal/docker seen only in internal/kind does not count for internal/docker, whatever the other home holds",
			files:   map[string]string{"internal/kind/argv.go": kindDelete},
			mustSee: map[string][]string{"internal/docker": {"delete cluster"}, "internal/kind": {"delete cluster"}},
			wantAll: []string{`internal/docker builds "delete cluster" today`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems := judgeDestructiveSources(t, tt.files, tt.exceptions, tt.mustSee)
			if tt.wantNone {
				if len(problems) != 0 {
					t.Errorf("problems = %q, want none", problems)
				}
				return
			}
			for _, want := range tt.wantAll {
				if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, want) }) {
					t.Errorf("no problem contains %q; problems = %q", want, problems)
				}
			}
		})
	}
}

// The exported-argv check on sources.
func TestExportedArgvTakers(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"an exported function with a variadic string", "package docker\nfunc Run(args ...string) {}\n", []string{"Run"}},
		{"an unexported helper", "package docker\nfunc run(args ...string) {}\n", nil},
		{"a method of an unexported type", "package docker\ntype cli struct{}\nfunc (cli) Build(args ...string) {}\n", nil},
		{"a method of an exported type", "package docker\ntype Cli struct{}\nfunc (*Cli) Build(args ...string) {}\n", []string{"(*Cli).Build"}},
		{"a slice of IDs is not an argv", "package docker\nfunc Digests(ids []string) {}\n", nil},
		{"a variadic of another type", "package docker\nfunc Pick(n ...int) {}\n", nil},
		{"a test file is not read", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string][]byte{"internal/docker/x.go": []byte(tt.src)}
			if tt.src == "" {
				files = map[string][]byte{"internal/docker/x_test.go": []byte("package docker\nfunc Run(args ...string) {}\n")}
			}
			got, err := exportedArgvTakers(files)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("exportedArgvTakers = %v, want %v", got, tt.want)
			}
		})
	}
}

// The module's exceptions are well formed, whatever the sources hold: a typo in a
// path would otherwise read as "no site, no problem".
func TestDestructiveExceptionsAreWellFormed(t *testing.T) {
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range destructiveExceptions {
		key := e.File + " " + e.Func
		if seen[key] {
			t.Errorf("exception %s is listed twice", key)
		}
		seen[key] = true
		if strings.TrimSpace(e.Reason) == "" || e.Sites < 1 {
			t.Errorf("exception %s needs a reason and at least one site", key)
		}
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(e.File))); err != nil {
			t.Errorf("exception %s names a file that cannot be read: %v", key, err)
		}
	}
	for _, home := range destructiveHomes {
		if !strings.HasPrefix(home, "internal/") || strings.HasSuffix(home, "/") {
			t.Errorf("home %q must be a slash path from the module root, without a trailing slash", home)
		}
	}
}

// ── OC-59b2: the table of must-see verbs is by home ──────────────────────────

// Every home has an entry and every entry is a home: a home added to destructiveHomes without the
// verbs it builds would pass blind, and an entry for a directory that is not a home is dead.
func TestDestructiveMustSeeHasOneEntryPerHome(t *testing.T) {
	for _, home := range destructiveHomes {
		if len(destructiveMustSee[home]) == 0 {
			t.Errorf("destructiveMustSee has no verb for %s: the guard would pass blind if its detector went blind", home)
		}
	}
	for home := range destructiveMustSee {
		if !contains(destructiveHomes, home) {
			t.Errorf("destructiveMustSee names %s, which is not in destructiveHomes", home)
		}
	}
	if !contains(destructiveMustSee["internal/kind"], "delete cluster") {
		t.Errorf("destructiveMustSee[internal/kind] = %q, want it to hold `delete cluster` (deleteArgv, OC-59b2)", destructiveMustSee["internal/kind"])
	}
	for _, verb := range []string{"stop", "kill", "rm", "rmi", "volume rm", "network rm", "network prune"} {
		if !contains(destructiveMustSee["internal/docker"], verb) {
			t.Errorf("destructiveMustSee[internal/docker] lost %q: the table only grows", verb)
		}
	}
}
