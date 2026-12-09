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

	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// The static halves of GG-29 (DEVDESK-931). The deletion of a branch is built in ONE file, delete_branch.go, as one
// Spec, `Sub: "branch"` with the options `--delete` and nothing else and the name as the only revision, run through
// the one seam deleteRun. Nothing in it forces (the executor's check is the other half: internal/gitexec, TestADeletionIsOneShapeOnly).

const deleteFile = "delete_branch.go"

// forbiddenForDelete is what a deletion of a branch never spells: the forced forms, the forms that reach another
// reference than a local branch, the other commands that could do its work, a refspec that deletes by pushing (an
// empty source: `:x`) or forces (`+x`), and the option that would hide the line the result is read from.
var forbiddenForDelete = []string{"-D", "-d", "--force", "-f", "-r", "--remotes", "-a", "--all", "--list", "--quiet", "-q", "--merged", "--no-merged",
	"--format", "--track", "--no-track", "--set-upstream-to", "--unset-upstream", "--move", "-m", "-M", "--copy", "-c", "-C",
	"push", "update-ref", "symbolic-ref", "checkout", "restore", "reset", "remote", "tag", "prune"}

func nonTestFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		if !strings.HasSuffix(f, "_test.go") {
			out = append(out, f)
		}
	}
	return out
}

func parseFile(t *testing.T, name string) *ast.File {
	t.Helper()
	src, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestTheBranchDeletionNeverForces(t *testing.T) {
	if _, err := os.Stat(deleteFile); err != nil {
		t.Fatalf("the deletion of a branch is built in %s: %v", deleteFile, err)
	}
	delete, builds := 0, 0
	for _, name := range nonTestFiles(t) {
		ast.Inspect(parseFile(t, name), func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.KeyValueExpr:
				// the command is a Spec: `Sub: "branch"` is built here, in the creation's file and in the one of the upstream
				// setting (GG-30)
				if key, ok := n.Key.(*ast.Ident); ok && key.Name == "Sub" {
					if lit, ok := n.Value.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if s, _ := strconv.Unquote(lit.Value); s == "branch" {
							builds++
							if name != deleteFile && name != "branch_create.go" && name != "track_branch.go" {
								t.Errorf("%s: a `branch` command is built outside the files of the creation, the deletion and the upstream", name)
							}
						}
					}
				}
			case *ast.BasicLit:
				if n.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(n.Value)
				if err != nil {
					return true
				}
				if name == deleteFile {
					if slices.Contains(forbiddenForDelete, s) {
						t.Errorf("%s: the literal %q spells what a deletion never does", deleteFile, s)
					}
					if strings.HasPrefix(s, ":") || strings.HasPrefix(s, "+") {
						t.Errorf("%s: the literal %q starts a refspec that deletes or forces", deleteFile, s)
					}
					if s == "--delete" {
						delete++
					}
				}
			}
			return true
		})
	}
	if builds != 3 {
		t.Errorf("%d places spell the `branch` subcommand, want the creation's, the deletion's and the upstream's", builds)
	}
	if delete != 1 {
		t.Errorf("%s spells --delete %d times, want exactly once: one command, one option", deleteFile, delete)
	}
}

// The deletion's Spec holds one option and one revision: the composite literal of its options is `[]string{"--delete"}`.
func TestTheDeletionSpecHoldsOneOptionAndTheNameOnly(t *testing.T) {
	f := parseFile(t, deleteFile)
	seen := false
	ast.Inspect(f, func(n ast.Node) bool {
		cl, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		for _, e := range cl.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			switch key.Name {
			case "Opts":
				seen = true
				opts, ok := kv.Value.(*ast.CompositeLit)
				if !ok || len(opts.Elts) != 1 {
					t.Errorf("%s: the options of the deletion are not the one literal `--delete`", deleteFile)
				}
			case "Paths", "Stdin", "Token", "TokenOrigin":
				t.Errorf("%s: the Spec of a deletion sets %s", deleteFile, key.Name)
			case "Revs":
				if revs, ok := kv.Value.(*ast.CompositeLit); !ok || len(revs.Elts) != 1 {
					t.Errorf("%s: the revisions of the deletion are not the one name", deleteFile)
				}
			}
		}
		return true
	})
	if !seen {
		t.Errorf("%s builds no Spec with Opts: the guard went blind", deleteFile)
	}
}

