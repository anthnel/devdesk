package gitexec

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitnet"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/loopback"
)

// GG-21 (DEVDESK-917), the executor's half: what a failed Network command hands the classifier, the
// words of git that classifier reads still being the ones this git prints, what ends a command that
// stalls, what the transport command is made of, and what is masked.

// gitnetSees runs a Network command that fails and says how the classifier names what git printed.
func gitnetSees(t *testing.T, r *gitrepo.Repo, s Spec) (Result, gitnet.Failure, error) {
	t.Helper()
	s.Repo, s.Profile = r.Root, Network
	res, err := Run(t.Context(), s)
	if err == nil {
		t.Fatal("the command did not fail")
	}
	return res, gitnet.Classify(gitnet.Input{Stderr: res.Stderr, TimedOut: errors.Is(err, ErrTimeout)}), err
}

// The classifier's patterns are the texts of the git on this machine: each scenario below runs the
// real command against a real server (or none) and requires the class the measured table gives it.
// When a git, curl or ssh words a line otherwise this is the test that fails, and the fix is a new
// measured text, never a looser pattern.
func TestTheClassifierReadsWhatThisGitSays(t *testing.T) {
	noProxyFor127(t)
	closed := loopback.ReservePort(t)
	tests := []struct {
		name string
		url  string
		sub  string
		revs func(url string) []string
		want gitnet.Failure
	}{
		{"a path that is no repository", gone(t), "fetch", remoteName, gitnet.Failure{Class: gitnet.ClassCannotReach, Reason: gitnet.ReasonNotFound}},
		{"nothing listens", fmt.Sprintf("http://127.0.0.1:%d/repo.git", closed), "fetch", remoteName, gitnet.Failure{Class: gitnet.ClassCannotReach, Reason: gitnet.ReasonConnect}},
		{"nothing listens, a push", fmt.Sprintf("http://127.0.0.1:%d/repo.git", closed), "push", pushRevs, gitnet.Failure{Class: gitnet.ClassCannotReach, Reason: gitnet.ReasonConnect}},
		{"a server that wants a login", unauthorizedServer(t), "fetch", remoteName, gitnet.Failure{Class: gitnet.ClassInteraction}},
		{"a push to a server that wants a login", unauthorizedServer(t), "push", pushRevs, gitnet.Failure{Class: gitnet.ClassInteraction}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t)
			r.SetConfig("remote.origin.url", tc.url)
			r.SetConfig("remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
			_, got, _ := gitnetSees(t, r, Spec{Sub: tc.sub, Revs: tc.revs(tc.url)})
			if got != tc.want {
				t.Errorf("classified %+v, want %+v", got, tc.want)
			}
		})
	}
}

func remoteName(string) []string { return []string{"origin"} }
func pushRevs(string) []string   { return []string{"origin", "refs/heads/main:refs/heads/topic"} }

func noProxyFor127(t *testing.T) {
	t.Helper()
	t.Setenv("NO_PROXY", "127.0.0.1")
	t.Setenv("no_proxy", "127.0.0.1")
}

func gone(t *testing.T) string { return t.TempDir() + "/no-such-remote.git" }

