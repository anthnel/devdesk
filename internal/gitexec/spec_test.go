package gitexec

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func spec(p Profile, sub string) Spec { return Spec{Repo: "/does/not/exist", Profile: p, Sub: sub} }

func TestBuildArgvIsBuiltByStructure(t *testing.T) {
	tests := []struct {
		name string
		s    Spec
		want []string
	}{
		{"sub only", spec(Read, "status"), []string{"status"}},
		{"options", Spec{Profile: Read, Sub: "status", Opts: []string{"--porcelain=v2", "-z"}}, []string{"status", "--porcelain=v2", "-z"}},
		{"revs after --end-of-options", Spec{Profile: Read, Sub: "rev-list", Opts: []string{"--count"}, Revs: []string{"HEAD"}},
			[]string{"rev-list", "--count", "--end-of-options", "HEAD"}},
		{"paths after --", Spec{Profile: Read, Sub: "ls-files", Paths: []string{"a b", "-p"}},
			[]string{"ls-files", "--", "a b", "-p"}},
		{"all four parts in order", Spec{Profile: Read, Sub: "log", Opts: []string{"-1"}, Revs: []string{"main"}, Paths: []string{"x"}},
			[]string{"log", "--no-ext-diff", "--no-textconv", "-1", "--end-of-options", "main", "--", "x"}},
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
	ok := Spec{Repo: "/does/not/exist", Profile: Read, Sub: "log"}
	with := func(f func(*Spec)) Spec { s := ok; f(&s); return s }
	tests := map[string]Spec{
		"no profile":               with(func(s *Spec) { s.Profile = 0 }),
		"a profile past the last":  with(func(s *Spec) { s.Profile = Commit + 1 }),
		"a relative repository":    with(func(s *Spec) { s.Repo = "repo" }),
		"an empty repository":      with(func(s *Spec) { s.Repo = "" }),
		"a NUL in the repository":  with(func(s *Spec) { s.Repo = "/a\x00b" }),
		"an option as subcommand":  with(func(s *Spec) { s.Sub = "--upload-pack=evil" }),
		"two commands in Sub":      with(func(s *Spec) { s.Sub = "log -p" }),
		"a capital":                with(func(s *Spec) { s.Sub = "Log" }),
		"an empty Sub":             with(func(s *Spec) { s.Sub = "" }),
		"a double space":           with(func(s *Spec) { s.Sub = "stash  list" }),
		"a command of no profile":  with(func(s *Spec) { s.Sub = "difftool" }),
		"a command of another one": with(func(s *Spec) { s.Sub = "push" }),
		"an option without dash":   with(func(s *Spec) { s.Opts = []string{"main"} }),
		"an empty option":          with(func(s *Spec) { s.Opts = []string{""} }),
		"a lone dash":              with(func(s *Spec) { s.Opts = []string{"-"} }),
		"the end of options":       with(func(s *Spec) { s.Opts = []string{"--"} }),
		"--end-of-options":         with(func(s *Spec) { s.Opts = []string{"--end-of-options"} }),
		"--output":                 with(func(s *Spec) { s.Opts = []string{"--output=/tmp/x"} }),
		"--ext-diff":               with(func(s *Spec) { s.Opts = []string{"--ext-diff"} }),
		"--textconv":               with(func(s *Spec) { s.Opts = []string{"--textconv"} }),
		"--upload-pack":            with(func(s *Spec) { s.Sub, s.Profile, s.Opts = "fetch", Network, []string{"--upload-pack=evil"} }),
		"--exec":                   with(func(s *Spec) { s.Sub, s.Profile, s.Opts = "push", Network, []string{"--exec=evil"} }),
		"--receive-pack":           with(func(s *Spec) { s.Sub, s.Profile, s.Opts = "push", Network, []string{"--receive-pack", "x"} }),
		"--remote":                 with(func(s *Spec) { s.Sub, s.Opts = "archive", []string{"--remote=ssh://x"} }),
		"a NUL in an option":       with(func(s *Spec) { s.Opts = []string{"-a\x00"} }),
		"an empty revision":        with(func(s *Spec) { s.Revs = []string{""} }),
		"a lone -- as revision":    with(func(s *Spec) { s.Revs = []string{"--"} }),
		"a NUL in a revision":      with(func(s *Spec) { s.Revs = []string{"a\x00b"} }),
		"an empty path":            with(func(s *Spec) { s.Paths = []string{""} }),
		"a NUL in a path":          with(func(s *Spec) { s.Paths = []string{"a\x00b"} }),
		"a negative timeout":       with(func(s *Spec) { s.Timeout = -time.Second }),
		"a negative cap":           with(func(s *Spec) { s.MaxOut = -1 }),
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
		{Repo: "/x", Profile: Read, Sub: "log", Revs: []string{hostile, "--", ""}},
		{Repo: "/x", Profile: Read, Sub: "log", Revs: []string{"a"}, Paths: []string{hostile + "\x00"}},
	} {
		_, err := Run(context.Background(), s)
		if err == nil || strings.Contains(err.Error(), "pwned") {
			t.Errorf("err = %v", err)
		}
	}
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
