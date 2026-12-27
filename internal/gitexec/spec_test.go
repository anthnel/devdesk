package gitexec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// absentRepo is an absolute path, on every platform, where nothing exists: a Spec that is refused
// before git runs never reaches it.
var absentRepo = filepath.Join(os.TempDir(), "devdesk-no-repository")

func spec(p Profile, sub string) Spec { return Spec{Repo: absentRepo, Profile: p, Sub: sub} }

// A literal `/x` is absolute on Unix only: on Windows validate refuses it for its path, so a test of the shape that
// accepts it fails there and a test that expects a refusal passes for the wrong reason (DEVDESK-1066). A Spec of a test
// names absentRepo or a repository of the harness.
func TestNoSpecOfATestNamesAPathAbsoluteOnUnixOnly(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil || len(files) < 50 {
		t.Fatalf("%d test files, %v: the scan reads the wrong folder", len(files), err)
	}
	literal := regexp.MustCompile(`Repo:\s*"/`)
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if literal.MatchString(line) && !strings.Contains(line, "literal.MatchString") {
				t.Errorf("%s:%d names a repository by a Unix path: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}

func TestBuildArgvIsBuiltByStructure(t *testing.T) {
	tests := []struct {
		name string
		s    Spec
		want []string
	}{
		{"sub only", spec(Read, "status"), []string{"status", "--ignore-submodules=dirty"}},
		{"options", Spec{Profile: Read, Sub: "status", Opts: []string{"--porcelain=v2", "-z"}}, []string{"status", "--ignore-submodules=dirty", "--porcelain=v2", "-z"}},
		{"revs after --end-of-options", Spec{Profile: Read, Sub: "rev-list", Opts: []string{"--count"}, Revs: []string{"HEAD"}},
			[]string{"rev-list", "--count", "--end-of-options", "HEAD", "--"}},
		{"a command that reads revisions closes them with --", Spec{Profile: Read, Sub: "show", Opts: []string{"-p"}, Revs: []string{"main"}},
			[]string{"show", "--no-ext-diff", "--no-textconv", "--ignore-submodules=dirty", "-p", "--end-of-options", "main", "--"}},
		{"a command that takes no path after its revisions is not given one", Spec{Profile: Read, Sub: "for-each-ref", Revs: []string{"refs/heads/"}},
			[]string{"for-each-ref", "--end-of-options", "refs/heads/"}},
		{"paths after --", Spec{Profile: Read, Sub: "ls-files", Paths: []string{"a b", "-p"}},
			[]string{"ls-files", "--", "a b", "-p"}},
		{"all four parts in order", Spec{Profile: Read, Sub: "log", Opts: []string{"-1"}, Revs: []string{"main"}, Paths: []string{"x"}},
			[]string{"log", "--no-ext-diff", "--no-textconv", "--ignore-submodules=dirty", "-1", "--end-of-options", "main", "--", "x"}},
		{"a subcommand of a subcommand", spec(WriteLocal, "stash push"), []string{"stash", "push"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildArgv(tt.s); !slices.Equal(got, tt.want) {
				t.Errorf("argv = %q, want %q", got, tt.want)
			}
		})
	}
}

// No configuration travels in the argument list: it is in the environment (GIT_CONFIG_COUNT),
// where a child of git inherits it, and where it cannot be mistaken for an option.
func TestTheArgvCarriesNoConfigurationOption(t *testing.T) {
	for p := Read; p <= Commit; p++ {
		for sub := range allowedSubs[p] {
			argv := buildArgv(Spec{Profile: p, Sub: sub})
			if slices.Contains(argv, "-c") || slices.Contains(argv, "--config-env") {
				t.Errorf("%s %s: %q", p, sub, argv)
			}
		}
	}
}

// The diff drawing commands never run an external diff or a textconv, whatever the
// configuration says (criterion on diff, show and log -p).
func TestDiffCommandsForceTheirSwitches(t *testing.T) {
	for _, sub := range []string{"diff", "show", "log", "stash list"} {
		argv := buildArgv(Spec{Profile: Read, Sub: sub, Opts: []string{"-p"}})
		for _, want := range []string{"--no-ext-diff", "--no-textconv"} {
			if !slices.Contains(argv, want) {
				t.Errorf("%s: %q lacks %s", sub, argv, want)
			}
		}
	}
	if argv := buildArgv(Spec{Profile: Read, Sub: "status"}); slices.Contains(argv, "--no-textconv") {
		t.Errorf("status takes no diff option: %q", argv)
	}
}

// A submodule's status runs the filter drivers of a configuration nobody read; a -c setting
// loses to submodule.<name>.ignore of .git/config, so the commands that ask for it are given
// the option.
func TestStatusAndDiffsNeverAskASubmoduleForItsOwnStatus(t *testing.T) {
	for _, sub := range []string{"status", "diff", "diff-tree", "show", "log", "stash list"} {
		if argv := buildArgv(Spec{Profile: Read, Sub: sub}); !slices.Contains(argv, "--ignore-submodules=dirty") {
			t.Errorf("%s: %q", sub, argv)
		}
	}
}

// git keeps the first remote.<name>.uploadpack it reads, so the programs of a transport
// are forced by option on the commands that have one.
func TestTransportProgramsAreForcedByOption(t *testing.T) {
	for _, sub := range []string{"fetch", "ls-remote"} {
		if argv := buildArgv(spec(Network, sub)); !slices.Contains(argv, "--upload-pack=git-upload-pack") {
			t.Errorf("%s: %q", sub, argv)
		}
	}
	if argv := buildArgv(spec(Network, "push")); !slices.Contains(argv, "--receive-pack=git-receive-pack") {
		t.Errorf("push: %q", argv)
	}
}

func TestRunRefusesAnInvalidSpecBeforeTouchingAnything(t *testing.T) {
	ok := Spec{Repo: absentRepo, Profile: Read, Sub: "log"}
	with := func(f func(*Spec)) Spec { s := ok; f(&s); return s }
	tests := map[string]Spec{
		"no profile":                    with(func(s *Spec) { s.Profile = 0 }),
		"a profile past the last":       with(func(s *Spec) { s.Profile = Commit + 1 }),
		"a relative repository":         with(func(s *Spec) { s.Repo = "repo" }),
		"an empty repository":           with(func(s *Spec) { s.Repo = "" }),
		"a NUL in the repository":       with(func(s *Spec) { s.Repo = "/a\x00b" }),
		"an option as subcommand":       with(func(s *Spec) { s.Sub = "--upload-pack=evil" }),
		"two commands in Sub":           with(func(s *Spec) { s.Sub = "log -p" }),
		"a capital":                     with(func(s *Spec) { s.Sub = "Log" }),
		"an empty Sub":                  with(func(s *Spec) { s.Sub = "" }),
		"a double space":                with(func(s *Spec) { s.Sub = "stash  list" }),
		"a command of no profile":       with(func(s *Spec) { s.Sub = "difftool" }),
		"a command of another one":      with(func(s *Spec) { s.Sub = "push" }),
		"an option without dash":        with(func(s *Spec) { s.Opts = []string{"main"} }),
		"an empty option":               with(func(s *Spec) { s.Opts = []string{""} }),
		"a lone dash":                   with(func(s *Spec) { s.Opts = []string{"-"} }),
		"the end of options":            with(func(s *Spec) { s.Opts = []string{"--"} }),
		"--end-of-options":              with(func(s *Spec) { s.Opts = []string{"--end-of-options"} }),
		"--output":                      with(func(s *Spec) { s.Opts = []string{"--output=/tmp/x"} }),
		"--ext-diff":                    with(func(s *Spec) { s.Opts = []string{"--ext-diff"} }),
		"--textconv":                    with(func(s *Spec) { s.Opts = []string{"--textconv"} }),
		"--upload-pack":                 with(func(s *Spec) { s.Sub, s.Profile, s.Opts = "fetch", Network, []string{"--upload-pack=evil"} }),
		"--exec":                        with(func(s *Spec) { s.Sub, s.Profile, s.Opts = "push", Network, []string{"--exec=evil"} }),
		"--receive-pack":                with(func(s *Spec) { s.Sub, s.Profile, s.Opts = "push", Network, []string{"--receive-pack", "x"} }),
		"--remote":                      with(func(s *Spec) { s.Sub, s.Opts = "archive", []string{"--remote=ssh://x"} }),
		"a NUL in an option":            with(func(s *Spec) { s.Opts = []string{"-a\x00"} }),
		"an empty revision":             with(func(s *Spec) { s.Revs = []string{""} }),
		"a lone -- as revision":         with(func(s *Spec) { s.Revs = []string{"--"} }),
		"a NUL in a revision":           with(func(s *Spec) { s.Revs = []string{"a\x00b"} }),
		"an empty path":                 with(func(s *Spec) { s.Paths = []string{""} }),
		"a NUL in a path":               with(func(s *Spec) { s.Paths = []string{"a\x00b"} }),
		"an abbreviated --upload-pack":  with(func(s *Spec) { s.Sub, s.Profile, s.Opts = "fetch", Network, []string{"--upload-pac=evil"} }),
		"an abbreviated --exec":         with(func(s *Spec) { s.Sub, s.Profile, s.Opts = "push", Network, []string{"--ex=evil"} }),
		"an abbreviated --output":       with(func(s *Spec) { s.Opts = []string{"--outp=/tmp/x"} }),
		"archive -o":                    with(func(s *Spec) { s.Sub, s.Opts = "archive", []string{"-o"} }),
		"archive --output":              with(func(s *Spec) { s.Sub, s.Opts = "archive", []string{"--output=/tmp/x"} }),
		"a short option bundle":         with(func(s *Spec) { s.Sub, s.Opts = "ls-files", []string{"-zc"} }),
		"-O":                            with(func(s *Spec) { s.Sub, s.Opts = "ls-files", []string{"-O"} }),
		"--show-signature":              with(func(s *Spec) { s.Opts = []string{"--show-signature"} }),
		"-S":                            with(func(s *Spec) { s.Sub, s.Profile, s.Opts = "commit", Commit, []string{"-S"} }),
		"--gpg-sign":                    with(func(s *Spec) { s.Sub, s.Profile, s.Opts = "commit", Commit, []string{"--gpg-sign"} }),
		"--force":                       with(func(s *Spec) { s.Sub, s.Profile, s.Opts = "switch", WriteLocal, []string{"--force"} }),
		"--submodule":                   with(func(s *Spec) { s.Sub, s.Opts = "diff", []string{"--submodule=log"} }),
		"-U past seven digits":          with(func(s *Spec) { s.Sub, s.Opts = "diff", []string{"-U12345678"} }),
		"-U past what git holds":        with(func(s *Spec) { s.Sub, s.Opts = "show", []string{"-U4294967296"} }),
		"-U with a sign":                with(func(s *Spec) { s.Sub, s.Opts = "diff", []string{"-U-1"} }),
		"--unified past what git holds": with(func(s *Spec) { s.Sub, s.Opts = "diff", []string{"--unified=2147483648"} }),
		"--unified negative":            with(func(s *Spec) { s.Sub, s.Opts = "diff", []string{"--unified=-1"} }),
		"--unified empty":               with(func(s *Spec) { s.Sub, s.Opts = "show", []string{"--unified="} }),
		"--unified not a number":        with(func(s *Spec) { s.Sub, s.Opts = "diff", []string{"--unified=abc"} }),
		"-U with no number":             with(func(s *Spec) { s.Sub, s.Opts = "diff", []string{"-U"} }),
		"--all of a fetch":              with(func(s *Spec) { s.Sub, s.Profile, s.Opts = "fetch", Network, []string{"--all"} }),
		"--multiple of a fetch":         with(func(s *Spec) { s.Sub, s.Profile, s.Opts = "fetch", Network, []string{"--multiple"} }),
		"a fetch with no remote":        with(func(s *Spec) { s.Sub, s.Profile = "fetch", Network }),
		"a push with no refspec":        with(func(s *Spec) { s.Sub, s.Profile, s.Revs = "push", Network, []string{"origin"} }),
		"an archive of another format":  with(func(s *Spec) { s.Sub, s.Opts = "archive", []string{"--format=tgz"} }),
		"an archive with no value":      with(func(s *Spec) { s.Sub, s.Opts = "archive", []string{"--format"} }),
		"a config that writes":          with(func(s *Spec) { s.Sub, s.Revs = "config", []string{"core.fsmonitor", "/evil"} }),
		"a config of another file":      with(func(s *Spec) { s.Sub, s.Opts = "config", []string{"--get", "--file=/tmp/x"} }),
		"a config that adds":            with(func(s *Spec) { s.Sub, s.Opts = "config", []string{"--add"} }),
		"a symbolic-ref that rewrites":  with(func(s *Spec) { s.Sub, s.Revs = "symbolic-ref", []string{"HEAD", "refs/heads/x"} }),
		"a symbolic-ref of nothing":     with(func(s *Spec) { s.Sub = "symbolic-ref" }),
		"remote update":                 with(func(s *Spec) { s.Sub = "remote update" }),
		"a remote that adds":            with(func(s *Spec) { s.Sub, s.Revs = "remote", []string{"add", "x", "/y"} }),
		"remote show":                   with(func(s *Spec) { s.Sub = "remote show" }),
		"check-ref-format":              with(func(s *Spec) { s.Sub = "check-ref-format" }),
		"remote get-url of two":         with(func(s *Spec) { s.Sub, s.Revs = "remote get-url", []string{"a", "b"} }),
		"a commit with a revision":      with(func(s *Spec) { s.Sub, s.Profile, s.Revs = "commit", Commit, []string{"HEAD"} }),
		"a negative timeout":            with(func(s *Spec) { s.Timeout = -time.Second }),
		"a negative cap":                with(func(s *Spec) { s.MaxOut = -1 }),
	}
	for name, s := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Run(context.Background(), s)
			if !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("err = %v, want ErrInvalidSpec (the repository does not exist: nothing may have been tried)", err)
			}
		})
	}
}

