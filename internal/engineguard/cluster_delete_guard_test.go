package engineguard_test

import (
	"strings"
	"sync"
	"testing"
)

// OC-65a (DEVDESK-883), guard G12a: a cluster is deleted from ONE place. The barrier of a deletion is the
// confirmation of 65b, which asks for the name of the cluster again: after the modal named the cluster, said
// what is destroyed and that ~/.kube/config is not changed. No other path may call Backend.Delete: not the
// router, not the MCP server, not a second view, not a helper "for tests". This test is the static half; the
// other half is the type system (confirmedDeletion is unexported, and only (Model).handleDeleteConfirmed of
// 65b builds one, guard G12b).
//
// The twin of G11a (cluster_create_guard_test.go), and it shares its detector (cluster_call_helpers_test.go):
// it reads the non-test .go files of the module with go/parser and fails, with file, line and function, on a
// call X.Delete(a, b, c) with three arguments, where X is not the name of an imported package. The
// heuristic is the shape of Backend.Delete(ctx, name, kubeconfig): three arguments, a method. It sees
// b.Delete(ctx, n, k), m.backend.Delete(...), c.deletion.backend.Delete(...).
//
// What is not a site: a call with two or four arguments (a cache's Delete(key), a store's Delete(slug)),
// pkg.Delete(a, b, c) of an imported package (slices.Delete(s, i, j), the function of a package), a
// _test.go file, a file of another language.
//
// Six exceptions, all permanent, each with its reason (key = file + function, Sites exact; one whose code is
// gone, whose count differs or without a reason fails). OC-64 (cancel a creation, with a compensating delete
// inside the lane the creation holds) has its own entry: compensateCreation in
// internal/ui/clusters/compensate.go, called from the goroutine of runCreationCmd.
// Needs, to go green: the call in internal/ui/clusters/delete_run.go, function runDeletionCmd, and the one in
// internal/ui/clusters/compensate.go, function compensateCreation (OC-64a1).
//
// Limits, written here and in network.md: a call through a function value (f := b.Delete; f(...)), through
// an interface of another method name, through a dot import or through reflection is not seen; a
// confirmedDeletion built by var c confirmedDeletion then field by field is not this guard's (it is G12b's
// and the review's: the type has no exported field).

var deleteCallExceptions = []methodCallException{
	{
		File: "internal/ui/clusters/delete_run.go", Func: "runDeletionCmd", Sites: 1,
		Reason: "permanent: the one call of Backend.Delete in the application. It runs the deletion the confirmation of the name froze, in the goroutine that holds the cluster lane, and nowhere else.",
	},
	{
		File: "internal/ui/clusters/compensate.go", Func: "compensateCreation", Sites: 1,
		Reason: "permanent: the compensating delete of a creation the user cancelled while the tool ran (OC-64). It runs in the goroutine of runCreationCmd, inside the lane the creation holds, on the name of that creation and its dedicated kubeconfig, and only when the backend says the tool had started.",
	},
	{
		File: "internal/cluster/clustertest/conformance.go", Func: "checkEndedContexts", Sites: 1,
		Reason: "permanent: the conformance suite every backend runs, with a context that ended; clustertest is imported by _test.go files only.",
	},
	{
		File: "internal/cluster/clustertest/conformance.go", Func: "checkZeroNameDelete", Sites: 1,
		Reason: "permanent: the conformance suite hands Delete the zero name to see it refused; imported by _test.go files only.",
	},
	{
		File: "internal/cluster/clustertest/conformance.go", Func: "checkNotDedicatedKubeconfig", Sites: 1,
		Reason: "permanent: the conformance suite hands Delete a kubeconfig that is not the dedicated one to see it refused; imported by _test.go files only.",
	},
	{
		File: "internal/forge/github/write.go", Func: "(*Forge).DeleteRepository", Sites: 1,
		Reason: "permanent: go-github's Repositories.Delete(ctx, owner, name) deletes a repository, not a cluster; it has three arguments by coincidence.",
	},
}

func scanDeleteCalls(name string, src []byte) ([]methodCall, error) {
	return scanMethodCalls(name, src, "Delete", 3)
}

func judgeDeleteCalls(found []methodCall, exceptions []methodCallException) []string {
	return judgeMethodCalls(found, exceptions, "Delete", "deleteCallExceptions",
		"a cluster is deleted from runDeletionCmd (internal/ui/clusters/delete_run.go), after the confirmation named the cluster "+
			"and asked for its name again (OC-65, DEVDESK-883, G12a), and from compensateCreation (internal/ui/clusters/compensate.go), "+
			"which removes what a creation cancelled by the user made (OC-64, DEVDESK-882); nowhere else")
}

