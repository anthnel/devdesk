package gitexec

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-34 (DEVDESK-936): a commit signs when the user's configuration says so, with the user's own program, and with no
// terminal to ask anything on. The executor's part is what these tests hold: the Commit profile alone stops switching
// the signature off; the signing programs a repository's configuration names are replaced by git's defaults (and the
// listing of the configuration is read for it, TestTheCommitProfileReadsTheListing), the ones of the system and global
// files are put back; the environment gives a signer no terminal to open; and no form of the commit rule changes the
// signing from the command line. What the view does with a refusal is the view's (steps 3 to 5 of the plan).

// A signing key a literal ssh key is enough for: git hands it to the program as a file, it does not read it.
const literalSSHKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl devdesk-test"

// ssh signing, and gpg.ssh.defaultKeyCommand with it, came with git 2.34.
var sshSigningSince = gitversion.Version{Major: 2, Minor: 34}

// measuredGit is the oldest git on which the behaviours the tests below measured were seen (git 2.47.3, the notes of
// docs/measurements). Below it a control of such a behaviour logs instead of failing, and above it it is asserted
// (DEVDESK-1057: git 2.32.7 behaves otherwise for three of them).
var measuredGit = gitversion.Version{Major: 2, Minor: 47}

// beforeMeasured says the git on PATH is older than measuredGit.
func beforeMeasured(t *testing.T) bool {
	t.Helper()
	have := gitrepo.GitVersion(t)
	return !have.IsZero() && have.Less(measuredGit)
}

// isolateSigners keeps a test that reaches the default signer (gpg, ssh-keygen) off the machine's own keys: an empty
// GNUPGHOME of its own, no ssh agent, and the agent gpg may have started for it ended with the test. Global (t.Setenv):
// no t.Parallel.
func isolateSigners(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("GNUPGHOME", home)
	t.Setenv("SSH_AUTH_SOCK", "")
	t.Cleanup(func() {
		if gpgconf, err := exec.LookPath("gpgconf"); err == nil {
			_ = exec.Command(gpgconf, "--homedir", home, "--kill", "gpg-agent").Run() //nolint:gosec // gpgconf, ending the agent a test started
		}
	})
}

// skipBefore skips the test, with the reason, on a git older than the release that has the setting.
func skipBefore(t *testing.T, since gitversion.Version, what string) {
	t.Helper()
	if have := gitrepo.GitVersion(t); !since.IsZero() && !have.IsZero() && have.Less(since) {
		t.Skipf("%s needs git %s: this git is %s", what, since.MajorMinor(), have)
	}
}

// rawAsTheUser is a raw git command run the way the user's shell would: the user's global configuration applies (the
// home useGlobalConfig made) and nothing of the harness's isolation names another file. It is the control of every test
// below: it must reach the vector, or a silent sentinel proves nothing.
func rawAsTheUser(r *gitrepo.Repo, args ...string) gitrepo.Result {
	return r.TryWith(withHome(r.EnvWithout("GIT_CONFIG_GLOBAL"), os.Getenv("HOME")), args...)
}

// exitOrNil fails the test when Run did not start the command: a refused Spec or a missing repository would make a
// silent sentinel mean nothing. A signing that fails is an ExitError and is allowed.
func exitOrNil(t *testing.T, err error, res Result) {
	t.Helper()
	var exit *ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("Run did not start the command: %v\n%s", err, res.Stderr)
	}
}

