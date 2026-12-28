package sameorigin_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// DEVDESK-1075: the guard that keeps a credential on the origin it was chosen
// for. It parses the production sources of the module (go/ast, no type
// information) and reports:
//
//	G1  a go-github or go-gitlab client built outside its backend, or without
//	    sameorigin.NewClient()
//	G2  a backend built outside internal/forge/session, which is where
//	    forge.GuardRedirects is applied
//	G3  a place that puts a credential on a request: SetBasicAuth, WithAuthToken,
//	    an Authorization, PRIVATE-TOKEN or JOB-TOKEN header, or a header line of
//	    one of them. Each is listed in credentialSites with its redirect policy.
//
// What it cannot see: a header name held in a variable or in a constant of
// another module, a credential in the userinfo of a URL, one handed to another
// program in its environment, and a second send added to a listed function.

const (
	modulePath     = "github.com/anthnel/devdesk"
	sameOriginPath = modulePath + "/internal/sameorigin"
	githubPrefix   = "github.com/google/go-github/"
	gitlabPrefix   = "gitlab.com/gitlab-org/api/client-go"
	githubDir      = "internal/forge/github"
	gitlabDir      = "internal/forge/gitlab"
	sessionDir     = "internal/forge/session"
)

const (
	ruleSDK     = "G1"
	ruleBackend = "G2"
	ruleSend    = "G3"
)

// Redirect policies of a listed credential send.
const (
	refuseOffOrigin = "refuse-off-origin" // a redirect to another origin fails
	stripOffOrigin  = "strip-off-origin"  // followed, the credential removed
	noFollow        = "no-follow"         // no redirect is followed at all
)

var credentialHeaders = []string{"authorization", "private-token", "job-token"}

type finding struct {
	File string // slash path from the module root
	Line int
	Rule string
	Func string
	What string
}

func (f finding) String() string {
	return fmt.Sprintf("%s:%d: %s (%s) %s", f.File, f.Line, f.Rule, f.Func, f.What)
}

type credentialSite struct {
	File, Func, Policy, Why string
}

// credentialSites is the closed inventory of G3.
var credentialSites = []credentialSite{
	{
		File: "internal/forge/github/github.go", Func: "New", Policy: refuseOffOrigin,
		Why: "the client under the token is sameorigin.NewClient()",
	},
	{
		File: "internal/registrymgr/nexus.go", Func: "NexusDetector.nexusGET", Policy: refuseOffOrigin,
		Why: "nexusHTTPClient uses oci.RefuseOffOriginRedirect",
	},
	{
		File: "internal/oci/registry.go", Func: "doRequestContext", Policy: refuseOffOrigin,
		Why: "registryHTTPClient uses RefuseOffOriginRedirect",
	},
	{
		File: "internal/oci/registry.go", Func: "exchangeBearerTokenContext", Policy: refuseOffOrigin,
		Why: "registryHTTPClient uses RefuseOffOriginRedirect; checkRealmOrigin judges the realm first",
	},
	{
		File: "internal/oci/oci.go", Func: "Client.get", Policy: stripOffOrigin,
		Why: "a layer blob goes through followBlobRedirect, which removes Authorization once off origin; the other calls refuse",
	},
	{
		File: "internal/gitexec/token.go", Func: "tokenSetting", Policy: noFollow,
		Why: "the header comes with http.<origin>/.followRedirects=false, and is held back when a user setting overrides it",
	},
	{
		File: "internal/nexusbench/nexusapi.go", Func: "client.do", Policy: noFollow,
		Why: "the bench client returns http.ErrUseLastResponse",
	},
	{
		File: "internal/nexusbench/nexusapi.go", Func: "client.recorded", Policy: noFollow,
		Why: "the bench client returns http.ErrUseLastResponse",
	},
}

type source struct {
	name string // slash path from the module root
	file *ast.File
}

type credentialScanner struct {
	fset    *token.FileSet
	consts  map[string]map[string]string // package dir -> constant -> string value
	file    string
	imports map[string]string // local name -> import path
	out     []finding
}

// scanSources parses every source, then judges each: constants are resolved
// across the files of a package and across packages of the module.
func scanSources(sources map[string]string) ([]finding, error) {
	fset := token.NewFileSet()
	var parsed []source
	for name, src := range sources {
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		parsed = append(parsed, source{name, f})
	}
	s := &credentialScanner{fset: fset, consts: map[string]map[string]string{}}
	// Three rounds settle a constant defined from another one.
	for range 3 {
		for _, p := range parsed {
			s.collectConsts(p)
		}
	}
	for _, p := range parsed {
		s.scan(p)
	}
	slices.SortStableFunc(s.out, func(a, b finding) int {
		if c := strings.Compare(a.File, b.File); c != 0 {
			return c
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Rule, b.Rule)
	})
	return s.out, nil
}

