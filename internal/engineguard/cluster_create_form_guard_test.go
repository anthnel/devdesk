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

// OC-63a2 (DEVDESK-880), guard G11b, plan B1 and B2: the type system keeps every other package from building
// the value a creation is made of (confirmedCreation is unexported, with no exported field); this guard keeps
// the package itself honest. Exactly ONE place makes a confirmedCreation in non-test code: the Create button
// of the form, (*createForm).confirm in internal/ui/clusters/create_form.go. Not the model, not the router
// helpers of the package, not a "quick" helper (OC-64's compensation and OC-65's deletion have their own entries of G12a and build no confirmedCreation).
// G11a (cluster_create_guard_test.go) is the other half: one call of Backend.Create.
//
// A static test in the vein of G11a, whose helpers it reuses (funcLabel, scanDestructiveTree,
// launchModuleRoot, launchGuardMinimum). It reads the non-test .go files of the module with go/parser and
// fails, with file, line and function, on a site that makes a confirmedCreation:
//
//   - a composite literal confirmedCreation{...}, with or without fields (confirmedCreation{} is a creation
//     with no backend: the type has a zero value, and Next() refuses it, but nothing may build it);
//   - new(confirmedCreation);
//   - a declaration var c confirmedCreation inside a function (it is filled field by field afterwards).
//
// What is not a site: a field, a parameter or a result of that type (they receive one), a conversion of
// nothing, a _test.go file (tests build the value with confirmedFor; the type system, not the guard, keeps
// the other packages from doing it).
//
// One exception, permanent, with its reason; one whose code is gone, whose count differs or without a reason
// fails. Needs, to go green: internal/ui/clusters/create_form.go, (*createForm).confirm.
//
// Limits, written here and in network.md: a type alias, a generic instantiation, a conversion through
// reflection and a struct copied from one built elsewhere are not seen; the guard names the type by its
// identifier, so another type called confirmedCreation in another package would be read the same way (none
// exists, and a second one would deserve the same scrutiny).

const confirmedTypeName = "confirmedCreation"

type confirmedException struct {
	File   string
	Func   string
	Sites  int
	Reason string
}

var confirmedExceptions = []confirmedException{
	{
		File: "internal/ui/clusters/create_form.go", Func: "(*createForm).confirm", Sites: 1,
		Reason: "permanent: the Create button of the creation form. It runs after the form showed the profile, the name, the image, " +
			"the ports, the mounts, the kubeconfig, the tool and the warnings, and it copies the profile it freezes.",
	},
}

type confirmedSite struct {
	File string
	Line int
	Func string
	Form string // literal, new, var
	Type string // the guarded type: confirmedCreation (G11b) or confirmedDeletion (G12b)
}

func (s confirmedSite) String() string {
	return fmt.Sprintf("%s:%d: %s of %s (in %s)", s.File, s.Line, s.Form, s.Type, s.Func)
}

func isTypeNamed(e ast.Expr, typeName string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == typeName
}

// scanConfirmedSites parses src as the file name and returns the sites that make a confirmedCreation.
func scanConfirmedSites(name string, src []byte) ([]confirmedSite, error) {
	return scanTypeSites(confirmedTypeName, name, src)
}

// scanTypeSites is the detector shared by G11b and G12b (OC-65b): the sites of src, read as the file name,
// that make a value of the type named typeName, by the identifier alone (a selector such as other.T is not it).
func scanTypeSites(typeName, name string, src []byte) ([]confirmedSite, error) {
	if strings.HasSuffix(name, "_test.go") {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var sites []confirmedSite
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		add := func(n ast.Node, form string) {
			sites = append(sites, confirmedSite{File: name, Line: fset.Position(n.Pos()).Line, Func: label, Form: form, Type: typeName})
		}
		_, inFunc := decl.(*ast.FuncDecl)
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CompositeLit:
				if isTypeNamed(n.Type, typeName) {
					add(n, "literal")
				}
			case *ast.CallExpr:
				if fn, ok := n.Fun.(*ast.Ident); ok && fn.Name == "new" && len(n.Args) == 1 && isTypeNamed(n.Args[0], typeName) {
					add(n, "new")
				}
			case *ast.ValueSpec:
				// var c confirmedCreation, in a function body: a package-level var of the type would be a
				// shared value and is read the same way.
				if n.Type != nil && isTypeNamed(n.Type, typeName) && (inFunc || len(n.Values) == 0) {
					add(n, "var")
				}
			}
			return true
		})
	}
	sort.SliceStable(sites, func(i, j int) bool { return sites[i].Line < sites[j].Line })
	return sites, nil
}

// createButtonOwner is the sentence G11b ends its refusals with.
const createButtonOwner = "only the Create button of the form, (*createForm).confirm in internal/ui/clusters/create_form.go, makes a %s, after it showed what " +
	"will be created (OC-63a, DEVDESK-880, G11b)"

