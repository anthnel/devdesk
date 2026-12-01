package engineguard_test

import (
	"strings"
	"sync"
	"testing"
)

// OC-65b (DEVDESK-883), guard G12b, plan B4: the type system keeps every other package from building the value
// a deletion is made of (confirmedDeletion is unexported, with no exported field); this guard keeps the
// package itself honest. Exactly ONE place makes a confirmedDeletion in non-test code: the answer of the
// confirmation that asked for the name again, (Model).handleDeleteConfirmed in internal/ui/clusters/delete.go.
// Not the key `D`, not the opening of the modal, not a router helper, not OC-64's compensation (which will
// call Backend.Delete from the chain of the creation under its own entry of G12a, never through this value).
// G12a (cluster_delete_guard_test.go) is the other half: one call of Backend.Delete.
//
// The detector and the judgement are those of G11b (cluster_create_form_guard_test.go: scanTypeSites,
// judgeTypeSites), applied to the other type. It reads the non-test .go files of the module with go/parser and
// fails, with file, line and function, on a site that makes a confirmedDeletion:
//
//   - a composite literal confirmedDeletion{...}, with or without fields;
//   - new(confirmedDeletion);
//   - a declaration var c confirmedDeletion inside a function (it is filled field by field afterwards).
//
// What is not a site: a field, a parameter or a result of that type, a slice of them, another type, a type of
// the same name behind a package selector, a _test.go file (tests build the value with confirmedDeletionFor;
// the type system, not the guard, keeps the other packages from doing it).
//
// One exception, permanent, with its reason; one whose code is gone, whose count differs or without a reason
// fails. Needs, to go green: internal/ui/clusters/delete.go, (Model).handleDeleteConfirmed.
//
// Limits, written here and in network.md: a type alias, a generic instantiation, a conversion through
// reflection and a struct copied from one built elsewhere are not seen; the guard names the type by its
// identifier, so another type called confirmedDeletion in the same package would be read the same way (none
// exists).

const deletionTypeName = "confirmedDeletion"

// typedConfirmationOwner is the sentence G12b ends its refusals with.
const typedConfirmationOwner = "only the answer of the confirmation that asked for the name again, (Model).handleDeleteConfirmed in " +
	"internal/ui/clusters/delete.go, makes a %s, after the name was typed again (OC-65b, DEVDESK-883, G12b)"

var deletionExceptions = []confirmedException{
	{
		File: "internal/ui/clusters/delete.go", Func: "(Model).handleDeleteConfirmed", Sites: 1,
		Reason: "permanent: the answer of the confirmation that froze the cluster, showed what is destroyed and what stays, " +
			"and asked for its name again. It runs only when the modal is open and what was typed equals the frozen name, " +
			"and it reads the availability again on that name before it builds the value.",
	},
}

func scanDeletionSites(name string, src []byte) ([]confirmedSite, error) {
	return scanTypeSites(deletionTypeName, name, src)
}

func judgeDeletionSites(found []confirmedSite, exceptions []confirmedException) []string {
	return judgeTypeSites(deletionTypeName, typedConfirmationOwner, found, exceptions)
}

// ── The module ───────────────────────────────────────────────────────────────

var (
	deletionScanOnce   sync.Once
	deletionScanResult confirmedScan
	deletionScanErr    error
)

func scanDeletionRepo(t *testing.T) confirmedScan {
	t.Helper()
	deletionScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			deletionScanErr = err
			return
		}
		deletionScanResult.sites, deletionScanResult.files, deletionScanErr = scanDestructiveTree(root, scanDeletionSites)
	})
	if deletionScanErr != nil {
		t.Fatalf("scanning the module for confirmedDeletion: %v", deletionScanErr)
	}
	if deletionScanResult.files < launchGuardMinimum {
		t.Fatalf("the guard read %d files, want the whole module (at least %d)", deletionScanResult.files, launchGuardMinimum)
	}
	return deletionScanResult
}

// Red until the gesture exists: no non-test code builds a confirmedDeletion today, so the exception has no code.
func TestAConfirmedDeletionIsBuiltOnlyByTheTypedConfirmation(t *testing.T) {
	for _, p := range judgeDeletionSites(scanDeletionRepo(t).sites, deletionExceptions) {
		t.Error(p)
	}
}

