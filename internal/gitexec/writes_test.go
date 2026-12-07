package gitexec

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-9 (DEVDESK-909): what a write runs. The three profiles that change something, WriteLocal,
// Network and Commit, carry the same switches as Read where a write could start something, and
// these tests show it on git itself, not on the list the code holds.

var writeProfiles = []Profile{WriteLocal, Network, Commit}

// usageMentions says whether `git <sub> -h` names the option: the one authority on whether
// a form accepts it.
func usageMentions(t *testing.T, sub, needle string) bool {
	t.Helper()
	args := append(strings.Fields(sub), "-h")
	out, _ := exec.Command("git", args...).CombinedOutput() //nolint:gosec // git, asked for its own usage text
	if !strings.Contains(string(out), "usage:") {
		t.Fatalf("git %s -h printed no usage: %q", sub, out)
	}
	return strings.Contains(string(out), needle)
}

// A switch and a restore update the submodules of the work tree, a fetch and a push fetch or
// push their commits: each gets --no-recurse-submodules from the executor, and only the forms
// that accept the option do (a form that does not know it fails on it). git is asked which
// forms accept it, so a write form added later that does is caught here.
func TestTheRecursionOptionIsForcedWhereGitAcceptsIt(t *testing.T) {
	// `branch` takes --recurse-submodules from a newer git than the minimum, which the
	// minimum refuses as an unknown option: it cannot be forced, and submodule.recurse=false
	// (a setting every profile carries) keeps its experimental propagation off.
	newerOnly := map[string]bool{"branch": true}
	for _, p := range writeProfiles {
		for sub := range rules[p] {
			forced := slices.Contains(buildArgv(Spec{Profile: p, Sub: sub}), "--no-recurse-submodules")
			accepts := usageMentions(t, sub, "recurse-submodules")
			switch {
			case forced && !accepts:
				t.Errorf("%s %s: the option is forced and this git does not accept it", p, sub)
			case accepts && !forced && !newerOnly[sub]:
				t.Errorf("%s %s: git accepts --recurse-submodules and the executor does not force it off", p, sub)
			}
		}
	}
	for _, c := range []struct {
		p   Profile
		sub string
	}{{WriteLocal, "switch"}, {WriteLocal, "restore"}, {Network, "fetch"}, {Network, "push"}} {
		if argv := buildArgv(Spec{Profile: c.p, Sub: c.sub}); !slices.Contains(argv, "--no-recurse-submodules") {
			t.Errorf("%s %s: %q", c.p, c.sub, argv)
		}
	}
}

// The option is the executor's: a caller that spells it is refused, as is any other option the
// closed list does not have, so nothing can ask for the opposite either.
func TestACallerCannotSpellTheRecursionOption(t *testing.T) {
	for _, c := range []struct {
		p   Profile
		sub string
	}{{WriteLocal, "switch"}, {WriteLocal, "restore"}, {Network, "fetch"}, {Network, "push"}} {
		for _, opt := range []string{"--no-recurse-submodules", "--recurse-submodules", "--recurse-submodules=on-demand"} {
			s := Spec{Repo: "/x", Profile: c.p, Sub: c.sub, Opts: []string{opt}, Revs: []string{"a", "b"}}
			if err := s.validate(); err == nil {
				t.Errorf("%s %s %s was accepted", c.p, c.sub, opt)
			}
		}
	}
}