// What the user's own files name, a commit starts: the program of the format, from the global file. The sentinel stands
// for 1Password's op-ssh-sign or the gpg of a wrapper; it signs nothing, so git fails the commit after starting it, which
// is allowed: the sentinel is what is looked at. The raw command on an identical repository is the control. Today the
// profile points every program at a path nothing is at and switches the signature off, so the sentinel is silent.
func TestACommitUsesTheUsersOwnSigningProgram(t *testing.T) {
	skip.OnWindows(t, "the signing programs are POSIX shell scripts")
	for _, tc := range []struct {
		name   string
		since  gitversion.Version
		config func(program string) string
	}{
		{name: "gpg.program", config: func(program string) string {
			return "[commit]\n\tgpgsign = true\n[user]\n\tsigningkey = 0123456789ABCDEF\n[gpg]\n\tprogram = " + program + "\n"
		}},
		{name: "gpg.ssh.program", since: sshSigningSince, config: func(program string) string {
			return "[commit]\n\tgpgsign = true\n[user]\n\tsigningkey = " + literalSSHKey + "\n[gpg]\n\tformat = ssh\n[gpg \"ssh\"]\n\tprogram = " + program + "\n"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			skipBefore(t, tc.since, tc.name)
			isolateSigners(t)
			signer := gitrepo.NewSentinel(t)
			useGlobalConfig(t, committer+tc.config(signer.Script()))

			control := newRepo(t)
			stageForCommit(control)
			rawAsTheUser(control, "commit", "--quiet", "--message=control")
			signer.SentinelExists(t) // the control: git starts the user's program for this configuration
			signer.Reset()

			r := newRepo(t)
			res, err := Run(t.Context(), stagedCommitting(r, "signed by the user's program"))
			exitOrNil(t, err, res)
			signer.SentinelExists(t)
		})
	}
}

// What a repository's own configuration names, a commit never starts, even with no audit before it (the audit refuses
// these keys before any write, and the executor is the line behind it: a key added between the audit and git). The
// repository asks for a signature (commit.gpgsign is a Safe key of the audit), so the commit must not be made unsigned
// either: it goes through git's default signer, which has no key here, and fails with nothing committed. The raw command
// on an identical repository starts the sentinel, the control. gpg.ssh.defaultKeyCommand is the one with no vector in the
// harness: the test arms it by hand (no `gitrepo.GPGSSHDefaultKeyCommand`), and git asks it only when no key is set.
func TestACommitNeverRunsTheRepositorysSigningProgram(t *testing.T) {
	skip.OnWindows(t, "the signing programs are POSIX shell scripts")
	for _, tc := range []struct {
		name  string
		since gitversion.Version
		arm   func(r *gitrepo.Repo, program string)
	}{
		{name: "gpg.program", arm: func(r *gitrepo.Repo, program string) {
			r.SetConfig("commit.gpgsign", "true")
			r.SetConfig("user.signingkey", "0123456789ABCDEF")
			r.SetConfig("gpg.program", program)
		}},
		{name: "gpg.openpgp.program", arm: func(r *gitrepo.Repo, program string) {
			r.SetConfig("commit.gpgsign", "true")
			r.SetConfig("user.signingkey", "0123456789ABCDEF")
			r.SetConfig("gpg.openpgp.program", program)
		}},
		{name: "gpg.x509.program", arm: func(r *gitrepo.Repo, program string) {
			r.SetConfig("commit.gpgsign", "true")
			r.SetConfig("user.signingkey", "0123456789ABCDEF")
			r.SetConfig("gpg.format", "x509")
			r.SetConfig("gpg.x509.program", program)
		}},
		{name: "gpg.ssh.program", since: sshSigningSince, arm: func(r *gitrepo.Repo, program string) {
			r.SetConfig("commit.gpgsign", "true")
			r.SetConfig("user.signingkey", literalSSHKey)
			r.SetConfig("gpg.format", "ssh")
			r.SetConfig("gpg.ssh.program", program)
		}},
		{name: "gpg.ssh.defaultKeyCommand", since: sshSigningSince, arm: func(r *gitrepo.Repo, program string) {
			r.SetConfig("commit.gpgsign", "true")
			r.SetConfig("gpg.format", "ssh")
			r.SetConfig("gpg.ssh.defaultKeyCommand", program)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			skipBefore(t, tc.since, tc.name)
			isolateSigners(t)
			useGlobalConfig(t, committer)
			signer := gitrepo.NewSentinel(t)

			control := newRepo(t)
			tc.arm(control, signer.Script())
			stageForCommit(control)
			control.Try("commit", "--quiet", "--message=control") // it fails: the sentinel signs nothing
			signer.SentinelExists(t)
			signer.Reset()

			r := newRepo(t)
			tc.arm(r, signer.Script())
			stageForCommit(r)
			before := r.Git("rev-parse", "HEAD")
			res, err := Run(t.Context(), committing(r, "signed by nobody"))
			exitOrNil(t, err, res)
			signer.NoSentinel(t)
			if err == nil || r.Git("rev-parse", "HEAD") != before {
				t.Errorf("the commit was made (err = %v): the repository asks for a signature and the default signer has no key, "+
					"so nothing may be committed unsigned: the profile still switches the signature off", err)
			}
		})
	}
}