func (s *credentialScanner) enter(p source) {
	s.file = p.name
	s.imports = map[string]string{}
	for _, imp := range p.file.Imports {
		ip, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		local := path.Base(ip)
		switch {
		case strings.HasPrefix(ip, gitlabPrefix):
			local = "gitlab"
		case imp.Name == nil && strings.HasPrefix(ip, githubPrefix):
			local = "github"
		}
		if imp.Name != nil {
			local = imp.Name.Name
		}
		s.imports[local] = ip
	}
}

func (s *credentialScanner) collectConsts(p source) {
	s.enter(p)
	dir := path.Dir(p.name)
	if s.consts[dir] == nil {
		s.consts[dir] = map[string]string{}
	}
	ast.Inspect(p.file, func(n ast.Node) bool {
		d, ok := n.(*ast.GenDecl)
		if !ok || d.Tok != token.CONST {
			return true
		}
		for _, spec := range d.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					break
				}
				if v, ok := s.value(vs.Values[i]); ok {
					s.consts[dir][name.Name] = v
				}
			}
		}
		return false
	})
}

// value is the string a constant expression stands for.
func (s *credentialScanner) value(e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			v, err := strconv.Unquote(e.Value)
			return v, err == nil
		}
	case *ast.ParenExpr:
		return s.value(e.X)
	case *ast.BinaryExpr:
		a, ok := s.value(e.X)
		b, ok2 := s.value(e.Y)
		return a + b, ok && ok2 && e.Op == token.ADD
	case *ast.Ident:
		v, ok := s.consts[path.Dir(s.file)][e.Name]
		return v, ok
	case *ast.SelectorExpr:
		if id, ok := e.X.(*ast.Ident); ok {
			if dir, ok := strings.CutPrefix(s.imports[id.Name], modulePath+"/"); ok {
				v, ok := s.consts[dir][e.Sel.Name]
				return v, ok
			}
		}
	}
	return "", false
}

func (s *credentialScanner) isCredentialHeader(e ast.Expr) bool {
	v, ok := s.value(e)
	return ok && slices.Contains(credentialHeaders, strings.ToLower(v))
}

// holdsHeaderLine reports a string that is a credential header line, alone or
// as the value of a setting ("http.extraHeader=Authorization: x").
func holdsHeaderLine(v string) bool {
	for _, part := range strings.Split(strings.ToLower(v), "=") {
		name, _, found := strings.Cut(part, ":")
		if found && slices.Contains(credentialHeaders, name) {
			return true
		}
	}
	return false
}

// isPlaceholder reports a header value that ends in "<redacted>": a recorded
// request being cleaned, not a send.
func (s *credentialScanner) isPlaceholder(e ast.Expr) bool {
	if b, ok := e.(*ast.BinaryExpr); ok && b.Op == token.ADD {
		e = b.Y
	}
	v, ok := s.value(e)
	return ok && strings.HasSuffix(v, "<redacted>")
}

// pkgSel is the import path and name of a pkg.Name expression.
func (s *credentialScanner) pkgSel(e ast.Expr) (string, string) {
	if sel, ok := e.(*ast.SelectorExpr); ok {
		if id, ok := sel.X.(*ast.Ident); ok {
			return s.imports[id.Name], sel.Sel.Name
		}
	}
	return "", ""
}

func (s *credentialScanner) add(pos token.Pos, rule, fn, what string) {
	s.out = append(s.out, finding{File: s.file, Line: s.fset.Position(pos).Line, Rule: rule, Func: fn, What: what})
}

func (s *credentialScanner) scan(p source) {
	s.enter(p)
	for _, imp := range p.file.Imports {
		ip, _ := strconv.Unquote(imp.Path.Value)
		if imp.Name == nil || imp.Name.Name != "." {
			continue
		}
		switch {
		case strings.HasPrefix(ip, githubPrefix), strings.HasPrefix(ip, gitlabPrefix):
			s.add(imp.Pos(), ruleSDK, "import", "dot import")
		case ip == modulePath+"/"+githubDir, ip == modulePath+"/"+gitlabDir:
			s.add(imp.Pos(), ruleBackend, "import", "dot import")
		}
	}
	for _, decl := range p.file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			s.inspect(d, declName(d))
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch sp := spec.(type) {
				case *ast.ValueSpec:
					s.inspect(sp, sp.Names[0].Name)
				case *ast.TypeSpec:
					s.inspect(sp, sp.Name.Name)
				}
			}
		}
	}
}

