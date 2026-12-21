package gitexec

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// A Read form that is in noFilterForms is run without the listing of the configuration, so the
// filter drivers the configuration declares are NOT emptied for it. The claim that makes that safe
// is that the form cannot start one, and these tests are the proof, one form at a time: a work
// tree whose every file is routed through a filter driver (`* filter=x`) and whose index has no
// stat information, so a status has to convert every file (the racy, dirty case), the driver
// declared in every place a driver can be declared, and for each form
//
//   - the raw git command of the form, run on one repository, does not start the sentinel (the
//     form cannot start a filter: a form that does is removed from the table, not skipped), while
//     the raw command that does convert the work tree, run on the same repository afterwards,
//     does (the control: without it a silent sentinel could mean a dead trap or a clean tree);
//   - Run on a second, identical repository leaves the sentinel silent, and so does the Run of a
//     form that still lists (status, archive), which is the other half of the contract.

// noFilterCase is what a test needs to run one form of the table: the Spec, and why the form
// cannot start a filter, which is the sentence a reviewer disagrees with.
type noFilterCase struct {
	spec func(root string) Spec
	why  string
}

func readSpec(sub string, revs []string, opts ...string) func(string) Spec {
	return func(root string) Spec { return Spec{Repo: root, Profile: Read, Sub: sub, Opts: opts, Revs: revs} }
}

// noFilterCases has one row per form of noFilterForms: TestTheTableOfFormsWithoutAListingIsExactlyThis
// fails on a form with no row and on a row with no form.
var noFilterCases = map[string]noFilterCase{
	"rev-parse":        {readSpec("rev-parse", []string{"HEAD"}, "--verify"), "resolves a name through the references and the object database; reads no file of the work tree"},
	"symbolic-ref":     {readSpec("symbolic-ref", []string{"HEAD"}, "--short"), "reads one reference"},
	"for-each-ref":     {readSpec("for-each-ref", []string{"refs/heads/"}, "--format=%(refname)"), "lists references and the objects they name; reads no file of the work tree"},
	"show-ref":         {readSpec("show-ref", nil, "--head"), "lists references"},
	"rev-list":         {readSpec("rev-list", []string{"HEAD"}, "--count"), "walks commits; no diff, no file"},
	"log":              {readSpec("log", []string{"HEAD"}, "-p", "-2"), "draws a diff between two TREES: blobs come from the object database as stored, clean and smudge convert between the work tree and the object database only"},
	"stash list":       {readSpec("stash list", nil, "-p"), "a log of the stash reference, its diffs are between trees"},
	"reflog":           {readSpec("reflog", []string{"refs/stash"}, "--format=%H %gs", "-1"), "displays the log of one reference: a commit, its subject and its reflog selector; no diff, no file"},
	"worktree list":    {readSpec("worktree list", nil), "reads the list of work trees from the git directory"},
	"ls-tree":          {readSpec("ls-tree", []string{"HEAD"}, "-r"), "lists a tree object"},
	"diff-tree":        {readSpec("diff-tree", []string{"HEAD", "HEAD"}, "-r", "--raw", "-z", "--no-renames"), "compares two trees and has no mode that reads the work tree or the index (unlike diff): blobs come from the object database as stored"},
	"check-ref-format": {readSpec("check-ref-format", []string{"main"}, "--branch"), "checks a name against the rules of a reference and, for @{-n}, reads the reflog of HEAD; reads no file of the work tree"},
	"merge-base":       {readSpec("merge-base", []string{"HEAD", "HEAD"}), "walks commits"},
	"config":           {readSpec("config", nil, "--list"), "reads configuration files"},
	"remote":           {readSpec("remote", nil), "lists the remotes of the configuration"},
	"remote get-url":   {readSpec("remote get-url", []string{"origin"}), "reads the URL of one remote of the configuration"},
}

// noFilterExtras are further Specs of a form of the table: the exact ones a read of the view starts,
// when their options differ from the row's (a diff drawn as names and statuses, with the detection of
// renames and copies) and the proof of the row does not already cover them.
var noFilterExtras = map[string][]func(root string) Spec{
	// GG-29b: the local branches HEAD already holds, with the exact options the read of the view starts
	"for-each-ref": {readSpec("for-each-ref", []string{"refs/heads/"}, "--format=%(refname)%00%(objectname)", "--sort=refname",
		"--merged=HEAD", "--count=5001")},
	"log": {readSpec("log", []string{"HEAD"}, "--max-count=1", "--format=", "--diff-merges=first-parent",
		"--name-status", "-z", "-M", "--find-copies", "--root")},
}