// What an inherited environment hands a signer: a terminal to prompt on is not one. GPG_TTY (pinentry-curses opens the
// terminal it names and draws on it: measured), an askpass program, and ssh's rule that makes it consult the askpass even
// with a display (SSH_ASKPASS_REQUIRE=force would run an inherited one, and with DISPLAY set and an empty SSH_ASKPASS
// ssh-keygen tries exec("") of it: measured), so a commit that needs a passphrase fails at once instead. The display is
// kept: a graphical pinentry is the user's own and the way a desktop user unlocks a key (Q3 a), and the agent socket and
// the home of the keys are the user's. The other profiles do not need it.
func TestTheCommitEnvironmentCarriesNoTerminalForASigner(t *testing.T) {
	base := []string{
		"PATH=/usr/bin", "HOME=/home/u", "GPG_TTY=/dev/pts/7", "gpg_tty=/dev/pts/8",
		"SSH_ASKPASS=/usr/bin/ssh-askpass", "SSH_ASKPASS_REQUIRE=force",
		"DISPLAY=:0", "WAYLAND_DISPLAY=wayland-0", "SSH_AUTH_SOCK=/run/user/1000/agent", "GNUPGHOME=/home/u/.gnupg",
	}
	check := func(t *testing.T, env []string) {
		t.Helper()
		for _, e := range env {
			if name, _, _ := strings.Cut(e, "="); strings.EqualFold(name, "GPG_TTY") && strings.TrimPrefix(e, name+"=") != "" {
				t.Errorf("%s reached the command: a pinentry would open that terminal and draw on it", e)
			}
		}
		if got, ok := envValue(env, "SSH_ASKPASS"); !ok || got != "" {
			t.Errorf("SSH_ASKPASS = %q (set %v), want it set and empty: no askpass program is started", got, ok)
		}
		if got, ok := envValue(env, "SSH_ASKPASS_REQUIRE"); !ok || got != "never" {
			t.Errorf("SSH_ASKPASS_REQUIRE = %q (set %v), want never: ssh consults no askpass program, whatever DISPLAY says", got, ok)
		}
		for k, want := range map[string]string{
			"DISPLAY": ":0", "WAYLAND_DISPLAY": "wayland-0", "SSH_AUTH_SOCK": "/run/user/1000/agent", "GNUPGHOME": "/home/u/.gnupg",
		} {
			if got, ok := envValue(env, k); !ok || got != want {
				t.Errorf("%s = %q (set %v), want the user's %q", k, got, ok, want)
			}
		}
	}
	t.Run("the environment function", func(t *testing.T) {
		check(t, environment(base, Commit, nil, ""))
	})
	t.Run("the command of a Run", func(t *testing.T) {
		for _, kv := range base {
			k, v, _ := strings.Cut(kv, "=")
			if k == "PATH" || k == "HOME" {
				continue
			}
			t.Setenv(k, v)
		}
		env, _ := commitEnvironment(t)
		check(t, env)
	})
}

