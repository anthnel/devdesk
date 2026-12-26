//go:build linux

package gitexec

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-34 (DEVDESK-936), step 2: the REAL signers. A signature that needs a passphrase must fail at once, with nothing
// drawn on any terminal and no program asked, whatever the environment hands the commit. The sentinels of signing_test.go
// prove which program is started; these prove what the real gpg, pinentry-curses, ssh-keygen and agents do with the
// environment a Commit gives them. The measurements are in docs/measurements/2026-12-20-commit-signing.md. The tests need
// gpg, gpg-agent, pinentry-curses, ssh-keygen and a pseudo-terminal, and skip, with the reason, without them. They set
// GNUPGHOME, GPG_TTY and SSH_AUTH_SOCK for the process (t.Setenv): no t.Parallel.

// openPseudoTerminal is pseudoTerminal (process_tty_linux_test.go) with a size, which pinentry-curses needs to draw
// anything: a terminal of 0 x 0 cells makes it fail with "Screen or window too small" before it writes a byte, and the
// control would then prove nothing. It also returns the name a program is told (GPG_TTY).
func openPseudoTerminal(t *testing.T) (name string, screen func() string) {
	t.Helper()
	slave, read := pseudoTerminal(t)
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80}); err != nil {
		t.Skip("cannot size the pseudo-terminal:", err)
	}
	return slave.Name(), read
}

// settled returns what the screen holds once nothing was written for a moment, so a pinentry that is still restoring the
// terminal as it exits is counted whole.
func settled(screen func() string) string {
	last := screen()
	for stable := 0; stable < 3; {
		time.Sleep(100 * time.Millisecond)
		if now := screen(); len(now) == len(last) {
			stable++
		} else {
			last, stable = now, 0
		}
	}
	return last
}

// signingConfig is the user's global file for a commit that signs with a key.
func signingConfig(key string, ssh bool) string {
	cfg := committer + "[commit]\n\tgpgsign = true\n[user]\n\tsigningkey = " + key + "\n"
	if ssh {
		cfg += "[gpg]\n\tformat = ssh\n"
	}
	return cfg
}

// A signature that needs a prompt draws nothing on the terminal the environment names. The terminal is a pseudo-terminal
// the test holds; GPG_TTY names its slave in the environment of the PARENT, the agent was started on it (a shell that
// exports GPG_TTY does exactly that), and the real pinentry-curses is the agent's pinentry. A commit through Run fails
// fast, nothing is committed, and not one byte arrives on the master: the executor drops GPG_TTY, so the client tells the
// agent no terminal and the pinentry fails with "Inappropriate ioctl for device" (the agent does not fall back on the
// terminal it started on: measured, section 3). The control is the same raw command with GPG_TTY in its environment: the
// pinentry opens the terminal and draws on it, so a silent screen above means something.
func TestASignatureThatNeedsAPromptWritesNothingOnTheTerminal(t *testing.T) {
	pinentry := gitrepo.PinentryProgram(t)
	home, fingerprint := gitrepo.GPGHome(t, gitrepo.GPGPassphrase)
	// the control waits for a person: a short timeout ends it, a minute is the pinentry's default
	gitrepo.GPGAgentConf(t, home, "pinentry-program "+pinentry, "pinentry-timeout 1")
	tty, screen := openPseudoTerminal(t)
	t.Setenv("GPG_TTY", tty)
	t.Setenv("TERM", "xterm")
	gitrepo.StartGPGAgent(t, home, "GPG_TTY="+tty, "TERM=xterm")
	useGlobalConfig(t, signingConfig(fingerprint, false))

	r := newRepo(t)
	before := r.Git("rev-parse", "HEAD")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	res, err := Run(ctx, stagedCommitting(r, "needs a passphrase"))
	var exit *ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("Run: err = %v, want the failure of a signature that cannot be unlocked\n%s", err, res.Stderr)
	}
	if got := settled(screen); got != "" {
		t.Errorf("%d bytes reached the terminal named by GPG_TTY: a pinentry drew on it\n%q", len(got), got)
	}
	if after := r.Git("rev-parse", "HEAD"); after != before {
		t.Errorf("HEAD moved from %s to %s: a commit was made with no passphrase", before, after)
	}
	if !strings.Contains(res.Stderr, "PINENTRY_LAUNCHED") {
		if beforeMeasured(t) && strings.TrimSpace(res.Stderr) == "error: gpg failed to sign the data\nfatal: failed to write commit object" {
			// git 2.32.7 keeps the status of gpg to itself on a failed signature (gpg-interface.c, sign_buffer) and
			// prints these two lines alone, so whether the pinentry ran cannot be seen here (DEVDESK-1057)
			t.Skipf("git %s does not print gpg's status on a failed signature: whether the pinentry ran cannot be told", gitrepo.GitVersion(t))
		}
		t.Errorf("the signature never reached the pinentry, so nothing was proved about the terminal:\n%s", res.Stderr)
	}

	// the control: the same configuration, the raw command, GPG_TTY in its environment
	control := newRepo(t)
	stageForCommit(control)
	// the harness's environment has a gpg home of its own and no desktop (GG-34): the control names the home of the key
	env := append(withHome(control.EnvWithout("GIT_CONFIG_GLOBAL"), os.Getenv("HOME")), "GNUPGHOME="+home, "GPG_TTY="+tty, "TERM=xterm")
	raw := control.TryWith(env, "commit", "--quiet", "--message=control")
	if got := settled(screen); got == "" {
		t.Fatalf("the control drew nothing on the terminal: a silent screen proves nothing (exit %d)\n%s", raw.ExitCode, raw.Stderr)
	}
}

