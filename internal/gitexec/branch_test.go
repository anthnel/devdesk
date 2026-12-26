package gitexec

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The executor's half of the creation of a branch in the git view (GG-28, DEVDESK-930). What the tests hold:
//
//	rules[Read]["check-ref-format"] = rule(o("--branch")).revs(1, 1).need("--branch")   // and in noFilterForms
//	var bareRevs = set("check-ref-format")                    // argv.go: no --end-of-options, no `--` for these
//	func CreatableBranch(name string) bool                    // branch.go
//	func checkBranch(s Spec) error                            // branch.go, called by validate for WriteLocal "branch"
//
// A check-ref-format Spec with a Path is refused (the argv has no place for one).
//
// `git check-ref-format --branch <name>` is the one form that reads a name literally: git takes it only with EXACTLY three
// words (`check-ref-format --branch --end-of-options x` ends 129), so the executor adds neither `--end-of-options` nor
// `--` for it. With three words git does read `-foo` as a name (and refuses it) but EXPANDS `@{-1}` into the name of
// the previous branch and answers 0: the caller's decision is that the output equals the name.
//
// A creation is `branch --no-track --end-of-options <name> <full hash>` and nothing else: the SHORT name (git
// would create refs/heads/refs/heads/x for `refs/heads/x`), a full hash of 40 or 64 lowercase hex digits, `--no-track`
// always there and `--track` never. A `branch` Spec with revisions and none of the read or delete forms is a creation.

const (
	fullHash40 = "0123456789abcdef0123456789abcdef01234567"
	fullHash64 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

func refFormatSpec(root, name string, opts ...string) Spec {
	if opts == nil {
		opts = []string{"--branch"}
	}
	return Spec{Repo: root, Profile: Read, Sub: "check-ref-format", Opts: opts, Revs: []string{name}}
}

func createSpec(root, name, start string, opts ...string) Spec {
	if opts == nil {
		opts = []string{"--no-track"}
	}
	return Spec{Repo: root, Profile: WriteLocal, Sub: "branch", Opts: opts, Revs: []string{name, start}}
}

func TestCheckRefFormatIsThreeWords(t *testing.T) {
	s := refFormatSpec(absentRepo, "feature/x")
	if err := s.validate(); err != nil {
		t.Fatal(err)
	}
	want := []string{"check-ref-format", "--branch", "feature/x"}
	if got := buildArgv(s); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	// no delimiter at all: git refuses the form once it has a fourth word
	for _, name := range []string{"main", "-foo", "@{-1}", "a b", "--branch", "feature/x"} {
		argv := buildArgv(refFormatSpec(absentRepo, name))
		if len(argv) != 3 || slices.Contains(argv, "--end-of-options") || slices.Contains(argv, "--") {
			t.Errorf("name %q: argv = %q, want exactly three words", name, argv)
		}
		if argv[2] != name {
			t.Errorf("name %q: the third word is %q", name, argv[2])
		}
	}
	if !Allows(Read, "check-ref-format") {
		t.Error("the Read profile does not list check-ref-format")
	}
	if Allows(WriteLocal, "check-ref-format") || Allows(Network, "check-ref-format") || Allows(Commit, "check-ref-format") {
		t.Error("only the Read profile lists check-ref-format")
	}
	if !noFilterForms["check-ref-format"] {
		t.Error("check-ref-format reads no file of the work tree: it belongs to noFilterForms")
	}
	// the other commands keep their delimiter
	other := buildArgv(Spec{Repo: absentRepo, Profile: Read, Sub: "rev-parse", Opts: []string{"--verify"}, Revs: []string{"HEAD"}})
	if !slices.Contains(other, "--end-of-options") {
		t.Errorf("rev-parse lost its --end-of-options: %q", other)
	}
}

// The rule is the one form: --branch, one name. Anything else of check-ref-format (it can normalize, accept a
// pattern, let a one-level name through) is refused.
func TestCheckRefFormatTakesTheBranchFormAndOneName(t *testing.T) {
	bad := map[string]Spec{
		"no option":         {Repo: absentRepo, Profile: Read, Sub: "check-ref-format", Revs: []string{"main"}},
		"no name":           {Repo: absentRepo, Profile: Read, Sub: "check-ref-format", Opts: []string{"--branch"}},
		"two names":         {Repo: absentRepo, Profile: Read, Sub: "check-ref-format", Opts: []string{"--branch"}, Revs: []string{"a", "b"}},
		"a path":            {Repo: absentRepo, Profile: Read, Sub: "check-ref-format", Opts: []string{"--branch"}, Revs: []string{"a"}, Paths: []string{"x"}},
		"--normalize":       refFormatSpec(absentRepo, "a", "--branch", "--normalize"),
		"--allow-onelevel":  refFormatSpec(absentRepo, "a", "--branch", "--allow-onelevel"),
		"--refspec-pattern": refFormatSpec(absentRepo, "a", "--branch", "--refspec-pattern"),
		"--branch=x":        refFormatSpec(absentRepo, "a", "--branch=x"),
		"an abbreviation":   refFormatSpec(absentRepo, "a", "--bran"),
		"an empty name":     refFormatSpec(absentRepo, ""),
		"a NUL":             refFormatSpec(absentRepo, "a\x00b"),
		"the lone --":       refFormatSpec(absentRepo, "--"),
		"WriteLocal":        {Repo: absentRepo, Profile: WriteLocal, Sub: "check-ref-format", Opts: []string{"--branch"}, Revs: []string{"a"}},
	}
	for name, s := range bad {
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want ErrInvalidSpec", name, err)
		}
	}
}

