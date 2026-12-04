package engineguard_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"sort"
	"strconv"
	"strings"
)

// The detector shared by the guards that fence a method of cluster.Backend, or of cluster.Stopper, to ONE call
// site: G11a (Create, OC-63a1), G12a (Delete, OC-65a) and G14a (Stop and Start, OC-70). They read the non-test
// .go files of the module with go/parser and fail, with file, line and function, on a call
// X.<Method>(a, b, ...) with the arity of the method where X is not the name of an imported package: three
// arguments for Backend.<Method>(ctx, req-or-name, third), two for Stopper.<Method>(ctx, name). What each guard
// allows is its own list of exceptions (key = file + function, Sites exact, a reason). The arity is a parameter
// of the scan; G11a and G12a pass 3 and say and see what they always did.
//
// Extracted from cluster_create_guard_test.go without changing what G11a sees or says.

// methodCall is one call of X.<Method> with three arguments.
type methodCall struct {
	File   string
	Line   int
	Func   string
	Recv   string
	Method string
	// Arity is the number of arguments of the call (2 or 3; the zero value reads as 3, the shape of G11a and
	// G12a). Assertion marks a site that is not a call but a type assertion or a type switch case (G14a),
	// whose Method is the interface it asserts.
	Arity     int
	Assertion bool
}

func (c methodCall) String() string {
	method := c.Method
	if method == "" {
		method = "Create"
	}
	if c.Assertion {
		return fmt.Sprintf("%s:%d: a type assertion to %s (in %s)", c.File, c.Line, method, c.Func)
	}
	switch c.Arity {
	case 2:
		return fmt.Sprintf("%s:%d: %s.%s(a, b) with two arguments (in %s)", c.File, c.Line, c.Recv, method, c.Func)
	}
	return fmt.Sprintf("%s:%d: %s.%s(a, b, c) with three arguments (in %s)", c.File, c.Line, c.Recv, method, c.Func)
}

// methodCallException is a function that may call the method with three arguments, and why.
type methodCallException struct {
	File   string
	Func   string
	Sites  int
	Reason string
}

// importedNames returns the local names the file gives its imports.
func importedNames(f *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		switch {
		case imp.Name != nil:
			names[imp.Name.Name] = true
		default:
			base := path.Base(p)
			if len(base) > 1 && base[0] == 'v' && strings.Trim(base[1:], "0123456789") == "" {
				base = path.Base(path.Dir(p)) // .../client-go/v2 is client-go
			}
			names[strings.ReplaceAll(base, "-", "")] = true
			names[base] = true
		}
	}
	return names
}

// recvText renders the receiver of a call for the report.
func recvText(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return recvText(e.X) + "." + e.Sel.Name
	case *ast.CallExpr:
		return recvText(e.Fun) + "(...)"
	case *ast.IndexExpr:
		return recvText(e.X) + "[...]"
	case *ast.ParenExpr:
		return recvText(e.X)
	case *ast.StarExpr:
		return "*" + recvText(e.X)
	}
	return "<expr>"
}

// scanMethodCalls parses src as the file name (a slash path from the module root) and returns the sites of
// a call X.<method>(...) with arity arguments, ordered by line. A _test.go file is not read.
func scanMethodCalls(name string, src []byte, method string, arity int) ([]methodCall, error) {
	if strings.HasSuffix(name, "_test.go") {
		return nil, nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	imported := importedNames(f)
	var sites []methodCall
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		ast.Inspect(decl, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != arity {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != method {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && imported[id.Name] {
				return true // pkg.<Method>(...): a function of another package
			}
			sites = append(sites, methodCall{File: name, Line: fset.Position(call.Pos()).Line, Func: label, Recv: recvText(sel.X), Method: method, Arity: arity})
			return true
		})
	}
	sort.SliceStable(sites, func(i, j int) bool { return sites[i].Line < sites[j].Line })
	return sites, nil
}

// judgeMethodCalls turns the sites found into the problems to report: an exception without a reason, whose
// code is gone, or whose count differs, and every site no exception covers (with the sentence of the guard).
func judgeMethodCalls(found []methodCall, exceptions []methodCallException, method, listName, advice string) []string {
	var problems []string
	byFunc := map[string][]methodCall{}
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
			problems = append(problems, fmt.Sprintf("exception %s %s has no reason: say why it may call %s", e.File, e.Func, method))
		case len(sites) == 0:
			problems = append(problems, fmt.Sprintf(
				"the exception still exists but its code is gone: %s %s has no call left; delete it from %s", e.File, e.Func, listName))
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
			problems = append(problems, fmt.Sprintf("%s: %s", s, advice))
		}
	}
	return problems
}