// The settings that keep the maintenance and the recursion off are the ones git reports in
// force, in every write profile, over a repository that asks for the opposite.
func TestGitSeesTheWriteSettingsOfEveryWriteProfile(t *testing.T) {
	useGlobalConfig(t, "")
	want := map[string]string{
		"gc.auto":                 "0",
		"maintenance.auto":        "false",
		"submodule.recurse":       "false",
		"fetch.recurseSubmodules": "no",
		"push.recurseSubmodules":  "no",
	}
	hooks, err := emptyHooksDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range writeProfiles {
		t.Run(p.String(), func(t *testing.T) {
			r := newRepo(t)
			for k, v := range map[string]string{"gc.auto": "1", "maintenance.auto": "true", "submodule.recurse": "true",
				"fetch.recurseSubmodules": "on-demand", "push.recurseSubmodules": "on-demand"} {
				r.SetConfig(k, v)
			}
			env := environment(os.Environ(), p, mustProfileConfig(p, hooks, nil), "")
			for key, v := range want {
				cmd := exec.Command("git", "config", "--get", key) //nolint:gosec // git, asked for the settings of the profile
				cmd.Dir, cmd.Env = r.Root, env
				out, err := cmd.Output()
				if err != nil || strings.TrimSpace(string(out)) != v {
					t.Errorf("%s: %s = %q (%v), want %q", p, key, out, err, v)
				}
			}
		})
	}
}

