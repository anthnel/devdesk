package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// OC-50 (DEVDESK-865), guard G9, requirement S7: DevDesk never reads a Compose
// file or a .env, never looks for one, and never starts `compose`. A repository
// the user opens is untrusted: a Compose file can name an image, a build
// context, a command or an environment, and a .env holds secrets. S7 says no
// .env is copied or cached and no Compose file is searched for automatically;
// this guard keeps the whole module from ever doing either, so the story that
// adds Compose projects (OC-51 onward) reads only what the engine reports
// (the com.docker.compose.* labels), never a file of the repository.
//
// A static test in the vein of guards G2, G3 and G8 (launch_guard_test.go,
// destructive_guard_test.go, pull_guard_test.go, whose helpers it reuses:
// importName, constString, fileConsts, funcLabel, execCallee, calleeName,
// isStringSlice, argvCallees, scanDestructiveTree, launchModuleRoot,
// launchGuardMinimum, contains): it reads every non-test .go file of the module
// with go/parser, no type information, and reports, with file and line, each
// place that spells a Compose or .env file name, or an argv that holds the word
// compose. _test.go files are not scanned (the canary tests that plant a decoy
// .env and a compose.yaml are the run-time half: compose_decoy_test.go,
// compose_decoy_actions_test.go in internal/ui/containers and compose_decoy_test.go,
// compose_decoy_surfaces_test.go in internal/app).
//
// What counts as a site (each is reported once):
//
//	file name   a string literal, or a folded constant or concatenation of
//	            literals, whose base name (after the last / or \, any letter case)
//	            is one of: compose.y(a)ml, docker-compose.y(a)ml,
//	            podman-compose.y(a)ml and their override or environment variants
//	            (compose.override.yaml, docker-compose.prod.yml), `.env` or
//	            `.env.<anything>`; or a glob that contains "compose" or "env" and
//	            matches one of those names (compose.y*ml, docker-compose*, *.env,
//	            .env*). It does not matter whether the literal is handed to
//	            os.Open, ReadFile, Stat, Glob, WalkDir, filepath.Join, a struct
//	            field or a map key: the name is spelled, so it is a site. That is
//	            deliberate. The module has no reason to spell one, and a reviewer
//	            reads an exception better than a detector that guesses which
//	            callee reads.
//	argv        a []string composite literal, or the arguments of exec.Command /
//	            exec.CommandContext (the binary included), or of one of the
//	            helpers that take an argv (argvCallees), in which an element folds
//	            to compose, docker-compose, podman-compose or compose-spec (any
//	            letter case, a path and ".exe" ignored).
//
// What does not count: a comment, the word compose inside a longer string (a UI
// sentence, a log line, an error), overlay.Compose and any other identifier,
// "composer.json", "versions.env" (a name that merely ends in .env is not a
// .env), ".envrc", and the file name "config-*.yaml" of the context files.
//
// An exception is keyed by file and function, carries the exact number of sites
// and a reason, exactly as launchException and pullException: an entry whose
// code is gone, whose count differs or that has no reason fails the test. The
// list is a debt register that shrinks.
//
// Limits, stated here and not hidden (G2, G3 and G8 say the same of themselves):
//
//   - A file name built at run time (name + ".yaml", fmt.Sprintf("%s.env", x),
//     strings.Join), read from a variable, a field, an environment variable
//     (COMPOSE_FILE, COMPOSE_PROJECT_NAME, COMPOSE_ENV_FILES) or a function
//     result, and a constant defined in another file are not seen.
//   - A directory walk that reads every *.yaml or *.yml file and decides by
//     content (internal/k8s Discover does) never spells a Compose name, so it is
//     not seen, though it opens a compose.yaml when the repository has one. The
//     glob rule needs "compose" or "env" in the pattern for that reason: a bare
//     *.yaml is not reported.
//   - An external binary DevDesk starts (Trivy, Gitleaks, plumber, kubeconform,
//     git) may read a Compose file or a .env on its own; that is the tool's
//     business and not part of this perimeter.
//   - A word list built word by word (args = append(args, "compose")), a verb
//     from a variable, a shell line ("sh", "-c", "docker compose up") and a
//     function value (start := exec.Command) are not seen.
//   - An argv is recognised by its syntax: a []string literal, exec.Command and
//     CommandContext, and the helpers of argvCallees. Not seen: a named slice type
//     (type argv []string; argv{"compose"}), an array ([2]string{"docker", "compose"}),
//     append([]string{"docker"}, "compose"), and a helper that takes an argv and is not
//     in argvCallees. The module holds none of these today for the word compose
//     (checked: no named []string type and no array literal spells it).
//   - The bare stems docker-compose, podman-compose and any literal that starts with
//     "compose.", "docker-compose." or "podman-compose." are reported as file names
//     outside an argv; the bare word "compose" is only an argv word (it is too common
//     as a plain word to be a name).
//   - Only literals that spell the name EXACTLY are seen: "docker-compose.yml"
//     inside "see docker-compose.yml for details" is a sentence, not a name.
//   - docs-site, testdata, vendor and every directory that starts with a dot are
//     not walked (the walk is the one of G2); non-Go sources (scripts, workflows,
//     mise.toml) are not read.