// declName is "Func" or "Type.Method".
func declName(d *ast.FuncDecl) string {
	if d.Recv == nil || len(d.Recv.List) == 0 {
		return d.Name.Name
	}
	t := d.Recv.List[0].Type
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
		case *ast.IndexExpr:
			t = x.X
		case *ast.IndexListExpr:
			t = x.X
		case *ast.Ident:
			return x.Name + "." + d.Name.Name
		default:
			return d.Name.Name
		}
	}
}

// isGuardedClient reports the expression sameorigin.NewClient().
func (s *credentialScanner) isGuardedClient(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}
	ip, name := s.pkgSel(call.Fun)
	return ip == sameOriginPath && name == "NewClient"
}

// sdkConstructor reports a reference to a client constructor of either SDK.
func (s *credentialScanner) sdkConstructor(e ast.Expr) (dir, name string, ok bool) {
	ip, name := s.pkgSel(e)
	switch {
	case strings.HasPrefix(ip, githubPrefix):
		dir = githubDir
		ok = slices.Contains([]string{"NewClient", "NewClientWithEnvProxy", "NewTokenClient", "NewEnterpriseClient"}, name)
	case strings.HasPrefix(ip, gitlabPrefix):
		dir = gitlabDir
		ok = strings.HasPrefix(name, "New") && strings.HasSuffix(name, "Client")
	}
	return dir, name, ok
}

// guardedConstruction reports whether call builds an SDK client the allowed way.
func (s *credentialScanner) guardedConstruction(call *ast.CallExpr, dir, name string) bool {
	if path.Dir(s.file) != dir {
		return false
	}
	if dir == githubDir {
		return name == "NewClient" && len(call.Args) == 1 && s.isGuardedClient(call.Args[0])
	}
	var total, guarded int
	for _, arg := range call.Args {
		opt, ok := arg.(*ast.CallExpr)
		if !ok {
			continue
		}
		if ip, fn := s.pkgSel(opt.Fun); strings.HasPrefix(ip, gitlabPrefix) && fn == "WithHTTPClient" {
			total++
			if len(opt.Args) == 1 && s.isGuardedClient(opt.Args[0]) {
				guarded++
			}
		}
	}
	return total == 1 && guarded == 1
}

func (s *credentialScanner) inspect(node ast.Node, fn string) {
	allowed := map[ast.Expr]bool{} // constructor references already accepted
	ast.Inspect(node, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if dir, name, ok := s.sdkConstructor(n.Fun); ok && s.guardedConstruction(n, dir, name) {
				allowed[n.Fun] = true
			}
			sel, ok := n.Fun.(*ast.SelectorExpr)
			if ok && (sel.Sel.Name == "Set" || sel.Sel.Name == "Add") && len(n.Args) == 2 &&
				s.isCredentialHeader(n.Args[0]) && !s.isPlaceholder(n.Args[1]) {
				s.add(n.Pos(), ruleSend, fn, "header "+sel.Sel.Name)
			}
		case *ast.SelectorExpr:
			if _, name, ok := s.sdkConstructor(n); ok && !allowed[n] {
				s.add(n.Pos(), ruleSDK, fn, name)
			}
			ip, name := s.pkgSel(n)
			if (ip == modulePath+"/"+githubDir || ip == modulePath+"/"+gitlabDir) &&
				(name == "New" || name == "NewWithClient") && path.Dir(s.file) != sessionDir {
				s.add(n.Pos(), ruleBackend, fn, path.Base(ip)+"."+name)
			}
			if n.Sel.Name == "SetBasicAuth" || n.Sel.Name == "WithAuthToken" {
				s.add(n.Pos(), ruleSend, fn, n.Sel.Name)
			}
		case *ast.AssignStmt:
			for _, lhs := range n.Lhs {
				if ix, ok := lhs.(*ast.IndexExpr); ok && s.isCredentialHeader(ix.Index) {
					s.add(n.Pos(), ruleSend, fn, "header assignment")
				}
			}
		case *ast.CompositeLit:
			if ip, name := s.pkgSel(n.Type); ip == "net/http" && name == "Header" {
				for _, elt := range n.Elts {
					if kv, ok := elt.(*ast.KeyValueExpr); ok && s.isCredentialHeader(kv.Key) {
						s.add(kv.Pos(), ruleSend, fn, "header literal")
					}
				}
			}
		case *ast.BasicLit:
			v, ok := s.value(n)
			if !ok {
				return true
			}
			if holdsHeaderLine(v) {
				s.add(n.Pos(), ruleSend, fn, "header line")
			}
		}
		return true
	})
}

