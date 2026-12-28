package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// OC-70 (DEVDESK-888), guard N1, the guard that goes with docker.ProbeAPIReady: a command is run INSIDE a node of a
// cluster from ONE place, docker.nodeKubectl (DEVDESK-1076: the install of the routing and the reads below
// share it; it was getFromNode). Since OC-97 (DEVDESK-1058) it serves a second read,
// docker.ReadAPIServerVersion (`get --raw /version`, the lab proof of a node image), under the same validation.
// The probe of the API server runs `<engine> exec <id> kubectl --kubeconfig <path> get
// --raw /readyz` in the control-plane node: the credentials stay in the node, no port of the host is involved,
// and nothing DevDesk reads leaves it. A second place that spells `exec ... kubectl` could run something else
// there with the same reach (the administrator's kubeconfig is in that container), so the argv is built once,
// by a function that takes typed parameters and validates them, in the one package that starts the engine.
//
// Like G2, G3 and G9 it reads every non-test .go file of the module with go/parser and fails, with file, line
// and function, on a []string composite literal in which the constants (folded: a literal, or a constant of
// the file) "exec" and "kubectl" both appear, at any position. Words, not programs: a literal that is not an
// engine argv but spells both is reported too, and an exception is the way out.
//
// What is not a site: a literal that holds only one of the two words, an array, a slice of another type, a
// _test.go file, a file of another language, the words of a sentence.
//
// Limits, stated here and not hidden: an argv built word by word (append), a word read from a variable, a
// field or a constant of another file, a call that gets the words as separate arguments
// (exec.Command("docker", "exec", id, "kubectl")), a shell line and a function value are not seen. The
// destructive verbs stay G3's (a `stop` or a `rm` there), the binaries G2's (exec.Command of `kubectl`).

type nodeExecSite struct {
	File string
	Line int
	Func string
}

func (s nodeExecSite) String() string { return fmt.Sprintf("%s:%d (in %s)", s.File, s.Line, s.Func) }

type nodeExecException struct {
	File   string
	Func   string
	Sites  int
	Reason string
}

var nodeExecExceptions = []nodeExecException{
	{
		File: "internal/docker/node_kubectl.go", Func: "nodeKubectl", Sites: 1,
		Reason: "permanent: the one place that runs a command in a node of a cluster. It builds the argv from the validated identifier and kubeconfig path, followed by words built by the functions of internal/docker only (TestOnlyTheNodeCommandsRunInANode), with a deadline and the caller's context.",
	},
}

func scanNodeExec(name string, src []byte) ([]nodeExecSite, error) {
	if strings.HasSuffix(name, "_test.go") {
		return nil, nil // the tests of the probe spell its argv on purpose
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	consts := fileConsts(f, nil)
	var out []nodeExecSite
	for _, decl := range f.Decls {
		ast.Inspect(decl, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || !isStringSliceType(lit.Type) {
				return true
			}
			var words []string
			for _, e := range lit.Elts {
				if s, ok := constString(e, consts, nil); ok {
					words = append(words, s)
				}
			}
			if slices.Contains(words, "exec") && slices.Contains(words, "kubectl") {
				out = append(out, nodeExecSite{File: name, Line: fset.Position(lit.Pos()).Line, Func: funcLabel(decl)})
			}
			return true
		})
	}
	return out, nil
}

func isStringSliceType(e ast.Expr) bool {
	arr, ok := e.(*ast.ArrayType)
	if !ok || arr.Len != nil {
		return false
	}
	id, ok := arr.Elt.(*ast.Ident)
	return ok && id.Name == "string"
}

func judgeNodeExec(found []nodeExecSite, exceptions []nodeExecException) []string {
	var problems []string
	byFunc := map[string][]nodeExecSite{}
	for _, s := range found {
		key := s.File + "\x00" + s.Func
		byFunc[key] = append(byFunc[key], s)
	}
	covered := map[string]bool{}
	for _, e := range exceptions {
		key := e.File + "\x00" + e.Func
		covered[key] = true
		switch sites := byFunc[key]; {
		case strings.TrimSpace(e.Reason) == "":
			problems = append(problems, fmt.Sprintf("exception %s %s has no reason: say why it may run a command in a node", e.File, e.Func))
		case len(sites) == 0:
			problems = append(problems, fmt.Sprintf("the exception still exists but its code is gone: %s %s has no site left; delete it from nodeExecExceptions", e.File, e.Func))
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
			problems = append(problems, fmt.Sprintf("%s: a []string literal spells `exec` and `kubectl`: a command is run in a node of a cluster "+
				"from docker.nodeKubectl (internal/docker/node_kubectl.go), behind functions that validate their parameters, and nowhere else (OC-70, DEVDESK-888, DEVDESK-1076)", s))
		}
	}
	return problems
}