// composeKind says what a site is.
const (
	composeKindFile = "file name"
	composeKindArgv = "argv"
)

// composeWords are the words that make an argv a Compose argv.
var composeWords = []string{"compose", "docker-compose", "podman-compose", "compose-spec"}

// composeFileRE matches the base name (lower case) of a Compose file, with the
// variants Compose itself reads or a team writes (compose.override.yaml,
// docker-compose.prod.yml, docker-compose-prod.yml, compose-dev.yaml, docker-compose_dev.yml).
var composeFileRE = regexp.MustCompile(`^(?:docker-|podman-)?compose[-._a-z0-9]*\.ya?ml$`)

// composeGlobProbes are the names a glob must match to count as a search for a
// Compose file or a .env.
var composeGlobProbes = []string{
	"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml",
	"podman-compose.yaml", "compose.override.yaml", "docker-compose.override.yml", "docker-compose-prod.yml",
	".env", ".env.local", ".env.production",
}

// composeMustSee are synthetic sources, each of which the detector must
// report. The guard fails when it stops seeing one: it would be passing because the
// detector went blind, not because nothing reads a Compose file. (The module itself may have
// no site left, so the proof is on sources held in memory, as TestComposeDetectorOnSources.)
var composeMustSee = []struct {
	Name string
	Kind string
	Src  string
}{
	{"compose.yaml", composeKindFile, `package p
import "os"
func f() { _, _ = os.ReadFile("compose.yaml") }
`},
	{"docker-compose.yml", composeKindFile, `package p
import "os"
func f() { _, _ = os.Open("docker-compose.yml") }
`},
	{".env", composeKindFile, `package p
import "os"
func f() { _, _ = os.ReadFile(".env") }
`},
	{".env.local", composeKindFile, `package p
func f() string { return ".env.local" }
`},
	{"a glob", composeKindFile, `package p
import "path/filepath"
func f() { _, _ = filepath.Glob("compose.y*ml") }
`},
	{"docker compose argv", composeKindArgv, `package p
import "os/exec"
func f() { _ = exec.Command("docker", "compose", "up") }
`},
	{"a compose word list", composeKindArgv, `package p
func f() []string { return []string{"-p", "x", "compose", "ps"} }
`},
	{"docker-compose binary", composeKindArgv, `package p
import "os/exec"
func f() { _ = exec.Command("docker-compose", "up") }
`},
}

// composeException is a function that spells a Compose or .env name, or a compose
// argv, and why it may. Same rules as launchException, destructiveException and
// pullException: keyed by file and function, Sites is the exact count, a debt
// register that shrinks, an entry whose code is gone fails the test. A new one needs
// a reason a reviewer can disagree with.
type composeException struct {
	File   string // slash path from the module root
	Func   string // see funcLabel
	Sites  int
	Reason string
}

