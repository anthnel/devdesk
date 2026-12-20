package gitview

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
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

	// GG-33a: the hooks of the repository RUN, so no source that builds, judges or words the commit may spell a way to skip
	// one, from the key to the environment of the child
	t.Run("every source of the commit spells no way to skip a hook", func(t *testing.T) {
		kinds := map[string]int{}
		files := 0
		for _, set := range commitSourceSets {
			names := set.files(t)
			if len(names) < set.atLeast {
				t.Errorf("%s: %d file(s) read, want at least %d: the guard went blind, or a file was renamed (%v)", set.pattern, len(names), set.atLeast, names)
			}
			for _, name := range names {
				src, err := os.ReadFile(name)
				if err != nil {
					t.Fatal(err)
				}
				files++
				found, used := hookSkipFindings(name, src)
				for _, f := range found {
					t.Error(f)
				}
				for _, kind := range used {
					kinds[kind]++
					if want := allowedUse[kind]; filepath.Base(name) != want {
						t.Errorf("%s: the exception %q is allowed in %s alone", name, kind, want)
					}
				}
			}
		}
		if files < 8 {
			t.Errorf("%d files read: the guard went blind", files)
		}
		// an exception that is no longer there is a guarantee that is gone: the machine's HUSKY=0 or SKIP=... would skip the
		// hooks of the repository and the commit would look checked
		for kind, want := range map[string]int{useHookSkipTable: hookSkipTableSize, useGitHint: gitHintWordings} {
			if kinds[kind] != want {
				t.Errorf("the exception %q was seen %d time(s), want %d", kind, kinds[kind], want)
			}
		}
	})
}

// commitSourceSet is a glob of the sources of the commit and how many files it must find.
type commitSourceSet struct {
	pattern string
	atLeast int
}

func (s commitSourceSet) files(t *testing.T) []string {
	t.Helper()
	all, err := filepath.Glob(s.pattern)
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

// commitSourceSets are the sources of a commit: the view (the key, the field, the hooks, what they did), the pure decisions
// and sentences, the command the executor builds, and the environment it hands the child (the one place the executor
// touches a variable a hook runner reads).
var commitSourceSets = []commitSourceSet{
	{"commit*.go", 3},
	{"hook*.go", 1},
	{"../commit*.go", 2},
	{"../hook*.go", 0},
	{"../../../gitexec/commit.go", 1},
	{"../../../gitexec/env.go", 1},
}

// The two exceptions, each in one file: the executor DROPS from the environment of a commit the variables that make a hook
// framework skip itself, from ONE named table (env.go, hookSkipVariables, names only, never a value), and the decisions
// recognise the two lines git prints for a hook it skipped.
const (
	useHookSkipTable = "the table of the variables a commit does not pass on"
	useGitHint       = "the hint git prints for a hook that is not executable"
)

var allowedUse = map[string]string{useHookSkipTable: "env.go", useGitHint: "commit_hooks.go"}

// hookSkipTableName is the one table, in env.go, whose elements may spell the names of the variables to drop; hookSkipTableSize
// is how many the guard expects to see (the executor's own test holds the exact list).
const (
	hookSkipTableName = "hookSkipVariables"
	hookSkipTableSize = 7
)

// gitHintWordings is how many wordings of git's advice line commit_hooks.go spells: 2.47.3 and 2.56.1 (measured).
const gitHintWordings = 2

// hookSkipName is the shape of an element of the table: a name in capitals, never `NAME=value` (a value set is the thing the
// guard forbids).
var hookSkipName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// skipWords are the spellings, lower-cased, that mean "do not run the hook" or "do not check": a literal that holds one is
// reported. A bare `-n` and a bare `SKIP` are caught by equality, since `-n` and `skip` are common inside longer words.
var (
	skipSubstrings = []string{"--no-verify", "hookspath", "husky", "skip=", "advice.ignoredhook", "no-post-rewrite", "pre_commit_allow_no_config", "git_skip", "lefthook", "skip_simple_git_hooks", "overcommit_disable"}
	skipExact      = []string{"-n", "skip"}
)

// hookSkipFindings reads one Go source and returns the string literals that spell a way to skip a hook (or the checks that
// come with it), and the exceptions it met. The rules:
//   - a literal that holds --no-verify, core.hooksPath (any case), HUSKY (any case), SKIP=, advice.ignoredHook, the
//     --no-post-rewrite flag or the variable of the pre-commit framework, or is exactly -n or SKIP, is reported;
//   - so is a literal that holds both `hook.` and `.enabled` (hook.<name>.enabled=false switches a hook off);
//   - EXCEPT, each in the file allowedUse names: (1) the string literals that are the elements of the table
//     `var hookSkipVariables = [...]string{...}`, each a bare name in capitals (never `NAME=value`): the list of the variables
//     the environment of a commit DROPS; in env.go the way that table is used is held too (skipsHooks is exactly
//     `p == Commit && slices.Contains(hookSkipVariables[:], upper)` and environment skips on it with an `if` whose whole body is
//     `continue`), so a removal turned into a value, kept for another profile or left in the environment is reported;
//     (2) advice.ignoredHook inside a literal that starts with `hint: `, which is git's own sentence being recognised, not a
//     setting being given.
//
// Limits: a word split over two literals ("HUS" + "KY") and a word built at run time are not seen; comments are not scanned.
func hookSkipFindings(name string, src []byte) (findings, used []string) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		return []string{name + ": " + err.Error()}, nil
	}
	table := hookSkipTableOf(f)
	if filepath.Base(name) == "env.go" {
		findings = append(findings, hookSkipUseFindings(fset, f, name)...)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		lower := strings.ToLower(s)
		at := fset.Position(lit.Pos())
		var spelled []string
		for _, w := range skipSubstrings {
			if strings.Contains(lower, w) {
				spelled = append(spelled, w)
			}
		}
		if slices.Contains(skipExact, lower) || (s == "-n") {
			spelled = append(spelled, "exactly "+strconv.Quote(s))
		}
		if strings.Contains(lower, "hook.") && strings.Contains(lower, ".enabled") {
			spelled = append(spelled, "hook.<name>.enabled")
		}
		if len(spelled) == 0 {
			return true
		}
		// the exceptions: each one explains the whole literal, so a literal that holds anything else is reported
		if table[lit] && hookSkipName.MatchString(s) {
			used = append(used, useHookSkipTable)
			return true
		}
		if strings.HasPrefix(s, "hint: ") && len(spelled) == 1 && spelled[0] == "advice.ignoredhook" {
			used = append(used, useGitHint)
			return true
		}
		findings = append(findings, fmt.Sprintf("%s: the literal %q spells a way to skip a hook (%s)", at, s, strings.Join(spelled, ", ")))
		return true
	})
	return findings, used
}