// Criterion 5, a remote branch is never deleted: no file of the view builds a push but push.go, nothing of the view starts a
// command of the `Network` profile but the fetch and the push of F and Z, a refspec is built only in push.go (from
// `refs/heads/<a>:refs/heads/<b>`, whose source is never empty), and the literal that would delete one, a colon first, is
// spelled nowhere. The cell of the table greys D on a remote branch, which is the key's half (TestDOnARemoteBranchOrATag...).
func TestNoDeletionOfARemoteBranchIsSpelledAnywhere(t *testing.T) {
	seen := 0
	for _, name := range nonTestFiles(t) {
		ast.Inspect(parseFile(t, name), func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.KeyValueExpr:
				if key, ok := n.Key.(*ast.Ident); ok && key.Name == "Sub" {
					if lit, ok := n.Value.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						s, _ := strconv.Unquote(lit.Value)
						seen++
						if s == "push" && name != "push.go" {
							t.Errorf("%s: a push is built outside push.go", name)
						}
					}
				}
			case *ast.BasicLit:
				if n.Kind != token.STRING {
					return true
				}
				if s, err := strconv.Unquote(n.Value); err == nil && strings.HasPrefix(s, ":") && len(s) > 1 && !strings.HasPrefix(s, "::") &&
					name != "text.go" && !strings.ContainsAny(s[1:2], " ") {
					t.Errorf("%s: the literal %q starts with a colon: a refspec with no source deletes the branch it names", name, s)
				}
			}
			return true
		})
	}
	if seen < 3 {
		t.Errorf("the guard saw %d commands: it went blind", seen)
	}
	// the deletion never names the remote-tracking namespace to act on it
	delFile := parseFile(t, deleteFile)
	ast.Inspect(delFile, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if s, _ := strconv.Unquote(lit.Value); strings.Contains(s, "refs/remotes") {
				t.Errorf("%s: the literal %q names the remote-tracking namespace", deleteFile, s)
			}
		}
		return true
	})
}

// The key table says what the story says, and the declaration of the action is the one command.
func TestDeletingABranchDeclaresTheBranchCommandAndTouchesNoFile(t *testing.T) {
	runs, ok := gitgraph.ActionRuns(keymap.ActDeleteBranch)
	if !ok || len(runs) != 1 || runs[0].Sub != "branch" {
		t.Errorf("runs = %+v", runs)
	}
	if gitgraph.TouchesFiles(keymap.ActDeleteBranch) {
		t.Error("deleting a branch is gated by the table: it converts no file")
	}
}

// The help says it (Rule 114): D, what it deletes, what it refuses, that nothing is forced, how to leave.
func TestTheHelpDescribesTheDeletionOfABranch(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	c := m.GetHelpContent()
	var body string
	for _, s := range c.Sections {
		if s.Title == "Deleting a branch" {
			body = s.Body
		}
	}
	if body == "" {
		t.Fatal("the help has no section `Deleting a branch`")
	}
	for _, want := range []string{"D", "Branches", "merged", "never forced", "enter", "esc", "Cancel"} {
		if !strings.Contains(body, want) {
			t.Errorf("the section does not mention %q:\n%s", want, body)
		}
	}
	if text := helpText(c); strings.Contains(text, "Delete branch is not available yet") {
		t.Error("the help still says deleting a branch is not available")
	}
}

// The user page quotes what the view says when a branch is deleted or refused.
func TestTheGitViewPageQuotesTheSentencesOfTheDeletionOfABranch(t *testing.T) {
	page := readDoc(t, docsPage)
	for _, sentence := range []string{
		"## Deleting a branch",
		gitgraph.ReasonBranchDeleteCurrent.Text,
		gitgraph.BranchNotMerged("feat", 3, false, "main").Text,
		gitgraph.BranchNotInUpstream("feat", 2, "origin/feat").Text,
		gitgraph.BranchUnpushed("feat").Text,
		gitgraph.BranchUpstreamGone("feat").Text,
		gitgraph.ReasonBranchDeleteNameUnsafe.Text,
		gitgraph.BranchDeleteUnmerged("feat").Text,
		gitgraph.BranchNotDeleted("feat").Text,
		"Deleted feat (was 1a2b3c4d) — N creates it back",
		"Deleting a branch can't be interrupted once started",
	} {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
}