// A server that accepts the connection and never answers. The command ends at its time limit with
// ErrTimeout, what it started goes with it (the server sees every connection close), the classifier
// calls it a timeout, and a command ended by its caller says Canceled and is not.
func TestAStalledCommandEndsAtItsLimitOrWhenItsCallerSaysSo(t *testing.T) {
	noProxyFor127(t)
	var accepted, closed atomic.Int32
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			go func() {
				defer func() { _ = c.Close() }()
				buf := make([]byte, 4096)
				for {
					if _, err := c.Read(buf); err != nil {
						closed.Add(1)
						return
					}
				}
			}()
		}
	}()
	waitAllClosed := func(t *testing.T) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			if a := accepted.Load(); a > 0 && a == closed.Load() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d connections accepted, %d closed: a process of the command is still there", accepted.Load(), closed.Load())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	r := newRepo(t)
	r.SetConfig("remote.origin.url", "http://"+ln.Addr().String()+"/repo.git")
	r.SetConfig("remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")

	t.Run("the time limit", func(t *testing.T) {
		start := time.Now()
		res, got, err := gitnetSees(t, r, Spec{Sub: "fetch", Revs: []string{"origin"}, Timeout: 700 * time.Millisecond})
		if !errors.Is(err, ErrTimeout) {
			t.Fatalf("err = %v, want ErrTimeout", err)
		}
		if got != (gitnet.Failure{Class: gitnet.ClassTimeout}) {
			t.Errorf("classified %+v (stderr %q)", got, res.Stderr)
		}
		if d := time.Since(start); d > 20*time.Second {
			t.Errorf("the command outlived its limit by far: %v", d)
		}
		waitAllClosed(t)
	})

	accepted.Store(0)
	closed.Store(0)
	t.Run("the caller's cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			for accepted.Load() == 0 {
				time.Sleep(5 * time.Millisecond)
			}
			cancel()
		}()
		_, err := Run(ctx, Spec{Repo: r.Root, Profile: Network, Sub: "fetch", Revs: []string{"origin"}})
		if !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
			t.Fatalf("err = %v, want a cancellation that is no timeout", err)
		}
		waitAllClosed(t)
	})
}

// What a failure leaves in front of the user is masked wherever git echoes it. The URL of the remote
// the Spec names by NAME is read from the configuration (git://user:pass@host is echoed as
// `unable to look up user:pass@host`, in no shape of a URL), and a secret of one or two characters
// does not turn every such letter of git's text into a mask.
func TestTheCredentialsOfAConfiguredRemoteAreMaskedWhenItIsNamedByItsName(t *testing.T) {
	port := loopback.ReservePort(t)
	r := newRepo(t)
	r.SetConfig("remote.origin.url", fmt.Sprintf("git://tok3n-user:%s@127.0.0.1:%d/repo.git", canary.Value, port))
	res, _, err := gitnetSees(t, r, Spec{Sub: "fetch", Revs: []string{"origin"}})
	canary.AssertAbsent(t, canary.Static("stderr", res.Stderr), canary.Static("error", err.Error()))
	if strings.Contains(res.Stderr, "tok3n-user") {
		t.Errorf("the user name of the URL came back: %q", res.Stderr)
	}
	// the control: this git does print it, so the test shows something
	raw := r.Try("fetch", "origin")
	if !strings.Contains(raw.Stderr, canary.Value) {
		t.Skipf("this git does not echo the credentials of a git:// URL: %q", raw.Stderr)
	}
}

func TestAShortSecretDoesNotMangleTheText(t *testing.T) {
	text := "fatal: unable to access 'https://ab:c@host.example/r.git/': Operation too slow"
	got := maskStderr(text, []string{"https://ab:c@host.example/r.git"})
	if !strings.Contains(got, "Operation too slow") || strings.Count(got, "***") != 1 {
		t.Errorf("the text was mangled: %q", got)
	}
}

func TestOnlyTheURLsTheSpecAddressesAreCandidatesOfTheMask(t *testing.T) {
	entries := []configEntry{
		{scope: "local", key: "remote.origin.url", value: "https://u:pw123@h.example/r.git"},
		{scope: "local", key: "remote.origin.pushurl", value: "ssh://u:pw456@h.example/r.git"},
		{scope: "local", key: "remote.other.url", value: "https://u:pw000@h.example/r.git"},
		{scope: "local", key: "remote.a.b.url", value: "https://u:pwdot@h.example/r.git"},
		{scope: "global", key: "url.https://u:pw789@mirror.example/.insteadof", value: "https://u:pw123@h.example/"},
		{scope: "global", key: "url.https://u:pwNO@mirror.example/.insteadof", value: "https://nothing.example/"},
		{scope: "local", key: "core.editor", value: "https://nope:pw111@h.example/"},
	}
	got := strings.Join(configURLs(entries, []string{"origin", "a.b"}), " ")
	for _, want := range []string{"pw123", "pw456", "pw789", "pwdot"} {
		if !strings.Contains(got, want) {
			t.Errorf("%s is not a candidate: %q", want, got)
		}
	}
	for _, not := range []string{"pw000", "pw111", "pwNO"} {
		if strings.Contains(got, not) {
			t.Errorf("%s is a candidate and should not be: %q", not, got)
		}
	}
	if len(configURLs(entries, nil)) != 0 {
		t.Error("a Spec that addresses no remote has candidates")
	}
}