// hookSkipTableOf returns the elements of `var hookSkipVariables = [...]string{...}` that are string literals.
func hookSkipTableOf(f *ast.File) map[*ast.BasicLit]bool {
	out := map[*ast.BasicLit]bool{}
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		for _, sp := range gd.Specs {
			vs, ok := sp.(*ast.ValueSpec)
			if !ok || len(vs.Names) != 1 || vs.Names[0].Name != hookSkipTableName || len(vs.Values) != 1 {
				continue
			}
			lit, ok := vs.Values[0].(*ast.CompositeLit)
			if !ok {
				continue
			}
			for _, e := range lit.Elts {
				if b, ok := e.(*ast.BasicLit); ok && b.Kind == token.STRING {
					out[b] = true
				}
			}
		}
	}
	return out
}

// exprText is the source form of an expression.
func exprText(fset *token.FileSet, e ast.Node) string {
	var b strings.Builder
	_ = printer.Fprint(&b, fset, e)
	return b.String()
}

// hookSkipUseFindings holds the use of the table in env.go: the predicate is Commit-only and the loop of the environment
// skips on it, in an `if` whose whole body is `continue`.
func hookSkipUseFindings(fset *token.FileSet, f *ast.File, name string) []string {
	const wantPredicate = "p == Commit && slices.Contains(hookSkipVariables[:], upper)"
	var out []string
	sawPredicate, sawSkip := false, false
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		switch fd.Name.Name {
		case "skipsHooks":
			sawPredicate = true
			ret, ok := ast.Node(nil), false
			if fd.Body != nil && len(fd.Body.List) == 1 {
				if r, isRet := fd.Body.List[0].(*ast.ReturnStmt); isRet && len(r.Results) == 1 {
					ret, ok = r.Results[0], true
				}
			}
			if !ok || exprText(fset, ret) != wantPredicate {
				out = append(out, name+": skipsHooks is not exactly `return "+wantPredicate+"`: the variables are dropped for the Commit profile alone")
			}
		case "environment":
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				ifs, ok := n.(*ast.IfStmt)
				if !ok || !strings.Contains(exprText(fset, ifs.Cond), "skipsHooks(p, upper)") {
					return true
				}
				if len(ifs.Body.List) == 1 {
					if b, ok := ifs.Body.List[0].(*ast.BranchStmt); ok && b.Tok == token.CONTINUE && b.Label == nil {
						sawSkip = true
					}
				}
				return true
			})
		}
	}
	if !sawPredicate {
		out = append(out, name+": no skipsHooks: the removal of the variables that skip a hook is gone or moved")
	}
	if !sawSkip {
		out = append(out, name+": environment does not `continue` on skipsHooks(p, upper): a variable that skips a hook is passed on")
	}
	return out
}