// Measured on git 2.47.3: with three words git reads `-foo` as the name and refuses it (128), and it
// EXPANDS `@{-1}` (the previous branch) and answers 0. The raw command is the control: the premise of the
// decision, "the output must equal the name", is what git does, not what the test assumes.
func TestCheckRefFormatReadsTheNameLiterally(t *testing.T) {
	r := gitrepo.New(t)
	r.Git("branch", "other")
	r.Git("switch", "-q", "other")
	r.Git("switch", "-q", "main")

	// the control
	if raw := r.Try("check-ref-format", "--branch", "@{-1}"); raw.Err != nil || strings.TrimSpace(raw.Stdout) != "other" {
		t.Fatalf("control: git does not expand @{-1} here (%v, %q), the test proves nothing", raw.Err, raw.Stdout)
	}

	t.Run("a leading dash is a name, and refused as one", func(t *testing.T) {
		res, err := Run(t.Context(), refFormatSpec(r.Root, "-foo"))
		var exit *ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("err = %v (stdout %q), want git's refusal as an ExitError", err, res.Stdout)
		}
		if exit.Code != 128 {
			t.Errorf("exit code = %d, want 128 (a name git refuses)", exit.Code)
		}
	})
	t.Run("@{-1} is expanded by git, so the output is not the name", func(t *testing.T) {
		res, err := Run(t.Context(), refFormatSpec(r.Root, "@{-1}"))
		if err != nil {
			t.Fatalf("Run: %v\n%s", err, res.Stderr)
		}
		if got := strings.TrimSuffix(res.Stdout, "\n"); got == "@{-1}" || got != "other" {
			t.Errorf("output = %q: the executor must run git as the plain three-word form, whose answer the caller compares with the name", res.Stdout)
		}
	})
	t.Run("a good name is answered with itself", func(t *testing.T) {
		for _, name := range []string{"main", "feature/x", "v1.2", "fonctionnalité"} {
			res, err := Run(t.Context(), refFormatSpec(r.Root, name))
			if err != nil {
				t.Fatalf("%q: %v\n%s", name, err, res.Stderr)
			}
			if res.Stdout != name+"\n" {
				t.Errorf("%q: output = %q", name, res.Stdout)
			}
			if res.Processes != 2 {
				t.Errorf("%q: %d processes, want 2: the check of the repository and the command, no listing", name, res.Processes)
			}
		}
	})
	t.Run("git's refusals", func(t *testing.T) {
		for _, name := range []string{"a b", "a..b", "a~", "a^", "a:b", "a\\b", "a.lock", "a@{b", "a//b", ".a", "a.", "/a", "a/", "a?b", "a*b", "a[b", "a\x01b", "HEAD", "--branch"} {
			res, err := Run(t.Context(), refFormatSpec(r.Root, name))
			var exit *ExitError
			if !errors.As(err, &exit) || (exit.Code != 128 && exit.Code != 129) {
				t.Errorf("%q: err = %v, stdout %q, want a refusal", name, err, res.Stdout)
			}
		}
	})
}

// The same on a repository that is not one: the check of the executor refuses first.
func TestCheckRefFormatNeedsARepository(t *testing.T) {
	_, err := Run(t.Context(), refFormatSpec(gitrepo.NotARepository(t), "main"))
	if err == nil {
		t.Fatal("check-ref-format ran outside a repository")
	}
}

