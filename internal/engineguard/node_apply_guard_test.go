package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
)

// DEVDESK-1076, guard G15: a manifest is applied in a node from ONE call site, and what it applies is the
// manifest of a step of the install plan (internal/clusterrouting, embedded and checksum-pinned).
//
// docker.ApplyInNode hands bytes to the administrator's client of a node. Outside internal/docker it is named
// once, by the seam of internal/kind (`var applyInNode = docker.ApplyInNode`), and the seam is named once
// more, called by installRouting with `<step>.Manifest`, step being a clusterrouting.Step (a parameter, or
// the value of a range over clusterrouting.Plan(...)). Nobody outside internal/clusterrouting writes a
// Manifest field or builds a Step.
//
// Limits: go/ast only, no type information. A variable that shadows the step under the same name, or a
// write into the bytes of a step (step.Manifest[0] = 'x') through another name, are not seen. A dot
// import is not seen, and `.Manifest =` is checked only in the files that import clusterrouting.

const (
	routingPlanPackage = "github.com/anthnel/devdesk/internal/clusterrouting"
	nodeDockerPackage  = "github.com/anthnel/devdesk/internal/docker"
	applySeamFile      = "internal/kind/routing.go"
)

type applyUse struct {
	What string // "seam", "call" or a fault
	File string
	Line int
	Func string
}

func (u applyUse) String() string {
	return fmt.Sprintf("%s:%d: %s (in %s)", u.File, u.Line, u.What, u.Func)
}

// stepNames are the names of decl that hold a clusterrouting.Step.
func stepNames(decl ast.Decl, routing string) map[string]bool {
	names := map[string]bool{}
	ast.Inspect(decl, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Field:
			if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Step" && isPackageIdent(sel.X, routing) {
				for _, id := range n.Names {
					names[id.Name] = true
				}
			}
		case *ast.RangeStmt:
			call, ok := n.X.(*ast.CallExpr)
			if !ok {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Plan" && isPackageIdent(sel.X, routing) {
				if id, ok := n.Value.(*ast.Ident); ok {
					names[id.Name] = true
				}
			}
		}
		return true
	})
	return names
}

func isPackageIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && name != "" && id.Name == name
}

func scanNodeApplies(name string, src []byte) ([]applyUse, error) {
	if strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "internal/clusterrouting/") {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	docker := importName(f, nodeDockerPackage, "docker")
	routing := importName(f, routingPlanPackage, "clusterrouting")
	inKind := strings.HasPrefix(name, "internal/kind/")

	var out []applyUse
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		add := func(n ast.Node, what string) {
			out = append(out, applyUse{What: what, File: name, Line: fset.Position(n.Pos()).Line, Func: label})
		}
		steps := stepNames(decl, routing)
		calls := map[*ast.Ident]bool{}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				id, ok := n.Fun.(*ast.Ident)
				if !ok || !inKind || id.Name != "applyInNode" {
					return true
				}
				calls[id] = true
				sel, ok := manifestArg(n)
				switch {
				case !ok:
					add(n, "applies something that is not the Manifest of a step")
				case !steps[sel]:
					add(n, "applies the Manifest of "+sel+", which is not a clusterrouting.Step")
				default:
					add(n, "call")
				}
			case *ast.SelectorExpr:
				if n.Sel.Name == "ApplyInNode" && isPackageIdent(n.X, docker) {
					add(n, "seam")
				}
			case *ast.Ident:
				// Any other mention of the seam: a second name for it, or a reassignment.
				if inKind && n.Name == "applyInNode" && !calls[n] && !declaresName(decl, n) {
					add(n, "names applyInNode outside its declaration and its call")
				}
			case *ast.AssignStmt:
				for _, lhs := range n.Lhs {
					if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "Manifest" && routing != "" {
						add(n, "writes a Manifest field")
					}
				}
			case *ast.CompositeLit:
				if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Step" && isPackageIdent(sel.X, routing) {
					add(n, "builds a clusterrouting.Step")
				}
			}
			return true
		})
	}
	return out, nil
}

// manifestArg is the X of the fourth argument when it reads X.Manifest.
func manifestArg(call *ast.CallExpr) (string, bool) {
	if len(call.Args) != 5 {
		return "", false
	}
	sel, ok := call.Args[3].(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Manifest" {
		return "", false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", false
	}
	return id.Name, true
}

