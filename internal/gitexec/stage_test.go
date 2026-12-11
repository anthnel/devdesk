package gitexec

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// The executor's half of staging and unstaging in the git view (GG-31, DEVDESK-923). The contract the tests hold, for
// the code to be written against (D-a of the plan, `internal/gitexec/stage.go`, called by validate for WriteLocal):
//
//	func checkAdd(s Spec) error       // WriteLocal "add"
//	func checkRestore(s Spec) error   // WriteLocal "restore"
//	func checkRm(s Spec) error        // WriteLocal "rm"
//
// Three closed forms, one per action, and no other shape of these three subcommands:
//
//	add -- <path>...                                              stage (one file, a folder, or the list of "stage all")
//	restore --no-recurse-submodules --staged -- <path>...         unstage, HEAD resolves (the option is the executor's)
//	rm --cached -- <path>                                         unstage on a branch with no commit, ONE path
//
//   - `add` takes no option at all: the options it had (`--update`, `-u`, `--all`, `-A`, `--intent-to-add`, `-N`,
//     `--verbose`, `-v`, `--dry-run`, `-n`) leave its rule, and no other (`-f`, `--force`, `--renormalize`,
//     `--chmod`, `--sparse`, `--ignore-errors`, `--pathspec-from-file`, `-p`, `-i`, `-e`) joins it; at least one path;
//   - `restore` takes EXACTLY `--staged`: `--worktree`, `-W` and `--source` leave its rule (a restore of the work tree
//     discards what the user wrote, and `--source` reads another commit), `--quiet` is not part of the form either;
//     at least one path (two for a staged rename), no upper bound in the form;
//   - `rm` takes EXACTLY `--cached` and EXACTLY one path: `-r`, `--ignore-unmatch`, `--dry-run`, `-n` leave its rule
//     (a folder is never removed from the index by recursion), `-f` and `--force` stay refused, `--quiet` is not
//     part of the form;
//   - for the three: no revision, every path non-empty and without a NUL, the paths after a `--` that the executor
//     always writes, and no `--end-of-options` (there is no revision to protect).
//
// `--quiet` is left out of the closed forms on purpose (the plan said "tolerated if the test needs it": it does not),
// so a Spec that spells it is refused; the tests below do not rely on it either way for the three forms, only on
// the exact shapes.

func stageSpec(root string, paths ...string) Spec {
	return Spec{Repo: root, Profile: WriteLocal, Sub: "add", Paths: paths}
}

func unstageSpec(root string, paths ...string) Spec {
	return Spec{Repo: root, Profile: WriteLocal, Sub: "restore", Opts: []string{"--staged"}, Paths: paths}
}

func removeSpec(root string, paths ...string) Spec {
	return Spec{Repo: root, Profile: WriteLocal, Sub: "rm", Opts: []string{"--cached"}, Paths: paths}
}