// ── The module ───────────────────────────────────────────────────────────────

type deleteScan struct {
	sites []methodCall
	files int
}

var (
	deleteScanOnce   sync.Once
	deleteScanResult deleteScan
	deleteScanErr    error
)

func scanDeleteRepo(t *testing.T) deleteScan {
	t.Helper()
	deleteScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			deleteScanErr = err
			return
		}
		deleteScanResult.sites, deleteScanResult.files, deleteScanErr = scanDestructiveTree(root, scanDeleteCalls)
	})
	if deleteScanErr != nil {
		t.Fatalf("scanning the module for calls of Delete: %v", deleteScanErr)
	}
	if deleteScanResult.files < launchGuardMinimum {
		t.Fatalf("the delete guard read %d files, want the whole module (at least %d)", deleteScanResult.files, launchGuardMinimum)
	}
	return deleteScanResult
}

// The real module: every call of Delete with three arguments is in an exception, and every exception still
// has its code. Red while internal/ui/clusters/delete_run.go has no call in runDeletionCmd.
func TestAClusterIsDeletedFromOneCallSite(t *testing.T) {
	scan := scanDeleteRepo(t)
	for _, p := range judgeDeleteCalls(scan.sites, deleteCallExceptions) {
		t.Error(p)
	}
}

// The guard sees the two places a cluster is deleted, and the sites of the other four exceptions: a detector
// that went blind would pass because there is nothing to see, not because nothing calls (deleteMustSee).
func TestDeleteCallDetectorStillSeesWhatItMustSee(t *testing.T) {
	scan := scanDeleteRepo(t)
	for _, e := range deleteCallExceptions {
		n := 0
		for _, s := range scan.sites {
			if s.File == e.File && s.Func == e.Func {
				n++
			}
		}
		if n != e.Sites {
			t.Errorf("the detector found %d call(s) in %s %s, want %d: it is blind, or the code moved", n, e.File, e.Func, e.Sites)
		}
	}
	// And only the ones the exceptions name, in the real module.
	if len(scan.sites) != len(deleteCallExceptions) {
		t.Errorf("the module holds %d three-argument calls of Delete, want the %d of the exceptions: %v", len(scan.sites), len(deleteCallExceptions), scan.sites)
	}
}

func TestAClusterIsDeletedByTheRunnerOfTheViewAndNobodyElse(t *testing.T) {
	scan := scanDeleteRepo(t)
	for _, s := range scan.sites {
		if strings.HasPrefix(s.File, "internal/ui/") && s.File != "internal/ui/clusters/delete_run.go" && s.File != "internal/ui/clusters/compensate.go" {
			t.Errorf("%s: a view other than the Clusters deletion chain and its compensation calls Delete", s)
		}
		if strings.HasPrefix(s.File, "internal/app/") || strings.HasPrefix(s.File, "internal/mcp/") {
			t.Errorf("%s: the router and the MCP server never delete a cluster (plan R4, D194)", s)
		}
	}
	// The creation runner deletes nothing itself: the compensation of a cancelled creation is one function of its
	// own file (compensate.go), called by it, so that the only place that spells the call is easy to find.
	for _, s := range scan.sites {
		if s.File == "internal/ui/clusters/create_run.go" {
			t.Errorf("%s: runCreationCmd calls Delete itself: the compensation is compensateCreation (compensate.go)", s)
		}
	}
}

// The compensation has ONE exception, in its own file and function, and the two homes are the only ones of
// the application.
func TestTheCompensationHasItsOwnEntry(t *testing.T) {
	var found *methodCallException
	for i, e := range deleteCallExceptions {
		if e.File == "internal/ui/clusters/compensate.go" {
			found = &deleteCallExceptions[i]
		}
	}
	if found == nil {
		t.Fatal("no exception for internal/ui/clusters/compensate.go: the compensation of OC-64 must be registered, not hidden")
	}
	if found.Func != "compensateCreation" || found.Sites != 1 {
		t.Errorf("the compensation entry is %s with %d site(s), want compensateCreation with exactly 1", found.Func, found.Sites)
	}
	for _, want := range []string{"cancelled", "lane"} {
		if !strings.Contains(found.Reason, want) {
			t.Errorf("the reason of the compensation does not mention %q: %s", want, found.Reason)
		}
	}
	var homes int
	for _, e := range deleteCallExceptions {
		if strings.HasPrefix(e.File, "internal/ui/") {
			homes++
		}
	}
	if homes != 2 {
		t.Errorf("%d exceptions in internal/ui, want exactly the deletion runner and the compensation", homes)
	}
}

