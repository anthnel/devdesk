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
	"unicode"
	"unicode/utf8"
)

// OC-59a (DEVDESK-874), guard G10 and the backend import guard.
//
// DevDesk talks about "a local Kubernetes cluster" and "the cluster tool": the tool that runs
// the clusters today is one backend among those a second one could join (D25), and no text
// DevDesk writes names it. The word is allowed only as DATA: the value a user writes in
// kubernetes.backend (cluster.DefaultBackend), a binary's path and version, a node image
// reference, a context name a kubeconfig holds, a log. This file holds two static tests in the
// vein of G2, G3, G8 and G9, whose helpers it reuses (importName, constString, fileConsts,
// funcLabel, scanDestructiveTree, launchModuleRoot, launchGuardMinimum):
//
//   - G10, TestNoUserFacingTextNamesTheBackend: a non-test string literal (or folded
//     concatenation of literals and file-level constants) of a declared list of packages
//     (vocabularyScopes) that holds the word "kind", at the word and in any letter case.
//   - the import guard, TestTheViewsDoNotImportABackend: only main.go and the backend package
//     itself import a backend package; a view, the router, the MCP server and every test of
//     those reach a backend through cluster.Backend (the fake of clustertest in tests).
//
// What counts as a site (each reported once, with file, line and function):
//
//	a string literal (interpreted or raw), or a concatenation folded by constString, whose
//	text matches (?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$). Seen: "kind", "Kind cluster",
//	"kind-dev", "see kind docs", "ki" + "nd". The English word is a false positive that is
//	WANTED: the screen of a cluster must never let a reader find the tool's name, even by
//	homonymy; the sentence is rephrased, not excepted.
//
// What does not count: "kindest/node", "kindly", "mankind" (the word is not whole), an
// identifier (jobs.Kind, wslenv.Kind), a comment, an import path, a struct tag (yaml:"kind"),
// a _test.go file, and a file outside vocabularyScopes.
//
// An exception is keyed by file and function, carries the exact number of sites and a reason,
// exactly as composeException: a missing reason, a function whose code is gone, a different
// count or a file the guard does not scan fails the test.
//
// Limits, stated here and not hidden:
//
//   - A word built at run time (strings.ToLower(x), fmt.Sprintf("%s", name)), read from a
//     variable, a field, a file or a constant of another file is not seen.
//   - A word joined by an underscore (KIND_EXPERIMENTAL_PROVIDER, kind_config) is not seen: the
//     underscore is a word character. Such names live in the backend package, out of scope.
//   - Data (a path, a version, an image reference, a written value, a context name, a log)
//     reaches the screen without being seen. That is intended.
//   - A package outside vocabularyScopes is not read: the configuration view shows the value
//     written, :jobs and the MCP tools are not in the perimeter (the story adds them).
//   - Text that is not Go (docs-site, help generated elsewhere) is not read.

const clusterModulePath = "github.com/anthnel/devdesk"

// vocabularyWordRE is the word the guard looks for.
var vocabularyWordRE = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)

// vocabularyScope is a place the guard reads: a directory (and everything below it) or one
// .go file, as a slash path from the module root.
type vocabularyScope struct {
	Path     string
	Required bool   // must exist and hold at least one scanned file; false for a package a later story creates
	Story    string // who added it, for the reviewer
}

// vocabularyScopes is the declared list of packages whose texts are the user's. A story that
// creates texts adds its package here: internal/config/kubernetes.go (OC-60a, one file: the rest
// of internal/config carries the yaml tag `kind` of the registries) and internal/ui/clusters
// (OC-62a, Required since the view exists) and internal/ui/jobsview (OC-62b, the `Kind` column of :jobs
// is titled `Type`).
var vocabularyScopes = []vocabularyScope{
	{Path: "internal/cluster", Required: true, Story: "OC-59a"},              // clustertest included
	{Path: "internal/command", Required: true, Story: "OC-59a"},              // the aliases of the view (OC-62 adds :clusters, :k8s)
	{Path: "internal/jobs", Required: true, Story: "OC-59a"},                 // the words of a cluster run (OC-63a adds a kind of run)
	{Path: "internal/config/kubernetes.go", Required: true, Story: "OC-60a"}, // one file: the rest of internal/config carries the yaml tag `kind` of the registries
	{Path: "internal/ui/clusters", Required: true, Story: "OC-62"},           // the view exists since OC-62a (DEVDESK-879)
	{Path: "internal/ui/jobsview", Required: true, Story: "OC-62"},           // OC-62b: its column is `Type` since it was `Kind`, a homonym of the tool's name
	{Path: "internal/ui/containers", Required: true, Story: "OC-86"},         // OC-86: the footer says `Node of cluster 'dev'`, a sentence about clusters
}

// vocabularyException is a function that spells the word in a text, and why it may.
type vocabularyException struct {
	File   string // slash path from the module root
	Func   string // see funcLabel; "<package level>" outside a function
	Sites  int
	Reason string
}

// vocabularyExceptions is the register of the places that spell the word: one, and it is data.
var vocabularyExceptions = []vocabularyException{
	{
		File:  "internal/cluster/backend.go",
		Func:  "<package level>",
		Sites: 1,
		Reason: "DefaultBackend: the value a user writes in kubernetes.backend and the one the absent key resolves to. " +
			"Data (D25): shown only as the accepted value of the configuration key, never in a sentence.",
	},
}

// vocabularySite is one literal that holds the word.
type vocabularySite struct {
	File string // slash path from the module root
	Line int
	Func string
	Text string // the literal, folded
}

func (s vocabularySite) String() string {
	return fmt.Sprintf("%s:%d: the text %q names the cluster tool (in %s)", s.File, s.Line, cutPrintable(s.Text, 60), s.Func)
}

// cutPrintable keeps s printable and at most n bytes, cut on a rune boundary.
func cutPrintable(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, s)
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "..."
}

// ── Scope ────────────────────────────────────────────────────────────────────

// vocabularyInScope reports whether file (a slash path from the module root) is read: a scope
// that is a .go file matches that file, any other scope matches the files below that directory
// (and not a directory whose name merely starts the same: internal/clusterx is not internal/cluster).
func vocabularyInScope(file string, scopes []vocabularyScope) bool {
	return slices.ContainsFunc(scopes, func(s vocabularyScope) bool {
		if strings.HasSuffix(s.Path, ".go") {
			return file == s.Path
		}
		return strings.HasPrefix(file, s.Path+"/")
	})
}

// ── Detector ─────────────────────────────────────────────────────────────────

// scanVocabulary parses src as the file name (a slash path from the module root) and returns
// its sites ordered by line. A _test.go file and a file outside vocabularyScopes have none.
func scanVocabulary(name string, src []byte) ([]vocabularySite, error) {
	return scanVocabularyIn(name, src, vocabularyScopes)
}