// indexPaths lists the paths of the index, whatever HEAD is (a branch with no commit has no HEAD to diff against).
func indexPaths(t *testing.T, r *gitrepo.Repo) []string {
	t.Helper()
	var out []string
	for _, p := range strings.Split(r.Git("ls-files", "-z"), "\x00") {
		if p = strings.TrimSuffix(p, "\n"); p != "" {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

func notRefused(t *testing.T, what string, err error) {
	t.Helper()
	if errors.Is(err, ErrInvalidSpec) {
		t.Errorf("%s: refused: %v", what, err)
	}
}

func TestAStageIsOneShape(t *testing.T) {
	good := stageSpec(absentRepo, "f")
	if err := good.validate(); err != nil {
		t.Fatal(err)
	}
	if got, want := buildArgv(good), []string{"add", "--", "f"}; !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	several := stageSpec(absentRepo, "a", "d/", "-x", "a b")
	if err := several.validate(); err != nil {
		t.Errorf("several paths: %v", err)
	}
	if got, want := buildArgv(several), []string{"add", "--", "a", "d/", "-x", "a b"}; !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if slices.Contains(buildArgv(good), "--end-of-options") {
		t.Errorf("a stage has no revision to protect: %q", buildArgv(good))
	}
	if !Allows(WriteLocal, "add") {
		t.Error("the WriteLocal profile does not list add")
	}
	for _, p := range []Profile{Read, Network, Commit} {
		if Allows(p, "add") {
			t.Errorf("the %s profile lists add: only WriteLocal stages", p)
		}
	}

	bad := map[string]Spec{
		"no path":                stageSpec(absentRepo),
		"an empty path":          stageSpec(absentRepo, "a", ""),
		"a NUL":                  stageSpec(absentRepo, "a\x00b"),
		"a revision":             {Repo: absentRepo, Profile: WriteLocal, Sub: "add", Revs: []string{"HEAD"}, Paths: []string{"f"}},
		"a revision and no path": {Repo: absentRepo, Profile: WriteLocal, Sub: "add", Revs: []string{"HEAD"}},
	}
	// every option the rule had, every one it never had and must never get, and the spellings git resolves to them
	for _, opt := range []string{"-A", "--all", "-u", "--update", "-N", "--intent-to-add", "-v", "--verbose", "-n", "--dry-run",
		"-f", "--force", "--renormalize", "--chmod=+x", "--chmod=-x", "--chmod", "--sparse", "--ignore-errors",
		"--ignore-removal", "--no-ignore-removal", "--pathspec-from-file=x", "--pathspec-from-file=-", "--pathspec-file-nul",
		"-p", "--patch", "-i", "--interactive", "-e", "--edit", "--refresh", "--ignore-missing", "--no-warn-embedded-repo",
		"--quiet", "-q", "--end-of-options", "--",
		// abbreviations and bundles of the above: git resolves `--al` to `--all` and `--upd` to `--update`
		"--al", "--upd", "--intent", "--dry", "--verb", "--forc", "--renorm", "--pathspec", "-Av", "-An", "-Nu", "-vn", "-uA"} {
		s := stageSpec(absentRepo, "f")
		s.Opts = []string{opt}
		bad["the option "+opt] = s
	}
	two := stageSpec(absentRepo, "f")
	two.Opts = []string{"-A", "--all"}
	bad["two options"] = two
	for name, s := range bad {
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want ErrInvalidSpec", name, err)
		}
	}
}

func TestAnUnstageIsOneShape(t *testing.T) {
	good := unstageSpec(absentRepo, "f")
	if err := good.validate(); err != nil {
		t.Fatal(err)
	}
	// the recursion option is the executor's, written first; the caller's option follows, then the delimiter
	want := []string{"restore", "--no-recurse-submodules", "--staged", "--", "f"}
	if got := buildArgv(good); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if slices.Contains(buildArgv(good), "--end-of-options") {
		t.Errorf("an unstage has no revision to protect: %q", buildArgv(good))
	}
	// a staged rename is unstaged at both of its paths in one command (Q5): the old name and the new one
	pair := unstageSpec(absentRepo, "old name", "new")
	if err := pair.validate(); err != nil {
		t.Errorf("two paths: %v", err)
	}
	if got, want := buildArgv(pair), []string{"restore", "--no-recurse-submodules", "--staged", "--", "old name", "new"}; !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if err := unstageSpec(absentRepo, "a", "b", "c", "d", "e").validate(); err != nil {
		t.Errorf("a list of five paths (no upper bound in the form): %v", err)
	}
	for _, p := range []Profile{Read, Network, Commit} {
		if Allows(p, "restore") {
			t.Errorf("the %s profile lists restore: only WriteLocal unstages", p)
		}
	}

	bad := map[string]Spec{
		"no option":     {Repo: absentRepo, Profile: WriteLocal, Sub: "restore", Paths: []string{"f"}},
		"no path":       unstageSpec(absentRepo),
		"an empty path": unstageSpec(absentRepo, ""),
		"a NUL":         unstageSpec(absentRepo, "a\x00"),
		"a revision":    {Repo: absentRepo, Profile: WriteLocal, Sub: "restore", Opts: []string{"--staged"}, Revs: []string{"HEAD"}, Paths: []string{"f"}},
	}
	// what would turn the unstage into a discard of the work tree or a restore from another commit
	for name, opts := range map[string][]string{
		"--worktree alone":        {"--worktree"},
		"-W alone":                {"-W"},
		"--staged and --worktree": {"--staged", "--worktree"},
		"--staged and -W":         {"--staged", "-W"},
		"--worktree and --staged": {"--worktree", "--staged"},
		"--source=HEAD~1":         {"--source=HEAD~1"},
		"--source alone":          {"--source"},
		"--staged and --source=x": {"--staged", "--source=HEAD~1"},
		"--staged and --source":   {"--staged", "--source"},
		"--staged and -s":         {"--staged", "-s"},
		"--staged twice":          {"--staged", "--staged"},
		"--staged and --quiet":    {"--staged", "--quiet"},
		"--staged and -q":         {"--staged", "-q"},
		"--staged=x":              {"--staged=x"},
		"an abbreviation --stag":  {"--stag"},
		"an abbreviation --sta":   {"--sta"},
		"an abbreviation --work":  {"--work"},
		"--ours":                  {"--staged", "--ours"},
		"--theirs":                {"--staged", "--theirs"},
		"--merge":                 {"--staged", "--merge"},
		"-m":                      {"--staged", "-m"},
		"--patch":                 {"--staged", "--patch"},
		"-p":                      {"--staged", "-p"},
		"--overlay":               {"--staged", "--overlay"},
		"--ignore-unmerged":       {"--staged", "--ignore-unmerged"},
		"--pathspec-from-file=x":  {"--staged", "--pathspec-from-file=x"},
		"--recurse-submodules":    {"--staged", "--recurse-submodules"},
		"--no-recurse-submodules": {"--staged", "--no-recurse-submodules"},
		"--force":                 {"--staged", "--force"},
		"-f":                      {"--staged", "-f"},
		"the end of the options":  {"--staged", "--end-of-options"},
		"a bundle":                {"-SW"},
	} {
		s := unstageSpec(absentRepo, "f")
		s.Opts = opts
		bad[name] = s
	}
	for name, s := range bad {
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want ErrInvalidSpec", name, err)
		}
	}
}

func TestAnUnstageOnAnUnbornBranchIsOneShape(t *testing.T) {
	good := removeSpec(absentRepo, "f")
	if err := good.validate(); err != nil {
		t.Fatal(err)
	}
	if got, want := buildArgv(good), []string{"rm", "--cached", "--", "f"}; !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if slices.Contains(buildArgv(good), "--end-of-options") || slices.Contains(buildArgv(good), "--no-recurse-submodules") {
		t.Errorf("rm takes neither the delimiter of the revisions nor the recursion option: %q", buildArgv(good))
	}
	for _, p := range []Profile{Read, Network, Commit} {
		if Allows(p, "rm") {
			t.Errorf("the %s profile lists rm: only WriteLocal unstages", p)
		}
	}

	bad := map[string]Spec{
		"no option":     {Repo: absentRepo, Profile: WriteLocal, Sub: "rm", Paths: []string{"f"}},
		"no path":       removeSpec(absentRepo),
		"two paths":     removeSpec(absentRepo, "a", "b"),
		"an empty path": removeSpec(absentRepo, ""),
		"a NUL":         removeSpec(absentRepo, "a\x00"),
		"a revision":    {Repo: absentRepo, Profile: WriteLocal, Sub: "rm", Opts: []string{"--cached"}, Revs: []string{"HEAD"}, Paths: []string{"f"}},
	}
	// what would remove a file from the work tree, a folder from the index, or hide a path git did not find
	for name, opts := range map[string][]string{
		"without --cached, -r":          {"-r"},
		"--cached and -r":               {"--cached", "-r"},
		"--cached and -f":               {"--cached", "-f"},
		"--cached and --force":          {"--cached", "--force"},
		"-f alone":                      {"-f"},
		"--cached and --ignore-unmatch": {"--cached", "--ignore-unmatch"},
		"--cached and -n":               {"--cached", "-n"},
		"--cached and --dry-run":        {"--cached", "--dry-run"},
		"--cached and --quiet":          {"--cached", "--quiet"},
		"--cached and -q":               {"--cached", "-q"},
		"--cached twice":                {"--cached", "--cached"},
		"--cached=x":                    {"--cached=x"},
		"an abbreviation --cache":       {"--cache"},
		"an abbreviation --cac":         {"--cac"},
		"--sparse":                      {"--cached", "--sparse"},
		"--pathspec-from-file=x":        {"--cached", "--pathspec-from-file=x"},
		"the end of the options":        {"--cached", "--end-of-options"},
		"a bundle":                      {"-rf"},
	} {
		s := removeSpec(absentRepo, "f")
		s.Opts = opts
		bad[name] = s
	}
	for name, s := range bad {
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want ErrInvalidSpec", name, err)
		}
	}
}

