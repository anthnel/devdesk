package gitview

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

// GG-34 (DEVDESK-936, D245): the commit of the view signs when the USER's configuration says so, and never decides it. No source
// that builds, judges or words a commit spells a way to turn a signature on or off: not `--no-gpg-sign` (which would let the view
// commit unsigned in a repository whose owner asked for the signature), not `-S` or `--gpg-sign` (which would sign with a key
// the user did not choose for this commit), not `commit.gpgsign` or `user.signingkey` (which would write the setting). The
// executor's half is the same, with the lines of its own profile as the only exceptions: the profiles that never sign say
// `commit.gpgSign=false` for themselves, and the closed list of refused options names the two options so the refusal says why.

// signingSite is a string literal that spells a way to decide a signature, and where it stands.
type signingSite struct {
	lit   string
	stack []ast.Node
	src   []byte
	fset  *token.FileSet
}

// spellsASigningDecision says a literal is one of the spellings the guard forbids.
func spellsASigningDecision(s string) bool {
	// the keys are compared whole: a sentence that names one (the help, a text git printed) writes nothing
	lower := strings.ToLower(s)
	return s == "-S" || strings.HasPrefix(s, "--gpg-sign") || strings.HasPrefix(s, "--no-gpg-sign") ||
		lower == "commit.gpgsign" || lower == "user.signingkey"
}

// signingSites returns every literal of a source that spells one, with the nodes that enclose it.
func signingSites(t *testing.T, name string, src []byte) []signingSite {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var sites []signingSite
	var stack []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		if s, err := strconv.Unquote(lit.Value); err == nil && spellsASigningDecision(s) {
			sites = append(sites, signingSite{lit: s, stack: slices.Clone(stack), src: src, fset: fset})
		}
		return true
	})
	return sites
}

// text is the source of a node.
func (s signingSite) text(n ast.Node) string {
	return string(s.src[s.fset.Position(n.Pos()).Offset:s.fset.Position(n.End()).Offset])
}

// inRefusedOpts says the literal is an element of the var `refusedOpts` of the executor (the list of options no profile takes).
func (s signingSite) inRefusedOpts() bool {
	for _, n := range s.stack {
		if v, ok := n.(*ast.ValueSpec); ok && len(v.Names) == 1 && v.Names[0].Name == "refusedOpts" {
			return true
		}
	}
	return false
}

// isTheProfileOwnLine says the literal is the key of `kv{"commit.gpgSign", "false"}` written in the branch of `if p != Commit`:
// the profiles that never sign, saying so for themselves.
func (s signingSite) isTheProfileOwnLine() bool {
	if len(s.stack) < 3 {
		return false
	}
	lit, ok := s.stack[len(s.stack)-2].(*ast.CompositeLit)
	if !ok || len(lit.Elts) != 2 || s.text(lit.Type) != "kv" || lit.Elts[0] != s.stack[len(s.stack)-1] {
		return false
	}
	if v, ok := lit.Elts[1].(*ast.BasicLit); !ok || v.Value != `"false"` {
		return false
	}
	for i := len(s.stack) - 1; i > 0; i-- {
		ifs, ok := s.stack[i-1].(*ast.IfStmt)
		if ok && s.stack[i] == ifs.Body && s.text(ifs.Cond) == "p != Commit" {
			return true
		}
	}
	return false
}

// executorFindings judges the literals of a file of internal/gitexec: the only places allowed are the refused list and the
// own line of the profiles that never sign. It returns what is wrong, and how many of each allowed kind it met.
func executorFindings(t *testing.T, name string, src []byte) (findings []string, refused, own int) {
	t.Helper()
	base := filepath.Base(name)
	for _, s := range signingSites(t, name, src) {
		switch {
		case base == "rules.go" && s.inRefusedOpts() && (s.lit == "--gpg-sign" || s.lit == "-S"):
			refused++
		case base == "config.go" && strings.EqualFold(s.lit, "commit.gpgSign") && s.isTheProfileOwnLine():
			own++
		default:
			findings = append(findings, name+": the literal "+strconv.Quote(s.lit)+" spells a way to decide a signature")
		}
	}
	return findings, refused, own
}

// viewFindings judges a file of the view or of its pure decisions: no literal of the kind at all.
func viewFindings(t *testing.T, name string, src []byte) []string {
	t.Helper()
	var out []string
	for _, s := range signingSites(t, name, src) {
		out = append(out, name+": the literal "+strconv.Quote(s.lit)+" spells a way to decide a signature")
	}
	return out
}

func sourcesOf(t *testing.T, pattern string) []string {
	t.Helper()
	all, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range all {
		if !strings.HasSuffix(f, "_test.go") {
			out = append(out, f)
		}
	}
	return out
}

