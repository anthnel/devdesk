package gitexec

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The executor's half of the deletion of a branch in the git view (GG-29, DEVDESK-931). The contract the tests hold,
// for the code to be written against:
//
//	func checkBranchDelete(s Spec) error   // branch.go, called by checkBranch BEFORE the exemption of branchForms
//
// A `branch` Spec of the WriteLocal profile that gives `--delete` is exactly one shape and no other:
//
//	branch --delete --end-of-options <name>
//
//   - Opts is EXACTLY ["--delete"]: no `--quiet` (the view reads the `Deleted branch` line), no `--remotes` or `-r`
//     (a remote-tracking branch is never deleted), no `--all`, `--list`, `--merged`, `--format`, `--track`, `--no-track`,
//     and not `--delete` twice; `-d`, `-D`, `--force`, `-f`, abbreviations (`--del`) and `--delete=x` are refused, as the
//     closed list of the rule already refuses them (`--force` and `-D` are not, and never will be, in it);
//   - one revision, the name of a local branch a switch may be given (SwitchableBranch: not `HEAD`, `-`, `@` or `@{-1}`,
//     which git EXPANDS into the previous branch: `branch -d @{-1}` deletes it), and no path. A name that starts with a
//     dash is literal after `--end-of-options` (measured: `-x` is deleted), and a name that is a whole hash too;
//   - before this story `--delete` was one of the branchForms that exempt a Spec from the creation shape, so
//     `--delete --remotes x y` and `--delete --all` passed with no judgement at all. It is judged now, whatever
//     branchForms holds.
//
// The form, measured on git 2.47.3: `Deleted branch feat (was 1a2b3c4).` on standard output, exit 1 and nothing
// deleted for a branch that is not merged (`not fully merged`), for the current branch and for one another work tree
// has, and with several names git deletes the ones it can and fails for the others: one name is the only safe shape.

func deleteSpec(root, name string, opts ...string) Spec {
	if opts == nil {
		opts = []string{"--delete"}
	}
	return Spec{Repo: root, Profile: WriteLocal, Sub: "branch", Opts: opts, Revs: []string{name}}
}