// Whatever the Spec holds, an accepted add, restore or rm is the exact form of its action, nothing between the verb and
// the delimiter but what the form names, and the paths are exactly the caller's, after the `--`.
func FuzzAStageSpec(f *testing.F) {
	f.Add(uint8(0), "", "", "f", "")
	f.Add(uint8(0), "-A", "", "f", "")
	f.Add(uint8(0), "-u", "--all", "f", "g")
	f.Add(uint8(0), "", "", "", "")
	f.Add(uint8(0), "", "", "-x", "a b")
	f.Add(uint8(1), "--staged", "", "f", "g")
	f.Add(uint8(1), "--staged", "--worktree", "f", "")
	f.Add(uint8(1), "--worktree", "", "f", "")
	f.Add(uint8(1), "--source=HEAD~1", "", "f", "")
	f.Add(uint8(1), "--staged", "", "", "")
	f.Add(uint8(2), "--cached", "", "f", "")
	f.Add(uint8(2), "--cached", "-r", "d", "")
	f.Add(uint8(2), "--cached", "", "a", "b")
	f.Add(uint8(2), "-f", "", "f", "")
	f.Add(uint8(0), "", "", "a\x00b", "")
	f.Add(uint8(1), "--staged", "", "HEAD", "--")
	f.Fuzz(func(t *testing.T, kind uint8, o1, o2, p1, p2 string) {
		sub := [...]string{"add", "restore", "rm"}[int(kind)%3]
		var opts, paths []string
		for _, o := range []string{o1, o2} {
			if o != "" {
				opts = append(opts, o)
			}
		}
		for _, p := range []string{p1, p2} {
			if p != "" {
				paths = append(paths, p)
			}
		}
		s := Spec{Repo: absentRepo, Profile: WriteLocal, Sub: sub, Opts: opts, Paths: paths}
		if s.validate() != nil {
			return
		}
		if len(paths) == 0 || len(s.Revs) != 0 {
			t.Fatalf("%s accepted with paths %q and revisions %q", sub, paths, s.Revs)
		}
		var head []string
		switch sub {
		case "add":
			head = []string{"add"}
			if len(opts) != 0 {
				t.Fatalf("add accepted with the options %q", opts)
			}
		case "restore":
			head = []string{"restore", "--no-recurse-submodules", "--staged"}
			if !slices.Equal(opts, []string{"--staged"}) {
				t.Fatalf("restore accepted with the options %q", opts)
			}
		case "rm":
			head = []string{"rm", "--cached"}
			if !slices.Equal(opts, []string{"--cached"}) || len(paths) != 1 {
				t.Fatalf("rm accepted with the options %q and the paths %q", opts, paths)
			}
		}
		want := append(append(slices.Clone(head), "--"), paths...)
		if got := buildArgv(s); !slices.Equal(got, want) {
			t.Fatalf("argv = %q, want %q", got, want)
		}
	})
}