// specsOf is the Specs the matrix runs for a form: the row's, then its extras.
func specsOf(sub, root string) []Spec {
	out := []Spec{noFilterCases[sub].spec(root)}
	for _, f := range noFilterExtras[sub] {
		out = append(out, f(root))
	}
	return out
}

func TestTheTableOfFormsWithoutAListingIsExactlyThis(t *testing.T) {
	want := slices.Sorted(maps.Keys(noFilterCases))
	got := slices.Sorted(maps.Keys(noFilterForms))
	if !slices.Equal(got, want) {
		t.Fatalf("noFilterForms = %v\ndeclared with a test row: %v\nAdd a form with a row (what it is, why it cannot start a filter) and the proof of the matrix below, or remove it.", got, want)
	}
	for sub, c := range noFilterCases {
		if c.why == "" {
			t.Errorf("%q: no reason said", sub)
		}
		if _, ok := rules[Read][sub]; !ok {
			t.Errorf("%q is in the table and is no form of the Read profile", sub)
		}
		if c.spec("/x").Profile != Read {
			t.Errorf("%q: only the Read profile may be in the table", sub)
		}
	}
	// the forms that read the work tree, or that were not proved, are not in it
	for _, sub := range []string{"status", "diff", "ls-files", "archive", "cat-file", "describe", "check-attr", "show"} {
		if noFilterForms[sub] {
			t.Errorf("%q must keep the listing", sub)
		}
	}
}

// where a driver is declared
type place string

const (
	inLocal     place = "local"
	inInclude   place = "include"
	inIncludeIf place = "includeIf"
	inGlobal    place = "global"
	inSubmodule place = "submodule"
)

var places = []place{inLocal, inInclude, inIncludeIf, inGlobal, inSubmodule}

// the programs git starts for a driver
var filterKinds = []string{"clean", "smudge", "process"}

// wakes is the raw command that converts the work tree through a driver of this kind, and the
// Spec of the form that still lists and does the same.
func wakes(kind string, root string) (raw []string, spec Spec) {
	if kind == "smudge" {
		return []string{"archive", "--format=tar", "HEAD"},
			Spec{Repo: root, Profile: Read, Sub: "archive", Opts: []string{"--format=tar"}, Revs: []string{"HEAD"}}
	}
	return []string{"status", "--porcelain"},
		Spec{Repo: root, Profile: Read, Sub: "status", Opts: []string{"--porcelain"}}
}

// scene is a repository armed the way one cell of the matrix says, and where to run the control.
type scene struct {
	r      *gitrepo.Repo
	target *gitrepo.Repo // where the driver is declared and the control runs: the submodule, or r
	sent   *gitrepo.Sentinel
}

// build makes one of the two identical repositories. forRun says the Run of the test will use it:
// then the user's global file is the one HOME names (Run drops GIT_CONFIG_GLOBAL), and for the raw
// commands it is the file the harness names.
func build(t *testing.T, kind string, at place, forRun bool) scene {
	t.Helper()
	r := gitrepo.New(t)
	target := r
	if at == inSubmodule {
		r = gitrepo.WithSubmodule(t)
		target = r.Submodules["libs/sub"]
	}
	// what the forms need, written before any driver exists (the harness commits with plumbing)
	r.CommitFile(".gitattributes", "* filter=x\n", "route every file through a driver")
	if at == inSubmodule {
		target.CommitFile(".gitattributes", "* filter=x\n", "route every file of the submodule through a driver")
		target.CommitFile("README.md", "sub readme\n", "a file the driver converts")
	}
	r.Git("update-ref", "--create-reflog", "-m", "a stash", "refs/stash", r.Head())
	r.Git("remote", "add", "origin", "file:///nonexistent/remote.git")
	// the work tree differs from the index, which has no stat information for what the harness
	// committed: git has to convert the file to know
	r.WriteFile("README.md", "edited in the work tree\n")
	if at == inSubmodule {
		target.WriteFile("README.md", "edited inside the submodule\n")
	}

	sent := gitrepo.NewSentinel(t)
	script := sent.Script()
	declare(t, r, target, at, kind, script, forRun)
	return scene{r: r, target: target, sent: sent}
}