// ── The detector on sources ──────────────────────────────────────────────────

func TestDeleteCallDetectorOnSources(t *testing.T) {
	for _, tc := range []struct {
		name string
		file string
		src  string
		want []string // receivers of the sites
	}{
		{"a method of a variable", "internal/x/a.go", `package x
func f(b backend) { _ = b.Delete(ctx, name, kubeconfig) }
`, []string{"b"}},
		{"a method of a field", "internal/x/a.go", `package x
func (m model) f() { _ = m.backend.Delete(ctx, name, kubeconfig) }
`, []string{"m.backend"}},
		{"a method of a deeper field", "internal/x/a.go", `package x
func f(c confirmed) { _ = c.deletion.backend.Delete(ctx, name, kubeconfig) }
`, []string{"c.deletion.backend"}},
		{"inside a function literal", "internal/x/a.go", `package x
func f(b backend) tea.Cmd { return func() tea.Msg { _ = b.Delete(ctx, n, k); return nil } }
`, []string{"b"}},
		{"the result of a call", "internal/x/a.go", `package x
func f() { _ = open().Delete(ctx, n, k) }
`, []string{"open(...)"}},
		{"a call of an imported package is not seen", "internal/x/a.go", `package x
import "slices"
func f(s []int) { _ = slices.Delete(s, 0, 1) }
`, nil},
		{"an imported package under an alias is not seen", "internal/x/a.go", `package x
import sl "slices"
func f(s []int) { _ = sl.Delete(s, 0, 1) }
`, nil},
		{"a versioned import is read by its package name", "internal/x/a.go", `package x
import "github.com/google/go-github/v68/github"
func f() { _ = github.Delete(a, b, c) }
`, nil},
		{"two arguments are not seen", "internal/x/a.go", `package x
func f(c cache) { _ = c.Delete(key, other) }
`, nil},
		{"one argument is not seen", "internal/x/a.go", `package x
func f(c cache) { _ = c.Delete(key) }
`, nil},
		{"four arguments are not seen", "internal/x/a.go", `package x
func f(b backend) { _ = b.Delete(ctx, name, kubeconfig, force) }
`, nil},
		{"another method name is not seen", "internal/x/a.go", `package x
func f(b backend) { _ = b.Remove(ctx, name, kubeconfig) }
`, nil},
		{"Create is not Delete", "internal/x/a.go", `package x
func f(b backend) { _ = b.Create(ctx, req, nil) }
`, nil},
		{"a test file is not read", "internal/x/a_test.go", `package x
func f(b backend) { _ = b.Delete(ctx, name, kubeconfig) }
`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sites, err := scanDeleteCalls(tc.file, []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range sites {
				got = append(got, s.Recv)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("receivers = %v, want %v", got, tc.want)
			}
		})
	}
}

// The detector reports the function that holds the call, whatever the nesting.
func TestDeleteCallDetectorNamesTheFunction(t *testing.T) {
	src := `package clusters
func runDeletionCmd(c confirmedDeletion, release func()) tea.Cmd {
	return func() tea.Msg { return outcome(c.backend.Delete(ctx, c.name, path)) }
}
func (m Model) other(b backend) { _ = b.Delete(ctx, n, k) }
func (m *Model) pointer(b backend) { _ = b.Delete(ctx, n, k) }
`
	sites, err := scanDeleteCalls("internal/ui/clusters/delete_run.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range sites {
		got = append(got, s.Func)
	}
	if want := "runDeletionCmd,(Model).other,(*Model).pointer"; strings.Join(got, ",") != want {
		t.Errorf("functions = %v, want %s", got, want)
	}
}

func TestDeleteCallDetectorReportsASourceItCannotParse(t *testing.T) {
	if _, err := scanDeleteCalls("internal/x/broken.go", []byte("package x\nfunc f( {")); err == nil {
		t.Error("a file that does not compile was read without an error: the guard would pass on a file it never saw")
	}
}