// A value that came from a repository is not in the text of a refusal: a terminal reads it.
func TestARefusalNeverQuotesARepositoryValue(t *testing.T) {
	hostile := "\x1b]0;pwned\x07"
	for _, s := range []Spec{
		{Repo: absentRepo, Profile: Read, Sub: "log", Revs: []string{hostile, "--", ""}},
		{Repo: absentRepo, Profile: Read, Sub: "log", Revs: []string{"a"}, Paths: []string{hostile + "\x00"}},
	} {
		_, err := Run(context.Background(), s)
		if err == nil || strings.Contains(err.Error(), "pwned") {
			t.Errorf("err = %v", err)
		}
	}
}

// A name of the lists must not be refused by the explicit refusals, or the rule it is in
// could never be used; and every option of a rule is spelled out in full.
func TestNoOptionOfARuleIsRefusedOrAbbreviated(t *testing.T) {
	for p, subs := range rules {
		for sub, r := range subs {
			for name := range r.opts {
				if refusedOpt(name) {
					t.Errorf("%s %s: %s is in the rule and refused", p, sub, name)
				}
				if name == "" || name[0] != '-' {
					t.Errorf("%s %s: %q is not an option", p, sub, name)
				}
			}
		}
	}
}

// The legitimate options of the stories that read the repository pass.
// The explicit refusal answers before the closed list does, so the reason is the right one.
func TestAnExplicitlyRefusedOptionSaysSo(t *testing.T) {
	for _, o := range []string{"--upload-pac=x", "--output=/tmp/x", "-o", "--show-signature", "--exe=x"} {
		_, err := Run(t.Context(), Spec{Repo: absentRepo, Profile: Read, Sub: "archive", Opts: []string{o}})
		if err == nil || !strings.Contains(err.Error(), "refused") {
			t.Errorf("%s: %v", o, err)
		}
	}
}