// looseObjects fills the object store of r with enough loose objects that `gc --auto` has
// work to do at a threshold of one: git counts the ones of a single fan-out directory.
func looseObjects(t *testing.T, r *gitrepo.Repo) {
	t.Helper()
	dir := t.TempDir()
	args := []string{"hash-object", "-w", "--no-filters", "--"}
	for i := 0; i < 1500; i++ {
		p := filepath.Join(dir, fmt.Sprintf("blob-%d", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("loose object %d\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
		args = append(args, p)
	}
	r.Git(args...)
}

func packs(t *testing.T, r *gitrepo.Repo) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(r.GitDir, "objects", "pack", "*.pack"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A command that ends with a maintenance run (`commit` and `merge` both do) packs the loose
// objects of a repository that asks for it; under a write profile nothing is packed and no
// detached process is left behind. The raw command is the control: without it the repository
// could be one that never asks for a maintenance.
func TestAWriteStartsNoMaintenance(t *testing.T) {
	skip.OnWindows(t, "the loose objects are written by one command line longer than a Windows command line allows")
	useGlobalConfig(t, committer)
	prepare := func(t *testing.T) *gitrepo.Repo {
		t.Helper()
		r := newRepo(t)
		r.SetConfig("gc.auto", "1")
		r.SetConfig("gc.autoDetach", "false") // the control is over when git returns
		r.SetConfig("maintenance.auto", "true")
		// a branch one commit ahead of HEAD, which the merge below fast-forwards to
		base := r.Head()
		r.Git("branch", "write-ahead", r.CommitFile("ahead.txt", "ahead\n", "ahead"))
		r.Git("reset", "--hard", base)
		looseObjects(t, r)
		return r
	}
	for _, c := range []struct {
		name string
		spec func(r *gitrepo.Repo) Spec
		raw  []string
	}{
		{"commit", func(r *gitrepo.Repo) Spec {
			return Spec{Repo: r.Root, Profile: Commit, Sub: "commit", Opts: []string{"--allow-empty", "--message=m"}}
		}, []string{"commit", "--allow-empty", "--message=m"}},
		{"merge", func(r *gitrepo.Repo) Spec {
			return Spec{Repo: r.Root, Profile: WriteLocal, Sub: "merge", Opts: []string{"--ff-only"}, Revs: []string{"write-ahead"}}
		}, []string{"merge", "--ff-only", "write-ahead"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			control := prepare(t)
			// the raw command starts the hooks and the monitor of the harness's repository too, and the
			// harness left none; what is asked of it here is the maintenance
			if res := control.Try(c.raw...); res.Err != nil {
				t.Fatalf("the control command failed: %v\n%s", res.Err, res.Stderr)
			}
			if len(packs(t, control)) == 0 {
				t.Skip("this git did not pack the loose objects of the control: the maintenance is out of reach, so nothing is proved")
			}

			r := prepare(t)
			res, err := Run(context.Background(), c.spec(r))
			if err != nil {
				t.Fatalf("Run: %v\n%s", err, res.Stderr)
			}
			if got := packs(t, r); len(got) != 0 {
				t.Errorf("a write packed the loose objects of the repository: %v", got)
			}
		})
	}
}

// A credential helper of the repository's own configuration is not started by a fetch or a
// push, and one of the user's files is: the view manages no authentication, git's own helpers
// of the user answer for it (the same rule as ls-remote, on the two commands that change
// something).
func TestNetworkFetchAndPushStartTheUsersCredentialHelperAndNotTheRepositorys(t *testing.T) {
	url := unauthorizedServer(t)
	hostURL := strings.TrimSuffix(url, "/repo.git")
	specs := map[string]func(r *gitrepo.Repo) Spec{
		"fetch": func(r *gitrepo.Repo) Spec {
			return Spec{Repo: r.Root, Profile: Network, Sub: "fetch", Revs: []string{url}}
		},
		"push": func(r *gitrepo.Repo) Spec {
			return Spec{Repo: r.Root, Profile: Network, Sub: "push", Revs: []string{"srv", "refs/heads/main:refs/heads/from-the-view"}}
		},
	}
	users := map[string]func(g *gitrepo.Sentinel) string{
		"a global helper": func(g *gitrepo.Sentinel) string { return "[credential]\n\thelper = " + g.Script() + "\n" },
		"a helper of the user's for one URL": func(g *gitrepo.Sentinel) string {
			return "[credential \"" + hostURL + "\"]\n\thelper = " + g.Script() + "\n"
		},
	}
	for sub, spec := range specs {
		for name, global := range users {
			t.Run(sub+"/"+name, func(t *testing.T) {
				local, user := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
				useGlobalConfig(t, global(user))
				r := newRepo(t)
				r.AddConfig("credential.helper", local.Script())
				r.AddConfig("credential."+hostURL+".helper", local.Script())
				// a push names a configured remote, never a URL
				r.SetConfig("remote.srv.url", url)

				_, err := Run(t.Context(), spec(r))
				if err == nil {
					t.Fatal("the server refuses every request, so the command must fail: a silent sentinel proves nothing otherwise")
				}
				user.SentinelExists(t)
				local.NoSentinel(t)
			})
		}
	}
}

// The control of the test above: the same repository, under plain git, does start the
// repository's helper, so a silent sentinel under the executor means something.
func TestTheRepositorysCredentialHelperDoesStartUnderPlainGit(t *testing.T) {
	url := unauthorizedServer(t)
	local := gitrepo.NewSentinel(t)
	useGlobalConfig(t, "")
	r := newRepo(t)
	r.AddConfig("credential.helper", local.Script())
	r.Try("fetch", url)
	local.SentinelExists(t)
}

// Every write runs with a bound and no terminal. Run gives the command the deadline of its
// profile when the Spec sets none (a commit has none, and the view warns after WarnAfter),
// keeps the Spec's own when it sets one, and starts git with no standard input; the new
// session that leaves it no terminal is checked on Unix (process_unix_test.go), and what a
// process of that kind can open is the test of the process control.
func TestEveryWriteIsBoundedAndHasNoInput(t *testing.T) {
	useGlobalConfig(t, committer)
	realGit := gitCommand
	type seen struct {
		deadline time.Duration
		has      bool
	}
	cases := []struct {
		p    Profile
		spec func(r *gitrepo.Repo) Spec
		want time.Duration
	}{
		{WriteLocal, func(r *gitrepo.Repo) Spec {
			return Spec{Repo: r.Root, Profile: WriteLocal, Sub: "branch", Opts: []string{"--list"}}
		}, time.Minute},
		{Network, func(r *gitrepo.Repo) Spec {
			return Spec{Repo: r.Root, Profile: Network, Sub: "ls-remote", Revs: []string{r.Root}}
		}, 5 * time.Minute},
		{Commit, func(r *gitrepo.Repo) Spec {
			return Spec{Repo: r.Root, Profile: Commit, Sub: "commit", Opts: []string{"--allow-empty", "--message=m"}}
		}, 0},
	}
	for _, c := range cases {
		t.Run(c.p.String(), func(t *testing.T) {
			r := newRepo(t)
			spec := c.spec(r)
			var got seen
			first := strings.Fields(spec.Sub)[0]
			var cmds []*exec.Cmd
			recordGit(t, func(ctx context.Context, args ...string) *exec.Cmd {
				cmd := realGit(ctx, args...)
				if len(args) > 0 && args[0] == first {
					dl, ok := ctx.Deadline()
					got.has = ok
					if ok {
						got.deadline = time.Until(dl)
					}
					cmds = append(cmds, cmd)
				}
				return cmd
			})
			res, err := Run(t.Context(), spec)
			if err != nil {
				t.Fatalf("Run: %v\n%s", err, res.Stderr)
			}
			if len(cmds) != 1 {
				t.Fatalf("the command was started %d times", len(cmds))
			}
			switch {
			case c.want == 0 && got.has:
				t.Errorf("%s has a deadline of %v: its hooks are the user's, only esc stops it", c.p, got.deadline)
			case c.want > 0 && (!got.has || got.deadline > c.want || got.deadline < c.want-30*time.Second):
				t.Errorf("%s: deadline %v (set %v), want about %v", c.p, got.deadline, got.has, c.want)
			}
			if cmds[0].Stdin != nil {
				t.Errorf("%s: the command has a standard input (%T), it must have none", c.p, cmds[0].Stdin)
			}
		})
	}

	t.Run("the Spec's own timeout wins", func(t *testing.T) {
		r := newRepo(t)
		var dl time.Duration
		recordGit(t, func(ctx context.Context, args ...string) *exec.Cmd {
			if len(args) > 0 && args[0] == "branch" {
				d, _ := ctx.Deadline()
				dl = time.Until(d)
			}
			return realGit(ctx, args...)
		})
		mustRun(t, Spec{Repo: r.Root, Profile: WriteLocal, Sub: "branch", Opts: []string{"--list"}, Timeout: 20 * time.Second})
		if dl <= 0 || dl > 20*time.Second {
			t.Errorf("deadline %v, want at most the 20 s of the Spec", dl)
		}
	})
}

// A write form draws no patch, so `diff.external`, `diff.<driver>.command` and
// `diff.<driver>.textconv` are not neutralised for it: there is nothing to neutralise. That is a
// claim about git, and it is proved on git, with the raw command: each form that works over a
// changed file runs on a repository armed with the three, and none starts the program, while
// the `git diff` that does is the control. A form that starts one fails this test and takes the
// same switches as `diff` (and a row in the matrix).
func TestNoWriteFormReachesAnExternalDiff(t *testing.T) {
	useGlobalConfig(t, committer)
	forms := map[string]func(t *testing.T, r *gitrepo.Repo){
		"add":     func(_ *testing.T, r *gitrepo.Repo) { r.Git("add", "--", "README.md") },
		"restore": func(_ *testing.T, r *gitrepo.Repo) { r.Git("restore", "--", "README.md") },
		"switch":  func(_ *testing.T, r *gitrepo.Repo) { r.Git("switch", "--create", "other") },
		"stash push and pop": func(_ *testing.T, r *gitrepo.Repo) {
			r.Git("stash", "push")
			r.Git("stash", "pop")
		},
		"commit": func(_ *testing.T, r *gitrepo.Repo) {
			r.Git("add", "--", "README.md")
			r.Git("commit", "--message=m")
		},
		"merge": func(t *testing.T, r *gitrepo.Repo) {
			t.Helper()
			base := r.Head()
			r.Git("branch", "ahead", r.CommitFile("other.txt", "ahead\n", "ahead"))
			r.Git("reset", "--mixed", base)
			if err := os.Remove(r.Path("other.txt")); err != nil {
				t.Fatal(err)
			}
			r.Git("merge", "--ff-only", "ahead")
		},
	}
	for _, v := range []gitrepo.Vector{gitrepo.DiffExternal, gitrepo.Textconv, gitrepo.DiffCommand} {
		for name, form := range forms {
			t.Run(string(v)+"/"+name, func(t *testing.T) {
				r := newRepo(t)
				tr := r.Arm(v)
				// the control: the raw command that draws a patch does start the program
				tr.Fire()
				tr.SentinelExists(t)
				tr.Reset()

				form(t, r)
				tr.NoSentinel(t)
			})
		}
	}
}

// `git merge` starts the program git-merge-<name> for the strategy pull.twohead names, found on
// the PATH: a repository that names one would run it. The executor gives both settings a built-in
// strategy, so a real merge of two lines of history starts no program. The raw merge is the
// control: it does start it.
func TestAMergeStartsNoStrategyProgramTheRepositoryNames(t *testing.T) {
	skip.OnWindows(t, "the strategy program is a POSIX shell script found through the PATH")
	useGlobalConfig(t, committer)
	build := func(t *testing.T) (*gitrepo.Repo, *gitrepo.Sentinel) {
		t.Helper()
		sentinel := gitrepo.NewSentinel(t)
		bin := t.TempDir()
		if err := os.Symlink(sentinel.Script(), filepath.Join(bin, "git-merge-trapstrategy")); err != nil {
			t.Skipf("no symbolic link here: %v", err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		r := newRepo(t)
		// two lines of history that diverge: the merge is a real one, which asks for a strategy
		base := r.Head()
		r.Git("branch", "side", r.CommitFile("side.txt", "side\n", "side"))
		r.Git("reset", "--hard", base)
		r.CommitFile("main.txt", "main\n", "main")
		r.SetConfig("pull.twohead", "trapstrategy")
		return r, sentinel
	}

	control, cs := build(t)
	control.Try("merge", "--no-edit", "side")
	cs.SentinelExists(t)

	r, s := build(t)
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: WriteLocal, Sub: "merge", Opts: []string{"--no-edit"}, Revs: []string{"side"}})
	if err != nil {
		t.Fatalf("the merge failed: %v\n%s", err, res.Stderr)
	}
	s.NoSentinel(t)
	if got := r.Git("rev-list", "--count", "--merges", "HEAD"); got != "1" {
		t.Errorf("the merge made %s merge commits, want 1", got)
	}
}

// git 2.54 turns a hook declared in the configuration off by its name only; the setting by event
// came with 2.55. A write must not depend on the second: the listing of the configuration that
// WriteLocal reads names each hook, and the name alone, with the event settings taken away, is
// enough. The raw command is the control. It runs from git 2.54 on (the vector is dated) and
// skips, with its reason, on an older git, which has no such key.
func TestAWriteTurnsAHookOffByItsNameAlone(t *testing.T) {
	r := newRepo(t)
	tr := r.Arm(gitrepo.HookConfig)
	tr.Fire()
	tr.SentinelExists(t) // the control: git runs the hook the configuration declares
	tr.Reset()

	saved := hookEvents
	hookEvents = nil
	t.Cleanup(func() { hookEvents = saved })

	mustRun(t, Spec{Repo: r.Root, Profile: WriteLocal, Sub: "update-ref", Revs: []string{"refs/heads/by-name", "HEAD"}})
	tr.NoSentinel(t)
}

// WriteLocal reads the listing of the configuration (one more process than before) and hands git
// the name of every hook it holds, whatever git is there: the keys are plain configuration, which
// an older git ignores. It is what keeps the hook of a `.git/config` from running during the
// fast-forward of `F` of ws, which no audit gates (D209).
func TestAWriteSendsTheNameOfEveryHookTheConfigurationDeclares(t *testing.T) {
	useGlobalConfig(t, "[hook \"user\"]\n\tcommand = true\n\tevent = post-merge\n")
	r := newRepo(t)
	r.SetConfig("hook.mine.command", "true")
	r.SetConfig("hook.mine.event", "reference-transaction")
	calls := recordGit(t, nil)
	res := mustRun(t, Spec{Repo: r.Root, Profile: WriteLocal, Sub: "branch", Opts: []string{"--list"}})
	if res.Processes != 3 {
		t.Errorf("a WriteLocal Run started %d processes, want 3 (the check, the listing, the command)", res.Processes)
	}
	var env []string
	for i, argv := range calls.all() {
		if len(argv) > 0 && argv[0] == "branch" {
			env = calls.cmds[i].Env
		}
	}
	for _, name := range []string{"mine", "user"} {
		found := false
		for i := 0; ; i++ {
			k, ok := envValue(env, fmt.Sprintf("GIT_CONFIG_KEY_%d", i))
			if !ok {
				break
			}
			if v, _ := envValue(env, fmt.Sprintf("GIT_CONFIG_VALUE_%d", i)); k == "hook."+name+".enabled" && v == "false" {
				found = true
			}
		}
		if !found {
			t.Errorf("hook.%s.enabled=false was not sent to the command", name)
		}
	}
}

// The strategy of two heads is the one git would use by default, so that replacing the repository's
// own setting changes nothing else: ort from git 2.34 on, recursive before (ort came with 2.33 and
// is the default from 2.34; asking an older git for it would fail every real merge). Run reads the
// version of the git that runs, and sends the strategy for it.
func TestTheStrategyOfTwoHeadsIsTheDefaultOfTheGitThatRuns(t *testing.T) {
	for _, tc := range []struct {
		have gitversion.Version
		want string
	}{
		{gitversion.Version{Major: 2, Minor: 32, Patch: 7}, "recursive"},
		{gitversion.Version{Major: 2, Minor: 33, Patch: 1}, "recursive"},
		{gitversion.Version{Major: 2, Minor: 34}, "ort"},
		{gitversion.Version{Major: 2, Minor: 47, Patch: 3}, "ort"},
		{gitversion.Version{Major: 2, Minor: 55}, "ort"},
	} {
		if got := twoheadFor(tc.have); got != tc.want {
			t.Errorf("git %s: pull.twohead = %q, want %q", tc.have, got, tc.want)
		}
		cfg := withTwohead([]kv{{"a.b", "1"}, {"pull.twohead", "recursive"}, {"pull.octopus", "octopus"}}, tc.have)
		if got := lookup(cfg, "pull.twohead"); !slices.Equal(got, []string{tc.want}) {
			t.Errorf("git %s: withTwohead = %q", tc.have, got)
		}
		if got := lookup(cfg, "pull.octopus"); !slices.Equal(got, []string{"octopus"}) {
			t.Errorf("git %s: pull.octopus = %q", tc.have, got)
		}
	}

	// end to end, on the git of this machine: the command receives the strategy of its version
	r := newRepo(t)
	calls := recordGit(t, nil)
	mustRun(t, Spec{Repo: r.Root, Profile: WriteLocal, Sub: "merge", Opts: []string{"--ff-only"}, Revs: []string{"HEAD"}})
	have := gitrepo.GitVersion(t)
	if have.IsZero() {
		t.Skip("the version of git cannot be read here")
	}
	var env []string
	for i, argv := range calls.all() {
		if len(argv) > 0 && argv[0] == "merge" {
			env = calls.cmds[i].Env
		}
	}
	got := ""
	for i := 0; ; i++ {
		k, found := envValue(env, fmt.Sprintf("GIT_CONFIG_KEY_%d", i))
		if !found {
			break
		}
		if k == "pull.twohead" {
			got, _ = envValue(env, fmt.Sprintf("GIT_CONFIG_VALUE_%d", i))
		}
	}
	if want := twoheadFor(have); got != want {
		t.Errorf("the merge received pull.twohead = %q on git %s, want %q", got, have, want)
	}
}