// The commit never skips, forces or writes a signature: not in the view, not in what words it, not in the executor outside the
// two lines that say it for the profiles that never sign.
func TestTheCommitNeverSkipsSigning(t *testing.T) {
	t.Run("the view and its decisions spell no way to decide a signature", func(t *testing.T) {
		files := append(sourcesOf(t, "*.go"), sourcesOf(t, "../*.go")...)
		if len(files) < 40 {
			t.Fatalf("%d files read: the guard went blind", len(files))
		}
		for _, name := range files {
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range viewFindings(t, name, src) {
				t.Error(f)
			}
		}
	})

	t.Run("the executor spells them only in its refused list and in the profiles that never sign", func(t *testing.T) {
		files := sourcesOf(t, "../../../gitexec/*.go")
		if len(files) < 10 {
			t.Fatalf("%d files read: the guard went blind", len(files))
		}
		refused, own := 0, 0
		for _, name := range files {
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			found, r, o := executorFindings(t, name, src)
			for _, f := range found {
				t.Error(f)
			}
			refused, own = refused+r, own+o
		}
		// a guard that no longer sees the lines it allows is blind, and one that sees more has met a new spelling
		if refused != 2 || own != 1 {
			t.Errorf("the refused list holds %d of the two options and %d own line(s) of the profile were seen, want 2 and 1", refused, own)
		}
	})
}

// The detector, on the real executor mutated in memory, and on small sources of the view: each way a signature could be decided
// is reported, and the real sources and their allowed lines are not.
func TestTheSigningGuardSeesWhatItForbids(t *testing.T) {
	rules, err := os.ReadFile("../../../gitexec/rules.go")
	if err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile("../../../gitexec/config.go")
	if err != nil {
		t.Fatal(err)
	}
	if found, refused, own := executorFindings(t, "rules.go", rules); len(found) != 0 || refused != 2 || own != 0 {
		t.Fatalf("the real rules.go: findings %v, refused %d", found, refused)
	}
	if found, refused, own := executorFindings(t, "config.go", config); len(found) != 0 || refused != 0 || own != 1 {
		t.Fatalf("the real config.go: findings %v, own %d", found, own)
	}

	mutations := map[string]struct {
		file   string
		src    string
		mutate func(string) string
	}{
		"the profile that never signs says true": {"config.go", string(config), func(s string) string {
			return strings.Replace(s, `kv{"commit.gpgSign", "false"}`, `kv{"commit.gpgSign", "true"}`, 1)
		}},
		"the line moves out of the profiles that never sign": {"config.go", string(config), func(s string) string {
			return strings.Replace(s, "\tif p != Commit {\n\t\t// a program of a signature format", "\tif p == Commit {\n\t\t// a program of a signature format", 1)
		}},
		"a signing option is built elsewhere in the executor": {"rules.go", string(rules), func(s string) string {
			return s + "\nvar signing = []string{\"--gpg-sign\"}\n"
		}},
		"the commit is made unsigned": {"rules.go", string(rules), func(s string) string {
			return s + "\nvar unsigned = []string{\"--no-gpg-sign\"}\n"
		}},
		"the key to sign with is written": {"config.go", string(config), func(s string) string {
			return s + "\nvar key = kv{\"user.signingkey\", \"ABCDEF\"}\n"
		}},
	}
	for name, m := range mutations {
		t.Run(name, func(t *testing.T) {
			mutated := m.mutate(m.src)
			if mutated == m.src {
				t.Fatal("the mutation changed nothing: the executor was reshaped, update the guard's expectations")
			}
			found, refused, own := executorFindings(t, m.file, []byte(mutated))
			if len(found) == 0 && refused == 2 && own <= 1 {
				t.Error("the mutated executor went unseen")
			}
		})
	}

	for name, src := range map[string]string{
		"no-gpg-sign":      `package x; var a = []string{"commit", "--no-gpg-sign"}`,
		"gpg-sign":         `package x; var a = "--gpg-sign=ABCD"`,
		"-S":               `package x; var a = []string{"-S"}`,
		"commit.gpgsign":   `package x; var a = "commit.gpgSign"`,
		"a key to sign by": `package x; var a = "user.signingKey"`,
	} {
		t.Run("the view: "+name, func(t *testing.T) {
			if len(viewFindings(t, "x.go", []byte(src))) == 0 {
				t.Error("went unseen")
			}
		})
	}
	if got := viewFindings(t, "x.go", []byte(`package x; var a = []string{"-s", "--signoff", "gpg.program"}`)); len(got) != 0 {
		t.Errorf("a spelling the guard does not forbid is reported: %v", got)
	}
}