// declare writes the driver of the kind where the cell says, pointing at the sentinel.
func declare(t *testing.T, r, target *gitrepo.Repo, at place, kind, script string, forRun bool) {
	t.Helper()
	key := "filter.x." + kind
	switch at {
	case inLocal, inSubmodule:
		target.SetConfig(key, script)
	case inInclude, inIncludeIf:
		file := filepath.Join(t.TempDir(), "included.cfg")
		r.Git("config", "--file", file, key, script)
		if at == inInclude {
			r.AddConfig("include.path", file)
		} else {
			r.AddConfig("includeIf.gitdir:"+filepath.ToSlash(r.GitDir)+".path", file)
		}
	case inGlobal:
		text := "[filter \"x\"]\n\t" + kind + " = " + script + "\n"
		if forRun {
			useGlobalConfig(t, text)
			return
		}
		for _, kv := range r.Env() {
			if path, ok := strings.CutPrefix(kv, "GIT_CONFIG_GLOBAL="); ok {
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatal("the harness names no global configuration file")
	}
}

// The matrix: every form of the table, every kind of driver, every place a driver is declared.
func TestTheFormsWithoutAListingCannotStartAFilter(t *testing.T) {
	forms := slices.Sorted(maps.Keys(noFilterForms))
	for _, kind := range filterKinds {
		for _, at := range places {
			t.Run(kind+"/"+string(at), func(t *testing.T) {
				// the first repository: the raw commands
				raw := build(t, kind, at, false)
				for _, sub := range forms {
					for _, s := range specsOf(sub, raw.r.Root) {
						raw.r.TryWith(raw.r.Env(), callerArgs(s)...) // it may fail: the sentinel is no filter that answers
						if calls := raw.sent.Calls(); len(calls) > 0 {
							t.Errorf("the raw command of %q starts a filter driver, so the form cannot be in noFilterForms (%v)", sub, calls)
						}
						raw.sent.Reset()
					}
				}
				// the control: the command that converts the work tree starts the same sentinel
				ctrl, _ := wakes(kind, raw.r.Root)
				raw.target.TryWith(raw.target.Env(), ctrl...)
				raw.sent.SentinelExists(t)

				// the second one: the same repository, Run
				run := build(t, kind, at, true)
				for _, sub := range forms {
					for _, s := range specsOf(sub, run.r.Root) {
						res, err := Run(context.Background(), s)
						if err != nil {
							t.Errorf("Run(%s %v): %v\n%s", sub, s.Opts, err, res.Stderr)
						}
						if res.Processes != 2 {
							t.Errorf("Run(%s %v) started %d processes, want 2: the check and the command, no listing", sub, s.Opts, res.Processes)
						}
						run.sent.NoSentinel(t)
						run.sent.Reset()
					}
				}
				// a form that still lists stays silent too
				_, listed := wakes(kind, run.r.Root)
				res, err := Run(context.Background(), listed)
				if err != nil {
					t.Fatalf("Run(%s): %v\n%s", listed.Sub, err, res.Stderr)
				}
				if res.Processes != 3 {
					t.Errorf("Run(%s) started %d processes, want 3", listed.Sub, res.Processes)
				}
				run.sent.NoSentinel(t)
			})
		}
	}
}

// A configuration that changes between two Runs of one generation is read again by the Run that
// lists, and the Run that does not list cannot start what it declares: neither starts a program.
func TestAConfigurationChangedBetweenTwoRunsStartsNothing(t *testing.T) {
	for _, kind := range filterKinds {
		for _, at := range []place{inLocal, inInclude, inIncludeIf, inGlobal} {
			t.Run(kind+"/"+string(at), func(t *testing.T) {
				// the repository, with no driver yet; the driver is declared after the first Run
				r := gitrepo.New(t)
				r.CommitFile(".gitattributes", "* filter=x\n", "route every file through a driver")
				r.WriteFile("README.md", "edited in the work tree\n")
				first := Spec{Repo: r.Root, Profile: Read, Sub: "for-each-ref", Opts: []string{"--format=%(refname)"}, Revs: []string{"refs/heads/"}}
				if _, err := Run(context.Background(), first); err != nil {
					t.Fatal(err)
				}

				sent := gitrepo.NewSentinel(t)
				declare(t, r, r, at, kind, sent.Script(), true)
				if at == inGlobal {
					declare(t, r, r, at, kind, sent.Script(), false) // the file the raw control reads
				}
				ctrl, listed := wakes(kind, r.Root)
				for _, s := range []Spec{
					first, // the form that does not list
					noFilterCases["log"].spec(r.Root),
					listed, // the form that lists reads the new driver and empties it
					first,
				} {
					if res, err := Run(context.Background(), s); err != nil {
						t.Fatalf("Run(%s): %v\n%s", s.Sub, err, res.Stderr)
					}
					sent.NoSentinel(t)
				}
				// the control, last, since converting the work tree is what it would otherwise spoil:
				// the driver that was declared after the first Run is a live one
				r.TryWith(r.Env(), ctrl...)
				sent.SentinelExists(t)
			})
		}
	}
}
