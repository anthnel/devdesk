package engineguard_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// OC-68: the contracts of the cluster tool are contracts like the engine's, in internal/kind, and the guards
// that hold the engine's hold them:
//
//   - G5 reads internal/kind like any other package: its contract files are *_contract_test.go, every
//     TestContract* of them starts with requireEngine(t), the package defines requireEngine in a _test.go file that
//     starts with enginecontract.Require(...). TestGuardContractTestsCallRequireEngine walks the whole module and
//     would see it; the test below says the package IS in what it sees, so a rename or a move cannot make the
//     cluster contracts leave the guard without a failure (the floor of contractFloor is met by the engine's).
//   - G2, G3, G4 and G6 read non-test files and are untouched: a contract does not spell an argument of the tool, it
//     calls the backend. The second test holds that on the contract files, which no static guard reads.

func clusterPackageFiles(t *testing.T) map[string][]byte {
	t.Helper()
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "internal", "kind")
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
		files["internal/kind/"+e.Name()] = src
	}
	return files
}

func TestG5SeesTheClusterPackage(t *testing.T) {
	files := clusterPackageFiles(t)

	sites, contractFiles, err := contractPackageSites(files)
	if err != nil {
		t.Fatal(err)
	}

	if contractFiles < 3 {
		t.Errorf("internal/kind has %d contract file(s), want at least 3 (the version and the empty list, the lifecycle, the refusals)", contractFiles)
	}
	for _, s := range sites {
		t.Errorf("%s", s)
	}
	// The rules R1 to R3 on the files themselves, as TestGuardContractTestsCallRequireEngine reads them.
	for rel, src := range files {
		found, err := contractSites(rel, src)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		for _, s := range found {
			t.Errorf("%s", s)
		}
	}
	// And every contract function of the package is in a contract file: the child-process test lists them by name.
	var contracts []string
	for rel, src := range files {
		if !isContractFile(rel) {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), rel, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && strings.HasPrefix(fn.Name.Name, "TestContract") {
				contracts = append(contracts, fn.Name.Name)
			}
		}
	}
	for _, want := range []string{"TestContractClusterToolAnswersItsVersion", "TestContractClusterListEmpty", "TestContractClusterLifecycle"} {
		if !slices.Contains(contracts, want) {
			t.Errorf("no %s in the contract files of internal/kind (found %v): contract.sh runs the empty list alone by its name", want, contracts)
		}
	}
}

// The words of an invocation of the cluster tool that no scenario may spell: a contract reaches the tool through
// Backend (whose argv guard G4 reads) and through createArgv, never with a literal of its own.
var clusterToolWords = []string{"--name", "--kubeconfig", "--config", "--wait", "--retain", "--all", "--image", "kubeconfig", "clusters", "cluster"}

func TestClusterContractScenariosSpellNoArgumentOfTheTool(t *testing.T) {
	scenarios := 0
	for rel, src := range clusterPackageFiles(t) {
		if !isContractFile(rel) {
			continue
		}
		scenarios++
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if path, _ := strconv.Unquote(imp.Path.Value); path == "os/exec" || path == "syscall" || path == "golang.org/x/sys/unix" {
				t.Errorf("%s imports %s: a scenario starts nothing and signals nothing, the runner and the backend do", rel, path)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if s, err := strconv.Unquote(lit.Value); err == nil && slices.Contains(clusterToolWords, s) {
				t.Errorf("%s:%d: the literal %q is an argument of the cluster tool: a scenario calls the backend, which builds its argv where guard G4 reads it",
					rel, fset.Position(lit.Pos()).Line, s)
			}
			return true
		})
	}
	if scenarios == 0 {
		t.Fatal("no contract file in internal/kind: the check would pass on nothing")
	}
}
