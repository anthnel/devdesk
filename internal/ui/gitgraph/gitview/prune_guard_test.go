package gitview

import (
	"go/ast"
	"go/token"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// The static halves of GG-29b (DEVDESK-1006). The prune builds no command of its own: every branch is deleted by deleteOne,
// the function of the deletion of one branch (delete_branch.go, which holds the one `--delete`), called once per frozen
// target from one loop, and the prune's file (prune_branches.go) spells nothing a deletion never does. Where the defaults of
// the remotes are derived (prune_defaults.go) the remote-tracking namespace may be named, to read it; where the lot is
// run (prune_branches.go) it never is, to act on it.

const (
	pruneFile         = "prune_branches.go"
	pruneDefaultsFile = "prune_defaults.go"
)

func TestThePruneNeverForces(t *testing.T) {
	if _, err := os.Stat(pruneFile); err != nil {
		t.Fatalf("the prune is built in %s: %v", pruneFile, err)
	}
	literals := 0
	ast.Inspect(parseFile(t, pruneFile), func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		literals++
		switch {
		case slices.Contains(forbiddenForDelete, s):
			t.Errorf("%s: the literal %q spells what a deletion never does", pruneFile, s)
		case s == "--delete" || s == "branch":
			t.Errorf("%s: the literal %q spells the command of a deletion, which is deleteOne's alone", pruneFile, s)
		case strings.HasPrefix(s, ":") || strings.HasPrefix(s, "+"):
			t.Errorf("%s: the literal %q starts a refspec that deletes or forces", pruneFile, s)
		case strings.Contains(s, "refs/remotes") || strings.Contains(s, "refs/tags"):
			t.Errorf("%s: the literal %q names a namespace the prune never acts on", pruneFile, s)
		}
		return true
	})
	if literals < 5 {
		t.Errorf("the guard saw %d literals in %s: it went blind", literals, pruneFile)
	}
}

// The prune starts git through deleteOne and nothing else: no Spec, no start of git of its own, no `Sub` key, and exactly one
// call of deleteOne, in the loop of runPrune over the frozen targets, one target per call.
func TestThePruneBuildsNoCommandOfItsOwn(t *testing.T) {
	f := parseFile(t, pruneFile)
	calls, inLoop := 0, 0
	var walk func(n ast.Node, fn string, loops int)
	walk = func(n ast.Node, fn string, loops int) {
		ast.Inspect(n, func(c ast.Node) bool {
			switch c := c.(type) {
			case *ast.FuncDecl:
				if c != n {
					walk(c.Body, c.Name.Name, 0)
					return false
				}
			case *ast.ForStmt:
				walk(c.Body, fn, loops+1)
				return false
			case *ast.RangeStmt:
				walk(c.Body, fn, loops+1)
				return false
			case *ast.CompositeLit:
				if sel, ok := c.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Spec" {
					t.Errorf("%s: %s builds a Spec: the prune builds no command", pruneFile, fn)
				}
			case *ast.KeyValueExpr:
				if key, ok := c.Key.(*ast.Ident); ok && (key.Name == "Sub" || key.Name == "Profile" || key.Name == "Opts") {
					t.Errorf("%s: %s sets %s of a command", pruneFile, fn, key.Name)
				}
			case *ast.CallExpr:
				name := ""
				switch fun := c.Fun.(type) {
				case *ast.Ident:
					name = fun.Name
				case *ast.SelectorExpr:
					name = fun.Sel.Name
				}
				switch name {
				case "Run", "deleteRun", "runDelete", "Clone", "Locate":
					t.Errorf("%s: %s calls %s: git is started by deleteOne alone", pruneFile, fn, name)
				case "deleteOne":
					calls++
					if loops > 0 && fn == "runPrune" {
						inLoop++
					}
				}
			}
			return true
		})
	}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
			walk(fd.Body, fd.Name.Name, 0)
		}
	}
	if calls != 1 || inLoop != 1 {
		t.Errorf("deleteOne is called %d times, %d of them in a loop of runPrune: want exactly one call, in the loop", calls, inLoop)
	}
}