func scanVocabularyIn(name string, src []byte, scopes []vocabularyScope) ([]vocabularySite, error) {
	if strings.HasSuffix(name, "_test.go") || !vocabularyInScope(name, scopes) {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	consts := fileConsts(f, nil)

	var out []vocabularySite
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		tags := map[token.Pos]bool{} // the literal of a struct tag is a tag, not a text
		ast.Inspect(decl, func(n ast.Node) bool {
			if fld, ok := n.(*ast.Field); ok && fld.Tag != nil {
				tags[fld.Tag.Pos()] = true
			}
			return true
		})
		check := func(pos token.Pos, s string) {
			if vocabularyWordRE.MatchString(s) {
				out = append(out, vocabularySite{File: name, Line: fset.Position(pos).Line, Func: label, Text: s})
			}
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ImportSpec:
				return false // an import path is not a text
			case *ast.BinaryExpr:
				if n.Op != token.ADD {
					return true
				}
				// "ki" + "nd": judged once, folded; a concatenation that holds a variable
				// falls through to its literal operands.
				if s, ok := constString(n, consts, nil); ok {
					check(n.Pos(), s)
					return false
				}
			case *ast.BasicLit:
				if n.Kind != token.STRING || tags[n.Pos()] {
					return true
				}
				if s, err := strconv.Unquote(n.Value); err == nil {
					check(n.Pos(), s)
				}
			}
			return true
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out, nil
}

// vocabularyMustSee are synthetic sources, each of which the detector must report. The guard
// fails when it stops seeing one: it would be passing because the detector went blind, not
// because nothing names the tool. (The module may have no site left, so the proof is on sources
// held in memory.)
var vocabularyMustSee = []struct {
	Name string
	Src  string
}{
	{"a literal", `package p
func f() string { return "kind" }
`},
	{"a sentence", `package p
func f() string { return "Create a kind cluster" }
`},
	{"a raw string", "package p\nfunc f() string { return `uses kind` }\n"},
	{"a folded concatenation", `package p
const a = "ki"
func f() string { return a + "nd" }
`},
	{"a constant", `package p
const tool = "kind"
`},
	{"a map key", `package p
var m = map[string]bool{"kind-dev": true}
`},
	{"a literal next to a variable", `package p
func f(x string) string { return x + " kind" }
`},
}

// ── Judgement ────────────────────────────────────────────────────────────────

// judgeVocabulary turns the sites found into the problems to report: a site without an
// exception, an exception whose count is not the number of sites, an exception whose code is
// gone, that has no reason or that names a file the guard does not read.
func judgeVocabulary(found []vocabularySite, exceptions []vocabularyException, scopes []vocabularyScope) []string {
	var problems []string
	byFunc := map[string][]vocabularySite{}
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
			problems = append(problems, fmt.Sprintf("exception %s %s has no reason: say why it may spell the tool's name", e.File, e.Func))
		case !strings.HasSuffix(e.File, ".go") || strings.HasSuffix(e.File, "_test.go") || !vocabularyInScope(e.File, scopes):
			problems = append(problems, fmt.Sprintf(
				"exception %s %s names a file the guard does not scan (not scanned: a test file or a path outside vocabularyScopes); delete it",
				e.File, e.Func))
		case len(sites) == 0:
			problems = append(problems, fmt.Sprintf(
				"the exception still exists but its code is gone: %s %s has no site left; delete it from vocabularyExceptions",
				e.File, e.Func))
		case len(sites) != e.Sites:
			problems = append(problems, fmt.Sprintf(
				"exception %s %s covers %d site(s) but the function has %d: %s",
				e.File, e.Func, e.Sites, len(sites), joinVocabulary(sites)))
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
				"%s; DevDesk never names it (OC-59a, D25): say \"cluster tool\" or move the word to data", s))
		}
	}
	return problems
}

func joinVocabulary(sites []vocabularySite) string {
	parts := make([]string, len(sites))
	for i, s := range sites {
		parts[i] = fmt.Sprintf("%s:%d", s.File, s.Line)
	}
	return strings.Join(parts, ", ")
}