var moduleScan = sync.OnceValues(func() (moduleResult, error) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		return moduleResult{}, err
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return moduleResult{}, err
	}
	sources := map[string]string{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			skipped := []string{"vendor", "testdata", "docs-site", "node_modules"}
			if p != root && (strings.HasPrefix(d.Name(), ".") || slices.Contains(skipped, d.Name())) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sources[filepath.ToSlash(rel)] = string(src)
		return nil
	})
	if err != nil {
		return moduleResult{}, err
	}
	findings, err := scanSources(sources)
	return moduleResult{findings, len(sources)}, err
})

type moduleResult struct {
	findings []finding
	files    int
}

func moduleFindings(t *testing.T) []finding {
	t.Helper()
	res, err := moduleScan()
	if err != nil {
		t.Fatalf("scanning the module: %v", err)
	}
	// A walk that reads almost nothing would pass for the wrong reason.
	if res.files < 50 {
		t.Fatalf("the guard read %d files, want the whole module", res.files)
	}
	return res.findings
}

func (c credentialSite) covers(f finding) bool {
	return f.Rule == ruleSend && f.File == c.File && f.Func == c.Func
}

func TestNoCredentialLeavesItsGuardedPath(t *testing.T) {
	for _, f := range moduleFindings(t) {
		switch {
		case f.Rule == ruleSDK:
			t.Errorf("%s: build SDK clients only in the forge backends, over sameorigin.NewClient()", f)
		case f.Rule == ruleBackend:
			t.Errorf("%s: build a backend through session.Backend, which words a refused redirect", f)
		case !slices.ContainsFunc(credentialSites, func(c credentialSite) bool { return c.covers(f) }):
			t.Errorf("%s: unlisted credential send; give its client a redirect policy, then add it to credentialSites", f)
		}
	}
}

func TestEveryCredentialSiteStillExists(t *testing.T) {
	findings := moduleFindings(t)
	seen := map[[2]string]bool{}
	for _, c := range credentialSites {
		if seen[[2]string{c.File, c.Func}] {
			t.Errorf("%s %s is listed twice", c.File, c.Func)
		}
		seen[[2]string{c.File, c.Func}] = true
		if !slices.Contains([]string{refuseOffOrigin, stripOffOrigin, noFollow}, c.Policy) {
			t.Errorf("%s %s: unknown policy %q", c.File, c.Func, c.Policy)
		}
		if strings.TrimSpace(c.Why) == "" {
			t.Errorf("%s %s needs a reason", c.File, c.Func)
		}
		if !slices.ContainsFunc(findings, c.covers) {
			t.Errorf("stale entry: %s %s sends no credential any more", c.File, c.Func)
		}
	}
}

