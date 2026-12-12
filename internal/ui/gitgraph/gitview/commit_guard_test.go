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

// The static halves of "a commit of the view never skips a hook, never amends, never widens and never takes its message
// from anywhere but the field" (GG-32, D242). The executor's half is the closed shape of the `commit` form
// (internal/gitexec, commit_test.go); this is the source of the code that builds the command.

// forbiddenInTheCommit are the words of git's own commit options that would skip a hook or a check, change what is
// committed, take the message or the author from somewhere else, or sign, and the settings and variables a hook runner
// reads to be switched off.
var forbiddenInTheCommit = []string{
	"--no-verify", "-n", "--no-post-rewrite", "--amend", "--fixup", "--squash", "--reuse-message", "-C", "--reedit-message", "-c",
	"--allow-empty", "--allow-empty-message", "-a", "--all", "--include", "-i", "--only", "-o", "--patch", "-p", "--interactive",
	"--message", "-m", "--file", "-F", "--edit", "-e", "--no-edit", "--template", "-t", "--author", "--date", "--trailer", "--signoff", "-s",
	"--gpg-sign", "-S", "--no-gpg-sign", "--cleanup", "--pathspec-from-file", "--reset-author", "--status", "--no-status", "--dry-run",
	"core.hooksPath", "core.hookspath", "HUSKY", "HUSKY_SKIP_HOOKS", "SKIP", "PRE_COMMIT_ALLOW_NO_CONFIG", "GIT_EDITOR", "GIT_AUTHOR_NAME",
	"GIT_COMMITTER_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL",
}

// forbiddenSubstrings are spellings that may be composed into a longer literal.
var forbiddenSubstrings = []string{"--no-verify", "core.hooksPath", "core.hookspath", "HUSKY", "--amend", "--allow-empty", "--message=", "--file=", "-c core."}

func TestTheCommitNeverBypassesTheHooksOrSkipsAnyCheck(t *testing.T) {
	seen := map[string]bool{}
	files := 0
	for _, file := range []string{"commit.go", "commit_form.go"} {
		src, err := os.ReadFile(file)
		if err != nil {
			if file == "commit.go" {
				t.Fatalf("the commit is built in %s: %v", file, err)
			}
			continue
		}
		files++
		f, err := parser.ParseFile(token.NewFileSet(), file, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.KeyValueExpr:
				key, ok := x.Key.(*ast.Ident)
				if !ok {
					return true
				}
				switch key.Name {
				case "Sub":
					if lit, ok := x.Value.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						s, _ := strconv.Unquote(lit.Value)
						seen["Sub:"+s] = true
						if s != "commit" {
							t.Errorf("%s builds the subcommand %q: only commit is built here", file, s)
						}
					}
				case "Stdin", "Paths", "Revs":
					t.Errorf("%s sets %s of the Spec: a commit takes no input, no path and no revision (the message is a datum)", file, key.Name)
				case "Message":
					seen["Message"] = true
				case "Opts":
					lit, ok := x.Value.(*ast.CompositeLit)
					if !ok {
						t.Errorf("%s: the options of the commit are not a list literal: nothing can say what they hold", file)
						return true
					}
					for _, e := range lit.Elts {
						b, ok := e.(*ast.BasicLit)
						if !ok || b.Kind != token.STRING {
							t.Errorf("%s: an option of the commit is not a literal", file)
							continue
						}
						if s, _ := strconv.Unquote(b.Value); s != "--quiet" {
							t.Errorf("%s: the option %q: --quiet is the one the view may give", file, s)
						}
					}
				}
			case *ast.SelectorExpr:
				if id, ok := x.X.(*ast.Ident); ok && id.Name == "os" && (x.Sel.Name == "Setenv" || x.Sel.Name == "Environ" || x.Sel.Name == "Unsetenv") {
					t.Errorf("%s touches the environment of the process (os.%s): the commit changes none", file, x.Sel.Name)
				}
			case *ast.ImportSpec:
				if p, _ := strconv.Unquote(x.Path.Value); p == "os/exec" {
					t.Errorf("%s imports os/exec: git is started by the executor", file)
				}
			case *ast.BasicLit:
				if x.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(x.Value)
				if err != nil {
					return true
				}
				if slices.Contains(forbiddenInTheCommit, s) {
					t.Errorf("%s: the literal %q spells what a commit of the view never does", file, s)
				}
				for _, sub := range forbiddenSubstrings {
					if strings.Contains(s, sub) {
						t.Errorf("%s: the literal %q holds %q", file, s, sub)
					}
				}
			}
			return true
		})
	}
	if files == 0 {
		t.Fatal("no file of the commit was read")
	}
	if !seen["Sub:commit"] || !seen["Message"] {
		t.Errorf("the guard saw no `Sub: \"commit\"` (%v) or no `Message:` (%v): it went blind, or the form is built elsewhere", seen["Sub:commit"], seen["Message"])
	}
}

// The Commit profile is named in one file of the view, the one that builds the command: the other writes are WriteLocal or
// Network, and a profile that lets hooks run is not reached from a file that is about something else.
func TestOnlyTheCommitUsesTheCommitProfile(t *testing.T) {
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	inCommit := 0
	for _, file := range names {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "gitexec" && sel.Sel.Name == "Commit" {
				if file != "commit.go" {
					t.Errorf("%s names gitexec.Commit: only commit.go builds a commit", file)
				}
				inCommit++
			}
			return true
		})
	}
	if inCommit == 0 {
		t.Error("no file names gitexec.Commit: the guard went blind, or the commit is built elsewhere")
	}
}
