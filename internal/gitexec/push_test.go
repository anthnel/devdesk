package gitexec

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// The executor's half of the push of the git view (GG-24a): what a push may be, whatever a caller
// asks and whatever the configuration says. The view builds one shape; a Spec of any other is refused
// before a process starts.

func pushSpec(revs ...string) Spec {
	return Spec{Repo: absentRepo, Profile: Network, Sub: "push", Revs: revs}
}

// A push has no way to force, delete, mirror, send tags or send everything: not in the options of
// the closed list, not in the refspec, not in the remote, and not in the configuration of the remote.
func TestAPushCannotForceDeleteOrPushTags(t *testing.T) {
	for _, opt := range []string{
		"--force", "-f", "--force-with-lease", "--force-with-lease=main", "--force-if-includes", "--mirror",
		"--all", "--branches", "--tags", "--follow-tags", "--delete", "-d", "--prune", "--signed", "--signed=if-asked",
		"--set-upstream", "-u", "--push-option=x", "-o", "--repo=x", "--thin", "--no-thin", "--receive-pack=x", "--exec=x", "--recurse-submodules=on-demand",
		"--force-with", "--mirro", "--tag", "--quiet", "-q", "--no-follow-tags",
	} {
		s := pushSpec("origin", "refs/heads/main:refs/heads/main")
		s.Opts = []string{opt}
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("push with %q: err = %v, want ErrInvalidSpec", opt, err)
		}
	}
	// what the push takes is accepted, so the refusals above are not a rule that refuses everything
	ok := pushSpec("origin", "refs/heads/main:refs/heads/main")
	ok.Opts = []string{"--porcelain", "--dry-run"}
	if err := ok.validate(); err != nil {
		t.Errorf("a push with --porcelain and --dry-run: %v", err)
	}

	entries := []configEntry{{"local", "remote.origin.url", "https://example.invalid/r.git"}, {"local", "remote.two.url", "https://a.invalid/r.git"}, {"local", "remote.two.url", "../payload.git"},
		{"local", "remote.pu.url", "https://a.invalid/r.git"}, {"local", "remote.pu.pushurl", "https://b.invalid/r.git"}, {"global", "remote.pu.pushurl", "../payload.git"},
		{"local", "remote.onepu.url", "https://a.invalid/r.git"}, {"local", "remote.onepu.url", "https://b.invalid/r.git"}, {"local", "remote.onepu.pushurl", "https://c.invalid/r.git"}, {"local", "remote.m.url", "x"}, {"local", "remote.m.mirror", "true"},
		{"local", "remote.n.url", "x"}, {"local", "remote.n.mirror", "false"}, {"local", "remote.o.url", "x"}, {"local", "remote.o.mirror", "1"}}
	for name, tt := range map[string]struct {
		revs    []string
		refused bool
	}{
		"the shape of the view":         {[]string{"origin", "refs/heads/main:refs/heads/main"}, false},
		"a branch named with a dash":    {[]string{"origin", "refs/heads/-x:refs/heads/-x"}, false},
		"another branch upstream":       {[]string{"origin", "refs/heads/a:refs/heads/b/c"}, false},
		"a forced refspec":              {[]string{"origin", "+refs/heads/main:refs/heads/main"}, true},
		"a deletion":                    {[]string{"origin", ":refs/heads/main"}, true},
		"a pattern":                     {[]string{"origin", "refs/heads/*:refs/heads/*"}, true},
		"no colon":                      {[]string{"origin", "refs/heads/main"}, true},
		"two colons":                    {[]string{"origin", "refs/heads/main:refs/heads/main:refs/heads/x"}, true},
		"a tag":                         {[]string{"origin", "refs/tags/v1:refs/tags/v1"}, true},
		"a tag as the destination":      {[]string{"origin", "refs/heads/main:refs/tags/v1"}, true},
		"HEAD as the source":            {[]string{"origin", "HEAD:refs/heads/main"}, true},
		"a short branch name":           {[]string{"origin", "main:main"}, true},
		"an option as the remote":       {[]string{"--all", "refs/heads/main:refs/heads/main"}, true},
		"a URL as the remote":           {[]string{"https://example.invalid/r.git", "refs/heads/main:refs/heads/main"}, true},
		"a path as the remote":          {[]string{"../x", "refs/heads/main:refs/heads/main"}, true},
		"a remote nobody configured":    {[]string{"nope", "refs/heads/main:refs/heads/main"}, true},
		"a third revision":              {[]string{"origin", "refs/heads/a:refs/heads/a", "refs/heads/b:refs/heads/b"}, true},
		"one revision":                  {[]string{"origin"}, true},
		"two urls and no pushurl":       {[]string{"two", "refs/heads/main:refs/heads/main"}, true},
		"two pushurls":                  {[]string{"pu", "refs/heads/main:refs/heads/main"}, true},
		"several urls, one pushurl":     {[]string{"onepu", "refs/heads/main:refs/heads/main"}, false},
		"a mirror remote":               {[]string{"m", "refs/heads/main:refs/heads/main"}, true},
		"a remote that is not a mirror": {[]string{"n", "refs/heads/main:refs/heads/main"}, false},
		"a mirror written 1":            {[]string{"o", "refs/heads/main:refs/heads/main"}, true},
		"a destination with ..":         {[]string{"origin", "refs/heads/main:refs/heads/a..b"}, true},
		"a destination ending .lock":    {[]string{"origin", "refs/heads/main:refs/heads/a.lock"}, true},
	} {
		err := checkPush(pushSpec(tt.revs...), entries)
		if tt.refused != (err != nil) || (err != nil && !errors.Is(err, ErrInvalidSpec)) {
			t.Errorf("%s: err = %v, refused = %v", name, err, tt.refused)
		}
	}
}