// The executor's three closed forms must not take away what other subcommands accept: a refused option is a prefix
// of nothing the rules allow. The plan names `--all` for the refusal list, which `check-attr` and `branch` take
// (and `git branch --all` is a read the view uses): this guard is what tells the coder to name the refusal in
// checkAdd instead.
func TestNoRefusedOptionIsAPrefixOfAnAllowedOption(t *testing.T) {
	for p, subs := range rules {
		for sub, rl := range subs {
			for name := range rl.opts {
				if !strings.HasPrefix(name, "--") {
					continue
				}
				if refusedOpt(name) {
					t.Errorf("%s %s lists %s, which refusedOpts (or a longer refused option it prefixes) would refuse before the rule is read", p, sub, name)
				}
			}
		}
	}
}

// Proofs on git itself: what the closed forms do on a real repository, the view's way (the executor), and what the
// options they no longer take would have done (the raw command is the control that the premise holds).

// The form stages the files it is given and no other; an ignored file is refused by git, never forced in.
func TestTheStageFormsNeverForceAndNeverWidenOnGit(t *testing.T) {
	r := newRepo(t)
	r.WriteFile(".gitignore", "ign\n")
	r.WriteFile("ign", "ignored\n")
	r.WriteFile("a", "a\n")
	r.WriteFile("b", "b\n")
	r.WriteFile("c", "c\n")
	r.WriteFile("README.md", "# edited\n")
	before := indexPaths(t, r)

	res, err := Run(t.Context(), stageSpec(r.Root, "ign"))
	var exit *ExitError
	if !errors.As(err, &exit) || exit.Code != 1 {
		t.Fatalf("add of an ignored file: err = %v, want git's refusal (exit 1)\n%s", err, res.Stderr)
	}
	if !strings.Contains(res.Stderr, "The following paths are ignored by one of your .gitignore files:") {
		t.Errorf("stderr = %q: the ignored list the view reads is not there", res.Stderr)
	}
	if after := indexPaths(t, r); !slices.Equal(after, before) {
		t.Errorf("an ignored file was staged: %q, was %q", after, before)
	}

	mustRun(t, stageSpec(r.Root, "a"))
	if after, want := indexPaths(t, r), append(slices.Clone(before), "a"); !slices.Equal(after, sortedCopy(want)) {
		t.Errorf("add -- a staged %q, want only a on top of %q", after, before)
	}
	// the other files, untracked or modified, are as they were
	if got := r.Git("status", "--porcelain", "-z", "--", "b", "c", "README.md"); !strings.Contains(got, "?? b") || !strings.Contains(got, "?? c") || !strings.Contains(got, " M README.md") {
		t.Errorf("a file that was not named changed: %q", got)
	}
	// a list is all or nothing: one missing path and not even the other one is staged
	_, err = Run(t.Context(), stageSpec(r.Root, "b", "nope"))
	if !errors.As(err, &exit) || exit.Code != 128 {
		t.Fatalf("add of a list with a missing path: err = %v, want git's refusal (exit 128)", err)
	}
	if slices.Contains(indexPaths(t, r), "b") {
		t.Error("b was staged although the command failed: a list is not all or nothing")
	}
}

