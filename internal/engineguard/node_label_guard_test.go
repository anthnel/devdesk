package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// OC-86 (DEVDESK-973), PR A: the label the cluster tool puts on the container of a node is DATA of
// the backend (internal/kind). The Containers view never spells it: it is given a
// cluster.NodeRecognizer built from NodeLabelKeys()[0] and reads the value of that key. A text
// outside the backend that holds the tool's label namespace is therefore a view or a package that
// started deciding what a node is by itself, which is what the recognizer exists to prevent
// (criterion 5: no false positive, nothing guessed from a name, an image or a label spelled in the
// view).
//
// The guard (TestNoTextNamesTheNodeLabelOutsideTheBackend) reads every non-test .go file of the
// module and fails, with file, line and function, on a string literal or a folded constant that
// holds `io.x-k8s` outside internal/kind. Tests are not scanned (they spell the label to prove the
// backend reads it), and neither are comments.
//
// Limits, stated rather than discovered:
//   - a word built at run time (a variable, a field, a call such as strings.Join), read from a
//     constant of another file, or split across a concatenation that holds a variable is not seen;
//   - the generic prefix of the namespace is what is searched, not the full key: a key under another
//     namespace (a second backend's) is the business of that backend's own package, and of the same
//     rule when it is added;
//   - data in a file that is not Go (a fixture, a document) is not read.

// nodeLabelNamespace is what the guard looks for. It is the namespace of the tool, not a sentence.
const nodeLabelNamespace = "io.x-k8s"

// nodeLabelHome is the one place that may spell it: the backend package.
const nodeLabelHome = "internal/kind"

type nodeLabelSite struct {
	File string // slash path from the module root
	Line int
	Func string
	Text string // the literal, folded
}

func (s nodeLabelSite) String() string {
	return fmt.Sprintf("%s:%d: the text %q spells the label of the cluster tool outside %s (in %s)", s.File, s.Line, cutPrintable(s.Text, 60), nodeLabelHome, s.Func)
}

// inNodeLabelHome reports whether file (a slash path from the module root) is in the backend
// package, and not in a package whose name merely starts the same.
func inNodeLabelHome(file string) bool { return strings.HasPrefix(file, nodeLabelHome+"/") }