// vocabularyRegistryProblems checks the registry itself: every scope is a clean slash path
// declared once, with a story, and a Required one holds at least one scanned file (counts is the
// number of non-test .go files read per scope); every exception has a reason, at least one site,
// a Go source that is not a test, a slash path, and is declared once.
func vocabularyRegistryProblems(scopes []vocabularyScope, exceptions []vocabularyException, counts map[string]int) []string {
	var problems []string
	seen := map[string]bool{}
	for _, s := range scopes {
		switch {
		case s.Path == "":
			problems = append(problems, "a scope has no path")
			continue
		case strings.Contains(s.Path, `\`), path.IsAbs(s.Path), strings.HasSuffix(s.Path, "/"),
			strings.HasPrefix(s.Path, "./"), strings.Contains(s.Path, ".."), path.Clean(s.Path) != s.Path:
			problems = append(problems, fmt.Sprintf("scope %q: Path must be a clean slash path from the module root, without a trailing slash", s.Path))
		}
		if seen[s.Path] {
			problems = append(problems, fmt.Sprintf("scope %q is declared twice", s.Path))
		}
		seen[s.Path] = true
		if strings.TrimSpace(s.Story) == "" {
			problems = append(problems, fmt.Sprintf("scope %q has no story", s.Path))
		}
		if s.Required && counts[s.Path] == 0 {
			problems = append(problems, fmt.Sprintf("scope %q is Required but holds no scanned file: the path is wrong or the package is gone", s.Path))
		}
	}
	seenEx := map[string]bool{}
	for _, e := range exceptions {
		key := e.File + " " + e.Func
		switch {
		case strings.TrimSpace(e.Reason) == "":
			problems = append(problems, fmt.Sprintf("exception %s has no reason", key))
		case e.Sites < 1:
			problems = append(problems, fmt.Sprintf("exception %s covers %d sites; delete it instead", key, e.Sites))
		case !strings.HasSuffix(e.File, ".go") || strings.HasSuffix(e.File, "_test.go"):
			problems = append(problems, fmt.Sprintf("exception %s names %s, which the guard does not scan", key, e.File))
		case strings.Contains(e.File, `\`) || path.IsAbs(e.File):
			problems = append(problems, fmt.Sprintf("exception %s: File must be a slash path from the module root", key))
		case seenEx[key]:
			problems = append(problems, fmt.Sprintf("exception %s is declared twice", key))
		}
		seenEx[key] = true
	}
	return problems
}

// ── The backend import guard ─────────────────────────────────────────────────

// clusterBackendPackages are the packages that implement cluster.Backend, as slash paths from the
// module root (prefix match, on a path boundary).
var clusterBackendPackages = []string{"internal/kind"}

// backendImportersAllowed are the files that may import one: the composition root and the backend
// itself. An entry that ends with "/" is a directory, any other is one file.
var backendImportersAllowed = []string{"main.go", "internal/kind/"}

const clusterTestPackage = "internal/cluster/clustertest"

// clusterImportSite is an import the two import guards judge.
type clusterImportSite struct {
	File string
	Line int
	Path string // the import path
	Rule string // "backend" or "clustertest"
}

func (s clusterImportSite) String() string {
	return fmt.Sprintf("%s:%d: imports %s", s.File, s.Line, s.Path)
}

func importsPackage(importPath, pkg string) bool {
	full := clusterModulePath + "/" + pkg
	return importPath == full || strings.HasPrefix(importPath, full+"/")
}

func backendImporterAllowed(file string) bool {
	return slices.ContainsFunc(backendImportersAllowed, func(a string) bool {
		if strings.HasSuffix(a, "/") {
			return strings.HasPrefix(file, a)
		}
		return file == a
	})
}

// scanClusterImports reads the imports of one file (tests included: a test of a view that imports
// a backend breaks criterion 6 as much as the view does) and returns the ones the guards judge.
func scanClusterImports(name string, src []byte) ([]clusterImportSite, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ImportsOnly|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out []clusterImportSite
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		line := fset.Position(imp.Pos()).Line
		for _, backend := range clusterBackendPackages {
			if importsPackage(p, backend) && !backendImporterAllowed(name) {
				out = append(out, clusterImportSite{File: name, Line: line, Path: p, Rule: "backend"})
			}
		}
		if importsPackage(p, clusterTestPackage) && !strings.HasSuffix(name, "_test.go") {
			out = append(out, clusterImportSite{File: name, Line: line, Path: p, Rule: "clustertest"})
		}
	}
	return out, nil
}

func judgeBackendImports(sites []clusterImportSite) []string {
	var problems []string
	for _, s := range sites {
		if s.Rule != "backend" {
			continue
		}
		if strings.HasPrefix(s.File, "internal/ui/") || strings.HasPrefix(s.File, "internal/app/") {
			problems = append(problems, fmt.Sprintf(
				"%s: a view and the router never import a cluster backend (OC-59a, criterion 6): use cluster.Backend, and clustertest.Fake in a test", s))
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"%s: only main.go and the backend package import a cluster backend (OC-59a): wire it in main.go with cluster.Provide", s))
	}
	return problems
}

func judgeClusterTestImports(sites []clusterImportSite) []string {
	var problems []string
	for _, s := range sites {
		if s.Rule == "clustertest" {
			problems = append(problems, fmt.Sprintf(
				"%s: internal/cluster/clustertest is a test double, only _test.go files import it (the fake must not reach the dk binary)", s))
		}
	}
	return problems
}

// ── The module ───────────────────────────────────────────────────────────────

var (
	vocabularyScanOnce   sync.Once
	vocabularyScanSites  []vocabularySite
	vocabularyScanFiles  int
	vocabularyScanCounts map[string]int
	vocabularyScanErr    error

	clusterImportsOnce  sync.Once
	clusterImportsSites []clusterImportSite
	clusterImportsFiles int
	clusterImportsErr   error
)

// scanVocabularyRepo scans the module that holds this package, once per test process, and counts
// the non-test files read in each scope.
func scanVocabularyRepo(t *testing.T) ([]vocabularySite, map[string]int) {
	t.Helper()
	vocabularyScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			vocabularyScanErr = err
			return
		}
		counts := map[string]int{}
		vocabularyScanSites, vocabularyScanFiles, vocabularyScanErr = scanDestructiveTree(root, func(name string, src []byte) ([]vocabularySite, error) {
			if !strings.HasSuffix(name, "_test.go") {
				for _, s := range vocabularyScopes {
					if vocabularyInScope(name, []vocabularyScope{s}) {
						counts[s.Path]++
					}
				}
			}
			return scanVocabulary(name, src)
		})
		vocabularyScanCounts = counts
	})
	if vocabularyScanErr != nil {
		t.Fatalf("scanning the module for the tool's name: %v", vocabularyScanErr)
	}
	if vocabularyScanFiles < launchGuardMinimum {
		t.Fatalf("the vocabulary guard read %d files, want the whole module (at least %d)", vocabularyScanFiles, launchGuardMinimum)
	}
	return vocabularyScanSites, vocabularyScanCounts
}

func scanClusterImportsRepo(t *testing.T) []clusterImportSite {
	t.Helper()
	clusterImportsOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			clusterImportsErr = err
			return
		}
		clusterImportsSites, clusterImportsFiles, clusterImportsErr = scanDestructiveTree(root, scanClusterImports)
	})
	if clusterImportsErr != nil {
		t.Fatalf("scanning the module for cluster imports: %v", clusterImportsErr)
	}
	if clusterImportsFiles < launchGuardMinimum {
		t.Fatalf("the cluster import guard read %d files, want the whole module (at least %d)", clusterImportsFiles, launchGuardMinimum)
	}
	return clusterImportsSites
}

// Criterion 7 on the real module (G10): no text of the declared packages names the tool outside
// a declared exception, and an exception whose code is gone, whose count differs or that has no
// reason fails.
func TestNoUserFacingTextNamesTheBackend(t *testing.T) {
	sites, _ := scanVocabularyRepo(t)
	for _, p := range judgeVocabulary(sites, vocabularyExceptions, vocabularyScopes) {
		t.Error(p)
	}
}

// The registry itself is well formed, and every Required scope holds a scanned file: a path that
// went stale would leave the guard reading nothing.
func TestVocabularyScopesAndExceptionsAreWellFormed(t *testing.T) {
	_, counts := scanVocabularyRepo(t)
	for _, p := range vocabularyRegistryProblems(vocabularyScopes, vocabularyExceptions, counts) {
		t.Error(p)
	}
}

// Criterion 7, the other way: a text added anywhere in the perimeter, here as a source held in
// memory, fails the guard and names the file and the line. The added source is judged on its
// own, so the answer does not depend on what the module holds today.
func TestAVocabularySiteAddedElsewhereFailsTheGuard(t *testing.T) {
	scanVocabularyRepo(t) // the whole module is read, or the guard is not on the module at all
	const src = `package p

func f() string { return "Create a kind cluster" }
`
	for _, file := range []string{
		"internal/cluster/x.go",
		"internal/cluster/types.go",
		"internal/cluster/clustertest/x.go",
		"internal/command/x.go",
		"internal/jobs/x.go",
		"internal/ui/clusters/x.go",
		"internal/ui/clusters/deep/x.go",
	} {
		t.Run(file, func(t *testing.T) {
			sites, err := scanVocabulary(file, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) == 0 {
				t.Fatal("the detector saw nothing in the added source")
			}
			got := strings.Join(judgeVocabulary(sites, vocabularyExceptions, vocabularyScopes), "\n")
			if !strings.Contains(got, file+":3") {
				t.Fatalf("a text added in %s did not fail the guard with its file and line: %q", file, got)
			}
		})
	}
}

// OC-86 (DEVDESK-973): :containers is in the perimeter, as a Required scope. Its sentences speak of
// clusters (the node line, and later the refusals that protect a node), so a text of internal/ui/containers
// that holds the word is a site and the guard fails with file and line. The package already held none.
func TestContainersViewIsInThePerimeter(t *testing.T) {
	const src = `package p

func line() string { return "Node of kind cluster" }

func help() string { return "Kind nodes are kept" }

func fine() string { return "Node of cluster" }

func data(kind string) string { return "Node of " + kind } // a variable, not seen
`
	sites, err := scanVocabulary("internal/ui/containers/nodes.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var funcs []string
	for _, s := range sites {
		funcs = append(funcs, s.Func)
	}
	if want := []string{"line", "help"}; !slices.Equal(funcs, want) {
		t.Errorf("the sites of internal/ui/containers are in %q, want %q", funcs, want)
	}
	if test, err := scanVocabulary("internal/ui/containers/nodes_test.go", []byte(src)); err != nil || len(test) != 0 {
		t.Errorf("a test file of the package is read: %v, %v", test, err)
	}
	got := strings.Join(judgeVocabulary(sites, vocabularyExceptions, vocabularyScopes), "\n")
	if !strings.Contains(got, "internal/ui/containers/nodes.go:3") {
		t.Errorf("a text added to internal/ui/containers did not fail the guard with its file and line: %q", got)
	}
	found := false
	for _, s := range vocabularyScopes {
		if s.Path == "internal/ui/containers" {
			found = true
			if !s.Required {
				t.Error("internal/ui/containers exists: its scope is Required")
			}
		}
	}
	if !found {
		t.Error("internal/ui/containers is not in vocabularyScopes")
	}
	// Not the package that merely starts the same.
	if other, err := scanVocabulary("internal/ui/containersx/x.go", []byte(src)); err != nil || len(other) != 0 {
		t.Errorf("internal/ui/containersx is read as if it were internal/ui/containers: %v, %v", other, err)
	}
}

// OC-62b: :jobs is in the perimeter. A text of internal/ui/jobsview that holds the word is a site; the
// guard no longer lets its column be titled Kind (a homonym of the tool's name once a cluster has jobs).
func TestJobsViewIsInThePerimeter(t *testing.T) {
	const src = `package p

func title() string { return "Kind" }

func help() string { return "Filter by kind, state, label or target" }

func fine() string { return "Type" }

func stopRefusal(kind string) string { return "A " + kind + " cannot be stopped" } // a variable, not seen
`
	sites, err := scanVocabulary("internal/ui/jobsview/model.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var funcs []string
	for _, s := range sites {
		funcs = append(funcs, s.Func)
	}
	if want := []string{"title", "help"}; !slices.Equal(funcs, want) {
		t.Errorf("the sites of internal/ui/jobsview are in %q, want %q", funcs, want)
	}
	if test, err := scanVocabulary("internal/ui/jobsview/model_test.go", []byte(src)); err != nil || len(test) != 0 {
		t.Errorf("a test file of the package is read: %v, %v", test, err)
	}
	for _, s := range vocabularyScopes {
		if s.Path == "internal/ui/jobsview" && !s.Required {
			t.Error("internal/ui/jobsview exists: its scope is Required")
		}
	}
}

// A source outside the declared packages is not read: internal/kind is the one place that is
// meant to name the tool, and the other packages are not in the perimeter (their story adds them).
func TestVocabularyOutOfScopeIsNotRead(t *testing.T) {
	const src = `package p

func f() string { return "kind" }
`
	for _, file := range []string{
		"internal/kind/x.go",
		"internal/kind/runner.go",
		"internal/docker/x.go",
		"internal/config/x.go",
		"internal/ui/jobsviewx/x.go", // starts like internal/ui/jobsview, is not below it
		"internal/jobsview/x.go",     // starts like internal/jobs, is not below it
		"internal/clusterx/x.go",     // starts like internal/cluster, is not below it
		"internal/ui/clustersx/x.go",
		"internal/mcp/x.go",
		"main.go",
		"cluster/x.go",
	} {
		t.Run(file, func(t *testing.T) {
			sites, err := scanVocabulary(file, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) != 0 {
				t.Errorf("a file outside the perimeter was read: %v", sites)
			}
		})
	}
	t.Run("a test file of a scanned package is not read", func(t *testing.T) {
		sites, err := scanVocabulary("internal/cluster/x_test.go", []byte(src))
		if err != nil || len(sites) != 0 {
			t.Errorf("sites = %v, err = %v, want none", sites, err)
		}
	})
}

func TestVocabularyScopeMatching(t *testing.T) {
	scopes := []vocabularyScope{
		{Path: "internal/config/kubernetes.go", Story: "OC-60a"},
		{Path: "internal/cluster", Story: "OC-59a"},
	}
	tests := []struct {
		file string
		want bool
	}{
		{"internal/config/kubernetes.go", true},
		{"internal/config/config.go", false},
		{"internal/config/kubernetes.go/x.go", false},
		{"internal/cluster/x.go", true},
		{"internal/cluster/clustertest/x.go", true},
		{"internal/cluster", false},
		{"internal/clusterx/x.go", false},
	}
	for _, tt := range tests {
		if got := vocabularyInScope(tt.file, scopes); got != tt.want {
			t.Errorf("vocabularyInScope(%q) = %v, want %v", tt.file, got, tt.want)
		}
	}
}

// ── The detector on sources ──────────────────────────────────────────────────

func TestVocabularyDetectorOnSources(t *testing.T) {
	const file = "internal/cluster/x.go"
	tests := []struct {
		name string
		src  string
		want []string // "<line> <folded text>"
	}{
		// ── seen
		{"a literal", "package p\nfunc f() string { return \"kind\" }\n", []string{"2 kind"}},
		{"a capitalized word in a sentence", "package p\nfunc f() string { return \"Kind cluster\" }\n", []string{"2 Kind cluster"}},
		{"upper case", "package p\nfunc f() string { return \"KIND\" }\n", []string{"2 KIND"}},
		{"a dash after the word", "package p\nfunc f() string { return \"kind-dev\" }\n", []string{"2 kind-dev"}},
		{"a dash before the word", "package p\nfunc f() string { return \"my-kind\" }\n", []string{"2 my-kind"}},
		{"a sentence", "package p\nfunc f() string { return \"see kind docs\" }\n", []string{"2 see kind docs"}},
		{"the English word", "package p\nfunc f() string { return \"this kind of cluster\" }\n", []string{"2 this kind of cluster"}},
		{"at the end of a sentence", "package p\nfunc f() string { return \"made with kind.\" }\n", []string{"2 made with kind."}},
		{"between punctuation", "package p\nfunc f() string { return \"(kind)\" }\n", []string{"2 (kind)"}},
		{"after a slash", "package p\nfunc f() string { return \"x/kind\" }\n", []string{"2 x/kind"}},
		{"a raw string", "package p\nfunc f() string { return `uses kind` }\n", []string{"2 uses kind"}},
		{"a multi-line raw string", "package p\nfunc f() string { return `first line\nuses kind\nlast` }\n", []string{"2 first line\nuses kind\nlast"}},
		{"a folded concatenation of two literals", "package p\nfunc f() string { return \"ki\" + \"nd\" }\n", []string{"2 kind"}},
		{"a folded concatenation with a constant", "package p\nconst a = \"ki\"\nfunc f() string { return a + \"nd\" }\n", []string{"3 kind"}},
		{"a sentence built from literals, reported once", "package p\nfunc f() string { return \"made with \" + \"kind \" + \"v1\" }\n",
			[]string{"2 made with kind v1"}},
		{"a literal next to a variable", "package p\nfunc f(x string) string { return x + \" kind\" }\n", []string{"2  kind"}},
		{"a constant", "package p\nconst tool = \"kind\"\n", []string{"2 kind"}},
		{"a map key and a field", "package p\ntype T struct{ A string }\nvar a = T{A: \"kind\"}\nvar b = map[string]bool{\"kind-dev\": true}\n",
			[]string{"3 kind", "4 kind-dev"}},
		{"an argument", "package p\nimport \"fmt\"\nfunc f() { fmt.Println(\"kind\") }\n", []string{"3 kind"}},
		{"two in one function", "package p\nfunc f() []string { return []string{\"kind\", \"a kind\"} }\n", []string{"2 kind", "2 a kind"}},

		// ── not seen
		{"kindest/node", "package p\nfunc f() string { return \"kindest/node:v1\" }\n", nil},
		{"kindly", "package p\nfunc f() string { return \"kindly\" }\n", nil},
		{"mankind", "package p\nfunc f() string { return \"mankind\" }\n", nil},
		{"a letter after, with an accent", "package p\nfunc f() string { return \"kindé\" }\n", nil},
		{"a digit around", "package p\nfunc f() string { return \"2kind kind2\" }\n", nil},
		{"jobs.Kind", "package p\nfunc f() string { return string(jobs.Kind) }\n", nil},
		{"an identifier named Kind", "package p\ntype Kind string\nconst KindCreate Kind = \"create\"\nfunc (k Kind) Cancellable() bool { return true }\n", nil},
		{"a comment", "package p\n// kind of text: kind\nfunc f() {} /* kind */\n", nil},
		{"a struct tag", "package p\ntype T struct {\n\tKind string `yaml:\"kind\"`\n}\n", nil},
		{"an import path", "package p\nimport _ \"example.com/x/kind\"\n", nil},
		{"KIND_EXPERIMENTAL_PROVIDER (the underscore is a word character: documented limit)", "package p\nfunc f() string { return \"KIND_EXPERIMENTAL_PROVIDER\" }\n", nil},
		{"kind_config (documented limit)", "package p\nfunc f() string { return \"kind_config\" }\n", nil},
		{"a run-time word (documented limit)", "package p\nimport \"strings\"\nfunc f(x string) string { return strings.ToLower(x) }\n", nil},
		{"a constant of another file (documented limit)", "package p\nfunc f() string { return other.Tool }\n", nil},
		{"a test file", "package p\nfunc f() string { return \"kind\" }\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name := file
			if tt.name == "a test file" {
				name = "internal/cluster/x_test.go"
			}
			sites, err := scanVocabulary(name, []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range sites {
				got = append(got, fmt.Sprintf("%d %s", s.Line, s.Text))
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("sites = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestVocabularyDetectorStillSeesWhatItMustSee(t *testing.T) {
	if len(vocabularyMustSee) == 0 {
		t.Fatal("vocabularyMustSee is empty: nothing proves the detector sees anything")
	}
	for _, m := range vocabularyMustSee {
		t.Run(m.Name, func(t *testing.T) {
			sites, err := scanVocabulary("internal/cluster/x.go", []byte(m.Src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) == 0 {
				t.Errorf("the detector no longer sees the tool's name in %q", m.Name)
			}
		})
	}
}

func TestVocabularyDetectorReportsASourceThatDoesNotParse(t *testing.T) {
	if _, err := scanVocabulary("internal/cluster/x.go", []byte("package p\nfunc (")); err == nil {
		t.Fatal("a source that does not parse was accepted: the guard would skip a file in silence")
	}
}

func TestVocabularyDetectorLabelsTheEnclosingFunction(t *testing.T) {
	sites, err := scanVocabulary("internal/cluster/x.go", []byte(`package p
type T struct{}
var x = "kind"
func top() string { return "kind" }
func (T) value() string { return "kind" }
func (*T) pointer() string { return "kind" }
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

func TestTheFailureMessageNamesFileLineAndFunction(t *testing.T) {
	sites, err := scanVocabulary("internal/cluster/x.go", []byte("package p\n\nfunc hello() string { return \"kind\\x1b[31m\" + \""+strings.Repeat("y", 100)+"\" }\n"))
	if err != nil || len(sites) != 1 {
		t.Fatalf("sites = %v, err = %v", sites, err)
	}
	got := judgeVocabulary(sites, nil, vocabularyScopes)
	if len(got) != 1 {
		t.Fatalf("problems = %q", got)
	}
	for _, want := range []string{"internal/cluster/x.go:3", "in hello", "names the cluster tool", "OC-59a", "D25"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("message %q does not hold %q", got[0], want)
		}
	}
	if strings.ContainsRune(got[0], 0x1b) || len(got[0]) > 400 {
		t.Errorf("the quoted text must be printable and cut: %q", got[0])
	}
}

// ── The judgement ────────────────────────────────────────────────────────────

func judgeVocabularySources(t *testing.T, files map[string]string, exceptions []vocabularyException, scopes []vocabularyScope) []string {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var found []vocabularySite
	for _, name := range names {
		sites, err := scanVocabularyIn(name, []byte(files[name]), scopes)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		found = append(found, sites...)
	}
	return judgeVocabulary(found, exceptions, scopes)
}

func TestVocabularyJudgement(t *testing.T) {
	scopes := []vocabularyScope{{Path: "internal/a", Story: "x"}, {Path: "internal/b", Story: "x"}}
	const reads = `package p
func read() string { return "kind" }
func other() string { return "my kind" }
`
	one := map[string]string{"internal/a/a.go": reads}
	tests := []struct {
		name       string
		files      map[string]string
		exceptions []vocabularyException
		want       []string // substrings of the problems; nil: none
	}{
		{"a site without an exception", one, nil, []string{"internal/a/a.go:2", "internal/a/a.go:3"}},
		{"an exception with its reason and its count", one, []vocabularyException{
			{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "a reason"},
		}, nil},
		{"an exception covers its own function only", one, []vocabularyException{
			{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"},
		}, []string{"internal/a/a.go:3"}},
		{"an exception without a reason", one, []vocabularyException{
			{File: "internal/a/a.go", Func: "read", Sites: 1},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "  "},
		}, []string{"has no reason", "has no reason"}},
		{"an exception whose code is gone", one, []vocabularyException{
			{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "removed", Sites: 1, Reason: "a reason"},
		}, []string{"its code is gone"}},
		{"an exception in a file that is gone", one, []vocabularyException{
			{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "a reason"},
			{File: "internal/b/b.go", Func: "read", Sites: 1, Reason: "a reason"},
		}, []string{"its code is gone"}},
		{"an exception whose count is too low", map[string]string{"internal/a/a.go": `package p
func read() []string { return []string{"kind", "a kind"} }
`}, []vocabularyException{{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"}},
			[]string{"covers 1 site(s) but the function has 2"}},
		{"an exception whose count is too high", one, []vocabularyException{
			{File: "internal/a/a.go", Func: "read", Sites: 2, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "a reason"},
		}, []string{"covers 2 site(s) but the function has 1"}},
		{"the same function name in two files", map[string]string{
			"internal/a/a.go": reads,
			"internal/b/b.go": reads,
		}, []vocabularyException{
			{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "a reason"},
		}, []string{"internal/b/b.go:2", "internal/b/b.go:3"}},
		{"an exception in a file outside the perimeter", one, []vocabularyException{
			{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "a reason"},
			{File: "internal/kind/runner.go", Func: "run", Sites: 1, Reason: "a reason"},
		}, []string{"not scanned"}},
		{"an exception in a test file", one, []vocabularyException{
			{File: "internal/a/a.go", Func: "read", Sites: 1, Reason: "a reason"},
			{File: "internal/a/a.go", Func: "other", Sites: 1, Reason: "a reason"},
			{File: "internal/a/a_test.go", Func: "read", Sites: 1, Reason: "a reason"},
		}, []string{"not scanned"}},
		{"a file outside the perimeter holds the word: no problem", map[string]string{"internal/kind/k.go": reads}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := judgeVocabularySources(t, tt.files, tt.exceptions, scopes)
			if len(got) != len(tt.want) {
				t.Fatalf("problems = %q, want %d matching %q", got, len(tt.want), tt.want)
			}
			used := make([]bool, len(got))
			for _, want := range tt.want {
				i := -1
				for j, p := range got {
					if !used[j] && strings.Contains(p, want) {
						i = j
						break
					}
				}
				if i < 0 {
					t.Errorf("no unused problem contains %q: %q", want, got)
					continue
				}
				used[i] = true
			}
		})
	}
}

func TestVocabularyRegistryJudgement(t *testing.T) {
	ex := vocabularyException{File: "internal/a/a.go", Func: "f", Sites: 1, Reason: "r"}
	tests := []struct {
		name       string
		scopes     []vocabularyScope
		exceptions []vocabularyException
		counts     map[string]int
		want       string // substring of the one problem; "" none
	}{
		{"well formed", []vocabularyScope{{Path: "internal/a", Required: true, Story: "s"}}, []vocabularyException{ex}, map[string]int{"internal/a": 2}, ""},
		{"an optional scope that is absent", []vocabularyScope{{Path: "internal/ui/clusters", Story: "s"}}, nil, nil, ""},
		{"a Required scope with no file", []vocabularyScope{{Path: "internal/a", Required: true, Story: "s"}}, nil, nil, "Required but holds no scanned file"},
		{"a backslash", []vocabularyScope{{Path: `internal\a`, Story: "s"}}, nil, nil, "clean slash path"},
		{"an absolute path", []vocabularyScope{{Path: "/internal/a", Story: "s"}}, nil, nil, "clean slash path"},
		{"a trailing slash", []vocabularyScope{{Path: "internal/a/", Story: "s"}}, nil, nil, "clean slash path"},
		{"a parent", []vocabularyScope{{Path: "internal/../a", Story: "s"}}, nil, nil, "clean slash path"},
		{"a duplicate", []vocabularyScope{{Path: "internal/a", Story: "s"}, {Path: "internal/a", Story: "s"}}, nil, nil, "declared twice"},
		{"no story", []vocabularyScope{{Path: "internal/a"}}, nil, nil, "no story"},
		{"no path", []vocabularyScope{{Story: "s"}}, nil, nil, "no path"},
		{"an exception without a reason", nil, []vocabularyException{{File: "internal/a/a.go", Func: "f", Sites: 1}}, nil, "no reason"},
		{"an exception with no site", nil, []vocabularyException{{File: "internal/a/a.go", Func: "f", Reason: "r"}}, nil, "delete it instead"},
		{"an exception on a test file", nil, []vocabularyException{{File: "internal/a/a_test.go", Func: "f", Sites: 1, Reason: "r"}}, nil, "does not scan"},
		{"an exception on a non-Go file", nil, []vocabularyException{{File: "internal/a/a.md", Func: "f", Sites: 1, Reason: "r"}}, nil, "does not scan"},
		{"an exception with a backslash", nil, []vocabularyException{{File: `internal\a\a.go`, Func: "f", Sites: 1, Reason: "r"}}, nil, "slash path"},
		{"a duplicate exception", nil, []vocabularyException{ex, ex}, nil, "declared twice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := vocabularyRegistryProblems(tt.scopes, tt.exceptions, tt.counts)
			switch {
			case tt.want == "" && len(got) != 0:
				t.Errorf("problems = %q, want none", got)
			case tt.want != "" && !slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, tt.want) }):
				t.Errorf("problems = %q, want one holding %q", got, tt.want)
			}
		})
	}
}

// ── The backend import guard ─────────────────────────────────────────────────

// Criterion 6 on the real module: nothing but main.go and the backend package imports a backend
// package, tests included. Today no backend package exists, so the module passes; the proof the
// guard sees is TestBackendImportGuardOnSources.
func TestTheViewsDoNotImportABackend(t *testing.T) {
	for _, p := range judgeBackendImports(scanClusterImportsRepo(t)) {
		t.Error(p)
	}
}

// Only a test file imports the fake: it must not reach the dk binary.
func TestOnlyTestsImportClusterTest(t *testing.T) {
	for _, p := range judgeClusterTestImports(scanClusterImportsRepo(t)) {
		t.Error(p)
	}
}

func TestBackendImportGuardOnSources(t *testing.T) {
	const kind = clusterModulePath + "/internal/kind"
	imp := func(path string) string { return "package p\n\nimport _ \"" + path + "\"\n" }
	tests := []struct {
		name string
		file string
		src  string
		want []string // substrings of the problems, in order
	}{
		{"a router test", "internal/app/x_test.go", imp(kind), []string{"internal/app/x_test.go:3", "criterion 6"}},
		{"the router", "internal/app/x.go", imp(kind), []string{"internal/app/x.go:3", "criterion 6"}},
		{"a view", "internal/ui/clusters/x.go", imp(kind), []string{"internal/ui/clusters/x.go:3", "criterion 6"}},
		{"a view test in a deep package", "internal/ui/containers/sub/x_test.go", imp(kind), []string{"criterion 6"}},
		{"a sub-package of the backend", "internal/ui/x.go", imp(kind + "/runner"), []string{"criterion 6"}},
		{"the MCP server", "internal/mcp/x.go", imp(kind), []string{"internal/mcp/x.go:3", "wire it in main.go with cluster.Provide"}},
		{"a command", "cmd/nexus-bench/x.go", imp(kind), []string{"wire it in main.go with cluster.Provide"}},
		{"a main.go that is not the root one", "cmd/nexus-bench/main.go", imp(kind), []string{"wire it in main.go with cluster.Provide"}},
		{"the composition root", "main.go", imp(kind), nil},
		{"the backend", "internal/kind/runner.go", imp(kind + "/inner"), nil},
		{"the test of the backend", "internal/kind/runner_test.go", imp(kind), nil},
		{"a package whose name starts the same", "internal/app/x.go", imp(kind + "x"), nil},
		{"an unrelated import", "internal/app/x.go", imp("example.com/other/internal/kind"), nil},
		{"the neutral package", "internal/app/x.go", imp(clusterModulePath + "/internal/cluster"), nil},
		{"no import", "internal/app/x.go", "package p\n", nil},
		{"a grouped import", "internal/app/x.go", "package p\n\nimport (\n\t\"fmt\"\n\t_ \"" + kind + "\"\n)\n", []string{"internal/app/x.go:5"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sites, err := scanClusterImports(tt.file, []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			got := judgeBackendImports(sites)
			if len(tt.want) == 0 {
				if len(got) != 0 {
					t.Errorf("problems = %q, want none", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("problems = %q, want one", got)
			}
			for _, want := range tt.want {
				if !strings.Contains(got[0], want) {
					t.Errorf("problem %q does not hold %q", got[0], want)
				}
			}
		})
	}
}

func TestClusterTestImportGuardOnSources(t *testing.T) {
	const fake = clusterModulePath + "/internal/cluster/clustertest"
	imp := func(path string) string { return "package p\n\nimport _ \"" + path + "\"\n" }
	tests := []struct {
		name string
		file string
		src  string
		want int
	}{
		{"a view", "internal/ui/clusters/model.go", imp(fake), 1},
		{"main.go", "main.go", imp(fake), 1},
		{"the cluster package itself", "internal/cluster/x.go", imp(fake), 1},
		{"a test of a view", "internal/ui/clusters/model_test.go", imp(fake), 0},
		{"an external test of the cluster package", "internal/cluster/x_test.go", imp(fake), 0},
		{"the fake's own test", "internal/cluster/clustertest/fake_test.go", imp(fake), 0},
		{"the neutral package", "internal/ui/clusters/model.go", imp(clusterModulePath + "/internal/cluster"), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sites, err := scanClusterImports(tt.file, []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			if got := judgeClusterTestImports(sites); len(got) != tt.want {
				t.Errorf("problems = %q, want %d", got, tt.want)
			}
		})
	}
}

func TestBackendImportGuardReportsASourceThatDoesNotParse(t *testing.T) {
	if _, err := scanClusterImports("internal/app/x.go", []byte("package p\nimport (")); err == nil {
		t.Fatal("a source that does not parse was accepted: the guard would skip a file in silence")
	}
}

func TestTheBackendRegistriesAreWellFormed(t *testing.T) {
	for _, p := range clusterBackendPackages {
		if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || strings.Contains(p, `\`) || !strings.HasPrefix(p, "internal/") {
			t.Errorf("backend package %q: want a slash path under internal/, without a trailing slash", p)
		}
	}
	for _, a := range backendImportersAllowed {
		if strings.Contains(a, `\`) || strings.HasPrefix(a, "/") {
			t.Errorf("allowed importer %q: want a slash path from the module root", a)
		}
	}
	// A backend package must be allowed to import itself.
	for _, p := range clusterBackendPackages {
		if !backendImporterAllowed(p + "/x.go") {
			t.Errorf("the backend package %s is not allowed to import itself", p)
		}
	}
}

// ── The default profile is built only where a creation is asked (OC-60b) ─────

// OC-60b (DEVDESK-876), criterion 3 and decision 8e: the default profile is generated in memory,
// when a creation asks for it, and is never written anywhere. The code that makes it
// (cluster.DefaultProfile) is called by internal/cluster itself and by the view that creates a
// cluster (internal/ui/clusters, OC-63a), and by nothing else: not the router, not an Init, not
// internal/config, not main.go, so nothing generates it at start-up, on a context switch or to
// save it. Static, in the vein of G10, whose helpers it reuses.
//
// What counts as a site: a selector <name>.DefaultProfile in a non-test .go file, where <name>
// is the local name the file gives the package internal/cluster (an aliased import is resolved;
// a function value `f := cluster.DefaultProfile` is a selector too). Tests are not scanned: a
// test builds the profile to check it.
//
// Limits: a dot import of internal/cluster (a bare DefaultProfile) is not seen, a call through
// reflection is not seen, a local variable that shadows the package name is read as the package,
// and a wrapper in an allowed package that the router then calls is not followed.

const clusterPackagePath = clusterModulePath + "/internal/cluster"

// defaultProfileCallers are the places that may call cluster.DefaultProfile, as slash paths from
// the module root: a directory (trailing "/", matched on a path boundary) or one file.
var defaultProfileCallers = []string{"internal/cluster/", "internal/ui/clusters/"}

// defaultProfileSite is one use of cluster.DefaultProfile.
type defaultProfileSite struct {
	File string
	Line int
	Func string
}

func (s defaultProfileSite) String() string {
	return fmt.Sprintf("%s:%d: cluster.DefaultProfile is used in %s", s.File, s.Line, s.Func)
}

func defaultProfileCallerAllowed(file string) bool {
	return slices.ContainsFunc(defaultProfileCallers, func(a string) bool {
		if strings.HasSuffix(a, "/") {
			return strings.HasPrefix(file, a)
		}
		return file == a
	})
}

// scanDefaultProfile returns every use of cluster.DefaultProfile in one non-test file; a test
// file yields nothing.
func scanDefaultProfile(name string, src []byte) ([]defaultProfileSite, error) {
	if strings.HasSuffix(name, "_test.go") {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	local := importName(f, clusterPackagePath, "cluster")
	if local == "" || local == "_" || local == "." {
		return nil, nil
	}
	var out []defaultProfileSite
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		ast.Inspect(decl, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "DefaultProfile" {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == local {
				out = append(out, defaultProfileSite{File: name, Line: fset.Position(sel.Pos()).Line, Func: label})
			}
			return true
		})
	}
	return out, nil
}

// judgeDefaultProfile reports the sites outside the allowed callers.
func judgeDefaultProfile(sites []defaultProfileSite) []string {
	var problems []string
	for _, s := range sites {
		if defaultProfileCallerAllowed(s.File) {
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"%s: the default profile is built only where a creation is asked, by internal/cluster and internal/ui/clusters, "+
				"and never saved (OC-60b, criterion 3)", s))
	}
	return problems
}

// defaultProfileMustSee is the proof the detector sees: sources the scan must report, with the
// file they are scanned as.
var defaultProfileMustSee = []struct {
	Name string
	File string
	Src  string
	Want int
}{
	{"a call", "internal/app/x.go", `package app
import "github.com/anthnel/devdesk/internal/cluster"
func f(c cluster.Capabilities) cluster.Profile { return cluster.DefaultProfile(c, cluster.Tool{}) }
`, 1},
	{"an aliased import", "internal/app/x.go", `package app
import c "github.com/anthnel/devdesk/internal/cluster"
func f(caps c.Capabilities) c.Profile { return c.DefaultProfile(caps, c.Tool{}) }
`, 1},
	{"a function value", "internal/app/x.go", `package app
import "github.com/anthnel/devdesk/internal/cluster"
var build = cluster.DefaultProfile
`, 1},
	{"a call at the package level of the composition root", "main.go", `package main
import "github.com/anthnel/devdesk/internal/cluster"
var p = cluster.DefaultProfile(cluster.Capabilities{}, cluster.Tool{})
`, 1},
	{"two uses", "internal/config/x.go", `package config
import "github.com/anthnel/devdesk/internal/cluster"
func f() { _ = cluster.DefaultProfile(cluster.Capabilities{}, cluster.Tool{}); _ = cluster.DefaultProfile(cluster.Capabilities{}, cluster.Tool{}) }
`, 2},
}

func TestTheDefaultProfileIsBuiltOnlyWhereACreationIsAsked(t *testing.T) {
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	sites, files, err := scanDestructiveTree(root, scanDefaultProfile)
	if err != nil {
		t.Fatalf("scanning the module for the default profile: %v", err)
	}
	if files < launchGuardMinimum {
		t.Fatalf("the default profile guard read %d files, want the whole module (at least %d)", files, launchGuardMinimum)
	}
	for _, p := range judgeDefaultProfile(sites) {
		t.Error(p)
	}
}

func TestDefaultProfileDetectorStillSeesWhatItMustSee(t *testing.T) {
	for _, tt := range defaultProfileMustSee {
		t.Run(tt.Name, func(t *testing.T) {
			sites, err := scanDefaultProfile(tt.File, []byte(tt.Src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) != tt.Want {
				t.Fatalf("sites = %v, want %d: the detector went blind", sites, tt.Want)
			}
			// Outside the allowed callers every site is a problem, with file and line.
			problems := judgeDefaultProfile(sites)
			if len(problems) != tt.Want {
				t.Fatalf("problems = %q, want %d", problems, tt.Want)
			}
			for _, p := range problems {
				if !strings.Contains(p, tt.File+":") || !strings.Contains(p, "OC-60b") {
					t.Errorf("problem %q does not name the file and the story", p)
				}
			}
		})
	}
}

func TestDefaultProfileDetectorOnSources(t *testing.T) {
	const imp = "import \"" + clusterPackagePath + "\"\n"
	call := "func f() { _ = cluster.DefaultProfile(cluster.Capabilities{}, cluster.Tool{}) }\n"
	tests := []struct {
		name     string
		file     string
		src      string
		wantSeen int
		wantBad  int
	}{
		{"the view that creates", "internal/ui/clusters/model.go", "package clusters\n" + imp + call, 1, 0},
		{"a file of that view in a deeper directory", "internal/ui/clusters/sub/x.go", "package sub\n" + imp + call, 1, 0},
		{"the cluster package itself through its sub-package", "internal/cluster/clustertest/x.go", "package clustertest\n" + imp + call, 1, 0},
		{"the router", "internal/app/x.go", "package app\n" + imp + call, 1, 1},
		{"the configuration", "internal/config/x.go", "package config\n" + imp + call, 1, 1},
		{"main.go", "main.go", "package main\n" + imp + call, 1, 1},
		{"another view", "internal/ui/containers/x.go", "package containers\n" + imp + call, 1, 1},
		{"a directory whose name starts like an allowed one", "internal/clustering/x.go", "package clustering\n" + imp + call, 1, 1},
		{"a directory that only starts like the view", "internal/ui/clusters2/x.go", "package clusters2\n" + imp + call, 1, 1},
		{"a test file is not scanned", "internal/app/x_test.go", "package app\n" + imp + call, 0, 0},
		{"a comment", "internal/app/x.go", "package app\n" + imp + "// cluster.DefaultProfile(c, t) is built by the view\nvar _ cluster.Tool\n", 0, 0},
		{"a string", "internal/app/x.go", "package app\n" + imp + "var s = \"cluster.DefaultProfile\"\nvar _ cluster.Tool\n", 0, 0},
		{"another function of the package", "internal/app/x.go", "package app\n" + imp + "func f() { _, _ = cluster.Open(\"\", cluster.Env{}) }\n", 0, 0},
		{"a method of another value with the same name", "internal/app/x.go", "package app\n" + imp + "type T struct{}\nfunc (T) DefaultProfile() {}\nfunc f(t T) { t.DefaultProfile() }\nvar _ cluster.Tool\n", 0, 0},
		{"another package of the same last element", "internal/app/x.go", "package app\nimport \"example.com/other/internal/cluster\"\nfunc f() { _ = cluster.DefaultProfile() }\n", 0, 0},
		{"a file that does not import the package", "internal/app/x.go", "package app\nfunc f() { _ = DefaultProfile() }\n", 0, 0},
		{"a blank import", "internal/app/x.go", "package app\nimport _ \"" + clusterPackagePath + "\"\n", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sites, err := scanDefaultProfile(tt.file, []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) != tt.wantSeen {
				t.Errorf("sites = %v, want %d", sites, tt.wantSeen)
			}
			if got := judgeDefaultProfile(sites); len(got) != tt.wantBad {
				t.Errorf("problems = %q, want %d", got, tt.wantBad)
			}
		})
	}
}

func TestDefaultProfileDetectorLabelsTheEnclosingFunctionAndTheLine(t *testing.T) {
	src := "package app\n" + // 1
		"import \"" + clusterPackagePath + "\"\n" + // 2
		"type T struct{}\n" + // 3
		"func (*T) build() {\n" + // 4
		"\t_ = cluster.DefaultProfile(cluster.Capabilities{}, cluster.Tool{})\n" + // 5
		"}\n" // 6
	sites, err := scanDefaultProfile("internal/app/x.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) != 1 || sites[0].Line != 5 || sites[0].Func != "(*T).build" {
		t.Fatalf("sites = %+v, want one at line 5 in (*T).build", sites)
	}
	problems := judgeDefaultProfile(sites)
	if len(problems) != 1 || !strings.Contains(problems[0], "internal/app/x.go:5") || !strings.Contains(problems[0], "(*T).build") {
		t.Errorf("problems = %q, want file, line and function", problems)
	}
}

func TestDefaultProfileDetectorReportsASourceThatDoesNotParse(t *testing.T) {
	if _, err := scanDefaultProfile("internal/app/x.go", []byte("package p\nimport (")); err == nil {
		t.Fatal("a source that does not parse was accepted: the guard would skip a file in silence")
	}
}

func TestTheDefaultProfileCallersAreWellFormed(t *testing.T) {
	for _, a := range defaultProfileCallers {
		if strings.Contains(a, `\`) || strings.HasPrefix(a, "/") || !strings.HasPrefix(a, "internal/") {
			t.Errorf("default profile caller %q: want a slash path under internal/", a)
		}
		if !strings.HasSuffix(a, "/") && !strings.HasSuffix(a, ".go") {
			t.Errorf("default profile caller %q: want a directory (trailing slash) or one .go file", a)
		}
	}
	// The two places the story names, and nothing wider.
	for _, want := range []string{"internal/cluster/x.go", "internal/ui/clusters/x.go"} {
		if !defaultProfileCallerAllowed(want) {
			t.Errorf("%s is not an allowed caller", want)
		}
	}
	for _, not := range []string{"internal/app/x.go", "internal/ui/x.go", "internal/config/kubernetes.go", "main.go", "internal/clusterx/x.go"} {
		if defaultProfileCallerAllowed(not) {
			t.Errorf("%s is an allowed caller: the default profile would be built outside a creation", not)
		}
	}
}