func judgeConfirmedSites(found []confirmedSite, exceptions []confirmedException) []string {
	return judgeTypeSites(confirmedTypeName, createButtonOwner, found, exceptions)
}

// judgeTypeSites is the judgement shared by G11b and G12b: every site is covered by an exception whose count
// is exact, every exception has code and a reason. owner is the format of the sentence that says who may
// build the type (one %s: the type).
func judgeTypeSites(typeName, owner string, found []confirmedSite, exceptions []confirmedException) []string {
	var problems []string
	byFunc := map[string][]confirmedSite{}
	for _, s := range found {
		if s.Type != "" && s.Type != typeName { // a site of the other guarded type is that guard's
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
			problems = append(problems, fmt.Sprintf("exception %s %s has no reason: say why it may build a %s", e.File, e.Func, typeName))
		case len(sites) == 0:
			problems = append(problems, fmt.Sprintf(
				"the exception still exists but its code is gone: %s %s builds no %s; delete it from the exceptions", e.File, e.Func, typeName))
		case len(sites) != e.Sites:
			problems = append(problems, fmt.Sprintf("exception %s %s covers %d site(s) but the function has %d", e.File, e.Func, e.Sites, len(sites)))
		}
	}
	var keys []string
	for k := range byFunc {
		if !covered[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, s := range byFunc[k] {
			problems = append(problems, fmt.Sprintf("%s: "+owner, s, typeName))
		}
	}
	return problems
}

// ── The module ───────────────────────────────────────────────────────────────

type confirmedScan struct {
	sites []confirmedSite
	files int
}

var (
	confirmedScanOnce   sync.Once
	confirmedScanResult confirmedScan
	confirmedScanErr    error
)

func scanConfirmedRepo(t *testing.T) confirmedScan {
	t.Helper()
	confirmedScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			confirmedScanErr = err
			return
		}
		confirmedScanResult.sites, confirmedScanResult.files, confirmedScanErr = scanDestructiveTree(root, scanConfirmedSites)
	})
	if confirmedScanErr != nil {
		t.Fatalf("scanning the module for confirmedCreation: %v", confirmedScanErr)
	}
	if confirmedScanResult.files < launchGuardMinimum {
		t.Fatalf("the guard read %d files, want the whole module (at least %d)", confirmedScanResult.files, launchGuardMinimum)
	}
	return confirmedScanResult
}

// Red until the form exists: no non-test code builds a confirmedCreation today, so the exception has no code.
func TestAConfirmedCreationIsBuiltOnlyByTheCreateButton(t *testing.T) {
	for _, p := range judgeConfirmedSites(scanConfirmedRepo(t).sites, confirmedExceptions) {
		t.Error(p)
	}
}

// The detector sees the one place, and only it: a detector gone blind would pass for nothing.
func TestConfirmedCreationDetectorStillSeesTheCreateButton(t *testing.T) {
	scan := scanConfirmedRepo(t)
	if len(scan.sites) != 1 {
		t.Fatalf("the module holds %d sites that make a %s, want exactly 1 (%v)", len(scan.sites), confirmedTypeName, scan.sites)
	}
	e := confirmedExceptions[0]
	if s := scan.sites[0]; s.File != e.File || s.Func != e.Func || s.Form != "literal" {
		t.Errorf("the only site is %s, want a literal in %s %s", s, e.File, e.Func)
	}
}

// ── The detector on sources ──────────────────────────────────────────────────