// An ssh key with a passphrase asks nobody. The environment carries the two things that make ssh ask a program: an
// askpass program (SSH_ASKPASS, with a DISPLAY ssh uses it without a terminal) and SSH_ASKPASS_REQUIRE=force (ssh uses it
// even with a terminal). The executor gives a signer no askpass and says SSH_ASKPASS_REQUIRE=never, so the sentinel
// stays silent and the commit fails at once. The controls run the raw command with the same environment: the sentinel
// runs, so its silence means something.
func TestAnSSHKeyWithAPassphraseAsksNobody(t *testing.T) {
	skipBefore(t, sshSigningSince, "ssh signing")
	_, pub := gitrepo.SSHKey(t, gitrepo.GPGPassphrase)
	t.Setenv("SSH_AUTH_SOCK", "")
	useGlobalConfig(t, signingConfig(pub, true))

	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"display", map[string]string{"DISPLAY": ":98"}},
		{"force", map[string]string{"SSH_ASKPASS_REQUIRE": "force"}},
		{"display_and_force", map[string]string{"DISPLAY": ":98", "SSH_ASKPASS_REQUIRE": "force"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			askpass := gitrepo.NewSentinel(t)
			t.Setenv("SSH_ASKPASS", askpass.Script())
			for k, v := range tc.env {
				t.Setenv(k, v)
			}

			control := newRepo(t)
			stageForCommit(control)
			env := append(withHome(control.EnvWithout("GIT_CONFIG_GLOBAL", "SSH_ASKPASS"), os.Getenv("HOME")), "SSH_ASKPASS="+askpass.Script())
			if d := os.Getenv("DISPLAY"); d != "" { // a command of the harness has no desktop of its own (GG-34): the control is given this test's
				env = append(env, "DISPLAY="+d)
			}
			control.TryWith(env, "commit", "--quiet", "--message=control")
			askpass.SentinelExists(t) // the control: ssh starts the askpass program for this environment
			askpass.Reset()

			r := newRepo(t)
			before := r.Git("rev-parse", "HEAD")
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			res, err := Run(ctx, stagedCommitting(r, "needs a passphrase"))
			var exit *ExitError
			if !errors.As(err, &exit) {
				t.Fatalf("Run: err = %v, want the failure of a key that cannot be unlocked\n%s", err, res.Stderr)
			}
			askpass.NoSentinel(t)
			// with a display and an empty SSH_ASKPASS, ssh tries exec("") of the program unless it was told never to consult
			// one (measured, section 9): that text says it looked
			if strings.Contains(res.Stderr, "ssh_askpass") {
				t.Errorf("ssh tried to start an askpass program:\n%s", res.Stderr)
			}
			if after := r.Git("rev-parse", "HEAD"); after != before {
				t.Errorf("HEAD moved from %s to %s: a commit was made with no passphrase", before, after)
			}
		})
	}
}

// A key the agent holds unlocked signs, with no terminal and no program asked: the commit is made and carries the
// signature in its gpgsig header. gpg with the passphrase in the agent's cache, and an ssh key loaded in an agent.
func TestAnUnlockedKeySigns(t *testing.T) {
	t.Run("gpg", func(t *testing.T) {
		home, fingerprint := gitrepo.GPGHome(t, gitrepo.GPGPassphrase)
		gitrepo.UnlockGPG(t, home, fingerprint, gitrepo.GPGPassphrase)
		useGlobalConfig(t, signingConfig(fingerprint, false))
		signedCommitIsMade(t, "-----BEGIN PGP SIGNATURE-----")
	})
	t.Run("ssh", func(t *testing.T) {
		skipBefore(t, sshSigningSince, "ssh signing")
		priv, pub := gitrepo.SSHKey(t, gitrepo.GPGPassphrase)
		gitrepo.LoadSSHKey(t, gitrepo.SSHAgent(t), priv, gitrepo.GPGPassphrase)
		useGlobalConfig(t, signingConfig(pub, true))
		signedCommitIsMade(t, "-----BEGIN SSH SIGNATURE-----")
	})
}

// signedCommitIsMade runs a commit through Run on a fresh repository and requires it made, with a gpgsig header that
// opens with the armor line.
func signedCommitIsMade(t *testing.T, armor string) {
	t.Helper()
	r := newRepo(t)
	before := r.Git("rev-parse", "HEAD")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	res, err := Run(ctx, stagedCommitting(r, "signed"))
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, res.Stderr)
	}
	if r.Git("rev-parse", "HEAD") == before {
		t.Fatal("HEAD did not move: the commit was not made")
	}
	if object := r.Git("cat-file", "-p", "HEAD"); !strings.Contains(object, "gpgsig "+armor) {
		t.Errorf("the commit carries no signature (%s):\n%s", armor, object)
	}
}