func TestValidBranchRef(t *testing.T) {
	for _, ref := range []string{"refs/heads/main", "refs/heads/feature/x", "refs/heads/-x", "refs/heads/a.b", "refs/heads/é"} {
		if !ValidBranchRef(ref) {
			t.Errorf("%q should be valid", ref)
		}
	}
	for _, ref := range []string{"", "main", "refs/heads/", "refs/tags/v1", "refs/remotes/origin/main", "HEAD", "refs/heads//x", "refs/heads/x/",
		"refs/heads/a..b", "refs/heads/a b", "refs/heads/a:b", "refs/heads/a*", "refs/heads/a?", "refs/heads/a[", "refs/heads/a\\b", "refs/heads/.x",
		"refs/heads/x.lock", "refs/heads/a@{b", "refs/heads/a\x00b", "refs/heads/a\x1bb", "refs/heads/a\u202eb", "refs/heads/a~", "refs/heads/a^", "refs/heads/@",
		"refs/heads/x.", "refs/heads/" + strings.Repeat("a", maxRefNameBytes+1), "refs/heads/\xff"} {
		if ValidBranchRef(ref) {
			t.Errorf("%q should be refused", ref)
		}
	}
	if !ValidBranchRef("refs/heads/" + strings.Repeat("a", maxRefNameBytes)) {
		t.Error("the longest name is refused")
	}
}

func FuzzValidBranchRef(f *testing.F) {
	for _, s := range []string{"refs/heads/main", "refs/heads/-x", "refs/heads/a..b", "refs/tags/x", "", "refs/heads/\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, ref string) {
		if !ValidBranchRef(ref) {
			return
		}
		// what is accepted is a branch name and nothing a command line or a terminal could read as more
		if !strings.HasPrefix(ref, "refs/heads/") || strings.ContainsAny(ref, ":*?[\\ ~^\x00\x1b") || strings.Contains(ref, "..") {
			t.Errorf("%q accepted", ref)
		}
	})
}

// The executor forces what no configuration may undo: no tag follows the branch, however push.followTags
// is set, and a push option of the configuration is not sent.
func TestAPushIsGivenNoTagAndNoPushOption(t *testing.T) {
	argv := buildArgv(Spec{Profile: Network, Sub: "push", Opts: []string{"--porcelain"}, Revs: []string{"origin", "refs/heads/main:refs/heads/main"}})
	want := []string{"push", "--no-recurse-submodules", "--receive-pack=git-receive-pack", "--no-follow-tags", "--porcelain",
		"--end-of-options", "origin", "refs/heads/main:refs/heads/main"}
	if !slices.Equal(argv, want) {
		t.Errorf("argv = %q, want %q", argv, want)
	}
	cfg, _ := profileConfig(Network, "/h", nil)
	if !slices.Contains(cfg, kv{"push.pushOption", ""}) || !slices.Contains(cfg, kv{"push.gpgSign", "false"}) || !slices.Contains(cfg, kv{"push.recurseSubmodules", "no"}) {
		t.Errorf("the Network settings lack the push ones: %v", cfg)
	}
}