// composeExceptions is the register of the two places that spell one of these names, both
// permanent: neither opens a Compose file or reads a .env.
var composeExceptions = []composeException{
	{
		File:  "internal/ui/fileicon/fileicon.go",
		Func:  "<package level>",
		Sites: 6,
		Reason: "the name-to-icon tables of :files and ws (basenames: four Compose names and .env; " +
			"extensions: .env). They match the name of an entry the user already sees in a listing " +
			"and pick an icon; no file is opened or read, and none is searched for",
	},
	{
		File:  "internal/scan/buildcontext.go",
		Func:  "<package level>",
		Sites: 1,
		Reason: "sensitiveNames: the names whose copy into an image CheckBuildContext reports " +
			"(DEVDESK-CTX-002). The check enumerates names with os.ReadDir and sensitiveCandidates " +
			"(a bounded filepath.WalkDir); the content of a .env is never opened or read. It runs from a " +
			"scan of a directory, never from an action on a container project",
	},
	{
		File:  "internal/scan/buildcontext.go",
		Func:  "isSensitiveName",
		Sites: 1,
		Reason: "the .env.<suffix> prefix of the same name check (a template such as .env.example is " +
			"let through): a comparison on a directory entry's name by sensitiveCandidates, " +
			"which never reads the file",
	},
}

// composeSite is one place that spells a Compose file name or a compose argv.
type composeSite struct {
	File string // slash path from the module root
	Line int
	Func string
	Kind string // composeKindFile or composeKindArgv
	Word string // the base name or the word that matched
	What string
}

func (s composeSite) String() string {
	return fmt.Sprintf("%s:%d: %s (in %s)", s.File, s.Line, s.What, s.Func)
}

// ── Detector ─────────────────────────────────────────────────────────────────

// composeFileWord returns the base name of s when s names a Compose file, a .env
// or a glob that searches for one, "" otherwise.
func composeFileWord(s string) string {
	base := s
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		base = s[i+1:]
	}
	low := strings.ToLower(base)
	switch {
	case low == "":
		return ""
	case low == ".env", strings.HasPrefix(low, ".env."):
		return base
	case composeFileRE.MatchString(low):
		return base
	case low == "docker-compose", low == "podman-compose",
		strings.HasPrefix(low, "compose."), strings.HasPrefix(low, "docker-compose."), strings.HasPrefix(low, "podman-compose."):
		// A bare stem or a stem with a dot (the start of a name built next to it, or the
		// pattern of a suffix search): spelled outside an argv, it is a name, not a verb.
		return base
	case strings.ContainsAny(low, "*?[") && (strings.Contains(low, "compose") || strings.Contains(low, "env")):
		for _, probe := range composeGlobProbes {
			if ok, err := path.Match(low, probe); err == nil && ok {
				return base
			}
		}
	}
	return ""
}

// composeArgvWord returns s when s, a word of an argv or the binary of a command,
// is a Compose word: the base of a path, without ".exe", any case.
func composeArgvWord(s string) string {
	name := s
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSuffix(strings.ToLower(name), ".exe")
	if slices.Contains(composeWords, name) {
		return s
	}
	return ""
}

// firstComposeArgvWord folds each of exprs and returns the first that is a compose word.
func firstComposeArgvWord(exprs []ast.Expr, consts map[string]string) string {
	for _, e := range exprs {
		if s, ok := constString(e, consts, nil); ok {
			if w := composeArgvWord(s); w != "" {
				return w
			}
		}
	}
	return ""
}

