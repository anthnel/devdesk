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
	"testing"
)

// OC-59b2 (DEVDESK-970), guard G4, criterion 2: every invocation of the cluster tool that creates
// or deletes a cluster names its cluster and its kubeconfig, both, once, and the tool is never
// asked for what acts on every cluster or prints a credential. Without `--name` the tool acts on
// the cluster named `kind` (or on $KIND_CLUSTER_NAME); without `--kubeconfig` it writes to
// $KUBECONFIG or to ~/.kube/config, the user's own file (D12 drops the variable; this guard
// drops the other half). `delete clusters`, `--all` and `get kubeconfig` act on, or print, what
// DevDesk did not create.
//
// A static test in the vein of G3 (destructive_guard_test.go, whose helpers it reuses:
// scanDestructiveTree, constString, fileConsts, funcLabel, importName, execCallee, isStringSlice,
// launchModuleRoot, launchGuardMinimum). It reads the non-test .go files of internal/kind with
// go/parser, no type information, and looks at every []string literal and every exec.Command or
// exec.CommandContext call (the words after the binary). The argv of the tool is built in one
// literal per function (argv.go), so the guard reads WHOLE literals, at ANY position of the
// words, not only the leading run of constants that G3 reads (`--name`, name, `--kubeconfig`
// would stop that one at the first variable).
//
// An invocation is a literal in which the constant words `create`, `cluster` or `delete`,
// `cluster` stand side by side. It must carry:
//
//   - exactly one `--kubeconfig` word, followed by a word that is not an option and not the
//     empty string;
//   - exactly one `--name` word, followed by a word that is not an option and not the empty
//     string.
//
// Anywhere in a literal of internal/kind, whether it is an invocation or not, these are refused:
// `delete clusters`, `get kubeconfig`, `export kubeconfig`, a word `--all` or `--retain`, and a
// glued form `--kubeconfig=...` or `--name=...` (a constant or the start of a concatenation),
// because the exactly-one rule counts separate words.
//
// kindArgvMustSee are the invocations the module builds today; the guard fails when it stops
// seeing one, because it would pass blind. `delete cluster` since OC-59b2, `create cluster` since
// OC-59b3a (createArgv, internal/kind/argv.go).
//
// Limits, stated here and not hidden:
//
//   - An argv assembled word by word (args = append(args, "--all")), a verb or an option read
//     from a variable or a function result, a constant defined in another file and a flag value
//     that is itself an option read at run time are not seen.
//   - Only internal/kind is read: an argv for the tool anywhere else is G2's (the tool is
//     started by internal/kind/runner.go only) and G3's (`delete cluster` outside the two homes).
//   - A _test.go file is not read: the tests spell argv words to assert them.
//   - The words are read, not the program: a []string{"get", "kubeconfig"} that is not an argv of
//     the tool is reported too; none exists today.

// kindArgvDir is the one directory the guard reads.
const kindArgvDir = "internal/kind/"

// kindArgvMustSee are the invocations internal/kind builds today.
var kindArgvMustSee = []string{"delete cluster", "create cluster"}

// kindRefusedPairs are two constant words next to each other that the tool is never given.
var kindRefusedPairs = [][2]string{{"delete", "clusters"}, {"get", "kubeconfig"}, {"export", "kubeconfig"}}

// kindRefusedWords are constant words the tool is never given.
var kindRefusedWords = []string{"--all", "--retain"}

// kindGluedPrefixes are the glued forms of the two options an invocation must spell as two words.
var kindGluedPrefixes = []string{"--kubeconfig=", "--name="}

// kindVerbs are the verbs that, followed by `cluster`, make a literal an invocation.
var kindVerbs = []string{"create", "delete"}

// kindArgvSite is one literal (or call) of internal/kind that either is an invocation or breaks a
// refusal. Problem is empty for an invocation that is well formed.
type kindArgvSite struct {
	File    string
	Line    int
	Func    string
	Verb    string // "create cluster", "delete cluster", or "" for a refusal outside an invocation
	Problem string
}