func sortedCopy(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

// An option of `add` is refused BEFORE git starts, so the work tree and the index are untouched: the form has none.
// The ones that matter are the forcing of an ignored file (`-f`), the empty entry of `-N`, the re-reading of the
// tracked files of `--renormalize` and the pathspec file. The raw command is the control for the first: plain git
// does force an ignored file in with `-f`.
func TestAnOptionOfAddIsRefusedAndStagesNothing(t *testing.T) {
	r := newRepo(t)
	r.WriteFile(".gitignore", "ign\n")
	r.WriteFile("ign", "ignored\n")
	r.WriteFile("a", "a\n")
	r.WriteFile("b", "b\n")
	r.WriteFile("README.md", "# edited\n")
	before := indexPaths(t, r)

	// the control, on another repository so that the tests below keep a clean index
	control := newRepo(t)
	control.WriteFile(".gitignore", "ign\n")
	control.WriteFile("ign", "ignored\n")
	control.Git("add", "-f", "--", "ign")
	if got := indexPaths(t, control); !slices.Contains(got, "ign") {
		t.Fatalf("control: `git add -f -- ign` did not force the ignored file in (%q): the premise of the test is gone", got)
	}

	for _, opt := range []string{"-A", "--all", "-u", "--update", "-N", "--intent-to-add", "-f", "--force", "--renormalize", "--sparse"} {
		s := stageSpec(r.Root, "a")
		s.Opts = []string{opt}
		if _, err := Run(t.Context(), s); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("add %s: err = %v, want ErrInvalidSpec", opt, err)
		}
		if after := indexPaths(t, r); !slices.Equal(after, before) {
			t.Fatalf("add %s changed the index: %q, was %q", opt, after, before)
		}
	}
	// the forcing of an ignored file, spelled with the path of the ignored file itself
	s := stageSpec(r.Root, "ign")
	s.Opts = []string{"--force"}
	if _, err := Run(t.Context(), s); !errors.Is(err, ErrInvalidSpec) {
		t.Errorf("add --force -- ign: err = %v, want ErrInvalidSpec", err)
	}
	if slices.Contains(indexPaths(t, r), "ign") {
		t.Error("an ignored file was forced into the index")
	}
}