var (
	nodeExecOnce  sync.Once
	nodeExecSites []nodeExecSite
	nodeExecFiles int
	nodeExecErr   error
)

func scanNodeExecRepo(t *testing.T) []nodeExecSite {
	t.Helper()
	nodeExecOnce.Do(func() {
		root, err := launchModuleRoot()
		if err != nil {
			nodeExecErr = err
			return
		}
		nodeExecSites, nodeExecFiles, nodeExecErr = scanDestructiveTree(root, scanNodeExec)
	})
	if nodeExecErr != nil {
		t.Fatalf("scanning the module for commands run in a node: %v", nodeExecErr)
	}
	if nodeExecFiles < launchGuardMinimum {
		t.Fatalf("the node exec guard read %d files, want the whole module (at least %d)", nodeExecFiles, launchGuardMinimum)
	}
	return nodeExecSites
}

// nodeReadCall is a use of docker.getFromNode: its function, and the path it asks for ("" when the use is not a
// call with a literal path).
type nodeReadCall struct{ Func, Path string }

// getFromNode takes the path, so the guard holds its uses too: a third one (/api/v1/secrets, with the
// administrator's kubeconfig) would spell neither `exec` nor `kubectl`. It is unexported, so only the files of
// internal/docker can name it.
func scanNodeReads(name string, src []byte) ([]nodeReadCall, error) {
	if !strings.HasPrefix(name, "internal/docker/") || strings.HasSuffix(name, "_test.go") {
		return nil, nil
	}
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out []nodeReadCall
	for _, decl := range f.Decls {
		called := map[*ast.Ident]string{}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				id, ok := n.Fun.(*ast.Ident)
				if !ok || len(n.Args) == 0 {
					return true
				}
				if lit, ok := n.Args[len(n.Args)-1].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					called[id], _ = strconv.Unquote(lit.Value)
				}
			case *ast.Ident:
				if fn, ok := decl.(*ast.FuncDecl); n.Name == "getFromNode" && (!ok || fn.Name != n) {
					out = append(out, nodeReadCall{Func: funcLabel(decl), Path: called[n]})
				}
			}
			return true
		})
	}
	return out, nil
}

func TestANodeIsAskedForTwoPathsOnly(t *testing.T) {
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := scanDestructiveTree(root, scanNodeReads)
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(got, func(a, b nodeReadCall) int { return strings.Compare(a.Path, b.Path) })
	want := []nodeReadCall{{"ProbeAPIReady", "/readyz"}, {"ReadAPIServerVersion", "/version"}}
	if !slices.Equal(got, want) {
		t.Errorf("uses of docker.getFromNode = %q, want exactly %q, each with a literal path", got, want)
	}
}

// scanNodeCommandUses lists the functions of internal/docker that name nodeKubectl. It takes any words, so the
// guard holds its callers: each builds its words from constants and validated values.
func scanNodeCommandUses(name string, src []byte) ([]nodeReadCall, error) {
	if !strings.HasPrefix(name, "internal/docker/") || strings.HasSuffix(name, "_test.go") {
		return nil, nil
	}
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out []nodeReadCall
	for _, decl := range f.Decls {
		ast.Inspect(decl, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "nodeKubectl" {
				if fn, ok := decl.(*ast.FuncDecl); !ok || fn.Name != id {
					out = append(out, nodeReadCall{Func: funcLabel(decl)})
				}
			}
			return true
		})
	}
	return out, nil
}

func TestOnlyTheNodeCommandsRunInANode(t *testing.T) {
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	uses, _, err := scanDestructiveTree(root, scanNodeCommandUses)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, u := range uses {
		got = append(got, u.Func)
	}
	slices.Sort(got)
	got = slices.Compact(got)
	want := []string{"ApplyInNode", "PodWaitingReasonsInNode", "RolloutInNode", "WaitInNode", "getFromNode"}
	if !slices.Equal(got, want) {
		t.Errorf("functions that use docker.nodeKubectl = %q, want exactly %q", got, want)
	}
}