func (s kindArgvSite) String() string {
	return fmt.Sprintf("%s:%d: %s (in %s)", s.File, s.Line, s.Problem, s.Func)
}

// kindWord is one element of an argv: its constant value when it has one, and the constant it
// starts with when it is a concatenation (for the glued forms).
type kindWord struct {
	Const    string
	IsConst  bool
	Leading  string // the leftmost constant of a concatenation, "" when none
	Position token.Pos
}

// leadingConst returns the leftmost string constant of a concatenation chain.
func leadingConst(e ast.Expr, consts map[string]string) string {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return leadingConst(e.X, consts)
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			if s, ok := constString(e.X, consts, nil); ok {
				return s
			}
			return leadingConst(e.X, consts)
		}
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			if s, err := strconv.Unquote(e.Value); err == nil {
				return s
			}
		}
	}
	return ""
}

func kindWordsOf(exprs []ast.Expr, consts map[string]string) []kindWord {
	out := make([]kindWord, len(exprs))
	for i, e := range exprs {
		s, ok := constString(e, consts, nil)
		out[i] = kindWord{Const: s, IsConst: ok, Position: e.Pos()}
		if !ok {
			out[i].Leading = leadingConst(e, consts)
		}
	}
	return out
}

// kindInvocationVerb returns "create cluster" or "delete cluster" when two words next to each
// other are that, "" otherwise.
func kindInvocationVerb(words []kindWord) string {
	for i := 0; i+1 < len(words); i++ {
		if words[i].IsConst && words[i+1].IsConst && words[i+1].Const == "cluster" && slices.Contains(kindVerbs, words[i].Const) {
			return words[i].Const + " cluster"
		}
	}
	return ""
}

// kindOptionProblem checks that option appears exactly once as a constant word, with a value
// after it that is not an option and not empty.
func kindOptionProblem(words []kindWord, option string) string {
	var at []int
	for i, w := range words {
		if w.IsConst && w.Const == option {
			at = append(at, i)
		}
	}
	if len(at) != 1 {
		return fmt.Sprintf("carries %d `%s` word(s), want exactly one", len(at), option)
	}
	i := at[0]
	if i+1 >= len(words) {
		return fmt.Sprintf("`%s` has no value after it", option)
	}
	if next := words[i+1]; next.IsConst && (next.Const == "" || strings.HasPrefix(next.Const, "-")) {
		return fmt.Sprintf("`%s` is followed by %q, not by its value", option, next.Const)
	}
	return ""
}

// kindRefusals returns what a literal holds that internal/kind never writes.
func kindRefusals(words []kindWord) []string {
	var out []string
	for i, w := range words {
		if w.IsConst && slices.Contains(kindRefusedWords, w.Const) {
			out = append(out, fmt.Sprintf("the word `%s` is refused: it acts on every cluster or keeps what a failure would remove", w.Const))
		}
		glued := w.Const
		if !w.IsConst {
			glued = w.Leading
		}
		for _, p := range kindGluedPrefixes {
			if strings.HasPrefix(glued, p) {
				out = append(out, fmt.Sprintf("the glued form `%s...` is refused: spell `%s` and its value as two words", p, strings.TrimSuffix(p, "=")))
			}
		}
		if i+1 < len(words) && w.IsConst && words[i+1].IsConst {
			for _, pair := range kindRefusedPairs {
				if w.Const == pair[0] && words[i+1].Const == pair[1] {
					out = append(out, fmt.Sprintf("the words `%s %s` are refused: the tool is never asked for them", pair[0], pair[1]))
				}
			}
		}
	}
	return out
}