// An unstage never touches the work tree, and a restore that could ("--worktree", "-W") or that reads another
// commit ("--source") is refused. Control: plain git does discard the edit with `--worktree`.
func TestAnUnstageCannotDiscardTheWorkTree(t *testing.T) {
	// the control
	control := newRepo(t)
	control.WriteFile("README.md", "# the user's edit\n")
	control.Git("add", "--", "README.md")
	control.Git("restore", "--staged", "--worktree", "--", "README.md")
	if b, err := os.ReadFile(control.Path("README.md")); err != nil || strings.Contains(string(b), "the user's edit") {
		t.Fatalf("control: plain git did not discard the edit (%q, %v): the premise of the test is gone", b, err)
	}

	r := newRepo(t)
	r.WriteFile("README.md", "# the user's edit\n")
	r.Git("add", "--", "README.md")
	for _, opts := range [][]string{{"--staged", "--worktree"}, {"--staged", "-W"}, {"--worktree"}, {"-W"}, {"--staged", "--source=HEAD~1"}, {"--source=HEAD~1"}} {
		s := unstageSpec(r.Root, "README.md")
		s.Opts = opts
		if _, err := Run(t.Context(), s); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("restore %q: err = %v, want ErrInvalidSpec", opts, err)
		}
		if b, err := os.ReadFile(r.Path("README.md")); err != nil || string(b) != "# the user's edit\n" {
			t.Fatalf("restore %q reached the work tree: %q, %v", opts, b, err)
		}
	}
	// and the real one leaves the edit where it is, unstaged
	mustRun(t, unstageSpec(r.Root, "README.md"))
	if b, err := os.ReadFile(r.Path("README.md")); err != nil || string(b) != "# the user's edit\n" {
		t.Fatalf("the unstage changed the work tree: %q, %v", b, err)
	}
	if got := r.Git("status", "--porcelain", "--", "README.md"); got != " M README.md" {
		t.Errorf("status after the unstage = %q, want an unstaged modification", got)
	}
}

// `rm --cached -r` takes a whole folder out of the index; the form takes one named path and never recurses.
func TestAnUnstageOnAnUnbornBranchNeverRecursesAndNeverTouchesTheWorkTree(t *testing.T) {
	r := gitrepo.Unborn(t)
	r.WriteFile("d/one", "1\n")
	r.WriteFile("d/two", "2\n")
	r.Git("--literal-pathspecs", "add", "--", "d/one", "d/two")
	before := indexPaths(t, r)

	for _, opts := range [][]string{{"--cached", "-r"}, {"--cached", "--ignore-unmatch"}, {"-r"}, {"--cached", "-f"}, {"--cached", "--force"}} {
		s := removeSpec(r.Root, "d")
		s.Opts = opts
		if _, err := Run(t.Context(), s); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("rm %q -- d: err = %v, want ErrInvalidSpec", opts, err)
		}
		if after := indexPaths(t, r); !slices.Equal(after, before) {
			t.Fatalf("rm %q changed the index: %q, was %q", opts, after, before)
		}
	}
	// a folder named without `-r` is git's own refusal: nothing removed
	if _, err := Run(t.Context(), removeSpec(r.Root, "d")); err == nil {
		t.Error("rm --cached -- d (a folder) succeeded")
	}
	if after := indexPaths(t, r); !slices.Equal(after, before) {
		t.Fatalf("rm of a folder changed the index: %q, was %q", after, before)
	}
	// the file form unstages that file only and leaves it on disk
	mustRun(t, removeSpec(r.Root, "d/one"))
	if after := indexPaths(t, r); slices.Contains(after, "d/one") || !slices.Contains(after, "d/two") {
		t.Errorf("rm --cached -- d/one left the index at %q", after)
	}
	if _, err := os.Stat(r.Path("d", "one")); err != nil {
		t.Errorf("the file is gone from the work tree: %v", err)
	}
}

// A file name is a name, for every form: nothing is read as an option, a glob or a pathspec magic. The same ten names
// for add, restore and rm; each is staged ALONE and unstaged ALONE (measured: docs/measurements/2026-12-11-stage-unstage.md).
func TestHostileNamesAreLiteralForEveryStageForm(t *testing.T) {
	skip.OnWindows(t, "names with *, ? and : are not valid file names on Windows")
	names := []string{"-x", "*", "?", "[", "a b", ":(top)x", ":/x", "HEAD", "--", "-"}

	t.Run("add and restore --staged", func(t *testing.T) {
		r := newRepo(t)
		for _, n := range names {
			r.WriteFile(n, "x\n")
		}
		base := indexPaths(t, r)
		for _, n := range names {
			mustRun(t, stageSpec(r.Root, n))
			want := sortedCopy(append(slices.Clone(base), n))
			if got := indexPaths(t, r); !slices.Equal(got, want) {
				t.Fatalf("add -- %q staged %q, want %q", n, got, want)
			}
			mustRun(t, unstageSpec(r.Root, n))
			if got := indexPaths(t, r); !slices.Equal(got, base) {
				t.Fatalf("restore --staged -- %q left %q, want %q", n, got, base)
			}
		}
	})
	t.Run("rm --cached on a branch with no commit", func(t *testing.T) {
		r := gitrepo.Unborn(t)
		for _, n := range names {
			r.WriteFile(n, "x\n")
		}
		base := indexPaths(t, r)
		for _, n := range names {
			r.Git("--literal-pathspecs", "add", "--", n)
			if got := indexPaths(t, r); !slices.Contains(got, n) {
				t.Fatalf("setup: %q was not staged (%q)", n, got)
			}
			mustRun(t, removeSpec(r.Root, n))
			if got := indexPaths(t, r); !slices.Equal(got, base) {
				t.Fatalf("rm --cached -- %q left %q, want %q", n, got, base)
			}
		}
	})
}