// The judge of the lot is the prune's own: the file hands deleteOne gitgraph.JudgePrune and never the judge of D, whose
// notice for a branch that was never pushed would let one go.
func TestThePruneJudgesWithJudgePrune(t *testing.T) {
	var judges []string
	ast.Inspect(parseFile(t, pruneFile), func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "gitgraph" && strings.HasPrefix(sel.Sel.Name, "Judge") {
				judges = append(judges, sel.Sel.Name)
			}
		}
		return true
	})
	if !slices.Contains(judges, "JudgePrune") || slices.Contains(judges, "JudgeDelete") {
		t.Errorf("%s names the judges %v: want JudgePrune and never JudgeDelete", pruneFile, judges)
	}
}

// The prune acts on no remote branch: nothing in it pushes, fetches or names the remote-tracking namespace to act on (the
// guard of the deletion, TestNoDeletionOfARemoteBranchIsSpelledAnywhere, scans every file and so this one too), and the file
// that reads the defaults of the remotes never starts a command either.
func TestThePruneActsOnNoRemoteBranchAndTheDefaultsStartNothing(t *testing.T) {
	seen := map[string]bool{}
	for _, name := range nonTestFiles(t) {
		seen[name] = true
	}
	for _, name := range []string{pruneFile, pruneDefaultsFile} {
		if !seen[name] {
			t.Errorf("%s does not exist: the guards went blind", name)
		}
	}
	ast.Inspect(parseFile(t, pruneDefaultsFile), func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.KeyValueExpr:
			if key, ok := n.Key.(*ast.Ident); ok && (key.Name == "Sub" || key.Name == "Profile") {
				t.Errorf("%s sets %s of a command: the defaults are read from memory", pruneDefaultsFile, key.Name)
			}
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && (id.Name == "gitread" || id.Name == "gitexec") && sel.Sel.Name != "Ref" {
					t.Errorf("%s calls %s.%s: the defaults cost no process", pruneDefaultsFile, id.Name, sel.Sel.Name)
				}
			}
		}
		return true
	})
}

// The help says it (Rule 114): P, what it prunes, what it keeps and why, that nothing is forced, how to answer and leave.
func TestTheHelpDescribesThePruneOfMergedBranches(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	c := m.GetHelpContent()
	var body string
	for _, s := range c.Sections {
		if s.Title == "Pruning merged branches" {
			body = s.Body
		}
	}
	if body == "" {
		t.Fatal("the help has no section `Pruning merged branches`")
	}
	for _, want := range []string{"P", "Branches", "merged", "never forced", "not pushed", "default", "checked out", "enter", "esc", "Cancel", "interrupted", "log"} {
		if !strings.Contains(body, want) {
			t.Errorf("the section does not mention %q:\n%s", want, body)
		}
	}
	if text := helpText(c); strings.Contains(text, "Prune is not available yet") || strings.Contains(text, "prune merged branches is not available") {
		t.Error("the help still says pruning is not available")
	}
	// the key is cited in the bindings with its action, and the greyed reason of the other levels is in the help
	found := false
	for _, kb := range c.KeyBindings {
		if kb.Key == keymap.Prune {
			found = true
		}
	}
	if !found && !strings.Contains(helpText(c), keymap.GitReasonOnlyBranchesPrunes) {
		t.Error("the help names neither P nor the reason it is greyed elsewhere")
	}
}

// The user page quotes what the view says when a prune is asked, refused and done.
func TestTheGitViewPageQuotesTheSentencesOfThePrune(t *testing.T) {
	page := readDoc(t, docsPage)
	for _, sentence := range []string{
		"## Pruning merged branches",
		gitgraph.ReasonBranchPruneNothing.Text,
		gitgraph.BranchPruneNothingKept(2).Text,
		gitgraph.ReasonBranchPruneDefaultUnknown.Text,
		keymap.GitReasonOnlyBranchesPrunes,
		"Deleted 3 branches",
		"Deleted 2 of 5 branches — 1 could not be deleted (checked out elsewhere), 1 skipped (tip moved), 1 already gone",
		"3 branches could not be deleted (not merged)",
		"2 not pushed branches kept",
		"1 with their upstream gone",
		"3 kept (current, default or checked out elsewhere)",
		"and 30 more merged branches are left for another P",
		"Each one is deleted only if it is still merged and has not moved; never forced. Their tips are written to the log.",
		"Pruning branches can't be interrupted once started",
	} {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
}