// scanKindArgv parses src as the file name (a slash path from the module root) and returns the
// invocations and refusals of internal/kind, ordered by line. A file outside internal/kind and a
// _test.go file have none.
func scanKindArgv(name string, src []byte) ([]kindArgvSite, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(name, kindArgvDir) || strings.HasSuffix(name, "_test.go") {
		return nil, nil
	}
	execName := importName(f, "os/exec", "exec")
	consts := fileConsts(f, nil)

	var out []kindArgvSite
	for _, decl := range f.Decls {
		label := funcLabel(decl)
		judge := func(pos token.Pos, exprs []ast.Expr) {
			words := kindWordsOf(exprs, consts)
			line := fset.Position(pos).Line
			add := func(verb, problem string) {
				out = append(out, kindArgvSite{File: name, Line: line, Func: label, Verb: verb, Problem: problem})
			}
			verb := kindInvocationVerb(words)
			if verb != "" {
				problem := kindOptionProblem(words, "--kubeconfig")
				if problem == "" {
					problem = kindOptionProblem(words, "--name")
				}
				add(verb, problem)
			}
			for _, r := range kindRefusals(words) {
				add("", r)
			}
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CompositeLit:
				if isStringSlice(n.Type) {
					judge(n.Pos(), n.Elts)
				}
			case *ast.CallExpr:
				if fn, binIdx := execCallee(n.Fun, execName); fn != "" && binIdx+1 <= len(n.Args) {
					judge(n.Pos(), n.Args[binIdx+1:])
				}
			}
			return true
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out, nil
}

// judgeKindArgv returns the problems to report: every site that has one, and every invocation of
// mustSee that was not seen.
func judgeKindArgv(found []kindArgvSite, mustSee []string) []string {
	var problems []string
	seen := map[string]bool{}
	for _, s := range found {
		if s.Verb != "" {
			seen[s.Verb] = true
		}
		if s.Problem != "" {
			hint := ""
			if s.Verb != "" {
				hint = fmt.Sprintf(" (an invocation of `%s` names its cluster and its kubeconfig, once each)", s.Verb)
			}
			problems = append(problems, s.String()+hint+" (OC-59b, DEVDESK-970, G4)")
		}
	}
	for _, verb := range mustSee {
		if !seen[verb] {
			problems = append(problems, fmt.Sprintf(
				"internal/kind builds `%s` today but guard G4 no longer sees it: the detector went blind or the argv moved; "+
					"update kindArgvMustSee (OC-59b, DEVDESK-970)", verb))
		}
	}
	return problems
}

// The module: every invocation of the tool that creates or deletes a cluster names both.
func TestEveryKindInvocationCarriesItsKubeconfig(t *testing.T) {
	root, err := launchModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	sites, files, err := scanDestructiveTree(root, scanKindArgv)
	if err != nil {
		t.Fatalf("scanning the module for the argv of the cluster tool: %v", err)
	}
	if files < launchGuardMinimum {
		t.Fatalf("guard G4 read %d files, want the whole module (at least %d)", files, launchGuardMinimum)
	}
	for _, p := range judgeKindArgv(sites, kindArgvMustSee) {
		t.Error(p)
	}
}

// kindCase is one source and what the detector must report: "line verb: fragment of the problem"
// for a site with a problem, "line verb" for an invocation that is well formed.
type kindCase struct {
	name string
	file string
	src  string
	want []string
}

const kindFile = "internal/kind/argv.go"

func TestKindArgvDetectorOnSources(t *testing.T) {
	tests := []kindCase{
		// well formed
		{"delete with its name and its kubeconfig", kindFile, `package kind
func deleteArgv(n, k string) []string { return []string{"delete", "cluster", "--name", n, "--kubeconfig", k} }
`, []string{"2 delete cluster"}},
		{"create with its name, its kubeconfig and more options", kindFile, `package kind
func createArgv(n, k, w string) []string {
	return []string{"create", "cluster", "--name", n, "--kubeconfig", k, "--config", "-", "--wait", w}
}
`, []string{"3 create cluster"}},
		{"the options before the verb's words are fine at any position", kindFile, `package kind
func deleteArgv(n, k string) []string { return []string{"--name", n, "delete", "cluster", "--kubeconfig", k} }
`, []string{"2 delete cluster"}},
		{"constants are folded", kindFile, `package kind
const verb = "delete"
const opt = "--kubeconfig"
func deleteArgv(n, k string) []string { return []string{verb, "cluster", "--name", n, opt, k} }
`, []string{"4 delete cluster"}},
		{"an exec call, the words after the binary", kindFile, `package kind
import ("context"; "os/exec")
func run(ctx context.Context, n, k string) { _ = exec.CommandContext(ctx, "kind", "delete", "cluster", "--name", n, "--kubeconfig", k) }
`, []string{"3 delete cluster"}},
		{"the other tool commands are not invocations", kindFile, `package kind
func a() []string { return []string{"version"} }
func b() []string { return []string{"get", "clusters"} }
`, nil},

		// the two options, once each
		{"no --kubeconfig", kindFile, `package kind
func deleteArgv(n string) []string { return []string{"delete", "cluster", "--name", n} }
`, []string{"2 delete cluster: carries 0 `--kubeconfig` word(s)"}},
		{"no --name", kindFile, `package kind
func deleteArgv(k string) []string { return []string{"delete", "cluster", "--kubeconfig", k} }
`, []string{"2 delete cluster: carries 0 `--name` word(s)"}},
		{"--name twice", kindFile, `package kind
func deleteArgv(n, k string) []string { return []string{"delete", "cluster", "--name", n, "--name", n, "--kubeconfig", k} }
`, []string{"2 delete cluster: carries 2 `--name` word(s)"}},
		{"--kubeconfig twice", kindFile, `package kind
func deleteArgv(n, k string) []string { return []string{"delete", "cluster", "--name", n, "--kubeconfig", k, "--kubeconfig", k} }
`, []string{"2 delete cluster: carries 2 `--kubeconfig` word(s)"}},
		{"--kubeconfig is last, with no value", kindFile, `package kind
func deleteArgv(n string) []string { return []string{"delete", "cluster", "--name", n, "--kubeconfig"} }
`, []string{"2 delete cluster: `--kubeconfig` has no value after it"}},
		{"--name is followed by an option", kindFile, `package kind
func deleteArgv(k string) []string { return []string{"delete", "cluster", "--name", "--kubeconfig", k} }
`, []string{"2 delete cluster: `--name` is followed by"}},
		{"--kubeconfig is followed by the empty string", kindFile, `package kind
func deleteArgv(n string) []string { return []string{"delete", "cluster", "--name", n, "--kubeconfig", ""} }
`, []string{"2 delete cluster: `--kubeconfig` is followed by"}},
		{"create without the kubeconfig", kindFile, `package kind
func createArgv(n string) []string { return []string{"create", "cluster", "--name", n, "--config", "-"} }
`, []string{"2 create cluster: carries 0 `--kubeconfig` word(s)"}},

		// refusals, in or out of an invocation
		{"--all next to delete", kindFile, `package kind
func deleteArgv(n, k string) []string { return []string{"delete", "cluster", "--all", "--name", n, "--kubeconfig", k} }
`, []string{"2 delete cluster", "2 : the word `--all` is refused"}},
		{"--retain next to create", kindFile, `package kind
func createArgv(n, k string) []string { return []string{"create", "cluster", "--retain", "--name", n, "--kubeconfig", k} }
`, []string{"2 create cluster", "2 : the word `--retain` is refused"}},
		{"delete clusters", kindFile, `package kind
func argv() []string { return []string{"delete", "clusters"} }
`, []string{"2 : the words `delete clusters` are refused"}},
		{"get kubeconfig", kindFile, `package kind
func argv(n string) []string { return []string{"get", "kubeconfig", "--name", n} }
`, []string{"2 : the words `get kubeconfig` are refused"}},
		{"export kubeconfig", kindFile, `package kind
func argv(n string) []string { return []string{"export", "kubeconfig", "--name", n} }
`, []string{"2 : the words `export kubeconfig` are refused"}},
		{"--kubeconfig glued with =, a concatenation", kindFile, `package kind
func deleteArgv(n, k string) []string { return []string{"delete", "cluster", "--name", n, "--kubeconfig=" + k} }
`, []string{"2 delete cluster: carries 0 `--kubeconfig` word(s)", "2 : the glued form `--kubeconfig=...` is refused"}},
		{"--name glued with =, a constant", kindFile, `package kind
func deleteArgv(k string) []string { return []string{"delete", "cluster", "--name=dev", "--kubeconfig", k} }
`, []string{"2 delete cluster: carries 0 `--name` word(s)", "2 : the glued form `--name=...` is refused"}},
		{"--all outside an invocation is refused too", kindFile, `package kind
func argv() []string { return []string{"get", "clusters", "--all"} }
`, []string{"2 : the word `--all` is refused"}},
		{"the report is in line order, one site each", kindFile, `package kind
func a() []string { return []string{"delete", "clusters"} }

func b() []string { return []string{"get", "kubeconfig"} }
`, []string{"2 : the words `delete clusters` are refused", "4 : the words `get kubeconfig` are refused"}},

		// where it reads
		{"another package is not read (G2 and G3 are its guards)", "internal/other/argv.go", `package other
func deleteArgv() []string { return []string{"delete", "cluster"} }
`, nil},
		{"a sibling directory with a similar name is not internal/kind", "internal/kindly/argv.go", `package kindly
func deleteArgv() []string { return []string{"delete", "cluster"} }
`, nil},
		{"a test file is not read", "internal/kind/argv_test.go", `package kind
func argv() []string { return []string{"delete", "clusters", "--all", "get", "kubeconfig"} }
`, nil},

		// the known limits, pinned so that lifting one is a visible change
		{"limit: an argv assembled word by word", kindFile, `package kind
func argv(n string) []string { args := []string{"delete", "cluster"}; args = append(args, "--all"); return args }
`, []string{"2 delete cluster: carries 0 `--kubeconfig` word(s)"}},
		{"limit: a verb read from a variable", kindFile, `package kind
func argv(verb string) []string { return []string{verb, "cluster", "--all"} }
`, []string{"2 : the word `--all` is refused"}},
		{"limit: a constant from another file", kindFile, `package kind
func argv(n string) []string { return []string{verbDelete, "cluster", "--name", n} }
`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sites, err := scanKindArgv(tt.file, []byte(tt.src))
			if err != nil {
				t.Fatalf("parsing the case: %v", err)
			}
			var got []string
			for _, s := range sites {
				entry := fmt.Sprintf("%d %s", s.Line, s.Verb)
				if s.Problem != "" {
					entry += ": " + s.Problem
				}
				got = append(got, entry)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("sites = %q, want %d matching %q", got, len(tt.want), tt.want)
			}
			for i, want := range tt.want {
				if !strings.Contains(got[i], want) {
					t.Errorf("site %d = %q, want it to contain %q", i, got[i], want)
				}
			}
		})
	}
}