// The real module: nodeKubectl is the one site.
func TestACommandIsRunInANodeFromOneCallSite(t *testing.T) {
	for _, p := range judgeNodeExec(scanNodeExecRepo(t), nodeExecExceptions) {
		t.Error(p)
	}
}

// A detector that went blind would pass because there is nothing to see: the guard sees the one site, and only it.
func TestTheNodeExecDetectorStillSeesTheSite(t *testing.T) {
	sites := scanNodeExecRepo(t)
	n := 0
	for _, s := range sites {
		if s.File == "internal/docker/node_kubectl.go" && s.Func == "nodeKubectl" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the detector found %d site(s) in internal/docker/node_kubectl.go nodeKubectl, want 1: it is blind, or the site moved", n)
	}
	if len(sites) != len(nodeExecExceptions) {
		t.Errorf("the module holds %d site(s), want the %d of the exceptions: %v", len(sites), len(nodeExecExceptions), sites)
	}
}

func TestTheNodeExecDetectorSeesEachShape(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want int
	}{
		{"the probe", `package p
func Probe(id, k string) []string { return []string{"exec", id, "kubectl", "--kubeconfig", k, "get", "--raw", "/readyz"} }
`, 1},
		{"constants of the file", `package p
const verb = "exec"
const tool = "kubectl"
func f(id string) []string { return []string{verb, id, tool} }
`, 1},
		{"a folded word", `package p
func f(id string) []string { return []string{"ex" + "ec", id, "kube" + "ctl"} }
`, 1},
		{"two in one function", `package p
func f(id string) { _ = []string{"exec", id, "kubectl"}; _ = []string{"kubectl", "exec"} }
`, 2},
		{"in a method", `package p
type T struct{}
func (t *T) Run(id string) []string { return []string{"exec", id, "kubectl"} }
`, 1},
		{"only exec", `package p
func f(id string) []string { return []string{"exec", id, "which", "bash"} }
`, 0},
		{"only kubectl", `package p
func f() []string { return []string{"kubectl", "get", "pods"} }
`, 0},
		{"a test file is not read", "", 0},
		{"a sentence", `package p
func f() string { return "exec kubectl" }
`, 0},
		{"an array", `package p
var a = [2]string{"exec", "kubectl"}
`, 0},
		{"another slice type", `package p
var a = []any{"exec", "kubectl"}
`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := "x.go"
			if tt.name == "a test file is not read" {
				file, tt.src = "x_test.go", `package p
func f(id string) []string { return []string{"exec", id, "kubectl"} }
`
			}
			got, err := scanNodeExec(file, []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tt.want {
				t.Errorf("sites = %v, want %d", got, tt.want)
			}
		})
	}
}

func TestTheNodeExecExceptionsAreHeldToTheirRules(t *testing.T) {
	site := func(file, fn string) nodeExecSite { return nodeExecSite{File: file, Line: 1, Func: fn} }
	tests := []struct {
		name       string
		found      []nodeExecSite
		exceptions []nodeExecException
		wantSubstr string // "" means no problem
	}{
		{"the exception and its site", []nodeExecSite{site("a.go", "f")}, []nodeExecException{{"a.go", "f", 1, "because"}}, ""},
		{"a site with no exception", []nodeExecSite{site("a.go", "f")}, nil, "a.go:1"},
		{"an exception without a reason", []nodeExecSite{site("a.go", "f")}, []nodeExecException{{"a.go", "f", 1, " "}}, "has no reason"},
		{"an exception whose code is gone", nil, []nodeExecException{{"a.go", "f", 1, "because"}}, "its code is gone"},
		{"a count that differs", []nodeExecSite{site("a.go", "f"), site("a.go", "f")}, []nodeExecException{{"a.go", "f", 1, "because"}}, "covers 1 site(s) but the function has 2"},
		{"another function of the same file", []nodeExecSite{site("a.go", "f"), site("a.go", "g")}, []nodeExecException{{"a.go", "f", 1, "because"}}, "a.go:1 (in g)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems := strings.Join(judgeNodeExec(tt.found, tt.exceptions), "\n")
			if (tt.wantSubstr == "") != (problems == "") || !strings.Contains(problems, tt.wantSubstr) {
				t.Errorf("problems = %q, want one that holds %q", problems, tt.wantSubstr)
			}
		})
	}
	for _, e := range nodeExecExceptions {
		if strings.TrimSpace(e.Reason) == "" || e.Sites < 1 {
			t.Errorf("exception %s %s has no reason or no site", e.File, e.Func)
		}
	}
}