// scanNodeLabel parses src as the file name and returns its sites, ordered by line. A _test.go file
// and a file of the backend have none.
func scanNodeLabel(name string, src []byte) ([]nodeLabelSite, error) {
	if strings.HasSuffix(name, "_test.go") || inNodeLabelHome(name) {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	consts := fileConsts(f, nil)

	var out []nodeLabelSite
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		check := func(pos token.Pos, s string) {
			if strings.Contains(s, nodeLabelNamespace) {
				out = append(out, nodeLabelSite{File: name, Line: fset.Position(pos).Line, Func: label, Text: s})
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
				// "io.x-" + "k8s.x": judged once, folded; a concatenation that holds a variable
				// falls through to its literal operands.
				if s, ok := constString(n, consts, nil); ok {
					check(n.Pos(), s)
					return false
				}
			case *ast.BasicLit:
				if n.Kind != token.STRING {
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

// nodeLabelMustSee are synthetic sources, each of which the detector must report when it is outside
// the backend, and none of which it may report inside it. The guard fails when it stops seeing one:
// it would be passing because the detector went blind, not because nothing spells the label.
var nodeLabelMustSee = []struct {
	Name string
	Src  string
}{
	{"a literal", "package p\nfunc f() string { return \"io.x-k8s.kind.cluster\" }\n"},
	{"a raw string", "package p\nfunc f() string { return `io.x-k8s.kind.role` }\n"},
	{"a constant", "package p\nconst label = \"io.x-k8s.kind.cluster\"\n"},
	{"a folded concatenation", "package p\nfunc f() string { return \"io.x-\" + \"k8s.kind.cluster\" }\n"},
	{"a folded constant", "package p\nconst a = \"io.x-\"\nfunc f() string { return a + \"k8s\" }\n"},
	{"a label inside a sentence", "package p\nfunc f() string { return \"carries io.x-k8s.kind.cluster\" }\n"},
	{"a key of a map literal", "package p\nvar m = map[string]string{\"io.x-k8s.kind.cluster\": \"dev\"}\n"},
	{"an argument", "package p\nfunc g(string) {}\nfunc f() { g(\"io.x-k8s.kind.cluster\") }\n"},
}

func TestNodeLabelDetectorOnSources(t *testing.T) {
	for _, tc := range nodeLabelMustSee {
		t.Run(tc.Name, func(t *testing.T) {
			sites, err := scanNodeLabel("internal/ui/containers/x.go", []byte(tc.Src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) == 0 {
				t.Fatal("the detector saw nothing in a source that spells the label")
			}
			if !strings.Contains(sites[0].String(), "x.go:") {
				t.Errorf("a site names no file and line: %q", sites[0].String())
			}
		})
	}

	for name, src := range map[string]string{
		"nothing":                 "package p\nfunc f() string { return \"cluster\" }\n",
		"a comment":               "package p\n// io.x-k8s.kind.cluster\nfunc f() {}\n",
		"a label of the project":  "package p\nconst l = \"com.docker.compose.project\"\n",
		"a variable":              "package p\nfunc f(label string) string { return label + \"x\" }\n",
		"the neighbour namespace": "package p\nconst l = \"io.k8s.cluster\"\n",
	} {
		sites, err := scanNodeLabel("internal/ui/containers/x.go", []byte(src))
		if err != nil || len(sites) != 0 {
			t.Errorf("%s: sites = %v, %v, want none", name, sites, err)
		}
	}
}

// The backend package and only it may spell the label; tests are not read; a package whose name
// starts like the backend's is not the backend.
func TestNodeLabelScopeIsTheBackendPackageAlone(t *testing.T) {
	const src = "package p\nconst l = \"io.x-k8s.kind.cluster\"\n"
	for file, want := range map[string]int{
		"internal/kind/labels.go":                   0,
		"internal/kind/deep/x.go":                   0,
		"internal/kindx/labels.go":                  1, // starts like internal/kind, is not below it
		"internal/kinds/labels.go":                  1,
		"internal/kind.go":                          1,
		"internal/ui/containers/nodes.go":           1,
		"internal/docker/labeled.go":                1,
		"internal/cluster/types.go":                 1,
		"internal/cluster/clustertest/fake.go":      1,
		"internal/ui/containers/nodes_test.go":      0, // a test file
		"internal/docker/labeled_test.go":           0,
		"internal/kind/labels_test.go":              0,
		"main.go":                                   1,
		"internal/app/cluster_nodes.go":             1,
		"internal/engineguard/node_label_x_test.go": 0,
	} {
		sites, err := scanNodeLabel(file, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if len(sites) != want {
			t.Errorf("%s: %d sites, want %d", file, len(sites), want)
		}
	}
}

var (
	nodeLabelScanOnce  sync.Once
	nodeLabelScanSites []nodeLabelSite
	nodeLabelScanFiles int
	nodeLabelScanErr   error
)

// scanNodeLabelRepo scans the module that holds this package, once per test process.
func scanNodeLabelRepo(t *testing.T) []nodeLabelSite {
	t.Helper()
	nodeLabelScanOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			nodeLabelScanErr = err
			return
		}
		nodeLabelScanSites, nodeLabelScanFiles, nodeLabelScanErr = scanDestructiveTree(root, scanNodeLabel)
	})
	if nodeLabelScanErr != nil {
		t.Fatalf("scanning the module for the label of the cluster tool: %v", nodeLabelScanErr)
	}
	if nodeLabelScanFiles < launchGuardMinimum {
		t.Fatalf("the node label guard read %d files, want the whole module (at least %d)", nodeLabelScanFiles, launchGuardMinimum)
	}
	return nodeLabelScanSites
}

// The guard on the real module: no text outside the backend spells the label.
func TestNoTextNamesTheNodeLabelOutsideTheBackend(t *testing.T) {
	for _, s := range scanNodeLabelRepo(t) {
		t.Error(s.String())
	}
}

// The detector is not blind on the real backend: it sees the label in internal/kind/labels.go when
// it is told the file is NOT the backend's. The guard would otherwise pass because it reads nothing.
// (The module's own file is judged as a file of another package, the one place it is allowed to be.)
func TestNodeLabelMustSeeTheBackendOwnFile(t *testing.T) {
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join(root, "internal", "kind", "labels.go"))
	if err != nil {
		t.Fatalf("reading the backend's own labels: %v", err)
	}
	sites, err := scanNodeLabel("internal/elsewhere/labels.go", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) < 2 {
		t.Errorf("the detector saw %d sites in internal/kind/labels.go read as another package's, want its two labels: %v", len(sites), sites)
	}
	// And inside its own package the same file is the one that may.
	if own, err := scanNodeLabel("internal/kind/labels.go", src); err != nil || len(own) != 0 {
		t.Errorf("the backend's own file is reported: %v, %v", own, err)
	}
}