func TestADeletionIsOneShapeOnly(t *testing.T) {
	good := deleteSpec(absentRepo, "feature/x")
	if err := good.validate(); err != nil {
		t.Fatal(err)
	}
	want := []string{"branch", "--delete", "--end-of-options", "feature/x"}
	if got := buildArgv(good); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if got := buildArgv(good); slices.Contains(got, "--") || slices.Contains(got, "--no-recurse-submodules") {
		t.Errorf("a deletion carries a delimiter or an option the form does not take: %q", got)
	}

	rev := func(revs ...string) Spec {
		return Spec{Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--delete"}, Revs: revs}
	}
	bad := map[string]Spec{
		// what the closed list refuses already, here to keep it so
		"-d":                  deleteSpec(absentRepo, "x", "-d"),
		"-D":                  deleteSpec(absentRepo, "x", "-D"),
		"--force":             deleteSpec(absentRepo, "x", "--delete", "--force"),
		"-f":                  deleteSpec(absentRepo, "x", "--delete", "-f"),
		"-df":                 deleteSpec(absentRepo, "x", "-df"),
		"-dq":                 deleteSpec(absentRepo, "x", "-dq"),
		"--del":               deleteSpec(absentRepo, "x", "--del"),
		"--dele":              deleteSpec(absentRepo, "x", "--dele"),
		"--delete=x":          deleteSpec(absentRepo, "x", "--delete=x"),
		"--delete, -D":        deleteSpec(absentRepo, "x", "--delete", "-D"),
		"--delete, --force-d": deleteSpec(absentRepo, "x", "--delete", "--force-delete"),
		// what the exemption of branchForms let through until now
		"--delete --remotes":         deleteSpec(absentRepo, "x", "--delete", "--remotes"),
		"--delete -r":                deleteSpec(absentRepo, "x", "--delete", "-r"),
		"-r first":                   deleteSpec(absentRepo, "x", "-r", "--delete"),
		"--delete --all":             deleteSpec(absentRepo, "x", "--delete", "--all"),
		"--delete -a":                deleteSpec(absentRepo, "x", "--delete", "-a"),
		"--delete --list":            deleteSpec(absentRepo, "x", "--delete", "--list"),
		"--list first":               deleteSpec(absentRepo, "x", "--list", "--delete"),
		"--delete --merged":          deleteSpec(absentRepo, "x", "--delete", "--merged="+fullHash40),
		"--delete --no-merged":       deleteSpec(absentRepo, "x", "--delete", "--no-merged="+fullHash40),
		"--delete --contains":        deleteSpec(absentRepo, "x", "--delete", "--contains="+fullHash40),
		"--delete --format":          deleteSpec(absentRepo, "x", "--delete", "--format=%(refname)"),
		"--delete --track":           deleteSpec(absentRepo, "x", "--delete", "--track"),
		"--delete --no-track":        deleteSpec(absentRepo, "x", "--delete", "--no-track"),
		"--delete --show-current":    deleteSpec(absentRepo, "x", "--delete", "--show-current"),
		"--delete --set-upstream-to": deleteSpec(absentRepo, "x", "--delete", "--set-upstream-to=origin/main"),
		"--delete --unset-upstream":  deleteSpec(absentRepo, "x", "--delete", "--unset-upstream"),
		// --quiet would hide the line the view reads
		"--delete --quiet": deleteSpec(absentRepo, "x", "--delete", "--quiet"),
		"--delete -q":      deleteSpec(absentRepo, "x", "--delete", "-q"),
		"--delete twice":   deleteSpec(absentRepo, "x", "--delete", "--delete"),
		// the shape of the revisions and the paths
		"no name":                 rev(),
		"two names":               rev("a", "b"),
		"three names":             rev("a", "b", "c"),
		"a name and a hash":       rev("a", fullHash40),
		"a pattern and a name":    rev("feat*", "x"),
		"a path":                  {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--delete"}, Revs: []string{"x"}, Paths: []string{"f"}},
		"a path and no name":      {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--delete"}, Paths: []string{"f"}},
		"--delete --remotes x y":  {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--delete", "--remotes"}, Revs: []string{"x", "y"}},
		"--delete --all, no name": {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--delete", "--all"}},
		"--delete, no name":       {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--delete"}},
	}
	for name, s := range bad {
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want ErrInvalidSpec", name, err)
		}
	}
}

// The name of a deletion is the name of a local branch and git takes it literally: what git would EXPAND is refused
// (`@{-1}` is the previous branch, measured), and so is anything a reference cannot be named with. A leading dash is
// literal after `--end-of-options`.
func TestADeletionNameIsLiteralAndChecked(t *testing.T) {
	for _, name := range []string{"HEAD", "-", "@", "@{-1}", "@{-2}", "@{u}", "@{upstream}", "a..b", "a b", "a\tb", "a\x01b", "a\x1bb", "a\x7fb",
		"a\u202eb", "a\u200bb", "a~1", "a^", "a:b", "a?b", "a*b", "a[b", "a\\b", "a.lock", "a/b.lock", "a//b", "/a", "a/", ".a", "a/.b",
		"a.", "a@{1}", "a\xffb", "", strings.Repeat("x", 256), "HEAD~1", "HEAD^"} {
		if name == "" {
			continue // an empty revision is refused by every Spec, and not this rule's
		}
		if err := deleteSpec(absentRepo, name).validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%.40q: err = %v, want ErrInvalidSpec", name, err)
		}
	}
	for _, name := range []string{"-x", "--force", "-D", "-d", "feature/x", "fonctionnalité", "日本語", "x-", "a@b", "v1.2", "Main",
		"a/" + fullHash40, fullHash40, strings.ToUpper(fullHash40), fullHash64, strings.Repeat("x", 255)} {
		s := deleteSpec(absentRepo, name)
		if err := s.validate(); err != nil {
			t.Errorf("%q: %v", name, err)
			continue
		}
		argv := buildArgv(s)
		if argv[len(argv)-1] != name || argv[len(argv)-2] != "--end-of-options" {
			t.Errorf("the name is not carried after --end-of-options: %q", argv)
		}
	}
}

// A deletion Spec is accepted exactly when its name is one a switch may be given and the Spec is the one shape.
func FuzzADeletionSpec(f *testing.F) {
	for _, s := range []string{"main", "feature/x", "-x", "-", "HEAD", "@", "@{-1}", "refs/heads/x", "a b", "a..b", "a.lock", "a\x00b", "",
		"a//b", "\u202e", "fonctionnalité", "x_HEAD", fullHash40, strings.Repeat("x", 256), "--", "--force", "-D"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		err := deleteSpec(absentRepo, name).validate()
		if name == "" || name == "--" || strings.ContainsRune(name, 0) {
			if err == nil {
				t.Fatalf("%q is accepted", name)
			}
			return
		}
		if want := SwitchableBranch(name); (err == nil) != want {
			t.Fatalf("%q: SwitchableBranch = %v and the deletion Spec says %v", name, want, err)
		}
		if err == nil {
			argv := buildArgv(deleteSpec(absentRepo, name))
			if argv[len(argv)-2] != "--end-of-options" || argv[len(argv)-1] != name {
				t.Fatalf("the name is not carried literally: %q", argv)
			}
		}
	})
}

// The form is judged whatever else the Spec holds: a deletion is never exempt from the shape because of another
// form of branchForms, and a Spec of branchForms that does not delete is judged as before.
func TestADeletionIsNoLongerExemptFromTheShape(t *testing.T) {
	for _, other := range []string{"--list", "--all", "-a", "--remotes", "-r", "--show-current",
		"--contains=" + fullHash40, "--merged=" + fullHash40, "--no-merged=" + fullHash40, "--set-upstream-to=main", "--unset-upstream"} {
		for _, revs := range [][]string{nil, {"x"}, {"x", "y"}, {"x", fullHash40}} {
			s := Spec{Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--delete", other}, Revs: revs}
			if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("--delete %s with %q: err = %v, want ErrInvalidSpec", other, revs, err)
			}
		}
	}
	// and the forms that do not delete are what they were
	for name, s := range map[string]Spec{
		"list a pattern": {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--list"}, Revs: []string{"feat*"}},
		"show current":   {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--show-current"}},
		"all":            {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"-a"}},
		"remotes":        {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--remotes"}},
		"contains":       {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--contains=" + fullHash40}},
	} {
		if err := s.validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Real git, the command the view sends: the branch is gone, its line is on standard output, and nothing else moved:
// not HEAD, not the other branches, not the work tree. A file called like a branch is no path to a deletion
// (`git branch --delete x` never reads a pathspec), and a branch whose name starts with a dash is deleted by its
// own name and not taken for an option.
func TestTheDeletionRunsOnGitAsBuilt(t *testing.T) {
	r := gitrepo.New(t)
	tip := r.Head()
	r.Git("branch", "feat", tip)
	r.Git("branch", "feature/deep/x", tip)
	r.Git("update-ref", "refs/heads/-x", tip)
	r.Git("update-ref", "refs/heads/"+fullHash40, tip)
	r.Git("branch", "keep", tip)
	r.WriteFile("feat", "a file called like the branch\n")
	r.WriteFile("-x", "a file called like an option\n")
	r.WriteFile("README.md", "edited, not staged\n")
	refs := func() []string {
		return strings.Split(r.Git("for-each-ref", "--format=%(refname) %(objectname)"), "\n")
	}
	statusBefore, headBefore := r.Git("status", "--porcelain"), r.Git("symbolic-ref", "HEAD")

	for _, name := range []string{"feat", "feature/deep/x", "-x", fullHash40} {
		before := refs()
		s := deleteSpec(r.Root, name)
		res, err := Run(t.Context(), s)
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, res.Stderr)
		}
		if !strings.Contains(res.Stdout, "Deleted branch "+name+" (was "+tip[:7]) {
			t.Errorf("%s: standard output = %q, want the `Deleted branch` line the view reads", name, res.Stdout)
		}
		if out := r.Try("rev-parse", "--verify", "-q", "refs/heads/"+name); out.Err == nil {
			t.Errorf("%s is still there", name)
		}
		after := refs()
		if len(after) != len(before)-1 {
			t.Errorf("%s: %d references before, %d after:\n%q", name, len(before), len(after), after)
		}
		for _, line := range after {
			if !slices.Contains(before, line) {
				t.Errorf("%s: %q appeared", name, line)
			}
		}
		if !slices.Contains(after, "refs/heads/keep "+tip) || !slices.Contains(after, "refs/heads/main "+tip) {
			t.Errorf("%s: another branch moved: %q", name, after)
		}
	}
	if got := r.Git("symbolic-ref", "HEAD"); got != headBefore {
		t.Errorf("HEAD moved to %s", got)
	}
	if got := r.Git("status", "--porcelain"); got != statusBefore {
		t.Errorf("the status changed:\n%s\nwas\n%s", got, statusBefore)
	}
	for file, want := range map[string]string{"feat": "a file called like the branch\n", "-x": "a file called like an option\n", "README.md": "edited, not staged\n"} {
		if got := readFile(t, r.Path(file)); got != want {
			t.Errorf("%s changed: %q", file, got)
		}
	}
}

// What the safe delete refuses, git refuses through the executor too and nothing is deleted: a branch that is not
// merged into HEAD, the current branch. The control is the forced delete, which plain git runs and the executor
// cannot.
func TestADeletionIsGitsSafeDeleteAndNeverForces(t *testing.T) {
	r := gitrepo.New(t)
	base := r.Head()
	r.Git("branch", "unmerged", base)
	r.Git("branch", "merged", base)
	r.Git("switch", "-q", "unmerged")
	ahead := r.CommitFile("only-here.txt", "x\n", "a commit only unmerged has")
	r.Git("switch", "-q", "main")
	refs := func() string { return r.Git("for-each-ref", "--format=%(refname) %(objectname)") }
	before := refs()

	for name, branch := range map[string]string{"not merged": "unmerged", "the current branch": "main"} {
		res, err := Run(t.Context(), deleteSpec(r.Root, branch))
		var exit *ExitError
		if !errors.As(err, &exit) {
			t.Errorf("%s: err = %v, stdout %q, want git's refusal", name, err, res.Stdout)
		}
		if got := refs(); got != before {
			t.Errorf("%s: the references changed:\n%s\nwas\n%s", name, got, before)
		}
	}
	// the control: the forced delete of plain git removes the branch the safe one refused, and that is the whole reason
	// the executor has no way to spell it
	if out := r.Try("branch", "-D", "unmerged"); out.Err != nil {
		t.Fatalf("control: %v\n%s", out.Err, out.Stderr)
	}
	if got := r.Try("rev-parse", "--verify", "-q", ahead); got.Err != nil {
		t.Fatalf("control: the commit is gone: %v", got.Err)
	}
	if out := r.Try("rev-parse", "--verify", "-q", "refs/heads/unmerged"); out.Err == nil {
		t.Fatal("control: -D did not delete the branch, so the test proves nothing")
	}
	// and the one that is merged goes
	if res, err := Run(t.Context(), deleteSpec(r.Root, "merged")); err != nil {
		t.Fatalf("%v\n%s", err, res.Stderr)
	}
}

// A name that looks like a remote-tracking branch deletes nothing of refs/remotes: without --remotes git looks under
// refs/heads/ only, so `origin/main` is "not found" (or the local branch of that very name), and the executor has no
// --remotes. The control is the plain `branch -d -r`, which does delete the remote-tracking reference.
func TestADeletionNeverReachesARemoteTrackingBranch(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	tip := r.Git("rev-parse", "refs/remotes/origin/main")
	remoteRefs := func() string {
		return r.Git("for-each-ref", "--format=%(refname) %(objectname)", "refs/remotes/", "refs/tags/")
	}
	before := remoteRefs()
	if before == "" {
		t.Fatal("the harness has no remote-tracking reference")
	}

	for _, name := range []string{"origin/main", "remotes/origin/main", "refs/remotes/origin/main"} {
		_, err := Run(t.Context(), deleteSpec(r.Root, name))
		var exit *ExitError
		if !errors.As(err, &exit) {
			t.Errorf("%s: err = %v, want git's refusal (no such local branch)", name, err)
		}
		if got := remoteRefs(); got != before {
			t.Errorf("%s: the remote-tracking references changed:\n%s\nwas\n%s", name, got, before)
		}
	}
	// a LOCAL branch called origin/main is deleted, the remote-tracking one stays
	r.Git("update-ref", "refs/heads/origin/main", tip)
	if res, err := Run(t.Context(), deleteSpec(r.Root, "origin/main")); err != nil {
		t.Fatalf("%v\n%s", err, res.Stderr)
	}
	if out := r.Try("rev-parse", "--verify", "-q", "refs/heads/origin/main"); out.Err == nil {
		t.Error("the local branch of that name is still there")
	}
	if got := remoteRefs(); got != before {
		t.Errorf("the remote-tracking references changed:\n%s\nwas\n%s", got, before)
	}
	// the control
	if out := r.Try("branch", "-d", "-r", "origin/main"); out.Err != nil {
		t.Fatalf("control: %v\n%s", out.Err, out.Stderr)
	}
	if got := remoteRefs(); got == before {
		t.Error("control: plain git did not delete the remote-tracking branch, so the test proves nothing")
	}
}

// With several names git deletes the ones it can and fails for the others, and nothing says which: the shape takes one
// name, and a raw git given two (the control) shows why.
func TestOneNameIsTheOnlySafeShapeBecauseGitDeletesWhatItCanOfSeveral(t *testing.T) {
	r := gitrepo.New(t)
	r.Git("branch", "feat", r.Head())
	before := r.Git("for-each-ref", "--format=%(refname)")
	s := Spec{Repo: r.Root, Profile: WriteLocal, Sub: "branch", Opts: []string{"--delete"}, Revs: []string{"feat", "nosuch"}}
	if _, err := Run(t.Context(), s); !errors.Is(err, ErrInvalidSpec) {
		t.Errorf("err = %v, want ErrInvalidSpec", err)
	}
	if got := r.Git("for-each-ref", "--format=%(refname)"); got != before {
		t.Errorf("the references changed:\n%s\nwas\n%s", got, before)
	}
	// the control: raw git, two names, one of them unknown: exit 1 and feat is gone all the same
	out := r.Try("branch", "--delete", "--end-of-options", "feat", "nosuch")
	if out.Err == nil || r.Try("rev-parse", "--verify", "-q", "refs/heads/feat").Err == nil {
		t.Fatal("control: git did not delete the one it could and fail for the other, so the premise of the shape is gone")
	}
}