// A staged rename is two entries: unstaging the new name alone leaves the deletion of the old one (measured), both
// in one command gives the index back as it was before the move (Q5).
func TestUnstagingBothPathsOfARenameRestoresTheIndex(t *testing.T) {
	r := newRepo(t)
	original := indexPaths(t, r)
	r.Git("mv", "README.md", "MOVED.md")
	if got := r.Git("status", "--porcelain"); !strings.HasPrefix(got, "R  README.md -> MOVED.md") {
		t.Fatalf("setup: status = %q", got)
	}
	mustRun(t, unstageSpec(r.Root, "README.md", "MOVED.md"))
	if got := indexPaths(t, r); !slices.Equal(got, original) {
		t.Errorf("index = %q, want the original %q", got, original)
	}
	if got := r.Git("status", "--porcelain"); !strings.Contains(got, " D README.md") || !strings.Contains(got, "?? MOVED.md") {
		t.Errorf("status = %q: the work tree keeps the move, the index does not", got)
	}
}

// An arguments list the system refuses is an error and stages nothing: the form has no upper bound of its own (the
// bound of "stage all" is the view's, MaxStageArgBytes, which keeps the list under what a system accepts).
func TestAnArgumentListTheSystemRefusesStagesNothing(t *testing.T) {
	skip.OnWindows(t, "the limit of a Windows command line is another one (D-b of the plan)")
	r := newRepo(t)
	r.WriteFile("real.txt", "x\n")
	paths := []string{"real.txt"}
	for i := 0; i < 150000; i++ {
		paths = append(paths, fmt.Sprintf("a-rather-long-name-for-a-path/%032d", i))
	}
	if _, err := Run(t.Context(), stageSpec(r.Root, paths...)); err == nil {
		t.Fatal("a list of 150000 paths was accepted by the system")
	}
	if slices.Contains(indexPaths(t, r), "real.txt") {
		t.Error("a command that did not start staged a file")
	}
}

// The three forms read no object a partial clone does not hold: nothing is downloaded, on any git (the Network
// profile alone allows a protocol). The test of the other write forms, TestAWriteOfAPartialCloneDownloadsNothingOnAnyGit,
// needs a control that downloads; none of these three does, since staging reads the work tree and the index.
func TestTheStageFormsOfAPartialCloneDownloadNothing(t *testing.T) {
	r := gitrepo.Partial(t)
	r.Remotes["origin"].CommitFile("README.md", "# edited at the source\n", "edit the readme")
	r.Git("fetch", "-q", "origin")
	r.WriteFile("README.md", "# edited here\n")
	r.WriteFile("new.txt", "new\n")
	before := missingObjects(t, r)
	if before == 0 {
		t.Fatal("control: the clone holds every object; this test proves nothing")
	}
	for _, s := range []Spec{stageSpec(r.Root, "README.md", "new.txt"), unstageSpec(r.Root, "README.md", "new.txt")} {
		_, err := Run(t.Context(), s)
		notRefused(t, s.Sub, err)
		if after := missingObjects(t, r); after != before {
			t.Fatalf("%s downloaded objects: %d missing before, %d after", s.Sub, before, after)
		}
	}
	r.Git("--literal-pathspecs", "add", "--", "new.txt")
	_, err := Run(t.Context(), removeSpec(r.Root, "new.txt"))
	notRefused(t, "rm", err)
	if after := missingObjects(t, r); after != before {
		t.Fatalf("rm downloaded objects: %d missing before, %d after", before, after)
	}
}