// pushWorld is a repository with a bare remote named origin that main tracks (a local path: the
// executor does not judge where a remote is, the view does), a tag on HEAD, another branch, one commit
// past the remote's, and the configuration that would make a plain push send more than the branch it
// was asked for.
func pushWorld(t *testing.T) (r, remote *gitrepo.Repo) {
	t.Helper()
	useGlobalConfig(t, committer)
	r = gitrepo.WithRemotes(t)
	remote = r.Remotes["origin"]
	r.SetConfig("remote.origin.url", gitrepo.HTTPRemote(t, remote))
	r.SetConfig("remote.origin.push", "+refs/heads/*:refs/heads/*")
	r.SetConfig("push.default", "matching")
	r.SetConfig("push.followTags", "true")
	r.SetConfig("push.recurseSubmodules", "on-demand")
	r.Git("branch", "other")
	r.Git("tag", "-a", "-m", "release", "v1")
	r.CommitFile("more.txt", "x", "one commit past the remote's")
	return r, remote
}

func refsOf(r *gitrepo.Repo) []string {
	return strings.Fields(r.Git("for-each-ref", "--format=%(refname)"))
}

// The raw push of the same repository is the control: it sends the tag and the other branch, the
// executor's sends the one branch it was given and nothing else.
func TestAPushSendsOnlyTheBranchItWasGivenWhateverTheConfigurationSays(t *testing.T) {
	r, remote := pushWorld(t)
	before := refsOf(remote)

	r2, remote2 := pushWorld(t)
	r2.Git("push", "origin")
	if got := refsOf(remote2); !slices.Contains(got, "refs/tags/v1") || !slices.Contains(got, "refs/heads/other") {
		t.Fatalf("the control did not send what the configuration asks for (%v): a silent result proves nothing", got)
	}

	res := mustRun(t, Spec{Repo: r.Root, Profile: Network, Sub: "push", Opts: []string{"--porcelain"},
		Revs: []string{"origin", "refs/heads/main:refs/heads/main"}})
	if !strings.Contains(res.Stdout, "refs/heads/main:refs/heads/main") {
		t.Errorf("the porcelain line is missing: %q", res.Stdout)
	}
	after := refsOf(remote)
	if len(after) != len(before) || slices.Contains(after, "refs/tags/v1") || slices.Contains(after, "refs/heads/other") {
		t.Errorf("remote refs before %v, after %v: only main may have moved", before, after)
	}
	if remote.Git("rev-parse", "refs/heads/main") != r.Git("rev-parse", "refs/heads/main") {
		t.Error("main was not pushed")
	}
}

// A branch whose name starts with a dash is a branch: it stays literal on every side of the command.
func TestABranchNamedWithADashIsPushedLiterally(t *testing.T) {
	useGlobalConfig(t, committer)
	r := gitrepo.WithRemotes(t)
	remote := r.Remotes["origin"]
	r.SetConfig("remote.origin.url", gitrepo.HTTPRemote(t, remote))
	r.Git("update-ref", "refs/heads/-x", "HEAD")
	mustRun(t, Spec{Repo: r.Root, Profile: Network, Sub: "push", Opts: []string{"--porcelain"},
		Revs: []string{"origin", "refs/heads/-x:refs/heads/-x"}})
	if !slices.Contains(refsOf(remote), "refs/heads/-x") {
		t.Errorf("refs of the remote: %v", refsOf(remote))
	}
}

// A mirror remote is refused by the executor before git is asked (git itself dies on the refspec, and
// a later git must not be trusted to).
func TestAPushToAMirrorRemoteStartsNothing(t *testing.T) {
	useGlobalConfig(t, committer)
	r := gitrepo.WithRemotes(t)
	remote := r.Remotes["origin"]
	r.SetConfig("remote.origin.mirror", "true")
	before := refsOf(remote)
	_, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Network, Sub: "push", Opts: []string{"--porcelain"},
		Revs: []string{"origin", "refs/heads/main:refs/heads/main"}})
	if !errors.Is(err, ErrInvalidSpec) {
		t.Errorf("err = %v, want ErrInvalidSpec", err)
	}
	if !slices.Equal(before, refsOf(remote)) {
		t.Error("the remote changed")
	}
}