// A call added anywhere, here as a source held in memory, fails the guard and names file, line and function.
func TestADeleteCallAddedElsewhereFailsTheGuard(t *testing.T) {
	scanDeleteRepo(t)
	added := map[string]string{
		"internal/app/cheat.go": `package app
func (a *App) quick(b backend) { _ = b.Delete(ctx, name, kubeconfig) }
`,
		"internal/mcp/cluster_tool.go": `package mcp
func remove(b backend, n name) error { return b.Delete(ctx, n, path) }
`,
		"internal/ui/clusters/other.go": `package clusters
func (m Model) sneaky() { _ = m.backend.Delete(ctx, name, path) }
`,
		"internal/ui/clusters/delete_run.go": `package clusters
func somethingElse(c confirmedDeletion) { _ = c.backend.Delete(ctx, name, path) }
`,
		"internal/ui/clusters/create_run.go": `package clusters
func runCreationCmd(c confirmedCreation) { _ = c.backend.Delete(ctx, name, path) }
`,
		"internal/ui/clusters/compensate.go": `package clusters
func sneakyCompensation(c confirmedCreation) { _ = c.backend.Delete(ctx, name, path) }
`,
	}
	for file, src := range added {
		t.Run(file, func(t *testing.T) {
			sites, err := scanDeleteCalls(file, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) == 0 {
				t.Fatal("the detector saw nothing in the added source")
			}
			got := strings.Join(judgeDeleteCalls(sites, deleteCallExceptions), "\n")
			if !strings.Contains(got, file+":") {
				t.Fatalf("a call added in %s did not fail the guard: %q", file, got)
			}
			if !strings.Contains(got, "runDeletionCmd") || !strings.Contains(got, "compensateCreation") || !strings.Contains(got, "G12a") {
				t.Errorf("the report does not say where a cluster is deleted: %q", got)
			}
		})
	}
}

// A second call inside runDeletionCmd itself is one site too many: the exception counts them.
func TestASecondCallInTheDeletionRunnerFailsTheGuard(t *testing.T) {
	src := `package clusters
func runDeletionCmd(c confirmedDeletion, release func()) tea.Cmd {
	_ = c.backend.Delete(ctx, c.name, path)
	_ = c.backend.Delete(ctx, c.name, path)
	return nil
}
`
	sites, err := scanDeleteCalls("internal/ui/clusters/delete_run.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(judgeDeleteCalls(sites, deleteCallExceptions[:1]), "\n")
	if !strings.Contains(got, "covers 1 site(s) but the function has 2") {
		t.Errorf("two calls in the runner did not fail the exception count: %q", got)
	}
}

// ── The exceptions ───────────────────────────────────────────────────────────

func TestDeleteCallExceptionsAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range deleteCallExceptions {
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
	if len(deleteCallExceptions) != 6 {
		t.Errorf("%d exceptions, want the 6 of the plan (the runner, the compensation, three functions of the conformance suite, go-github)", len(deleteCallExceptions))
	}
	// The home of the call is named, and it is the only one of the application.
	if first := deleteCallExceptions[0]; first.File != "internal/ui/clusters/delete_run.go" || first.Func != "runDeletionCmd" {
		t.Errorf("the first exception is %s %s, want the runner of the Clusters view", first.File, first.Func)
	}
	for _, e := range deleteCallExceptions[2:] {
		if strings.HasPrefix(e.File, "internal/ui/") || strings.HasPrefix(e.File, "internal/app/") || strings.HasPrefix(e.File, "internal/mcp/") {
			t.Errorf("exception %s %s is a second place of the application that deletes", e.File, e.Func)
		}
	}
}

// An exception whose code is gone fails, and so does one with no reason or one that no longer matches the
// number of sites.
func TestADeleteExceptionWhoseCodeIsGoneFails(t *testing.T) {
	got := strings.Join(judgeDeleteCalls(nil, deleteCallExceptions[:1]), "\n")
	if !strings.Contains(got, "its code is gone") {
		t.Errorf("an exception with no code left was not reported: %q", got)
	}
	noReason := []methodCallException{{File: "internal/x/a.go", Func: "f", Sites: 1}}
	sites := []methodCall{{File: "internal/x/a.go", Func: "f", Line: 3, Recv: "b", Method: "Delete"}}
	if got := strings.Join(judgeDeleteCalls(sites, noReason), "\n"); !strings.Contains(got, "has no reason") {
		t.Errorf("an exception with no reason was not reported: %q", got)
	}
}