func TestRefusedOptionsIncludeTheShortFormsAndTheAbbreviations(t *testing.T) {
	for _, name := range []string{"--upload-pack", "--upload-pac", "--upload-p", "--exe", "--exec", "--outp", "--output",
		"--show-sig", "--show-signature", "--gpg-sign", "--gpg", "-o", "-O", "-S", "-f", "-D", "--force", "--ext-d", "--text"} {
		if !refusedOpt(name) {
			t.Errorf("%s is not refused", name)
		}
	}
	for _, name := range []string{"--stat", "--all", "--format", "--exit-code", "-p", "-s", "--no-ext", "--ff-only"} {
		if refusedOpt(name) {
			t.Errorf("%s is refused", name)
		}
	}
}

func TestTheOptionsTheViewNeedsPass(t *testing.T) {
	ok := func(p Profile, sub string, opts ...string) {
		t.Helper()
		s := Spec{Repo: absentRepo, Profile: p, Sub: sub, Opts: opts}
		for i := 0; i < rules[p][sub].minRevs; i++ {
			s.Revs = append(s.Revs, "x")
		}
		if p == Commit && sub == "commit" {
			s.Message = "m"
		}
		if err := s.validate(); err != nil {
			t.Errorf("%s %s %q: %v", p, sub, opts, err)
		}
	}
	ok(Read, "log", "--topo-order", "--branches", "--remotes", "--tags", "-n500", "--format=%H%x00%P", "-z")
	ok(Read, "log", "-p", "-1")
	ok(Read, "status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all")
	ok(Read, "for-each-ref", "--format=%(refname)%00%(objectname)", "--sort=-committerdate", "--count=100")
	ok(Read, "diff", "--cached", "--unified=3", "--no-color", "-U5")
	ok(Read, "diff", "-U1000000", "--no-color")
	ok(Read, "diff", "--unified=9999999")
	ok(Read, "log", "-p", "--unified=0")
	ok(Read, "show", "-U9999999", "--format=", "-p")
	ok(Read, "show", "--format=", "-p", "--no-color")
	ok(Read, "worktree list", "--porcelain", "-z")
	ok(Read, "ls-files", "-z", "--others", "--exclude-standard")
	ok(Read, "rev-parse", "--verify", "--short=8")
	ok(Read, "config", "--list", "--show-scope", "-z")
	ok(Read, "config", "--get-regexp", "--name-only", "-z")
	ok(Read, "archive", "--format=zip", "--prefix=x/")
	ok(Read, "remote", "-v")
	ok(Read, "remote get-url")
	// GG-29: a deletion is the one shape (checkBranchDelete): --delete and exactly one name, which the helper above does
	// not give a `branch` Spec (it names no revision), so the Spec is written out
	if err := (Spec{Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--delete"}, Revs: []string{"x"}}).validate(); err != nil {
		t.Errorf("write-local branch --delete x: %v", err)
	}
	ok(Network, "fetch", "--no-prune", "--no-prune-tags")
	// GG-32: a commit takes --quiet and nothing else, and its message is the Spec's, not an option
	ok(Commit, "commit", "--quiet")
	ok(Commit, "commit", "-q")
	ok(Commit, "commit")
}

func TestEveryProfileHasADocumentedTimeout(t *testing.T) {
	want := map[Profile]time.Duration{Read: 30 * time.Second, WriteLocal: time.Minute, Network: 5 * time.Minute, Commit: 0}
	for p, d := range want {
		if got := DefaultTimeout(p); got != d {
			t.Errorf("DefaultTimeout(%s) = %v, want %v", p, got, d)
		}
	}
}

func TestEveryProfileListsSomeSubcommands(t *testing.T) {
	for p := Read; p <= Commit; p++ {
		if len(allowedSubs[p]) == 0 {
			t.Errorf("%s lists no subcommand", p)
		}
		if p.String() == "invalid" {
			t.Errorf("profile %d has no name", p)
		}
	}
	if Profile(0).String() != "invalid" {
		t.Error("the zero profile must not look valid")
	}
}

// A fetch of DevDesk deletes no reference and forces no tag (GG-22): the options that would are not
// in the closed list of the Network profile, so no caller can ask for them, and the two that switch
// the pruning off are.
func TestAFetchCannotPruneOrForceTags(t *testing.T) {
	for _, o := range []string{"--prune", "--prune-tags", "--tags", "--no-tags", "-p", "-P", "--force", "-f", "--all"} {
		s := Spec{Repo: absentRepo, Profile: Network, Sub: "fetch", Opts: []string{o}, Revs: []string{"origin"}}
		if err := s.validate(); err == nil {
			t.Errorf("fetch %s was accepted", o)
		}
	}
	for _, o := range []string{"--refmap=x", "--refmap=refs/heads/*:refs/remotes/o/*", "--refmap", "--refmap=+refs/*:refs/*"} {
		s := Spec{Repo: absentRepo, Profile: Network, Sub: "fetch", Opts: []string{o}, Revs: []string{"origin"}}
		if err := s.validate(); err == nil {
			t.Errorf("fetch %s was accepted: only an empty --refmap= is", o)
		}
	}
	for _, o := range []string{"--no-prune", "--no-prune-tags", "--refmap="} {
		s := Spec{Repo: absentRepo, Profile: Network, Sub: "fetch", Opts: []string{o}, Revs: []string{"origin"}}
		if err := s.validate(); err != nil {
			t.Errorf("fetch %s: %v", o, err)
		}
	}
}