// A source that does not parse is an error, not a silent pass.
func TestKindArgvDetectorReportsASourceThatDoesNotParse(t *testing.T) {
	if _, err := scanKindArgv(kindFile, []byte("package kind\nfunc (")); err == nil {
		t.Error("scanKindArgv accepted a source that does not parse")
	}
}

// The report cites file, line and function, the way the other guards do.
func TestKindArgvReportCitesFileLineAndFunction(t *testing.T) {
	sites, err := scanKindArgv(kindFile, []byte(`package kind
type B struct{}
func (b *B) bad(n string) []string { return []string{"delete", "cluster", "--name", n} }
`))
	if err != nil {
		t.Fatal(err)
	}
	problems := judgeKindArgv(sites, nil)
	if len(problems) != 1 {
		t.Fatalf("problems = %q, want one", problems)
	}
	for _, want := range []string{"internal/kind/argv.go:3", "(*B).bad", "G4"} {
		if !strings.Contains(problems[0], want) {
			t.Errorf("problem %q does not contain %q", problems[0], want)
		}
	}
}

// The blindness check: an invocation the module builds that the detector does not see is a
// failure, not a pass; one that is seen but malformed is the malformed report.
func TestKindArgvGuardFailsWhenItNoLongerSeesAnInvocation(t *testing.T) {
	got := judgeKindArgv(nil, []string{"delete cluster"})
	if len(got) != 1 || !strings.Contains(got[0], "`delete cluster`") || !strings.Contains(got[0], "no longer sees it") {
		t.Errorf("problems = %q, want the blindness report for delete cluster", got)
	}
	seen, err := scanKindArgv(kindFile, []byte(`package kind
func deleteArgv(n, k string) []string { return []string{"delete", "cluster", "--name", n, "--kubeconfig", k} }
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := judgeKindArgv(seen, []string{"delete cluster"}); len(got) != 0 {
		t.Errorf("problems = %q, want none for a well formed delete", got)
	}
	if got := judgeKindArgv(seen, []string{"delete cluster", "create cluster"}); len(got) != 1 || !strings.Contains(got[0], "`create cluster`") {
		t.Errorf("problems = %q, want the blindness report for create cluster only", got)
	}
}

func TestKindArgvMustSeeIsWhatTheModuleBuilds(t *testing.T) {
	// OC-59b3a inverts what OC-59b2 pinned: createArgv now exists, so the guard must see it and
	// fail when it stops seeing it, exactly as it does for `delete cluster`.
	for _, verb := range []string{"delete cluster", "create cluster"} {
		if !slices.Contains(kindArgvMustSee, verb) {
			t.Errorf("kindArgvMustSee = %q, want it to hold `%s` (OC-59b2, OC-59b3a)", kindArgvMustSee, verb)
		}
	}
	if len(kindArgvMustSee) != 2 {
		t.Errorf("kindArgvMustSee = %q, want exactly the two invocations the module builds", kindArgvMustSee)
	}
}

// createArgv's literal is the one G4 reads for `create cluster`: it carries its name and its
// kubeconfig once each, as separate words, and nothing G4 refuses.
func TestKindArgvSeesAWellFormedCreate(t *testing.T) {
	sites, err := scanKindArgv(kindFile, []byte(`package kind
func createArgv(n, k, w string) []string {
	return []string{"create", "cluster", "--name", n, "--kubeconfig", k, "--config", "-", "--wait", w}
}
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := judgeKindArgv(sites, []string{"create cluster"}); len(got) != 0 {
		t.Errorf("problems = %q, want none for the create argv of the plan", got)
	}
	// And the options it must not carry are refused (a --retain would keep the nodes of a failure).
	bad, err := scanKindArgv(kindFile, []byte(`package kind
func createArgv(n, k, w string) []string {
	return []string{"create", "cluster", "--retain", "--name", n, "--kubeconfig", k}
}
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := judgeKindArgv(bad, nil); len(got) != 1 || !strings.Contains(got[0], "--retain") {
		t.Errorf("problems = %q, want the refusal of --retain", got)
	}
	noName, err := scanKindArgv(kindFile, []byte(`package kind
func createArgv(k, w string) []string { return []string{"create", "cluster", "--kubeconfig", k} }
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := judgeKindArgv(noName, nil); len(got) != 1 || !strings.Contains(got[0], "--name") {
		t.Errorf("problems = %q, want the missing --name reported", got)
	}
}

// Guard F/P reads internal/kind as a home of the destructive verbs: a delete that carries a
// force or collateral option (here `--all`) is refused there too, whatever G4 says.
func TestTheForceGuardReadsTheDeleteOfTheClusterTool(t *testing.T) {
	sites, err := scanArgvWords(kindFile, []byte(`package kind
func deleteArgv(n, k string) []string { return []string{"delete", "cluster", "--all", "--name", n, "--kubeconfig", k} }
`))
	if err != nil {
		t.Fatal(err)
	}
	got := judgeForceAndPrune(sites, nil, nil)
	if len(got) != 1 || !strings.Contains(got[0], "--all") {
		t.Errorf("problems = %q, want the force option refused in internal/kind", got)
	}
	ok, err := scanArgvWords(kindFile, []byte(`package kind
func deleteArgv(n, k string) []string { return []string{"delete", "cluster", "--name", n, "--kubeconfig", k} }
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := judgeForceAndPrune(ok, nil, nil); len(got) != 0 {
		t.Errorf("problems = %q, want none for a bare delete", got)
	}
}