// scanCompose parses src as the file name (a slash path from the module root) and
// returns its sites ordered by line. A _test.go file has none.
func scanCompose(name string, src []byte) ([]composeSite, error) {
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

	var out []composeSite
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		add := func(pos token.Pos, kind, word, what string) {
			out = append(out, composeSite{File: name, Line: fset.Position(pos).Line, Func: label, Kind: kind, Word: word, What: what})
		}
		checkName := func(pos token.Pos, s string) {
			if w := composeFileWord(s); w != "" {
				add(pos, composeKindFile, w, fmt.Sprintf("the file name %q", w))
			}
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ImportSpec:
				return false // an import path is not a file name
			case *ast.BinaryExpr:
				if n.Op != token.ADD {
					return true
				}
				// "docker-" + "compose.yml": judged once, folded; a concatenation
				// that holds a variable falls through to its literal operands.
				if s, ok := constString(n, consts, nil); ok {
					checkName(n.Pos(), s)
					return false
				}
			case *ast.BasicLit:
				if n.Kind != token.STRING {
					return true
				}
				if s, err := strconv.Unquote(n.Value); err == nil {
					checkName(n.Pos(), s)
				}
			case *ast.CompositeLit:
				if !isStringSlice(n.Type) {
					return true
				}
				if w := firstComposeArgvWord(n.Elts, consts); w != "" {
					add(n.Pos(), composeKindArgv, w, fmt.Sprintf("an argv literal with the word %q", w))
				}
			case *ast.CallExpr:
				fn, binIdx := execCallee(n.Fun, execName)
				callee := calleeName(n.Fun)
				start := -1
				switch {
				case fn != "":
					start = binIdx // the binary counts: exec.Command("docker-compose", ...)
				case contains(argvCallees, callee):
					start = 0
				}
				if start >= 0 && start < len(n.Args) {
					if w := firstComposeArgvWord(n.Args[start:], consts); w != "" {
						add(n.Pos(), composeKindArgv, w, fmt.Sprintf("a call to %s with the word %q", callee, w))
					}
				}
			}
			return true
		})
	}
	// A bare stem (docker-compose) that is an argv word is both a file-name stem and an
	// argv word: report it once, as the argv it is, when the argv half sees it on the line.
	all := slices.Clone(out) // the predicate reads the list while DeleteFunc compacts it
	out = slices.DeleteFunc(out, func(s composeSite) bool {
		return s.Kind == composeKindFile && composeArgvWord(s.Word) != "" &&
			slices.ContainsFunc(all, func(a composeSite) bool {
				return a.Kind == composeKindArgv && a.Line == s.Line && a.Func == s.Func && strings.EqualFold(path.Base(strings.ReplaceAll(a.Word, `\`, "/")), s.Word)
			})
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out, nil
}

// ── Judgement ────────────────────────────────────────────────────────────────

// judgeCompose turns the sites found into the problems to report: a site without an
// exception, an exception whose count is not the number of sites, an exception whose
// code is gone or that is not well formed.
func judgeCompose(found []composeSite, exceptions []composeException) []string {
	var problems []string
	byFunc := map[string][]composeSite{}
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
			problems = append(problems, fmt.Sprintf("exception %s %s has no reason: say why it may spell a Compose file or run compose", e.File, e.Func))
		case len(sites) == 0:
			problems = append(problems, fmt.Sprintf(
				"the exception still exists but its code is gone: %s %s has no site left; delete it from composeExceptions",
				e.File, e.Func))
		case len(sites) != e.Sites:
			problems = append(problems, fmt.Sprintf(
				"exception %s %s covers %d site(s) but the function has %d: %s",
				e.File, e.Func, e.Sites, len(sites), joinCompose(sites)))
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
			switch s.Kind {
			case composeKindArgv:
				problems = append(problems, fmt.Sprintf(
					"%s: DevDesk never starts compose, it reads what the engine reports "+
						"(OC-50, DEVDESK-865, S7)", s))
			default:
				problems = append(problems, fmt.Sprintf(
					"%s: DevDesk never reads, lists or searches for a Compose file or a .env "+
						"(OC-50, DEVDESK-865, S7)", s))
			}
		}
	}
	return problems
}

func joinCompose(sites []composeSite) string {
	parts := make([]string, len(sites))
	for i, s := range sites {
		parts[i] = fmt.Sprintf("%s:%d", s.File, s.Line)
	}
	return strings.Join(parts, ", ")
}

// ── The module ───────────────────────────────────────────────────────────────

var (
	composeScanOnce  sync.Once
	composeScanSites []composeSite
	composeScanFiles int
	composeScanErr   error
)

// scanComposeRepo scans the module that holds this package, once per test process.
func scanComposeRepo(t *testing.T) []composeSite {
	t.Helper()
	composeScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			composeScanErr = err
			return
		}
		composeScanSites, composeScanFiles, composeScanErr = scanDestructiveTree(root, scanCompose)
	})
	if composeScanErr != nil {
		t.Fatalf("scanning the module for Compose files: %v", composeScanErr)
	}
	if composeScanFiles < launchGuardMinimum {
		t.Fatalf("the compose guard read %d files, want the whole module (at least %d)", composeScanFiles, launchGuardMinimum)
	}
	return composeScanSites
}

// Criteria 1 and 3 on the real module: no code outside a declared exception spells a
// Compose file name, a .env or a compose argv, and an exception whose code is gone, whose
// count differs or that has no reason fails.
func TestNoComposeFileIsRead(t *testing.T) {
	for _, p := range judgeCompose(scanComposeRepo(t), composeExceptions) {
		t.Error(p)
	}
}

// Criterion 1 on the real module, the other way: a read or a launch added anywhere,
// here as a source held in memory, fails the guard and names where. The added source is
// judged on its own, so the answer does not depend on what the module holds today.
func TestAComposeReadAddedElsewhereFailsTheGuard(t *testing.T) {
	scanComposeRepo(t) // the whole module is read, or the guard is not on the module at all
	added := map[string]string{
		"internal/ui/containers/project.go": `package containers
import "os"
func project() ([]byte, error) { return os.ReadFile("compose.yaml") }
`,
		"internal/docker/env.go": `package docker
import ("os"; "path/filepath")
func env(dir string) ([]byte, error) { return os.ReadFile(filepath.Join(dir, ".env")) }
`,
		"internal/mcp/up.go": `package mcp
import "os/exec"
func up() error { return exec.Command("docker", "compose", "up", "-d").Run() }
`,
		"internal/docker/projects.go": `package docker
func projectArgv(name string) []string { return []string{"compose", "-p", name, "ps"} }
`,
	}
	for file, src := range added {
		t.Run(file, func(t *testing.T) {
			sites, err := scanCompose(file, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) == 0 {
				t.Fatal("the detector saw nothing in the added source")
			}
			got := judgeCompose(sites, composeExceptions)
			if !strings.Contains(strings.Join(got, "\n"), file+":") {
				t.Fatalf("a Compose read added in %s did not fail the guard: %q", file, got)
			}
		})
	}
}

// ── The detector on sources ──────────────────────────────────────────────────

// composeCase is a source and the sites the detector must find in it, as
// "<line> <kind> <word>".
type composeCase struct {
	name string
	file string
	src  string
	want []string
}

func TestComposeDetectorOnSources(t *testing.T) {
	const file = "internal/other/x.go"
	tests := []composeCase{
		// ── file names, in the calls that read or enumerate
		{"ReadFile compose.yaml", file, `package p
import "os"
func f() { _, _ = os.ReadFile("compose.yaml") }
`, []string{"3 file name compose.yaml"}},
		{"Open docker-compose.yml", file, `package p
import "os"
func f() { _, _ = os.Open("docker-compose.yml") }
`, []string{"3 file name docker-compose.yml"}},
		{"Stat in a joined path", file, `package p
import ("os"; "path/filepath")
func f(dir string) { _, _ = os.Stat(filepath.Join(dir, "docker-compose.override.yaml")) }
`, []string{"3 file name docker-compose.override.yaml"}},
		{"a .env", file, `package p
import "os"
func f() { _, _ = os.ReadFile(".env") }
`, []string{"3 file name .env"}},
		{"a .env.<suffix>", file, `package p
import "os"
func f() { _, _ = os.ReadFile(".env.production") }
`, []string{"3 file name .env.production"}},
		{"a .env under a directory", file, `package p
func f() string { return "config/app/.env" }
`, []string{"2 file name .env"}},
		{"a Windows path", file, "package p\nfunc f() string { return `C:\\work\\app\\COMPOSE.YML` }\n",
			[]string{"2 file name COMPOSE.YML"}},
		{"a podman compose file", file, `package p
func f() string { return "podman-compose.yaml" }
`, []string{"2 file name podman-compose.yaml"}},
		{"an override with an environment", file, `package p
func f() string { return "compose.prod.yml" }
`, []string{"2 file name compose.prod.yml"}},
		{"a constant", file, `package p
const composeName = "compose.yml"
func f() string { return composeName }
`, []string{"2 file name compose.yml"}},
		{"a folded concatenation", file, `package p
const prefix = "docker-"
func f() string { return prefix + "compose.yml" }
`, []string{"3 file name docker-compose.yml"}},
		{"a concatenation with a variable", file, `package p
func f(dir string) string { return dir + "/compose.yaml" }
`, []string{"2 file name compose.yaml"}},
		{"a struct field and a map key", file, `package p
type T struct{ Name string }
var a = T{Name: ".env"}
var b = map[string]bool{"compose.yaml": true}
`, []string{"3 file name .env", "4 file name compose.yaml"}},
		{"a dash between the stem and the environment", file, `package p
func f() string { return "docker-compose-prod.yml" }
`, []string{"2 file name docker-compose-prod.yml"}},
		{"compose-dev.yaml", file, `package p
func f() string { return "compose-dev.yaml" }
`, []string{"2 file name compose-dev.yaml"}},
		{"an underscore variant", file, `package p
func f() string { return "docker-compose_dev.yml" }
`, []string{"2 file name docker-compose_dev.yml"}},
		{"a glob with a dash", file, `package p
import "path/filepath"
func f() { _, _ = filepath.Glob("docker-compose-*.yml") }
`, []string{"3 file name docker-compose-*.yml"}},
		{"a bare docker-compose outside an argv", file, `package p
func f() string { return "docker-compose" }
`, []string{"2 file name docker-compose"}},
		{"a bare podman-compose outside an argv", file, `package p
func f() string { return "podman-compose" }
`, []string{"2 file name podman-compose"}},
		{"compose. and docker-compose. stems", file, `package p
func f() []string { return []string{"compose.", "docker-compose."} }
`, []string{"2 file name compose.", "2 file name docker-compose."}},
		{"a named slice type is not seen (limit)", file, `package p
type argv []string
func f() argv { return argv{"compose", "up"} }
`, nil},
		{"an array is not seen (limit)", file, `package p
func f() [2]string { return [2]string{"docker", "compose"} }
`, nil},
		{"append to a literal is not seen (limit)", file, `package p
func f() []string { return append([]string{"docker"}, "compose") }
`, nil},
		{"a glob of compose files", file, `package p
import "path/filepath"
func f() { _, _ = filepath.Glob("compose.y*ml") }
`, []string{"3 file name compose.y*ml"}},
		{"a glob of docker-compose files", file, `package p
import "path/filepath"
func f(dir string) { _, _ = filepath.Glob(filepath.Join(dir, "docker-compose*")) }
`, []string{"3 file name docker-compose*"}},
		{"a *.env glob", file, `package p
import "path/filepath"
func f() { _, _ = filepath.Glob("*.env") }
`, []string{"3 file name *.env"}},
		{"a .env* glob", file, `package p
import "path/filepath"
func f() { _, _ = filepath.Glob(".env*") }
`, []string{"3 file name .env*"}},
		{"two names in one function", file, `package p
func f() []string { return []string{".env", "compose.yaml"} }
`, []string{"2 file name .env", "2 file name compose.yaml"}},

		// ── argv
		{"docker compose up", file, `package p
import "os/exec"
func f() { _ = exec.Command("docker", "compose", "up") }
`, []string{"3 argv compose"}},
		{"CommandContext with a path", file, `package p
import ("context"; "os/exec")
func f(ctx context.Context) { _ = exec.CommandContext(ctx, "/usr/bin/docker-compose", "up") }
`, []string{"3 argv /usr/bin/docker-compose"}},
		{"podman-compose.exe", file, `package p
import "os/exec"
func f() { _ = exec.Command("Podman-Compose.EXE", "ps") }
`, []string{"3 argv Podman-Compose.EXE"}},
		{"a word list", file, `package p
func f() []string { return []string{"-H", "x", "compose", "-p", "y", "down"} }
`, []string{"2 argv compose"}},
		{"a word list with a constant", file, `package p
const verb = "compose"
func f() []string { return []string{"docker", verb, "ps"} }
`, []string{"3 argv compose"}},
		{"an argv helper", file, `package p
func f() { _, _ = dockerOutput("compose", "ls") }
`, []string{"2 argv compose"}},
		{"compose-spec", file, `package p
func f() []string { return []string{"compose-spec"} }
`, []string{"2 argv compose-spec"}},
		{"a renamed os/exec", file, `package p
import run "os/exec"
func f() { _ = run.Command("docker", "compose") }
`, []string{"3 argv compose"}},
		{"a dot import of os/exec", file, `package p
import . "os/exec"
func f() { _ = Command("docker-compose") }
`, []string{"3 argv docker-compose"}},

		// ── not a site
		{"a comment", file, `package p
// compose.yaml and .env are never read; docker compose up neither.
func f() {}
`, nil},
		{"a UI sentence", file, `package p
func f() string { return "No compose.yaml found in this directory" }
`, nil},
		{"a log line", file, `package p
import "fmt"
func f() error { return fmt.Errorf("compose is not supported: .env ignored") }
`, nil},
		{"overlay.Compose", file, `package p
func f() []string { return overlay.Compose(nil, nil, 0, 0, 0) }
`, nil},
		{"composer.json", file, `package p
func f() string { return "composer.json" }
`, nil},
		{"versions.env is not a .env", file, `package p
func f() string { return "tools/engine-vms/versions.env" }
`, nil},
		{".envrc", file, `package p
func f() string { return ".envrc" }
`, nil},
		{"an environment word", file, `package p
func f() string { return "env" }
`, nil},
		{"a config file glob", file, `package p
func f() string { return "config-*.yaml" }
`, nil},
		{"a bare star", file, `package p
func f() string { return "*" }
`, nil},
		{"compose as a plain word", file, `package p
import "strings"
func f(s string) bool { return strings.Contains(s, "compose") }
`, nil},
		{"a word list that is not compose", file, `package p
func f() []string { return []string{"composer", "install"} }
`, nil},
		{"git pull", file, `package p
import "os/exec"
func f() { _ = exec.Command("git", "pull") }
`, nil},
		{"an import path", file, `package p
import _ "example.com/x/docker-compose.yml"
`, nil},
		{"a test file is not scanned", "internal/other/x_test.go", `package p
func f() string { return "compose.yaml" }
`, nil},
		{"a variable is not seen (limit)", file, `package p
func f(name string) string { return name }
`, nil},
		{"a built name is not seen (limit)", file, `package p
import "fmt"
func f(base string) string { return fmt.Sprintf("%s.yaml", base) }
`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sites, err := scanCompose(tt.file, []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range sites {
				got = append(got, fmt.Sprintf("%d %s %s", s.Line, s.Kind, s.Word))
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("sites = %q, want %q", got, tt.want)
			}
		})
	}
}

// composeMustSee: the detector reports each of the synthetic sources that stand for what the
// module could one day spell. A detector gone blind (a renamed helper, a wrong import
// name) would make TestNoComposeFileIsRead pass for nothing.
func TestComposeDetectorStillSeesWhatItMustSee(t *testing.T) {
	if len(composeMustSee) == 0 {
		t.Fatal("composeMustSee is empty: nothing proves the detector sees anything")
	}
	for _, m := range composeMustSee {
		t.Run(m.Name, func(t *testing.T) {
			sites, err := scanCompose("internal/other/x.go", []byte(m.Src))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(sites, func(s composeSite) bool { return s.Kind == m.Kind }) {
				t.Errorf("the detector no longer sees a %s in %q (sites: %v)", m.Kind, m.Name, sites)
			}
		})
	}
}

func TestComposeDetectorReportsASourceThatDoesNotParse(t *testing.T) {
	if _, err := scanCompose("internal/other/x.go", []byte("package p\nfunc (")); err == nil {
		t.Fatal("a source that does not parse was accepted: the guard would skip a file in silence")
	}
}

func TestComposeDetectorLabelsTheEnclosingFunction(t *testing.T) {
	sites, err := scanCompose("internal/other/x.go", []byte(`package p
type T struct{}
var x = ".env"
func top() string { return "compose.yaml" }
func (T) value() string { return "compose.yml" }
func (*T) pointer() string { return ".env.local" }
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

func judgeComposeSources(t *testing.T, files map[string]string, exceptions []composeException) []string {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var found []composeSite
	for _, name := range names {
		sites, err := scanCompose(name, []byte(files[name]))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		found = append(found, sites...)
	}
	return judgeCompose(found, exceptions)
}

func TestComposeJudgement(t *testing.T) {
	const reads = `package p
import "os"
func read() { _, _ = os.ReadFile(".env") }
func other() { _ = ".env.local" }
`
	one := map[string]string{"internal/a/a.go": reads}
	tests := []struct {
		name       string
		files      map[string]string
		exceptions []composeException
		want       []string // substrings of the problems, in order; nil: none
	}{
		{"a site without an exception", one, nil, []string{"internal/a/a.go:3", "internal/a/a.go:4"}},
		{"an exception with its reason and its count", one, []composeException{
			{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "a reason"},
		}, nil},
		{"an exception covers its own function only", one, []composeException{
			{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"},
		}, []string{"internal/a/a.go:4"}},
		{"an exception without a reason", one, []composeException{
			{File: "internal/a/a.go", Func: "read", Sites: 1},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "  "},
		}, []string{"has no reason", "has no reason"}},
		{"an exception whose code is gone", one, []composeException{
			{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "removed", Sites: 1, Reason: "a reason"},
		}, []string{"its code is gone"}},
		{"an exception in a file that is gone", one, []composeException{
			{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "a reason"},
			{File: "internal/b/b.go", Func: "read", Sites: 1, Reason: "a reason"},
		}, []string{"its code is gone"}},
		{"an exception whose count is too low", map[string]string{"internal/a/a.go": `package p
func read() []string { return []string{".env", "compose.yaml"} }
`}, []composeException{{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"}},
			[]string{"covers 1 site(s) but the function has 2"}},
		{"an exception whose count is too high", one, []composeException{
			{File: "internal/a/a.go", Func: "read", Sites: 2, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "a reason"},
		}, []string{"covers 2 site(s) but the function has 1"}},
		{"the same function name in two files", map[string]string{
			"internal/a/a.go": reads,
			"internal/b/b.go": reads,
		}, []composeException{
			{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "a reason"},
		}, []string{"internal/b/b.go:3", "internal/b/b.go:4"}},
		{"an argv names the word, the file kind names the name", map[string]string{
			"internal/a/a.go": `package p
func up() []string { return []string{"compose", "up"} }
func env() string { return ".env" }
`}, nil, []string{"never reads, lists or searches", "never starts compose"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := judgeComposeSources(t, tt.files, tt.exceptions)
			if len(got) != len(tt.want) {
				t.Fatalf("problems = %q, want %d matching %q", got, len(tt.want), tt.want)
			}
			// The judge orders by file then function name, not by line: each expected
			// substring must match one problem, each problem one substring.
			used := make([]bool, len(got))
			for _, want := range tt.want {
				i := slices.IndexFunc(got, func(p string) bool { return strings.Contains(p, want) })
				for i >= 0 && used[i] {
					j := slices.IndexFunc(got[i+1:], func(p string) bool { return strings.Contains(p, want) })
					if j < 0 {
						i = -1
						break
					}
					i += 1 + j
				}
				if i < 0 {
					t.Errorf("no problem contains %q: %q", want, got)
					continue
				}
				used[i] = true
			}
		})
	}
}

// Every exception of the real registry is well formed: a reason, at least one site, a
// Go source that is not a test, no duplicate key. (TestNoComposeFileIsRead says whether
// its code still exists.)
func TestComposeExceptionsAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range composeExceptions {
		key := e.File + " " + e.Func
		switch {
		case strings.TrimSpace(e.Reason) == "":
			t.Errorf("exception %s has no reason", key)
		case e.Sites < 1:
			t.Errorf("exception %s covers %d sites; delete it instead", key, e.Sites)
		case !strings.HasSuffix(e.File, ".go") || strings.HasSuffix(e.File, "_test.go"):
			t.Errorf("exception %s names %s, which the guard does not scan", key, e.File)
		case strings.Contains(e.File, `\`) || path.IsAbs(e.File):
			t.Errorf("exception %s: File must be a slash path from the module root", key)
		case seen[key]:
			t.Errorf("exception %s is declared twice", key)
		}
		seen[key] = true
	}
}