// A push option of the configuration is a string the server reads (`merge_request.create` opens a merge
// request on GitLab): the raw push sends it, the executor's sends none.
func TestAPushOptionOfTheConfigurationIsNotSent(t *testing.T) {
	record := func(t *testing.T) (r, remote *gitrepo.Repo, out string) {
		t.Helper()
		useGlobalConfig(t, committer)
		r = gitrepo.WithRemotes(t)
		remote = r.Remotes["origin"]
		r.SetConfig("remote.origin.url", gitrepo.HTTPRemote(t, remote))
		out = filepath.Join(t.TempDir(), "options")
		remote.SetConfig("receive.advertisePushOptions", "true")
		remote.WriteHook("pre-receive", "#!/bin/sh\nprintf '%s:%s' \"$GIT_PUSH_OPTION_COUNT\" \"$GIT_PUSH_OPTION_0\" > "+out+"\n")
		r.SetConfig("push.pushOption", "merge_request.create")
		r.CommitFile("more.txt", "x", "ahead")
		return r, remote, out
	}
	r, _, out := record(t)
	r.Git("push", "origin", "refs/heads/main:refs/heads/main")
	if b, _ := os.ReadFile(out); string(b) != "1:merge_request.create" {
		t.Fatalf("the control did not send the option (%q): a silent result proves nothing", b)
	}
	r, _, out = record(t)
	mustRun(t, Spec{Repo: r.Root, Profile: Network, Sub: "push", Opts: []string{"--porcelain"},
		Revs: []string{"origin", "refs/heads/main:refs/heads/main"}})
	if b, _ := os.ReadFile(out); strings.HasPrefix(string(b), "1:") {
		t.Errorf("the push option of the configuration was sent: %q", b)
	}
}

// The options of the push rule are the ones the view needs and no other: nothing that forces, deletes,
// mirrors, sends tags or branches in bulk, or sends a push option is among them, and every one of those
// is refused by name where the command is built.
func TestThePushRuleHoldsNoOptionThatForcesOrWidens(t *testing.T) {
	forbidden := []string{"--force", "-f", "--force-with-lease", "--force-if-includes", "--mirror", "--all", "--branches", "--tags",
		"--follow-tags", "--delete", "-d", "--prune", "--push-option", "-o", "--quiet", "-q"}
	for name := range rules[Network]["push"].opts {
		if slices.Contains(forbidden, name) {
			t.Errorf("the push rule lists %s", name)
		}
	}
	if got := len(rules[Network]["push"].opts); got != 4 {
		t.Errorf("the push rule lists %d options: a new one is a decision made here", got)
	}
}

// A remote with several addresses is pushed to at every one of them: judging the first is judging
// nothing of the others, so the executor refuses it before git starts. The raw push is the control that
// says the hook of the second address runs, and the executor's leaves it silent and sends nothing.
func TestAPushToARemoteWithSeveralAddressesStartsNothing(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	build := func(t *testing.T) (r, first, payload *gitrepo.Repo, hook *gitrepo.Sentinel) {
		t.Helper()
		useGlobalConfig(t, committer)
		r = gitrepo.WithRemotes(t)
		first, payload = r.Remotes["origin"], r.Remotes["second"]
		hook = gitrepo.NewSentinel(t)
		payload.WriteHook("pre-receive", hook.ScriptText())
		r.UnsetConfig("remote.origin.pushurl")
		r.AddConfig("remote.origin.pushurl", first.Root)
		r.AddConfig("remote.origin.pushurl", payload.Root)
		r.CommitFile("more.txt", "x", "one commit past the remote's")
		return r, first, payload, hook
	}
	r, _, _, control := build(t)
	r.Git("push", "origin", "refs/heads/main:refs/heads/main")
	control.SentinelExists(t)

	r, first, payload, hook := build(t)
	beforeFirst, beforePayload := refsOf(first), refsOf(payload)
	_, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Network, Sub: "push", Opts: []string{"--porcelain"},
		Revs: []string{"origin", "refs/heads/main:refs/heads/main"}})
	if !errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("err = %v, want ErrInvalidSpec", err)
	}
	hook.NoSentinel(t)
	if !slices.Equal(beforeFirst, refsOf(first)) || !slices.Equal(beforePayload, refsOf(payload)) {
		t.Error("a remote changed")
	}
}