// The detector sees the one place, and only it: a detector gone blind would pass for nothing.
func TestConfirmedDeletionDetectorStillSeesTheConfirmation(t *testing.T) {
	scan := scanDeletionRepo(t)
	if len(scan.sites) != 1 {
		t.Fatalf("the module holds %d sites that make a %s, want exactly 1 (%v)", len(scan.sites), deletionTypeName, scan.sites)
	}
	e := deletionExceptions[0]
	if s := scan.sites[0]; s.File != e.File || s.Func != e.Func || s.Form != "literal" {
		t.Errorf("the only site is %s, want a literal in %s %s", s, e.File, e.Func)
	}
}

// ── The detector on sources ──────────────────────────────────────────────────

func TestConfirmedDeletionDetectorOnSources(t *testing.T) {
	for _, tc := range []struct {
		name string
		file string
		src  string
		want []string // forms of the sites
	}{
		{"a literal with fields", "internal/ui/clusters/a.go", `package clusters
func f(b backend) confirmedDeletion { return confirmedDeletion{backend: b, name: n} }
`, []string{"literal"}},
		{"an empty literal", "internal/ui/clusters/a.go", `package clusters
func f() confirmedDeletion { return confirmedDeletion{} }
`, []string{"literal"}},
		{"a literal in a method", "internal/ui/clusters/a.go", `package clusters
func (m Model) f() { _ = confirmedDeletion{backend: m.backend} }
`, []string{"literal"}},
		{"a literal in a function literal", "internal/ui/clusters/a.go", `package clusters
func f() tea.Cmd { return func() tea.Msg { return run(confirmedDeletion{}) } }
`, []string{"literal"}},
		{"new", "internal/ui/clusters/a.go", `package clusters
func f() *confirmedDeletion { return new(confirmedDeletion) }
`, []string{"new"}},
		{"a var in a function", "internal/ui/clusters/a.go", `package clusters
func f() { var c confirmedDeletion; c.name = n; use(c) }
`, []string{"var"}},
		{"a field, a parameter and a result only receive one", "internal/ui/clusters/a.go", `package clusters
type ClusterDeleteStartedMsg struct{ deletion confirmedDeletion }
func runDeletionCmd(c confirmedDeletion, contextName string, release func()) confirmedDeletion { return c }
func (m ClusterDeleteStartedMsg) Next() tea.Cmd { return runDeletionCmd(m.deletion, m.context, m.release) }
`, nil},
		{"a slice of them is not a deletion", "internal/ui/clusters/a.go", `package clusters
func f() { _ = []confirmedDeletion{} }
`, nil},
		{"the type of the creation is not read", "internal/ui/clusters/a.go", `package clusters
func f() { _ = confirmedCreation{} }
`, nil},
		{"a type of the same name behind a package is not this one", "internal/ui/clusters/a.go", `package clusters
func f() { _ = other.confirmedDeletion{}; var c other.confirmedDeletion; _ = c }
`, nil},
		{"a test file is not read", "internal/ui/clusters/a_test.go", `package clusters
func f() { _ = confirmedDeletion{} }
`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sites, err := scanDeletionSites(tc.file, []byte(tc.src))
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

// The two guards watch their own type: a creation literal does not satisfy G12b and the reverse.
func TestTheTwoConfirmedTypesAreGuardedApart(t *testing.T) {
	src := []byte(`package clusters
func (m Model) handleDeleteConfirmed() { _ = confirmedCreation{}; _ = confirmedDeletion{} }
`)
	creations, err := scanConfirmedSites("internal/ui/clusters/delete.go", src)
	if err != nil {
		t.Fatal(err)
	}
	deletions, err := scanDeletionSites("internal/ui/clusters/delete.go", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(creations) != 1 || creations[0].Type != confirmedTypeName || len(deletions) != 1 || deletions[0].Type != deletionTypeName {
		t.Fatalf("creations %v, deletions %v: each guard must read its own type", creations, deletions)
	}
	if got := strings.Join(judgeConfirmedSites(creations, confirmedExceptions), "\n"); !strings.Contains(got, "confirmedCreation") {
		t.Errorf("a creation built in handleDeleteConfirmed did not fail G11b: %q", got)
	}
	// The exception of G12b is not spent on a creation that happens to be built in the same function.
	if got := strings.Join(judgeDeletionSites(creations, deletionExceptions), "\n"); !strings.Contains(got, "its code is gone") {
		t.Errorf("a creation built in handleDeleteConfirmed counted for the deletion exception: %q", got)
	}
}

func TestConfirmedDeletionDetectorReportsASourceItCannotParse(t *testing.T) {
	if _, err := scanDeletionSites("internal/ui/clusters/broken.go", []byte("package clusters\nfunc f( {")); err == nil {
		t.Error("a file that does not compile was read without an error: the guard would pass on a file it never saw")
	}
}

// A site added anywhere, here as a source in memory, fails the guard and names file, line and function.
func TestAConfirmedDeletionBuiltElsewhereFailsTheGuard(t *testing.T) {
	scanDeletionRepo(t)
	added := map[string]string{
		"internal/ui/clusters/helper.go": `package clusters
func (m Model) quick(b backend) confirmedDeletion { return confirmedDeletion{backend: b} }
`,
		"internal/ui/clusters/delete_run.go": `package clusters
func startAgain(c confirmedDeletion) confirmedDeletion { return confirmedDeletion{backend: c.backend, name: c.name} }
`,
		"internal/ui/clusters/delete.go": `package clusters
func (m Model) openDeleteModal() confirmedDeletion { return confirmedDeletion{} }
`,
		"internal/ui/clusters/create_form.go": `package clusters
func (f *createForm) confirm() confirmedDeletion { return confirmedDeletion{} }
`,
		"internal/ui/clusters/update.go": `package clusters
func (m Model) handleKeyMsg() { var c confirmedDeletion; _ = c }
`,
		"internal/app/cheat.go": `package app
func (a *App) cheat() { _ = new(confirmedDeletion) }
`,
	}
	for file, src := range added {
		t.Run(file, func(t *testing.T) {
			sites, err := scanDeletionSites(file, []byte(src))
			if err != nil || len(sites) == 0 {
				t.Fatalf("the detector saw nothing in the added source (%v)", err)
			}
			got := strings.Join(judgeDeletionSites(sites, deletionExceptions), "\n")
			if !strings.Contains(got, file+":") || !strings.Contains(got, "(in ") || !strings.Contains(got, "G12b") {
				t.Fatalf("a site added in %s did not fail the guard with file, function and the guard's name: %q", file, got)
			}
		})
	}
}

// A second literal inside handleDeleteConfirmed is one site too many: the exception counts them.
func TestASecondLiteralInHandleDeleteConfirmedFailsTheGuard(t *testing.T) {
	src := `package clusters
func (m Model) handleDeleteConfirmed(msg components.TypedConfirmModalYesMsg) (tea.Model, tea.Cmd) {
	if m.deleteTarget == nil { return m.startDeletion(confirmedDeletion{}) }
	return m.startDeletion(confirmedDeletion{backend: m.backend, name: m.deleteTarget.ref})
}
`
	sites, err := scanDeletionSites("internal/ui/clusters/delete.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(judgeDeletionSites(sites, deletionExceptions), "\n")
	if !strings.Contains(got, "covers 1 site(s) but the function has 2") {
		t.Errorf("two literals in handleDeleteConfirmed did not fail the exception count: %q", got)
	}
}

func TestConfirmedDeletionExceptionsAreWellFormed(t *testing.T) {
	for _, e := range deletionExceptions {
		switch {
		case strings.TrimSpace(e.Reason) == "":
			t.Errorf("exception %s %s has no reason", e.File, e.Func)
		case e.Sites < 1:
			t.Errorf("exception %s %s covers %d sites; delete it instead", e.File, e.Func, e.Sites)
		case !strings.HasSuffix(e.File, ".go") || strings.HasSuffix(e.File, "_test.go"):
			t.Errorf("exception %s names %s, which the guard does not scan", e.Func, e.File)
		}
	}
	if len(deletionExceptions) != 1 || deletionExceptions[0].Func != "(Model).handleDeleteConfirmed" {
		t.Errorf("the exceptions are %v, want the one of the confirmation", deletionExceptions)
	}
	// An exception whose code is gone fails, and so does one with no reason.
	if got := strings.Join(judgeDeletionSites(nil, deletionExceptions), "\n"); !strings.Contains(got, "its code is gone") {
		t.Errorf("an exception with no code left was not reported: %q", got)
	}
	noReason := []confirmedException{{File: "internal/x/a.go", Func: "f", Sites: 1}}
	sites := []confirmedSite{{File: "internal/x/a.go", Func: "f", Line: 3, Form: "literal", Type: deletionTypeName}}
	if got := strings.Join(judgeDeletionSites(sites, noReason), "\n"); !strings.Contains(got, "has no reason") {
		t.Errorf("an exception with no reason was not reported: %q", got)
	}
}