// The detector is not blind: a synthetic source holding each spelling is reported, the two exceptions pass only in their
// exact form, and a lookalike of either is reported. Without this a guard that reads nothing would be as green as one that
// reads everything.
func TestTheHookSkipGuardSeesWhatItForbids(t *testing.T) {
	forbidden := map[string]string{
		"no-verify":               `package x; var a = []string{"commit", "--no-verify"}`,
		"no-verify in a sentence": `package x; var a = "git commit --no-verify -q"`,
		"-n":                      `package x; var a = []string{"-n"}`,
		"hooksPath":               `package x; var a = "core.hooksPath"`,
		"hookspath lower case":    `package x; var a = "-c core.hookspath=/dev/null"`,
		"hooksPath split":         `package x; var a = "core." + "hooksPath"`,
		"HUSKY":                   `package x; var a = "HUSKY"`,
		"HUSKY set":               `package x; var a = "HUSKY=0"`,
		"HUSKY_SKIP_HOOKS":        `package x; var a = "HUSKY_SKIP_HOOKS=1"`,
		"hook enabled":            `package x; var a = "hook.pre-commit.enabled=false"`,
		"advice setting":          `package x; var a = "advice.ignoredHook=false"`,
		"SKIP=":                   `package x; var a = "SKIP=pre-commit"`,
		"SKIP":                    `package x; var a = "SKIP"`,
		"post-rewrite":            `package x; var a = "--no-post-rewrite"`,
		"pre-commit framework":    `package x; var a = "PRE_COMMIT_ALLOW_NO_CONFIG"`,
		"husky compared by hand": `package x
func f(p Profile, upper string) { if p == Commit && upper == "HUSKY" { continue } }`,
		"a skip variable compared by hand": `package x
func f(p Profile, upper string) { if p == Commit && upper == "LEFTHOOK" { continue } }`,
		"the table under another name": `package x
var skipNames = [...]string{"HUSKY", "SKIP"}`,
		"a value set in the table": `package x
var hookSkipVariables = [...]string{"HUSKY", "SKIP=pre-commit"}`,
		"a lower case name in the table": `package x
var hookSkipVariables = [...]string{"husky"}`,
		"a table that is not a list of names": `package x
var hookSkipVariables = map[string]string{"HUSKY": "0"}`,
		"a skip word in a list passed to the child": `package x
func f() []string { return []string{"HUSKY_SKIP_HOOKS"} }`,
		"hint that also sets": `package x; var a = "hint: advice.ignoredHook false HUSKY=0"`,
		"hint prefix missing": `package x; var a = "You can disable this warning with git config advice.ignoredHook false"`,
	}
	for name, src := range forbidden {
		t.Run(name, func(t *testing.T) {
			found, used := hookSkipFindings("synthetic.go", []byte(src))
			if len(found) == 0 {
				t.Errorf("a source that spells the forbidden word went unseen (exceptions used: %v)", used)
			}
		})
	}

	allowed := map[string]struct{ src, kind string }{
		"the table of the names": {`package x
var hookSkipVariables = [...]string{"SKIP"}`, useHookSkipTable},
		"the hint of git": {"package x\nconst a = \"hint: You can disable this warning with `git config advice.ignoredHook false`.\"", useGitHint},
	}
	for name, c := range allowed {
		t.Run(name, func(t *testing.T) {
			found, used := hookSkipFindings("synthetic.go", []byte(c.src))
			if len(found) != 0 || !slices.Equal(used, []string{c.kind}) {
				t.Errorf("findings %v, exceptions %v, want none and [%s]", found, used, c.kind)
			}
		})
	}

	if found, used := hookSkipFindings("clean.go", []byte(`package x; var a = []string{"commit", "--quiet", "-q", "a skipped hook", "nothing"}`)); len(found) != 0 || len(used) != 0 {
		t.Errorf("a source that spells none was reported: %v %v", found, used)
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

// ── No key skips the hooks (GG-33a) ─────────────────────────────────────────────────────────────────────────

// skipsTheHooksInWords reads a sentence of the key table (an action, what a key means, when it is greyed) for a promise to run
// a commit without its hooks. The verb comes first: "the hooks git skipped" is a fact about a commit, not a key.
var skipsTheHooksInWords = regexp.MustCompile(`(?i)no-verify|\b(skip|skips|bypass|bypasses|disable|disables|without)\s+(running\s+)?(the\s+|all\s+|its\s+|a\s+|any\s+)?([\w-]+\s+)?hooks?\b`)

// formKeys are keys a person can press in the open field that are not text and not enter or esc: none of them may start the
// commit, and so none can start it with a hook left out.
func formKeys() []string {
	keys := []string{"tab", "shift+tab", "up", "down", "left", "right", "home", "end", "pgup", "pgdown", "insert", "delete", "backspace",
		"alt+enter", "alt+backspace", "alt+tab", "alt+esc"}
	for i := 1; i <= 12; i++ {
		keys = append(keys, "f"+strconv.Itoa(i))
	}
	for c := 'a'; c <= 'z'; c++ {
		keys = append(keys, "ctrl+"+string(c), "alt+"+string(c))
	}
	return keys
}

// The key table has ONE way to commit, N, and the field has ONE way to start it, enter: there is no key that commits with the
// hooks left out, in the table, in a sentence of the table, or in the open field.
func TestNoKeySkipsTheHooks(t *testing.T) {
	t.Run("the table", func(t *testing.T) {
		commits := 0
		for _, b := range keymap.GitBindings() {
			runs, _ := gitgraph.ActionRuns(b.Action)
			for _, run := range runs {
				if run.Sub == "commit" && b.Action != keymap.ActCommit {
					t.Errorf("%q on %q starts a commit: only %q may", b.Action, b.Key, keymap.ActCommit)
				}
				if run.Profile == gitexec.Commit && b.Action != keymap.ActCommit {
					t.Errorf("%q on %q runs under the Commit profile, the one that runs the hooks", b.Action, b.Key)
				}
			}
			if b.Action == keymap.ActCommit {
				commits++
				if b.Key != keymap.New || b.Scope != keymap.GitScopeView || len(b.Levels) != 1 || b.Levels[0] != keymap.GitChanges || b.On != keymap.GitAny {
					t.Errorf("the commit is bound to %q (%s) at %v on %v: it is N, at the Changes level, in the view", b.Key, b.Scope, b.Levels, b.On)
				}
			}
			for _, s := range []string{string(b.Action), b.Meaning, b.When, b.Why, b.Family} {
				if skipsTheHooksInWords.MatchString(s) {
					t.Errorf("%q on %q says %q: no key skips the hooks", b.Action, b.Key, s)
				}
			}
		}
		if commits != 1 {
			t.Errorf("%d bindings commit, want exactly one", commits)
		}
		// a key kept for a story that is not delivered promises nothing of the kind either
		for _, r := range keymap.GitReserved() {
			if skipsTheHooksInWords.MatchString(r.Action + " " + r.Why + " " + r.Needs) {
				t.Errorf("the reservation %q on %q speaks of skipping hooks", r.Action, r.Key)
			}
		}
	})

	t.Run("the guard reads what it should", func(t *testing.T) {
		for _, s := range []string{"Commit without hooks", "Skip the pre-commit hook", "bypass hooks", "commit --no-verify", "Disable all hooks for this commit", "skip hooks"} {
			if !skipsTheHooksInWords.MatchString(s) {
				t.Errorf("%q went unseen", s)
			}
		}
		for _, s := range []string{"Commit what is staged; the hooks of the repository run", "Show the hooks git skipped", "a hook that is not executable is skipped by git"} {
			if skipsTheHooksInWords.MatchString(s) {
				t.Errorf("%q was reported", s)
			}
		}
	})

	t.Run("the field", func(t *testing.T) {
		skipNoSentinel(t)
		prog := gitrepo.NewSentinel(t)
		r := stagedOnly(t)
		r.WriteHook("pre-commit", prog.ScriptText())
		spies := countCommits(t)
		f := formOpen(t, r)

		sc := f.m.GetShortcuts()
		if keys := testutil.ShortcutKeys(sc); !slices.Equal(keys, []string{"enter", "esc"}) {
			t.Errorf("the header of the field lists %v, want enter and esc alone", keys)
		}

		for _, k := range formKeys() {
			if f.m.commitForm == nil {
				f.key(keymap.New)
				if f.m.commitForm == nil {
					t.Fatalf("after %q N does not open the field again", k)
				}
			}
			f.key(k)
			if spies.count() != 0 || f.started() {
				t.Fatalf("%q started a commit", k)
			}
		}
		prog.NoSentinel(t)

		// a message that spells the option is text: the hooks run all the same and git is given --quiet and nothing else
		if f.m.commitForm == nil {
			f.key(keymap.New)
		}
		f.typ("-n --no-verify")
		f.key("enter")
		if res := f.result(); res.Outcome != OutcomeDone {
			t.Fatalf("outcome %v (%+v)", res.Outcome, res.Refusal)
		}
		specs := spies.all()
		if len(specs) != 1 || !slices.Equal(specs[0].Opts, []string{"--quiet"}) || specs[0].Profile != gitexec.Commit {
			t.Fatalf("git was started with %+v: one commit, --quiet the only option", specs)
		}
		prog.SentinelExists(t)
		if got := len(prog.Calls()); got != 1 {
			t.Errorf("the pre-commit hook ran %d time(s), want once", got)
		}
		if got := lastMessage(r); !strings.Contains(got, "--no-verify") {
			t.Errorf("the message %q lost the text typed", got)
		}
	})
}

// ── Only the Commit profile runs the hooks of the repository (GG-33a) ───────────────────────────────────────

// The hooks of the repository run for a commit and for nothing else: no other profile can start a commit at all (a commit is
// the one command that runs pre-commit, prepare-commit-msg, commit-msg and post-commit), and the other writes a view makes
// keep the hooks they could meet (reference-transaction, post-index-change...) switched off. The matrix of the executor holds
// the same for every vector and every form (TestProfilesNeutraliseTheVectorsTheyMean); this is the proof from the view's side,
// with a raw command on an identical repository as the control of each, so a silent sentinel is never a dead trap.
func TestOnlyTheCommitProfileRunsTheHooksOfTheRepository(t *testing.T) {
	skipNoSentinel(t)
	for _, p := range []gitexec.Profile{gitexec.Read, gitexec.WriteLocal, gitexec.Network} {
		if gitexec.Allows(p, "commit") {
			t.Errorf("the %v profile lists commit", p)
		}
	}
	if !gitexec.Allows(gitexec.Commit, "commit") {
		t.Fatal("the Commit profile does not list commit: the guard is blind")
	}

	t.Run("no other profile starts a commit", func(t *testing.T) {
		for _, p := range []gitexec.Profile{gitexec.Read, gitexec.WriteLocal, gitexec.Network} {
			t.Run(p.String(), func(t *testing.T) {
				twin := stagedOnly(t)
				control := twin.Arm(gitrepo.HookPreCommit)
				if res := rawCommit(twin); res.Err != nil {
					t.Fatalf("control: %v\n%s", res.Err, res.Stderr)
				}
				control.SentinelExists(t)

				r := stagedOnly(t)
				tr := r.Arm(gitrepo.HookPreCommit)
				commits := commitCount(r)
				_, err := gitexec.Run(t.Context(), gitexec.Spec{Repo: r.Root, Profile: p, Sub: "commit", Opts: []string{"--quiet"}, Message: "from another profile"})
				if !errors.Is(err, gitexec.ErrInvalidSpec) {
					t.Errorf("the executor answered %v: a commit under a profile that is not Commit is a refused Spec, nothing started", err)
				}
				tr.NoSentinel(t)
				if got := commitCount(r); got != commits {
					t.Errorf("commits %d -> %d", commits, got)
				}
			})
		}
	})

	t.Run("the other writes run no hook", func(t *testing.T) {
		head := func(r *gitrepo.Repo) string { return strings.TrimSpace(r.Git("rev-parse", "HEAD")) }
		for _, c := range []struct {
			name   string
			vector gitrepo.Vector
			// raw is the control: the command that does the same work, on the armed twin
			raw func(r *gitrepo.Repo) gitrepo.Result
			// spec is the same work through the executor
			spec func(r *gitrepo.Repo) gitexec.Spec
			prep func(r *gitrepo.Repo)
		}{
			{"add", gitrepo.HookPostIndexChange,
				func(r *gitrepo.Repo) gitrepo.Result { return r.Try("add", "--", "new.txt") },
				func(r *gitrepo.Repo) gitexec.Spec {
					return gitexec.Spec{Repo: r.Root, Profile: gitexec.WriteLocal, Sub: "add", Paths: []string{"new.txt"}}
				},
				func(r *gitrepo.Repo) { r.WriteFile("new.txt", "new\n") }},
			{"branch", gitrepo.HookReferenceTransaction,
				func(r *gitrepo.Repo) gitrepo.Result { return r.Try("branch", "--no-track", "control", head(r)) },
				func(r *gitrepo.Repo) gitexec.Spec {
					return gitexec.Spec{Repo: r.Root, Profile: gitexec.WriteLocal, Sub: "branch", Opts: []string{"--no-track"}, Revs: []string{"viewbranch", head(r)}}
				},
				func(r *gitrepo.Repo) {}},
		} {
			t.Run(c.name, func(t *testing.T) {
				twin := withIdentity(gitrepo.New(t))
				ctl := twin.Arm(c.vector)
				c.prep(twin)
				ctl.Reset()
				if res := c.raw(twin); res.Err != nil {
					t.Fatalf("control: %v\n%s", res.Err, res.Stderr)
				}
				ctl.SentinelExists(t)

				r := withIdentity(gitrepo.New(t))
				tr := r.Arm(c.vector)
				c.prep(r)
				tr.Reset()
				if res, err := gitexec.Run(t.Context(), c.spec(r)); err != nil {
					t.Fatalf("Run failed, so a silent sentinel proves nothing: %v\n%s", err, res.Stderr)
				}
				tr.NoSentinel(t)
			})
		}
	})
}

// The same detector on the real environment of the executor, mutated in memory: the table and its use as written pass, and
// the ways they could be turned the other way round (kept for another profile, a value set, left in the environment, a name
// compared by hand) are each reported.
func TestTheHookSkipGuardSeesTheEnvironmentOfTheExecutorGoWrong(t *testing.T) {
	src, err := os.ReadFile("../../../gitexec/env.go")
	if err != nil {
		t.Fatal(err)
	}
	found, used := hookSkipFindings("env.go", src)
	if len(found) != 0 || len(used) != hookSkipTableSize || slices.ContainsFunc(used, func(k string) bool { return k != useHookSkipTable }) {
		t.Fatalf("the real environment: findings %v, exceptions %v", found, used)
	}
	text := string(src)
	for name, mutate := range map[string]func(string) string{
		"removal for the other profiles": func(s string) string {
			return strings.Replace(s, `return p == Commit && slices.Contains(`, `return p != Commit && slices.Contains(`, 1)
		},
		"removal for every profile": func(s string) string {
			return strings.Replace(s, `return p == Commit && slices.Contains(`, `return slices.Contains(`, 1)
		},
		"a value set in the table": func(s string) string { return strings.Replace(s, `"SKIP", //`, `"SKIP=pre-commit", //`, 1) },
		"a value set elsewhere":    func(s string) string { return strings.Replace(s, `"LC_ALL=C",`, `"LC_ALL=C", "HUSKY=0",`, 1) },
		"kept in the environment": func(s string) string {
			// the condition also drops SSH_ASKPASS_REQUIRE for Commit since GG-34: the mutation keeps the variable the table names
			const cond = "if dropped(upper) || skipsHooks(p, upper) || (p == Commit && upper == askpassRequire) {\n\t\t\tcontinue"
			return strings.Replace(s, cond, strings.Replace(cond, "continue", "out = append(out, e)\n\t\t\tcontinue", 1), 1)
		},
		"a name compared by hand": func(s string) string {
			return strings.Replace(s, "dropped(upper) || skipsHooks(p, upper)", `dropped(upper) || (p == Commit && upper == "HUSKY")`, 1)
		},
		"a skip of the pre-commit framework": func(s string) string {
			return strings.Replace(s, `"LC_ALL=C",`, `"LC_ALL=C", "SKIP=pre-commit",`, 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			mutated := mutate(text)
			if mutated == text {
				t.Fatal("the mutation changed nothing: env.go was reshaped, update the guard's expectations")
			}
			if found, _ := hookSkipFindings("env.go", []byte(mutated)); len(found) == 0 {
				t.Error("the mutated environment went unseen")
			}
		})
	}
}