func TestConfirmedCreationDetectorOnSources(t *testing.T) {
	for _, tc := range []struct {
		name string
		file string
		src  string
		want []string // forms of the sites
	}{
		{"a literal with fields", "internal/ui/clusters/a.go", `package clusters
func f(b backend) confirmedCreation { return confirmedCreation{backend: b, name: n} }
`, []string{"literal"}},
		{"an empty literal", "internal/ui/clusters/a.go", `package clusters
func f() confirmedCreation { return confirmedCreation{} }
`, []string{"literal"}},
		{"a literal in a method", "internal/ui/clusters/a.go", `package clusters
func (m Model) f() { _ = confirmedCreation{backend: m.backend} }
`, []string{"literal"}},
		{"a literal in a function literal", "internal/ui/clusters/a.go", `package clusters
func f() tea.Cmd { return func() tea.Msg { return run(confirmedCreation{}) } }
`, []string{"literal"}},
		{"new", "internal/ui/clusters/a.go", `package clusters
func f() *confirmedCreation { return new(confirmedCreation) }
`, []string{"new"}},
		{"a var in a function", "internal/ui/clusters/a.go", `package clusters
func f() { var c confirmedCreation; c.name = n; use(c) }
`, []string{"var"}},
		{"a field, a parameter and a result only receive one", "internal/ui/clusters/a.go", `package clusters
type ClusterCreateStartedMsg struct{ creation confirmedCreation }
func runCreationCmd(c confirmedCreation, release func()) confirmedCreation { return c }
func (m ClusterCreateStartedMsg) Next() tea.Cmd { return runCreationCmd(m.creation, m.release) }
`, nil},
		{"a slice of them is not a creation", "internal/ui/clusters/a.go", `package clusters
func f() { _ = []confirmedCreation{} }
`, nil},
		{"another type is not read", "internal/ui/clusters/a.go", `package clusters
func f() { _ = confirmedDeletion{} }
`, nil},
		{"a test file is not read", "internal/ui/clusters/a_test.go", `package clusters
func f() { _ = confirmedCreation{} }
`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sites, err := scanConfirmedSites(tc.file, []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range sites {
				got = append(got, s.Form)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("forms = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestConfirmedCreationDetectorReportsASourceItCannotParse(t *testing.T) {
	if _, err := scanConfirmedSites("internal/ui/clusters/broken.go", []byte("package clusters\nfunc f( {")); err == nil {
		t.Error("a file that does not compile was read without an error: the guard would pass on a file it never saw")
	}
}

// A site added anywhere, here as a source in memory, fails the guard and names file, line and function.
func TestAConfirmedCreationBuiltElsewhereFailsTheGuard(t *testing.T) {
	scanConfirmedRepo(t)
	added := map[string]string{
		"internal/ui/clusters/helper.go": `package clusters
func (m Model) quick(b backend) confirmedCreation { return confirmedCreation{backend: b} }
`,
		"internal/ui/clusters/create_run.go": `package clusters
func startAgain(c confirmedCreation) confirmedCreation { return confirmedCreation{backend: c.backend, name: c.name} }
`,
		"internal/ui/clusters/create_form.go": `package clusters
func (f *createForm) another() confirmedCreation { return confirmedCreation{} }
`,
		"internal/app/cheat.go": `package app
func (a *App) cheat() { var c confirmedCreation; _ = c }
`,
	}
	for file, src := range added {
		t.Run(file, func(t *testing.T) {
			sites, err := scanConfirmedSites(file, []byte(src))
			if err != nil || len(sites) == 0 {
				t.Fatalf("the detector saw nothing in the added source (%v)", err)
			}
			got := strings.Join(judgeConfirmedSites(sites, confirmedExceptions[:0]), "\n")
			if !strings.Contains(got, file+":") || !strings.Contains(got, "(in ") {
				t.Fatalf("a site added in %s did not fail the guard with file and function: %q", file, got)
			}
		})
	}
}

// A second literal inside confirm is one site too many: the exception counts them.
func TestASecondLiteralInConfirmFailsTheGuard(t *testing.T) {
	src := `package clusters
func (f *createForm) confirm(b cluster.Backend) (confirmedCreation, bool) {
	if f.bad { return confirmedCreation{}, false }
	return confirmedCreation{backend: b}, true
}
`
	sites, err := scanConfirmedSites("internal/ui/clusters/create_form.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(judgeConfirmedSites(sites, confirmedExceptions), "\n")
	if !strings.Contains(got, "covers 1 site(s) but the function has 2") {
		t.Errorf("two literals in confirm did not fail the exception count: %q", got)
	}
}

func TestConfirmedCreationExceptionsAreWellFormed(t *testing.T) {
	for _, e := range confirmedExceptions {
		switch {
		case strings.TrimSpace(e.Reason) == "":
			t.Errorf("exception %s %s has no reason", e.File, e.Func)
		case e.Sites < 1:
			t.Errorf("exception %s %s covers %d sites; delete it instead", e.File, e.Func, e.Sites)
		case !strings.HasSuffix(e.File, ".go") || strings.HasSuffix(e.File, "_test.go"):
			t.Errorf("exception %s names %s, which the guard does not scan", e.Func, e.File)
		}
	}
	if len(confirmedExceptions) != 1 || confirmedExceptions[0].Func != "(*createForm).confirm" {
		t.Errorf("the exceptions are %v, want the one of the Create button", confirmedExceptions)
	}
	// An exception whose code is gone fails, and so does one with no reason.
	if got := strings.Join(judgeConfirmedSites(nil, confirmedExceptions), "\n"); !strings.Contains(got, "its code is gone") {
		t.Errorf("an exception with no code left was not reported: %q", got)
	}
	noReason := []confirmedException{{File: "internal/x/a.go", Func: "f", Sites: 1}}
	sites := []confirmedSite{{File: "internal/x/a.go", Func: "f", Line: 3, Form: "literal"}}
	if got := strings.Join(judgeConfirmedSites(sites, noReason), "\n"); !strings.Contains(got, "has no reason") {
		t.Errorf("an exception with no reason was not reported: %q", got)
	}
}