// A repository that holds a great many URLs does not make every failure cost more: the candidates
// are few and the mask is quick.
func TestTheCandidatesOfTheConfigurationAreBounded(t *testing.T) {
	var entries []configEntry
	for i := 0; i < 5000; i++ {
		entries = append(entries,
			configEntry{scope: "local", key: "remote.origin.url", value: fmt.Sprintf("https://u:secret%d@h.example/r.git", i)},
			configEntry{scope: "local", key: "url.https://m.example/.insteadof", value: "https://u:secret0@h.example/"})
	}
	if got := configURLs(entries, []string{"origin"}); len(got) != maxConfigURLs {
		t.Errorf("%d candidates, want %d", len(got), maxConfigURLs)
	}
}

// A user's credential helper that is a Windows program is flagged on the result of a Network
// command, from the files of the user alone, so a message can say a window may have opened (GG-21).
func TestAWindowsHelperOfTheUserIsFlaggedOnTheResult(t *testing.T) {
	noProxyFor127(t)
	url := unauthorizedServer(t)
	for name, tc := range map[string]struct {
		global  string
		local   string
		profile Profile
		want    bool
	}{
		"a Windows manager in the global file":      {"[credential]\n\thelper = \"/mnt/c/Program Files/Git/mingw64/bin/git-credential-manager.exe\"\n", "", Network, true},
		"the same with an argument":                 {"[credential]\n\thelper = /mnt/c/g/git-credential-manager.exe get\n", "", Network, true},
		"in capitals":                               {"[credential]\n\thelper = /mnt/c/g/GIT-CREDENTIAL-MANAGER.EXE\n", "", Network, true},
		"for one URL":                               {"[credential \"" + strings.TrimSuffix(url, "/repo.git") + "\"]\n\thelper = /mnt/c/g/m.exe\n", "", Network, true},
		"a helper that is not a program of Windows": {"[credential]\n\thelper = store --file /nowhere\n", "", Network, false},
		"a name that only contains exe":             {"[credential]\n\thelper = /usr/bin/exegesis\n", "", Network, false},
		"none":                                      {"", "", Network, false},
		"the repository's, which is not run":        {"", "/mnt/c/g/git-credential-manager.exe", Network, false},
		"another profile":                           {"[credential]\n\thelper = /mnt/c/g/m.exe\n", "", Read, false},
	} {
		t.Run(name, func(t *testing.T) {
			useGlobalConfig(t, tc.global)
			r := newRepo(t)
			if tc.local != "" {
				r.AddConfig("credential.helper", tc.local)
			}
			s := Spec{Repo: r.Root, Profile: tc.profile, Sub: "ls-remote", Revs: []string{url}}
			if tc.profile == Read {
				s = Spec{Repo: r.Root, Profile: Read, Sub: "status"}
			}
			res, _ := Run(t.Context(), s)
			if res.WindowsHelper != tc.want {
				t.Errorf("WindowsHelper = %v, want %v", res.WindowsHelper, tc.want)
			}
		})
	}
}

// The user's ssh command is extended with BatchMode and never replaced or wrapped: its own words come
// first, with their quoting, and what follows is ours; a repository's own core.sshCommand does not
// run, and the user's global one does (criterion on the transport).
func TestTheUsersSSHCommandKeepsItsWordsAndGainsBatchMode(t *testing.T) {
	user, local := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
	useGlobalConfig(t, "[core]\n\tsshCommand = "+user.Script()+" -o 'ProxyJump=a b' -v\n")
	r := newRepo(t)
	r.SetConfig("core.sshCommand", local.Script())
	_, _ = Run(t.Context(), Spec{Repo: r.Root, Profile: Network, Sub: "ls-remote", Revs: []string{"ssh://trap.invalid/repo.git"}})
	user.SentinelExists(t)
	local.NoSentinel(t)
	calls := strings.Join(user.Calls(), "\n")
	if !strings.Contains(calls, "-o ProxyJump=a b -v -o BatchMode=yes") {
		t.Errorf("the user's words, quoting included, then BatchMode: %q", calls)
	}
}
