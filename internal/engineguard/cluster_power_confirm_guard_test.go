package engineguard_test

import (
	"strings"
	"sync"
	"testing"
)

// OC-70 (DEVDESK-888), guard G14b: the type system keeps every other package from building the value a stop or
// a start is made of (confirmedPower is unexported, with no exported field); this guard keeps the package
// itself honest. Exactly ONE place makes a confirmedPower in non-test code: the answer of the choice that K
// opens and the user picked `Stop cluster` or `Start cluster` in, (Model).handlePowerPicked in
// internal/ui/clusters/power.go. Not the key K, not the opening of the choice, not the router, not the machinery
// (runPowerCmd receives the value, it never makes one), and not the `Delete cluster` button, which opens the
// confirmation that asks for the name again and never reaches this value. G14a (cluster_power_guard_test.go) is
// the other half: one call of Stopper.Stop and Stopper.Start.
//
// The detector and the judgement are those of G11b and G12b (cluster_create_form_guard_test.go: scanTypeSites,
// judgeTypeSites), applied to this type. It reads the non-test .go files of the module with go/parser and fails,
// with file, line and function, on a site that makes a confirmedPower:
//
//   - a composite literal confirmedPower{...}, with or without fields;
//   - new(confirmedPower);
//   - a declaration var c confirmedPower inside a function (it is filled field by field afterwards).
//
// What is not a site: a field, a parameter or a result of that type, a slice of them, another type, a type of
// the same name behind a package selector, a _test.go file (tests build the value with confirmedPowerFor).
//
// One exception, permanent, with its reason; one whose code is gone, whose count differs or without a reason
// fails. Limits: a type alias, a generic instantiation, a conversion through reflection and a struct copied
// from one built elsewhere are not seen; the guard names the type by its identifier.

const powerTypeName = "confirmedPower"

// powerChoiceOwner is the sentence G14b ends its refusals with.
const powerChoiceOwner = "only the pick of the choice K opens, (Model).handlePowerPicked in internal/ui/clusters/power.go, makes a %s, " +
	"after it showed what a stop or a start does (OC-70, DEVDESK-888, G14b)"

var powerConfirmExceptions = []confirmedException{
	{
		File: "internal/ui/clusters/power.go", Func: "(Model).handlePowerPicked", Sites: 1,
		Reason: "permanent: the pick of `Stop cluster` or `Start cluster` in the choice K opens. It runs only for the opening " +
			"whose number the pick carries, reads the availability again on the cluster the choice froze and compares it with the " +
			"list in memory before it builds the value.",
	},
}

func scanPowerConfirmSites(name string, src []byte) ([]confirmedSite, error) {
	return scanTypeSites(powerTypeName, name, src)
}

func judgePowerConfirmSites(found []confirmedSite, exceptions []confirmedException) []string {
	return judgeTypeSites(powerTypeName, powerChoiceOwner, found, exceptions)
}

// ── The module ───────────────────────────────────────────────────────────────

var (
	powerConfirmScanOnce   sync.Once
	powerConfirmScanResult confirmedScan
	powerConfirmScanErr    error
)

func scanPowerConfirmRepo(t *testing.T) confirmedScan {
	t.Helper()
	powerConfirmScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			powerConfirmScanErr = err
			return
		}
		powerConfirmScanResult.sites, powerConfirmScanResult.files, powerConfirmScanErr = scanDestructiveTree(root, scanPowerConfirmSites)
	})
	if powerConfirmScanErr != nil {
		t.Fatalf("scanning the module for confirmedPower: %v", powerConfirmScanErr)
	}
	if powerConfirmScanResult.files < launchGuardMinimum {
		t.Fatalf("the guard read %d files, want the whole module (at least %d)", powerConfirmScanResult.files, launchGuardMinimum)
	}
	return powerConfirmScanResult
}

// Red until the gesture exists: no non-test code builds a confirmedPower today, so the exception has no code.
func TestAConfirmedPowerIsBuiltOnlyByTheKChoice(t *testing.T) {
	for _, p := range judgePowerConfirmSites(scanPowerConfirmRepo(t).sites, powerConfirmExceptions) {
		t.Error(p)
	}
}