func declaresName(decl ast.Decl, id *ast.Ident) bool {
	gen, ok := decl.(*ast.GenDecl)
	if !ok {
		return false
	}
	for _, spec := range gen.Specs {
		if v, ok := spec.(*ast.ValueSpec); ok && slices.Contains(v.Names, id) {
			return true
		}
	}
	return false
}

func judgeNodeApplies(uses []applyUse) []string {
	var problems []string
	seams, calls := 0, 0
	for _, u := range uses {
		switch {
		case u.What == "seam" && u.File == applySeamFile && u.Func != "installRouting":
			seams++
		case u.What == "call" && u.Func == "installRouting":
			calls++
		case u.What == "seam":
			problems = append(problems, fmt.Sprintf("%s:%d: docker.ApplyInNode is named outside the seam of %s (in %s)", u.File, u.Line, applySeamFile, u.Func))
		case u.What == "call":
			problems = append(problems, fmt.Sprintf("%s:%d: applyInNode is called from %s, only installRouting may", u.File, u.Line, u.Func))
		default:
			problems = append(problems, u.String())
		}
	}
	if seams != 1 {
		problems = append(problems, fmt.Sprintf("%d declaration(s) of the seam over docker.ApplyInNode in %s, want 1", seams, applySeamFile))
	}
	if calls != 1 {
		problems = append(problems, fmt.Sprintf("installRouting has %d call(s) of applyInNode, want 1", calls))
	}
	return problems
}

func TestAManifestIsAppliedInANodeFromOneCallSite(t *testing.T) {
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	uses, _, err := scanDestructiveTree(root, scanNodeApplies)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range judgeNodeApplies(uses) {
		t.Error(p)
	}
}

func TestTheNodeApplyDetectorOnSources(t *testing.T) {
	const head = `package kind
import (
	"github.com/anthnel/devdesk/internal/clusterrouting"
	"github.com/anthnel/devdesk/internal/docker"
)
var applyInNode = docker.ApplyInNode
`
	const good = `func installRouting() {
	for _, step := range clusterrouting.Plan(kind) {
		applyInNode(ctx, id, kc, step.Manifest, d)
	}
}
`
	tests := []struct {
		name string
		body string
		ok   bool
	}{
		{"the range over the plan", good, true},
		{"a range over a local slice", `func installRouting(local []clusterrouting.Step) { for _, s := range local { applyInNode(ctx, id, kc, s.Manifest, d) } }`, false},
		{"a range over the plan of another package", `func installRouting() { for _, s := range other.Plan(kind) { applyInNode(ctx, id, kc, s.Manifest, d) } }`, false},
		{"a range over another function of the package", `func installRouting() { for _, s := range clusterrouting.Steps(kind) { applyInNode(ctx, id, kc, s.Manifest, d) } }`, false},
		{"a step parameter", `func installRouting(s clusterrouting.Step) { applyInNode(ctx, id, kc, s.Manifest, d) }`, true},
		{"bytes of its own", `func installRouting(b []byte) { applyInNode(ctx, id, kc, b, d) }`, false},
		{"the manifest of something else", `func installRouting(x other) { applyInNode(ctx, id, kc, x.Manifest, d) }`, false},
		{"another caller", good + `func other(s clusterrouting.Step) { applyInNode(ctx, id, kc, s.Manifest, d) }`, false},
		{"the seam passed on", good + `func other() { run(applyInNode) }`, false},
		{"a direct call", good + `func other() { docker.ApplyInNode(ctx, id, kc, b, d) }`, false},
		{"a rewritten manifest", `func installRouting(s clusterrouting.Step) { s.Manifest = b; applyInNode(ctx, id, kc, s.Manifest, d) }`, false},
		{"a step of its own", `func installRouting() { s := clusterrouting.Step{}; applyInNode(ctx, id, kc, s.Manifest, d) }`, false},
		{"no call", ``, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			uses, err := scanNodeApplies(applySeamFile, []byte(head+tc.body))
			if err != nil {
				t.Fatal(err)
			}
			if problems := judgeNodeApplies(uses); (len(problems) == 0) != tc.ok {
				t.Errorf("problems = %q, want accepted = %v", problems, tc.ok)
			}
		})
	}
}
