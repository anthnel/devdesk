package gitrepo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The signing helpers (DEVDESK-936, GG-34) never reach the user's keys: every command of theirs runs with a HOME and a
// GNUPGHOME of the test, and what they start ends with the test.

func TestGPGHomeMakesAnIsolatedKeyTheAgentDoesNotHold(t *testing.T) {
	user, _ := os.UserHomeDir()
	home, fingerprint := GPGHome(t, GPGPassphrase)
	if !regexp.MustCompile(`^[0-9A-F]{40}$`).MatchString(fingerprint) {
		t.Errorf("fingerprint = %q, want 40 hexadecimal digits", fingerprint)
	}
	if got := os.Getenv("GNUPGHOME"); got != home {
		t.Errorf("GNUPGHOME = %q, want the home of the test %q", got, home)
	}
	if user != "" && strings.HasPrefix(home, filepath.Join(user, ".gnupg")) {
		t.Errorf("the gpg home %s is the user's own", home)
	}
	if info, err := os.Stat(home); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the gpg home must be 0700: %v %v", info, err)
	}
	env := signerEnv(home, "GNUPGHOME="+home)
	cached := func() bool {
		out := signerRun(t, env, "", "gpg-connect-agent", "keyinfo --list", "/bye")
		for _, line := range strings.Split(out, "\n") {
			if f := strings.Fields(line); len(f) > 7 && f[1] == "KEYINFO" && f[6] == "1" {
				return true
			}
		}
		return false
	}
	if cached() {
		t.Error("the agent holds the key before UnlockGPG: a signature would need no passphrase")
	}
	UnlockGPG(t, home, fingerprint, GPGPassphrase)
	if !cached() {
		t.Error("the agent does not hold the key after UnlockGPG")
	}
}

func TestSSHKeyIsProtectedAndAnAgentHoldsItOnlyOnceLoaded(t *testing.T) {
	priv, pub := SSHKey(t, GPGPassphrase)
	if _, err := os.Stat(pub); err != nil {
		t.Fatal(err)
	}
	env := signerEnv(filepath.Dir(priv))
	// a key with a passphrase cannot be read with a wrong (empty) one
	if _, err := signerTry(env, "", "ssh-keygen", "-y", "-P", "", "-f", priv); err == nil {
		t.Error("the key opens with an empty passphrase: it is not protected")
	}
	sock := SSHAgent(t)
	if os.Getenv("SSH_AUTH_SOCK") != sock {
		t.Errorf("SSH_AUTH_SOCK = %q, want %q", os.Getenv("SSH_AUTH_SOCK"), sock)
	}
	if _, err := signerTry(signerEnv(filepath.Dir(priv), "SSH_AUTH_SOCK="+sock), "", "ssh-add", "-l"); err == nil {
		t.Error("a new agent lists a key")
	}
	LoadSSHKey(t, sock, priv, GPGPassphrase)
}

// FakePinentry is what a test waits on to know a signature is blocked on a person: the agent starts it, asks it for the
// passphrase, and it logs both.
func TestFakePinentryIsAskedForThePassphraseAndSaysSo(t *testing.T) {
	home, fingerprint := GPGHome(t, GPGPassphrase)
	program, log := FakePinentry(t)
	GPGAgentConf(t, home, "pinentry-program "+program)

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	file := filepath.Join(home, "payload")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "gpg", "--batch", "--local-user", fingerprint, "--detach-sign", "--output", filepath.Join(home, "out.sig"), file) //nolint:gosec // gpg on a throwaway home
	cmd.Env = signerEnv(home, "GNUPGHOME="+home)
	detach(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	WaitForPinentry(t, log, 10*time.Second)
	lines := PinentryLog(log)
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "PIN-START ") || !strings.HasPrefix(lines[1], "PIN-WAIT ") {
		t.Errorf("log = %v, want PIN-START then PIN-WAIT", lines)
	}
	cancel() // gpg ends; the agent ends with the test
	_ = cmd.Wait()
}