func TestABranchCreationIsTheOneShape(t *testing.T) {
	good := createSpec(absentRepo, "feature/x", fullHash40)
	if err := good.validate(); err != nil {
		t.Fatal(err)
	}
	want := []string{"branch", "--no-track", "--end-of-options", "feature/x", fullHash40}
	if got := buildArgv(good); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if slices.Contains(buildArgv(good), "--no-recurse-submodules") || slices.Contains(buildArgv(good), "--") {
		t.Errorf("a branch creation carries an option or a delimiter the form does not take: %q", buildArgv(good))
	}
	if err := createSpec(absentRepo, "feature/x", fullHash64).validate(); err != nil {
		t.Errorf("a 64-digit hash (a sha256 repository): %v", err)
	}

	bad := map[string]Spec{
		"no --no-track":           createSpec(absentRepo, "x", fullHash40, "--quiet"),
		"no option at all":        {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Revs: []string{"x", fullHash40}},
		"--track":                 createSpec(absentRepo, "x", fullHash40, "--no-track", "--track"),
		"--track alone":           createSpec(absentRepo, "x", fullHash40, "--track"),
		"--track=direct":          createSpec(absentRepo, "x", fullHash40, "--track=direct"),
		"--track=inherit":         createSpec(absentRepo, "x", fullHash40, "--no-track", "--track=inherit"),
		"-t":                      createSpec(absentRepo, "x", fullHash40, "--no-track", "-t"),
		"one revision (HEAD)":     {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--no-track"}, Revs: []string{"x"}},
		"three revisions":         {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--no-track"}, Revs: []string{"x", fullHash40, fullHash40}},
		"a path":                  {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--no-track"}, Revs: []string{"x", fullHash40}, Paths: []string{"f"}},
		"a short hash":            createSpec(absentRepo, "x", fullHash40[:7]),
		"a 39-digit hash":         createSpec(absentRepo, "x", fullHash40[:39]),
		"a 41-digit hash":         createSpec(absentRepo, "x", fullHash40+"0"),
		"a 63-digit hash":         createSpec(absentRepo, "x", fullHash64[:63]),
		"an upper-case hash":      createSpec(absentRepo, "x", strings.ToUpper(fullHash40)),
		"a hash with a non-digit": createSpec(absentRepo, "x", fullHash40[:39]+"g"),
		"HEAD as the start":       createSpec(absentRepo, "x", "HEAD"),
		"a branch as the start":   createSpec(absentRepo, "x", "main"),
		"a ref as the start":      createSpec(absentRepo, "x", "refs/heads/main"),
		"a revision expression":   createSpec(absentRepo, "x", "HEAD~1"),
		"a tracking start point":  createSpec(absentRepo, "x", "origin/main"),
		"an option as the start":  createSpec(absentRepo, "x", "--force"),
		"a hash and a suffix":     createSpec(absentRepo, "x", fullHash40+"^{commit}"),
		"a name with a dash":      createSpec(absentRepo, "-x", fullHash40),
		"a name that is a --":     createSpec(absentRepo, "--force", fullHash40),
		"HEAD":                    createSpec(absentRepo, "HEAD", fullHash40),
		"@":                       createSpec(absentRepo, "@", fullHash40),
		"FETCH_HEAD":              createSpec(absentRepo, "FETCH_HEAD", fullHash40),
		"ORIG_HEAD":               createSpec(absentRepo, "ORIG_HEAD", fullHash40),
		"MERGE_HEAD":              createSpec(absentRepo, "MERGE_HEAD", fullHash40),
		"refs/heads/x":            createSpec(absentRepo, "refs/heads/x", fullHash40),
		"refs/tags/x":             createSpec(absentRepo, "refs/tags/x", fullHash40),
		"an empty name":           createSpec(absentRepo, "", fullHash40),
		"a name with a space":     createSpec(absentRepo, "a b", fullHash40),
		"a name with ..":          createSpec(absentRepo, "a..b", fullHash40),
		"a name with @{":          createSpec(absentRepo, "a@{1}", fullHash40),
		"a name ending in .lock":  createSpec(absentRepo, "a.lock", fullHash40),
		"a name with a control":   createSpec(absentRepo, "a\x1bb", fullHash40),
		"a name with a bidi mark": createSpec(absentRepo, "a\u202eb", fullHash40),
		"a name of 300 bytes":     createSpec(absentRepo, strings.Repeat("x", 300), fullHash40),
		"a name that is not UTF8": createSpec(absentRepo, "a\xffb", fullHash40),
		"a leading slash":         createSpec(absentRepo, "/x", fullHash40),
	}
	for name, s := range bad {
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want ErrInvalidSpec", name, err)
		}
	}
}

// The view's creation is the one shape; a Spec that carries an option of branchForms is exempt from that shape, so
// every entry of the list has to be an option with which git really lists, deletes or shows and never creates. The
// control is `--format`: it was in the list, and `branch --format=%(refname) --track --end-of-options x HEAD` makes x
// with an upstream (measured on git 2.47.3). Each form is run raw for the proof, and through the executor
// for what it lets in.
func TestAFormOfBranchThatIsExemptNeverCreatesABranch(t *testing.T) {
	r := gitrepo.New(t)
	hash := r.Head()
	refs := func() string { return r.Git("for-each-ref", "--format=%(refname) %(objectname)") }

	// the control: a creation by plain git is seen by `refs`, and `--format` creates (why it left the list)
	before := refs()
	if out := r.Try("branch", "control", "HEAD"); out.Err != nil || refs() == before {
		t.Fatalf("control: plain git did not create a branch (%v), the test proves nothing", out.Err)
	}
	if out := r.Try("branch", "--format=%(refname)", "--track", "--end-of-options", "viaformat", "HEAD"); out.Err != nil ||
		r.Try("rev-parse", "--verify", "-q", "refs/heads/viaformat").Err != nil {
		t.Fatalf("control: --format did not create a branch (%v), the premise of its removal is gone", out.Err)
	}
	if branchForms["--format"] {
		t.Error("--format is exempt from the creation shape, and git creates a branch with it")
	}

	forms := []string{"--list", "--delete", "--all", "-a", "--remotes", "-r", "--show-current",
		"--contains=" + hash, "--merged=" + hash, "--no-merged=" + hash, "--unset-upstream"}
	for form := range branchForms {
		if !slices.Contains(forms, form) && !slices.ContainsFunc(forms, func(f string) bool { return optName(f) == form }) {
			t.Errorf("%s is an exempt form this test does not run", form)
		}
	}
	for _, form := range forms {
		// GG-29: `--delete` is judged by checkBranchDelete before the exemption (branch_delete_test.go), so whether the
		// set still lists it is no longer this test's question; what it does is: it never creates a branch
		if form == "--delete" {
			continue
		}
		if !branchForms[optName(form)] {
			t.Errorf("%s is not in branchForms: the test runs a form that is not exempt", form)
		}
		for _, extra := range [][]string{nil, {"--track"}, {"--no-track"}} {
			for _, revs := range [][]string{{"viaform", "HEAD"}, {"viaform", hash}, {"viaform"}} {
				opts := append([]string{form}, extra...)
				snapshot := refs()
				raw := append(append([]string{"branch"}, opts...), "--end-of-options")
				r.Try(append(raw, revs...)...)
				if got := refs(); got != snapshot {
					t.Errorf("raw git branch %q %q changed the references:\n%s\nwas\n%s", opts, revs, got, snapshot)
					r.Git("update-ref", "-d", "refs/heads/viaform")
				}
				s := Spec{Repo: r.Root, Profile: WriteLocal, Sub: "branch", Opts: opts, Revs: revs}
				if s.validate() != nil {
					continue
				}
				_, _ = Run(t.Context(), s)
				if got := refs(); got != snapshot {
					t.Errorf("the executor let branch %q %q through and it changed the references:\n%s\nwas\n%s", opts, revs, got, snapshot)
					r.Git("update-ref", "-d", "refs/heads/viaform")
				}
			}
		}
	}
}

// --format is a list option and nothing else: with a name to make it is a creation, judged as one, and the shape
// refuses it (the exact shape names --no-track and never --track).
func TestAFormatOptionDoesNotExemptACreation(t *testing.T) {
	for name, s := range map[string]Spec{
		"--format and --track": {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--format=x", "--track"}, Revs: []string{"x", "HEAD"}},
		"--format alone":       {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--format=x"}, Revs: []string{"x", "HEAD"}},
		"--format, --no-track": {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--format=x", "--no-track"}, Revs: []string{"x", "HEAD"}},
		"--format, a name":     {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--format=x"}, Revs: []string{"x"}},
	} {
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want ErrInvalidSpec", name, err)
		}
	}
	// the listing with a format is still a listing
	for name, s := range map[string]Spec{
		"--format":         {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--format=%(refname)"}},
		"--format, --list": {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--format=x", "--list"}, Revs: []string{"feat*"}},
	} {
		if err := s.validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// What is not a creation keeps working: the reads and the deletion the closed list already had. A
// Spec with revisions and one of these forms is judged as before.
func TestTheOtherFormsOfBranchAreStillWhatTheyWere(t *testing.T) {
	for name, s := range map[string]Spec{
		"list a pattern": {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--list"}, Revs: []string{"feat*"}},
		"show current":   {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--show-current"}},
		"contains":       {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--contains=" + fullHash40}},
		"merged":         {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--merged=" + fullHash40}},
		"delete":         {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--delete"}, Revs: []string{"gone"}},
		"no revision":    {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--list"}},
		"all":            {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"-a"}},
		"unset upstream": {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--unset-upstream"}, Revs: []string{"x"}},
		// GG-30: --set-upstream-to is judged by checkBranchSetUpstream now (branch_upstream_test.go), no longer exempt
	} {
		if err := s.validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// No option that forces, moves, copies, edits or recurses is ever a part of a creation, whatever else the
// Spec holds, abbreviations and bundles included.
func TestABranchCreationCannotForceMoveOrCopy(t *testing.T) {
	for _, opt := range []string{
		"-f", "--force", "-C", "-D", "-m", "-M", "-c", "--copy", "--move", "--edit-description",
		"--recurse-submodules", "--recurse-submodules=on-demand", "--no-recurse-submodules",
		// abbreviations git resolves
		"--forc", "--for", "--mov", "--mo", "--cop", "--co", "--edit", "--edit-desc", "--recurse", "--recurse-sub",
		// bundles and glued values
		"-fq", "-qf", "-fc", "--no-track=x", "--quiet=x",
		// the other lines of git's usage that make or change a branch
		"--create-reflog", "--set-upstream", "--set-upstream-to", "--sort", "--column", "--omit-empty", "--ignore-case",
	} {
		for _, opts := range [][]string{{"--no-track", opt}, {opt, "--no-track"}} {
			s := createSpec(absentRepo, "x", fullHash40, opts...)
			if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("branch %q: err = %v, want ErrInvalidSpec", opts, err)
			}
		}
	}
}

// Real git: the branch exists at exactly that hash, HEAD, the index and the work tree did not move, and the
// command that made it is the one the test asked for.
func TestABranchCreationMakesThatBranchAtThatCommitAndNothingElse(t *testing.T) {
	r := gitrepo.New(t)
	older := r.Head()
	r.CommitFile("two.txt", "two\n", "two")
	r.WriteFile("README.md", "edited, not staged\n")
	r.WriteFile("untracked.txt", "u\n")
	headBefore, statusBefore := r.Git("symbolic-ref", "HEAD"), r.Git("status", "--porcelain")
	indexBefore := r.Git("ls-files", "-s")

	for _, name := range []string{"feature/x", "fonctionnalité", "v1.2", "a-b"} {
		res, err := Run(t.Context(), createSpec(r.Root, name, older))
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, res.Stderr)
		}
		if got := r.Git("rev-parse", "refs/heads/"+name); got != older {
			t.Errorf("%s: refs/heads/%s = %s, want %s", name, name, got, older)
		}
	}
	if got := r.Git("symbolic-ref", "HEAD"); got != headBefore {
		t.Errorf("HEAD moved to %s", got)
	}
	if got := r.Git("status", "--porcelain"); got != statusBefore {
		t.Errorf("the status changed:\n%s\nwas\n%s", got, statusBefore)
	}
	if got := r.Git("ls-files", "-s"); got != indexBefore {
		t.Error("the index changed")
	}
	if got := readFile(t, r.Path("README.md")); got != "edited, not staged\n" {
		t.Errorf("the work tree changed: %q", got)
	}
}

// A file called like the new branch is not a path to a branch creation: `git branch feat` never reads a pathspec.
func TestABranchCreationNamedLikeAFileLeavesTheFileAlone(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("feat", "a file called like the branch\n")
	r.WriteFile("README.md", "edited\n")
	res, err := Run(t.Context(), createSpec(r.Root, "feat", r.Head()))
	if err != nil {
		t.Fatalf("%v\n%s", err, res.Stderr)
	}
	if got := r.Git("rev-parse", "refs/heads/feat"); got != r.Head() {
		t.Errorf("feat is at %s", got)
	}
	if got := readFile(t, r.Path("feat")); got != "a file called like the branch\n" {
		t.Errorf("the file changed: %q", got)
	}
	if got := readFile(t, r.Path("README.md")); got != "edited\n" {
		t.Errorf("README.md changed: %q", got)
	}
}

// The creation overwrites, moves and replaces nothing: an existing name, and a name that collides with an
// existing one as a directory or a file of references (`a` and `a/b`), is git's refusal and the repository is as it
// was. A forced creation (the control) is what would have moved the branch.
func TestABranchCreationNeverMovesOrReplacesABranch(t *testing.T) {
	r := gitrepo.New(t)
	older := r.Head()
	newer := r.CommitFile("two.txt", "two\n", "two")
	r.Git("branch", "a", newer)
	r.Git("branch", "d/e", newer)

	refs := func() string { return r.Git("for-each-ref", "--format=%(refname) %(objectname)") }
	before := refs()
	for name, spec := range map[string]Spec{
		"an existing name":                      createSpec(r.Root, "main", older),
		"an existing name, not the current one": createSpec(r.Root, "a", older),
		"a name that is a directory":            createSpec(r.Root, "d", older),
		"a name under a branch":                 createSpec(r.Root, "a/b", older),
	} {
		res, err := Run(t.Context(), spec)
		var exit *ExitError
		if !errors.As(err, &exit) {
			t.Errorf("%s: err = %v, stdout %q, want git's refusal", name, err, res.Stdout)
		}
		if got := refs(); got != before {
			t.Errorf("%s: the references changed:\n%s\nwas\n%s", name, got, before)
		}
	}
	// the control: plain git with -f moves a branch that is not checked out to the older commit
	if out := r.Try("branch", "-f", "a", older); out.Err != nil {
		t.Fatalf("control: %v\n%s", out.Err, out.Stderr)
	}
	if got := r.Git("rev-parse", "a"); got != older {
		t.Error("control: -f did not move the branch, so the test proves nothing")
	}
}

// --no-track beats branch.autoSetupMerge: a creation sets no upstream. The control creates a branch from a
// remote-tracking name with the setting `always`, which tracks it.
func TestABranchCreationSetsNoUpstreamWhateverTheConfigurationSays(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	r.SetConfig("branch.autoSetupMerge", "always")
	r.SetConfig("branch.autoSetupRebase", "always")
	tip := r.Git("rev-parse", "refs/remotes/origin/main")

	if out := r.Try("branch", "control", "origin/main"); out.Err != nil {
		t.Fatalf("control: %v\n%s", out.Err, out.Stderr)
	}
	if out := r.Try("config", "--get", "branch.control.merge"); out.Err != nil {
		t.Fatal("control: git did not track the branch it made, so the test proves nothing")
	}

	res, err := Run(t.Context(), createSpec(r.Root, "made", tip))
	if err != nil {
		t.Fatalf("%v\n%s", err, res.Stderr)
	}
	for _, key := range []string{"branch.made.merge", "branch.made.remote", "branch.made.rebase"} {
		if out := r.Try("config", "--get", key); out.Err == nil {
			t.Errorf("%s is set to %q", key, out.Stdout)
		}
	}
	if got := r.Git("rev-parse", "refs/heads/made"); got != tip {
		t.Errorf("made is at %s, want %s", got, tip)
	}
}

// A sha256 repository has 64-digit hashes, and the executor judges the shape of a Spec, not the repository: a 64-digit
// start point is a valid one. No sha256 repository is created here (the harness has no factory for one, and a
// repository made by hand is refused by the run-time guard), so this proves the shape only, not a run on such a
// repository.
func TestACreationSpecTakesA64DigitStartPoint(t *testing.T) {
	if err := createSpec(absentRepo, "x", fullHash64).validate(); err != nil {
		t.Errorf("a 64-digit hash is refused: %v", err)
	}
	if err := createSpec(absentRepo, "x", fullHash64[:63]).validate(); !errors.Is(err, ErrInvalidSpec) {
		t.Errorf("a 63-digit hash is accepted: %v", err)
	}
}

func TestCreatableBranch(t *testing.T) {
	for _, name := range []string{"main", "feature/x", "v1.2", "fonctionnalité", "a-b", "x-", "a/b/c", "feat_HEADER", "Main", "a@b"} {
		if !CreatableBranch(name) {
			t.Errorf("%q is not creatable", name)
		}
	}
	for _, name := range []string{
		"", "-", "-x", "--x", "--force", "HEAD", "@", "FETCH_HEAD", "ORIG_HEAD", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REBASE_HEAD",
		"REVERT_HEAD", "BISECT_HEAD", "ANY_HEAD", "refs/heads/x", "refs/x", "refs/tags/v1", "refs/",
		"a b", "a..b", "a~", "a^", "a:b", "a?b", "a*b", "a[b", "a\\b", "a.lock", "a/b.lock", "a@{b", "a//b", ".a", "a/.b", "a.", "/a", "a/",
		"a\x01b", "a\x1bb", "a\u202eb", "a\u200bb", "a\xffb", strings.Repeat("x", 256),
	} {
		if CreatableBranch(name) {
			t.Errorf("%q is creatable", name)
		}
	}
	if !CreatableBranch(strings.Repeat("x", 255)) {
		t.Error("a name of exactly 255 bytes is refused")
	}
}

// A name that is a whole object name is masked by the object: `git rev-parse <40 hex>` answers the OBJECT, whatever
// branch has that name (measured on git 2.47.3, with a warning that the refname is ambiguous), and so does a 64-digit
// name in a sha256 repository and a name in capital letters. So a branch made like that is read as the commit by every
// tool, and the rule refuses the name: 40 or 64 hexadecimal digits, in any case, whatever the repository. What git does
// not mask is accepted: a part of a path (`a/<40 hex>`), 39 or 41 digits, a hexadecimal word that is not a whole hash.
func TestAFullHashNameIsMaskedByTheObjectAndRefused(t *testing.T) {
	r := gitrepo.New(t)
	object := r.Head()
	tip := r.CommitFile("two.txt", "two\n", "two")
	resolved := func(name string) string {
		out := r.Try("rev-parse", "--verify", "--quiet", name)
		return strings.TrimSpace(out.Stdout)
	}
	upper := strings.ToUpper(object)
	mixed := object[:20] + strings.ToUpper(object[20:])
	for _, name := range []string{object, upper, mixed} {
		// the control: git makes the branch, and the name reads as the object
		if out := r.Try("branch", name, tip); out.Err != nil {
			t.Fatalf("control: git does not make a branch called %s: %v", name, out.Err)
		}
		if got := resolved(name); got != object {
			t.Errorf("control: %s resolves to %s, want the object %s: the masking this rule is for is not what git does", name, got, object)
		}
		if CreatableBranch(name) {
			t.Errorf("%s is creatable", name)
		}
		if err := createSpec(r.Root, name, tip).validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: a creation Spec is accepted (%v)", name, err)
		}
		// on a file system that ignores case (APFS, NTFS) the loose reference of one spelling is the file of the next,
		// and git refused the second branch as existing (DEVDESK-1057): each spelling is made on its own
		r.Git("update-ref", "-d", "refs/heads/"+name)
	}
	for name, why := range map[string]string{
		"a/" + object:     "a part of a path is not a whole name",
		"x" + object:      "41 digits",
		object[:39]:       "39 digits",
		object[:7]:        "an abbreviation",
		"g" + object[1:]:  "not hexadecimal",
		object + "/b":     "a folder",
		"v" + object[:20]: "a word",
		"refs-" + object:  "a prefix",
	} {
		if !CreatableBranch(name) {
			t.Errorf("%s (%s) is refused: git does not mask it", name, why)
			continue
		}
		if out := r.Try("branch", name, tip); out.Err != nil {
			continue // a folder of an existing name, say: not this test's question
		}
		if got := resolved(name); got != tip && why != "an abbreviation" && why != "39 digits" {
			t.Errorf("%s (%s) resolves to %s, want its own tip %s", name, why, got, tip)
		}
	}
	// 64 digits: masked in a sha256 repository, not in this one; the rule cannot ask the repository and refuses both
	hash64 := strings.Repeat("ab", 32)
	if CreatableBranch(hash64) || CreatableBranch(strings.ToUpper(hash64)) {
		t.Error("a 64-digit name is creatable")
	}
}

// A creatable name is a switchable one with more: the two rules agree where they overlap, and the name that
// CreatableBranch accepts is one a creation Spec carries.
func FuzzCreatableBranch(f *testing.F) {
	for _, s := range []string{"main", "feature/x", "-x", "HEAD", "@", "FETCH_HEAD", "MERGE_HEAD", "refs/heads/x", "refs/x", "a b", "a..b",
		"a.lock", "a\x00b", "", "a//b", "\u202e", "fonctionnalité", "x_HEAD", strings.Repeat("x", 255), strings.Repeat("x", 256),
		fullHash40, strings.ToUpper(fullHash64), "a/" + fullHash40, fullHash40[:39]} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		ok := CreatableBranch(name)
		if ok != CreatableBranch(name) {
			t.Fatal("not deterministic")
		}
		if !ok {
			if name != "" && !strings.ContainsRune(name, 0) && name != "--" {
				// whatever the rule says, a refused name never reaches git through a creation
				if err := createSpec(absentRepo, name, fullHash40).validate(); err == nil {
					t.Fatalf("%q is not creatable and a creation Spec with it is accepted", name)
				}
			}
			return
		}
		if !SwitchableBranch(name) {
			t.Fatalf("%q is creatable and not switchable", name)
		}
		if strings.HasPrefix(name, "-") || strings.HasPrefix(name, "refs/") || name == "HEAD" || name == "@" || strings.HasSuffix(name, "_HEAD") {
			t.Fatalf("%q is creatable", name)
		}
		if err := createSpec(absentRepo, name, fullHash40).validate(); err != nil {
			t.Fatalf("%q is creatable and its creation Spec is refused: %v", name, err)
		}
		argv := buildArgv(createSpec(absentRepo, name, fullHash40))
		if argv[len(argv)-2] != name || !slices.Contains(argv, "--end-of-options") {
			t.Fatalf("the name is not carried after --end-of-options: %q", argv)
		}
	})
}

// The raw control of a name git would expand or reread is not what the executor sends: the name is the
// literal third word, so a file system entry can't change what it means.
func TestTheNameOfACheckIsNotReadFromTheWorkTree(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("HEAD", "a file called HEAD\n")
	res, err := Run(t.Context(), refFormatSpec(r.Root, "main"))
	if err != nil {
		t.Fatalf("%v\n%s", err, res.Stderr)
	}
	if res.Stdout != "main\n" {
		t.Errorf("output = %q", res.Stdout)
	}
	if _, err := os.Stat(r.Path("HEAD")); err != nil {
		t.Fatal(err)
	}
}

// The rule of the executor is never looser than git's: every name CreatableBranch accepts is a name
// `git check-ref-format --branch` answers with itself, across single characters in the three places a character
// can sit, the classes of the corpus and their pairs. (It is allowed to be stricter, and is: `@`, FETCH_HEAD and
// refs/heads/x are names git takes.) A count keeps the test from passing on a rule that accepts nothing.
func TestTheLocalRuleNeverAcceptsWhatGitRefuses(t *testing.T) {
	r := gitrepo.New(t)
	var names []string
	for c := rune(1); c < 0x80; c++ {
		s := string(c)
		names = append(names, "a"+s+"b", s+"ab", "ab"+s, "a/"+s, s+"/a")
	}
	for _, c := range []string{"\u00a0", "\u0085", "\u200b", "\u200d", "\u202e", "\u2060", "\ufeff", "é", "日", "\U0001f600", "\u3000", "\u2028"} {
		names = append(names, "a"+c+"b", c+"ab", "ab"+c)
	}
	names = append(names, "main", "feature/x", "a b", "a..b", "a~", "a^", "a:b", "a\\b", "a.lock", "a/b.lock", "a@{b", "a//b", ".a", "a/.b", "a.", "/a", "a/",
		"@", "@{", "a@", "@a", "a@{-1}", "HEAD", "head", "FETCH_HEAD", "refs/heads/x", "refs/x", "x.lock.y", "a/.lock", "a.lock.", "-", "--", "-a",
		"a/-b", "a-/b", "a/./b", "a/../b", "...", "a...b", "a.b.c", "{", "}", "a{b", "a}b", "a{0}", "@{-1}x", "x@{-1}")
	accepted := 0
	for _, name := range names {
		if !CreatableBranch(name) {
			continue
		}
		accepted++
		res, err := Run(t.Context(), refFormatSpec(r.Root, name))
		if err != nil || res.Stdout != name+"\n" {
			t.Errorf("CreatableBranch(%q) is true and git answers (%v, %q)", name, err, res.Stdout)
		}
	}
	if accepted < 100 {
		t.Errorf("only %d names of the corpus are accepted: the test proves little", accepted)
	}
}