func TestCredentialGuardDetectors(t *testing.T) {
	const imports = `package p
import (
	"net/http"
	gh "github.com/google/go-github/v68/github"
	gl "gitlab.com/gitlab-org/api/client-go"
	so "github.com/anthnel/devdesk/internal/sameorigin"
	ghf "github.com/anthnel/devdesk/internal/forge/github"
	glf "github.com/anthnel/devdesk/internal/forge/gitlab"
)
`
	// body starts on line 10.
	tests := []struct {
		name, file, body string
		want             []string
	}{
		{
			name: "G1 guarded GitHub client", file: githubDir + "/x.go",
			body: `func a() { _ = gh.NewClient(so.NewClient()) }`,
		},
		{
			name: "G1 GitHub client unguarded", file: githubDir + "/x.go",
			body: `func a() { _ = gh.NewClient(nil) }
func b() { _ = gh.NewClient(&http.Client{}) }
func c() { _ = gh.NewTokenClient(nil, "t") }
var d = gh.NewClient`,
			want: []string{"10 G1 a", "11 G1 b", "12 G1 c", "13 G1 d"},
		},
		{
			name: "G1 guarded GitLab client", file: gitlabDir + "/x.go",
			body: `func a() { _, _ = gl.NewClient("t", gl.WithBaseURL("u"), gl.WithHTTPClient(so.NewClient())) }`,
		},
		{
			name: "G1 GitLab client unguarded or overridden", file: gitlabDir + "/x.go",
			body: `func a() { _, _ = gl.NewClient("t") }
func b() { _, _ = gl.NewOAuthClient("t", gl.WithHTTPClient(http.DefaultClient)) }
func c() { _, _ = gl.NewJobClient("t", gl.WithHTTPClient(so.NewClient()), gl.WithHTTPClient(nil)) }`,
			want: []string{"10 G1 a", "11 G1 b", "12 G1 c"},
		},
		{
			name: "G1 a guarded client outside its backend", file: "internal/other/x.go",
			body: `func a() { _ = gh.NewClient(so.NewClient()) }
func b() { _, _ = gl.NewClient("t", gl.WithHTTPClient(so.NewClient())) }`,
			want: []string{"10 G1 a", "11 G1 b"},
		},
		{
			name: "G2 backend built outside session", file: "internal/other/x.go",
			body: `func a() { _, _ = ghf.New("u", "t") }
func b() { _, _ = glf.New("u", "t") }
var c = glf.NewWithClient`,
			want: []string{"10 G2 a", "11 G2 b", "12 G2 c"},
		},
		{
			name: "G2 session may build", file: sessionDir + "/x.go",
			body: `func a() { _, _ = ghf.New("u", "t"); _, _ = glf.New("u", "t") }`,
		},
		{
			name: "G3 every way to send", file: "internal/other/x.go",
			body: `const name = "Private-" + "Token"
func a(r *http.Request) { r.SetBasicAuth("u", "p") }
func b(r *http.Request) { r.Header.Set("authorization", "x") }
func c(h http.Header) { h.Add("JOB-TOKEN", "x") }
func d(r *http.Request) { r.Header.Set(name, "x") }
func e(h http.Header) { h["Authorization"] = []string{"x"} }
func f() { _ = http.Header{"PRIVATE-TOKEN": {"x"}} }
func g(c *gh.Client) { c.WithAuthToken("t") }
func h() string { return "Authorization: Bearer " + "x" }`,
			want: []string{
				"11 G3 a", "12 G3 b", "13 G3 c", "14 G3 d",
				"15 G3 e", "16 G3 f", "17 G3 g", "18 G3 h",
			},
		},
		{
			name: "G3 reading, deleting, redacting and other headers are not sends", file: "internal/other/x.go",
			body: `const redacted = "Basic <redacted>"
func a(r *http.Request) { _ = r.Header.Get("Authorization"); r.Header.Del("Authorization") }
func b(h http.Header, scheme string) { h.Set("Authorization", redacted); h.Set("Authorization", scheme+" <redacted>") }
func c(h http.Header) { h.Set("Accept", "x"); h.Set("WWW-Authenticate", "Bearer"); h.Set("Proxy-Authorization", "x") }`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			findings, err := scanSources(map[string]string{tt.file: imports + tt.body})
			if err != nil {
				t.Fatalf("scanSources: %v", err)
			}
			var got []string
			for _, f := range findings {
				got = append(got, fmt.Sprintf("%d %s %s", f.Line, f.Rule, f.Func))
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("findings = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCredentialGuardDetectsASettingThatHoldsAHeader(t *testing.T) {
	findings, err := scanSources(map[string]string{"internal/other/x.go": `package p
func a() string { return "http.extraHeader=Authorization: Basic x" }
func b() string { return "http.https://h.test/.extraHeader=PRIVATE-TOKEN: x" }
func c() string { return "note=Proxy-Authorization: x" }`})
	if err != nil {
		t.Fatalf("scanSources: %v", err)
	}
	var got []string
	for _, f := range findings {
		got = append(got, f.Rule+" "+f.Func)
	}
	if want := []string{"G3 a", "G3 b"}; !slices.Equal(got, want) {
		t.Errorf("findings = %q, want %q", got, want)
	}
}

func TestCredentialGuardResolvesConstantsAcrossPackages(t *testing.T) {
	findings, err := scanSources(map[string]string{
		"internal/names/n.go": `package names
const Header = "Authorization"`,
		"internal/other/x.go": `package p
import "github.com/anthnel/devdesk/internal/names"
func a(h interface{ Set(string, string) }) { h.Set(names.Header, "x") }`,
	})
	if err != nil {
		t.Fatalf("scanSources: %v", err)
	}
	if len(findings) != 1 || findings[0].Rule != ruleSend || findings[0].Func != "a" {
		t.Errorf("findings = %v, want one G3 send in a", findings)
	}
}