// No form of the commit rule changes whether a commit is signed: the signature is the configuration's, and a caller
// cannot ask for one nor switch it off for a single commit (`--no-gpg-sign` would let the view skip what a repository
// requires, `-S` would make a caller pick a key). Every spelling git resolves to them is refused too, by name, before
// anything starts; no other profile has a commit.
func TestACommitRefusesEveryFormThatChangesSigning(t *testing.T) {
	good := committing(&gitrepo.Repo{Root: absentRepo}, "a message")
	if err := good.validate(); err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{
		"-S", "-S0123456789ABCDEF", "-Skey", "--gpg-sign", "--gpg-sign=", "--gpg-sign=0123456789ABCDEF", "--gpg-sign=key id",
		"--no-gpg-sign",
		// abbreviations git resolves, and bundles with --quiet
		"--gpg", "--gpg-", "--gpg-s", "--gpg-sig", "--no-gpg", "--no-gpg-s", "--no-gpg-sig", "--no-gpg-sign=x", "-qS", "-Sq", "-qSkey",
	} {
		s := good
		s.Opts = []string{opt}
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want ErrInvalidSpec", opt, err)
		}
		s.Opts = []string{"--quiet", opt}
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("--quiet %s: err = %v, want ErrInvalidSpec", opt, err)
		}
	}

	// and through Run: refused, nothing started, no process counted
	r := newRepo(t)
	stageForCommit(r)
	calls := recordGit(t, nil)
	for _, opt := range []string{"-S", "--gpg-sign=0123456789ABCDEF", "--no-gpg-sign"} {
		s := committing(r, "refused")
		s.Opts = []string{opt}
		res, err := Run(t.Context(), s)
		if !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("Run with %s: err = %v, want ErrInvalidSpec", opt, err)
		}
		if res.Processes != 0 || len(subsStarted(calls)) != 0 {
			t.Errorf("Run with %s started %v (%d processes): a refused Spec starts nothing", opt, subsStarted(calls), res.Processes)
		}
	}

	// no profile lists a form that signs from the command line (a signed tag, a signed push, a signed merge), whatever
	// the subcommand: only the configuration signs, and only a commit
	for p := Read; p <= Commit; p++ {
		for sub := range rules[p] {
			for _, opt := range []string{"--gpg-sign", "--gpg-sign=x", "--no-gpg-sign", "--signed", "--signed=yes", "--local-user=x", "--show-signature"} {
				s := Spec{Repo: absentRepo, Profile: p, Sub: sub, Opts: []string{opt}}
				if sub == "commit" {
					s.Message = "m"
				}
				if err := s.validate(); err == nil {
					t.Errorf("%s %s accepts %s", p, sub, opt)
				}
			}
		}
	}
}

// Every profile but Commit still signs nothing, whatever the user's own files say, even when the signing is the
// user's: a merge commit or an annotated tag made by a write is no signature of the user's to give, and nobody is there
// to unlock the key. The user's program is the sentinel of their global file; the raw merge and tag, run as the user,
// start it (the control); the WriteLocal commands do not. It is the end-to-end half of TestOnlyTheCommitProfileSigns.
func TestNoProfileButCommitStartsTheUsersSigner(t *testing.T) {
	skip.OnWindows(t, "the signing programs are POSIX shell scripts")
	for _, tc := range []struct {
		name  string
		build func(t *testing.T, r *gitrepo.Repo) Spec
	}{
		{name: "a merge commit", build: func(t *testing.T, r *gitrepo.Repo) Spec {
			t.Helper()
			r.Git("switch", "--quiet", "--create", "side")
			r.CommitFile("side.txt", "side\n", "side")
			r.Git("switch", "--quiet", "-")
			r.CommitFile("main.txt", "main\n", "main")
			return Spec{Repo: r.Root, Profile: WriteLocal, Sub: "merge", Opts: []string{"--no-ff", "--no-edit"}, Revs: []string{"side"}}
		}},
		{name: "an annotated tag", build: func(t *testing.T, r *gitrepo.Repo) Spec {
			t.Helper()
			return Spec{Repo: r.Root, Profile: WriteLocal, Sub: "tag", Opts: []string{"--annotate", "--message=tagged"}, Revs: []string{"v1"}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			signer := gitrepo.NewSentinel(t)
			useGlobalConfig(t, committer+"[commit]\n\tgpgsign = true\n[tag]\n\tgpgsign = true\n\tforceSignAnnotated = true\n[user]\n\tsigningkey = 0123456789ABCDEF\n"+
				"[gpg]\n\tprogram = "+signer.Script()+"\n")

			control := newRepo(t)
			cs := tc.build(t, control)
			rawAsTheUser(control, callerArgs(cs)...)
			signer.SentinelExists(t) // the control: as the user, git starts the program for this command
			signer.Reset()

			r := newRepo(t)
			s := tc.build(t, r)
			res, err := Run(t.Context(), s)
			if err != nil {
				t.Fatalf("Run failed, so a silent sentinel proves nothing: %v\n%s", err, res.Stderr)
			}
			signer.NoSentinel(t)
		})
	}
}