// The detector sees the one place, and only it: a detector gone blind would pass for nothing.
func TestConfirmedPowerDetectorStillSeesTheChoice(t *testing.T) {
	scan := scanPowerConfirmRepo(t)
	if len(scan.sites) != 1 {
		t.Fatalf("the module holds %d sites that make a %s, want exactly 1 (%v)", len(scan.sites), powerTypeName, scan.sites)
	}
	e := powerConfirmExceptions[0]
	if s := scan.sites[0]; s.File != e.File || s.Func != e.Func || s.Form != "literal" {
		t.Errorf("the only site is %s, want a literal in %s %s", s, e.File, e.Func)
	}
}

// ── The detector on sources ──────────────────────────────────────────────────

func TestConfirmedPowerDetectorOnSources(t *testing.T) {
	for _, tc := range []struct {
		name string
		file string
		src  string
		want []string // forms of the sites
	}{
		{"a literal with fields", "internal/ui/clusters/a.go", `package clusters
func f(b backend) confirmedPower { return confirmedPower{backend: b, name: n, op: cluster.OpStop} }
`, []string{"literal"}},
		{"an empty literal", "internal/ui/clusters/a.go", `package clusters
func f() confirmedPower { return confirmedPower{} }
`, []string{"literal"}},
		{"a literal in a method", "internal/ui/clusters/a.go", `package clusters
func (m Model) f() { _ = confirmedPower{backend: m.backend} }
`, []string{"literal"}},
		{"a literal in a function literal", "internal/ui/clusters/a.go", `package clusters
func f() tea.Cmd { return func() tea.Msg { return run(confirmedPower{}) } }
`, []string{"literal"}},
		{"new", "internal/ui/clusters/a.go", `package clusters
func f() *confirmedPower { return new(confirmedPower) }
`, []string{"new"}},
		{"a var in a function", "internal/ui/clusters/a.go", `package clusters
func f() { var c confirmedPower; c.name = n; use(c) }
`, []string{"var"}},
		{"a field, a parameter and a result only receive one", "internal/ui/clusters/a.go", `package clusters
type ClusterPowerStartedMsg struct{ power confirmedPower }
func runPowerCmd(c confirmedPower, contextName string, release func()) confirmedPower { return c }
func (m ClusterPowerStartedMsg) Next() tea.Cmd { return runPowerCmd(m.power, m.context, m.release) }
`, nil},
		{"a slice of them is not a power", "internal/ui/clusters/a.go", `package clusters
func f() { _ = []confirmedPower{} }
`, nil},
		{"the type of the deletion is not read", "internal/ui/clusters/a.go", `package clusters
func f() { _ = confirmedDeletion{} }
`, nil},
		{"a type of the same name behind a package is not this one", "internal/ui/clusters/a.go", `package clusters
func f() { _ = other.confirmedPower{}; var c other.confirmedPower; _ = c }
`, nil},
		{"a test file is not read", "internal/ui/clusters/a_test.go", `package clusters
func f() { _ = confirmedPower{} }
`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sites, err := scanPowerConfirmSites(tc.file, []byte(tc.src))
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

// The guards watch their own type: a deletion literal does not satisfy G14b and the reverse.
func TestThePowerTypeIsGuardedApartFromTheOthers(t *testing.T) {
	src := []byte(`package clusters
func (m Model) handlePowerPicked() { _ = confirmedDeletion{}; _ = confirmedPower{} }
`)
	deletions, err := scanDeletionSites("internal/ui/clusters/power.go", src)
	if err != nil {
		t.Fatal(err)
	}
	powers, err := scanPowerConfirmSites("internal/ui/clusters/power.go", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(deletions) != 1 || deletions[0].Type != deletionTypeName || len(powers) != 1 || powers[0].Type != powerTypeName {
		t.Fatalf("deletions %v, powers %v: each guard must read its own type", deletions, powers)
	}
	if got := strings.Join(judgeDeletionSites(deletions, deletionExceptions), "\n"); !strings.Contains(got, "confirmedDeletion") {
		t.Errorf("a deletion built in handlePowerPicked did not fail G12b: %q", got)
	}
	// The exception of G14b is not spent on a deletion that happens to be built in the same function.
	if got := strings.Join(judgePowerConfirmSites(deletions, powerConfirmExceptions), "\n"); !strings.Contains(got, "its code is gone") {
		t.Errorf("a deletion built in handlePowerPicked counted for the power exception: %q", got)
	}
}

func TestConfirmedPowerDetectorReportsASourceItCannotParse(t *testing.T) {
	if _, err := scanPowerConfirmSites("internal/ui/clusters/broken.go", []byte("package clusters\nfunc f( {")); err == nil {
		t.Error("a file that does not compile was read without an error: the guard would pass on a file it never saw")
	}
}

// A site added anywhere, here as a source in memory, fails the guard and names file, line and function.
func TestAConfirmedPowerBuiltElsewhereFailsTheGuard(t *testing.T) {
	scanPowerConfirmRepo(t)
	added := map[string]string{
		"internal/ui/clusters/helper.go": `package clusters
func (m Model) quick(b backend) confirmedPower { return confirmedPower{backend: b} }
`,
		"internal/ui/clusters/power_run.go": `package clusters
func startAgain(c confirmedPower) confirmedPower { return confirmedPower{backend: c.backend, name: c.name, op: c.op} }
`,
		"internal/ui/clusters/power.go": `package clusters
func (m Model) openPowerChoice() confirmedPower { return confirmedPower{} }
`,
		"internal/ui/clusters/delete.go": `package clusters
func (m Model) handleDeleteConfirmed() confirmedPower { return confirmedPower{} }
`,
		"internal/ui/clusters/update.go": `package clusters
func (m Model) handleKeyMsg() { var c confirmedPower; _ = c }
`,
		"internal/app/cheat.go": `package app
func (a *App) cheat() { _ = new(confirmedPower) }
`,
	}
	for file, src := range added {
		t.Run(file, func(t *testing.T) {
			sites, err := scanPowerConfirmSites(file, []byte(src))
			if err != nil || len(sites) == 0 {
				t.Fatalf("the detector saw nothing in the added source (%v)", err)
			}
			got := strings.Join(judgePowerConfirmSites(sites, powerConfirmExceptions), "\n")
			if !strings.Contains(got, file+":") || !strings.Contains(got, "(in ") || !strings.Contains(got, "G14b") {
				t.Fatalf("a site added in %s did not fail the guard with file, function and the guard's name: %q", file, got)
			}
		})
	}
}

// A second literal inside handlePowerPicked is one site too many: the exception counts them.
func TestASecondLiteralInHandlePowerPickedFailsTheGuard(t *testing.T) {
	src := `package clusters
func (m Model) handlePowerPicked(msg clusterPowerPickedMsg) (tea.Model, tea.Cmd) {
	if m.powerTarget == nil { return m.startPower(confirmedPower{}) }
	return m.startPower(confirmedPower{backend: m.backend, name: m.powerTarget.ref, op: cluster.OpStop})
}
`
	sites, err := scanPowerConfirmSites("internal/ui/clusters/power.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(judgePowerConfirmSites(sites, powerConfirmExceptions), "\n")
	if !strings.Contains(got, "covers 1 site(s) but the function has 2") {
		t.Errorf("two literals in handlePowerPicked did not fail the exception count: %q", got)
	}
}

func TestConfirmedPowerExceptionsAreWellFormed(t *testing.T) {
	for _, e := range powerConfirmExceptions {
		switch {
		case strings.TrimSpace(e.Reason) == "":
			t.Errorf("exception %s %s has no reason", e.File, e.Func)
		case e.Sites < 1:
			t.Errorf("exception %s %s covers %d sites; delete it instead", e.File, e.Func, e.Sites)
		case !strings.HasSuffix(e.File, ".go") || strings.HasSuffix(e.File, "_test.go"):
			t.Errorf("exception %s names %s, which the guard does not scan", e.Func, e.File)
		}
	}
	if len(powerConfirmExceptions) != 1 || powerConfirmExceptions[0].Func != "(Model).handlePowerPicked" {
		t.Errorf("the exceptions are %v, want the one of the pick", powerConfirmExceptions)
	}
	// An exception whose code is gone fails, and so does one with no reason.
	if got := strings.Join(judgePowerConfirmSites(nil, powerConfirmExceptions), "\n"); !strings.Contains(got, "its code is gone") {
		t.Errorf("an exception with no code left was not reported: %q", got)
	}
	noReason := []confirmedException{{File: "internal/x/a.go", Func: "f", Sites: 1}}
	sites := []confirmedSite{{File: "internal/x/a.go", Func: "f", Line: 3, Form: "literal", Type: powerTypeName}}
	if got := strings.Join(judgePowerConfirmSites(sites, noReason), "\n"); !strings.Contains(got, "has no reason") {
		t.Errorf("an exception with no reason was not reported: %q", got)
	}
}
