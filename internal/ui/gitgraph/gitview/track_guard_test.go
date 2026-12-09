package gitview

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// The static half of "a tracking never forces and never uses the command the design rejected" (GG-30, D239). The
// source of track_branch.go holds no spelling of an option that forces, creates by another way, tracks by creating,
// unsets, detaches or guesses, nor the subcommands that would do other work; the one spelling of `--set-upstream-to=` is
// the second command, and the `branch` subcommand that starts it is built in this file alone (the creation's is
// branch_create.go's, the deletion's delete_branch.go's). The executor's half is the closed shape of the upstream
// setting (internal/gitexec, branch_test.go) and the refusal of `--track` by `switch` (switch_test.go of gitexec).
func TestTheTrackNeverForces(t *testing.T) {
	forbidden := []string{"-f", "--force", "-C", "-c", "--create", "--force-create", "--guess", "--track", "-t", "--no-track", "--unset-upstream",
		"--orphan", "--detach", "-d", "-D", "--delete", "--copy", "--move", "-M", "-m", "--recurse-submodules", "--set-upstream"}
	const file = "track_branch.go"
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("the tracking of a remote branch is built in %s: %v", file, err)
	}
	f, err := parser.ParseFile(token.NewFileSet(), file, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	upstreamTo, subBranch := 0, 0
	ast.Inspect(f, func(n ast.Node) bool {
		if kv, ok := n.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Sub" {
				if lit, ok := kv.Value.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					s, _ := strconv.Unquote(lit.Value)
					switch s {
					case "branch":
						subBranch++
					default:
						t.Errorf("%s builds the subcommand %q: only the upstream setting is built here", file, s)
					}
				}
			}
			return true
		}
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		if slices.Contains(forbidden, s) {
			t.Errorf("%s: the literal %q spells what a tracking never does", file, s)
		}
		if s == "checkout" || s == "switch" || s == "restore" || s == "reset" {
			t.Errorf("%s: the subcommand %q is not what a tracking builds (the switch is switch.go's)", file, s)
		}
		if strings.HasPrefix(s, "--set-upstream-to") {
			upstreamTo++
			if s != "--set-upstream-to=" {
				t.Errorf("%s: %q: the value is glued to the option as `--set-upstream-to=` followed by the reference of the line", file, s)
			}
		}
		if strings.HasPrefix(s, "+") {
			t.Errorf("%s: the literal %q starts with the sign that forces", file, s)
		}
		return true
	})
	if upstreamTo != 1 || subBranch != 1 {
		t.Errorf("%s spells `--set-upstream-to=` %d times and builds `branch` %d times, want once each", file, upstreamTo, subBranch)
	}
}

// No file of the package but track_branch.go spells the option of the upstream setting: the creation's file keeps
// `--no-track` and never sets an upstream, and nothing else sets one.
func TestOnlyTheTrackSetsAnUpstream(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range files {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, _ := strconv.Unquote(lit.Value)
			seen++
			if strings.HasPrefix(s, "--set-upstream") && name != "track_branch.go" {
				t.Errorf("%s: the literal %q sets an upstream outside track_branch.go", name, s)
			}
			return true
		})
	}
	if seen < 100 {
		t.Errorf("the guard saw %d string literals: it went blind", seen)
	}
}

// The page of the user quotes what the view says when a remote branch is tracked or refused, and what it leaves (the
// example names are short: the footer cuts a long pair of names).
func TestTheGitViewPageQuotesTheSentencesOfATrack(t *testing.T) {
	page := readDoc(t, docsPage)
	for _, sentence := range []string{
		"## Tracking a remote branch",
		gitgraph.LocalBranchExists("feat").Text,
		gitgraph.RemoteNotTrackable("origin/HEAD", gitgraph.WhyTrackSymbolic).Text,
		gitgraph.RemoteNotTrackable("origin/feat", gitgraph.WhyTrackSeveral).Text,
		gitgraph.RemoteNotTrackable("origin/feat", gitgraph.WhyTrackNoRemote).Text,
		gitgraph.RemoteNotTrackable("origin/feat", gitgraph.WhyTrackExcludes).Text,
		gitgraph.CreatedNotTracked("feat", "origin/feat").Text,
		gitgraph.BranchTrackedAndSwitched("feat", "origin/feat"),
		"Track origin/feat as feat and switch to it?",
		noteUninterruptible,
	} {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
}