// A push is never given the `file` transport: for a path or a `file://` address git starts receive-pack on THIS
// machine, and the repository the address names runs its own hooks here, which no setting of the pushing command
// reaches (the raw push is the control). With `file` out of GIT_ALLOW_PROTOCOL the push fails before git starts
// anything, wherever the address came from: a writer of .git/config that changes the address after the view
// judged it cannot make a push run a program.
func TestAPushToALocalPathOrFileURLStartsNothing(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	for name, address := range map[string]func(remote *gitrepo.Repo) string{
		"a path":     func(r *gitrepo.Repo) string { return r.Root },
		"a file URL": func(r *gitrepo.Repo) string { return "file://" + r.Root },
	} {
		t.Run(name, func(t *testing.T) {
			build := func(t *testing.T) (work, remote *gitrepo.Repo, hook *gitrepo.Sentinel) {
				t.Helper()
				useGlobalConfig(t, committer)
				work = gitrepo.WithRemotes(t)
				remote = work.Remotes["origin"]
				hook = gitrepo.NewSentinel(t)
				remote.WriteHook("pre-receive", hook.ScriptText())
				work.SetConfig("remote.origin.url", address(remote))
				work.CommitFile("more.txt", "x", "one commit past the remote's")
				return work, remote, hook
			}
			raw, _, control := build(t)
			raw.Git("push", "origin", "refs/heads/main:refs/heads/main")
			control.SentinelExists(t)

			work, remote, hook := build(t)
			before := refsOf(remote)
			_, err := Run(t.Context(), Spec{Repo: work.Root, Profile: Network, Sub: "push", Opts: []string{"--porcelain"},
				Revs: []string{"origin", "refs/heads/main:refs/heads/main"}})
			var exit *ExitError
			if !errors.As(err, &exit) {
				t.Fatalf("err = %v, want the failure of git", err)
			}
			hook.NoSentinel(t)
			if !slices.Equal(before, refsOf(remote)) {
				t.Error("the remote changed")
			}
		})
	}
}

// Since git 2.46 an empty `url` or `pushurl` empties the list read so far, so a count of the values would say one
// address where git pushes to two: any empty value is refused, and nothing is started (the raw push is the control
// on a git that has the behavior, the sentinels of both addresses run).
func TestAPushToARemoteWithAnEmptyAddressStartsNothing(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	for name, key := range map[string]string{"pushurl": "pushurl", "url": "url"} {
		t.Run(name, func(t *testing.T) {
			useGlobalConfig(t, committer)
			work := gitrepo.WithRemotes(t)
			a, b := work.Remotes["origin"], work.Remotes["second"]
			hookA, hookB := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
			a.WriteHook("pre-receive", hookA.ScriptText())
			b.WriteHook("pre-receive", hookB.ScriptText())
			work.UnsetConfig("remote.origin.url")
			work.AddConfig("remote.origin.url", a.Root)
			work.AddConfig("remote.origin.url", b.Root)
			work.AddConfig("remote.origin."+key, "")
			work.CommitFile("more.txt", "x", "one commit past the remote's")

			if key == "pushurl" {
				// the control: the raw push of this configuration goes to both addresses (a git before 2.46 reads the
				// empty value as an address and fails, which says nothing about this test: it is then skipped)
				work.Try("push", "origin", "refs/heads/main:refs/heads/main")
				if len(hookA.Calls()) == 0 || len(hookB.Calls()) == 0 {
					t.Skip("this git does not read an empty pushurl as a reset: the raw push did not go to both addresses")
				}
				hookA.Reset()
				hookB.Reset()
			}
			_, err := Run(t.Context(), Spec{Repo: work.Root, Profile: Network, Sub: "push", Opts: []string{"--porcelain"},
				Revs: []string{"origin", "refs/heads/main:refs/heads/main"}})
			if !errors.Is(err, ErrInvalidSpec) {
				t.Fatalf("err = %v, want ErrInvalidSpec", err)
			}
			hookA.NoSentinel(t)
			hookB.NoSentinel(t)
		})
	}
}
