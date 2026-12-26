package gitrepo

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Real signers for the tests of a signed commit (DEVDESK-936, GG-34). A signature is the one thing a test cannot
// replace with a sentinel: what git does when the key needs a passphrase, and what it prints, is the program's. So the
// harness makes a throwaway gpg home or ssh key, never the user's (GNUPGHOME, HOME and the agent socket of every command
// it starts are its own), and ends the agents it started when the test ends.
//
// What these helpers never do: touch ~/.gnupg, ~/.ssh or the agent of the machine, start a pinentry that could draw on a
// terminal the test did not give it, or sign anything but the throwaway key. A test that calls them skips, with the
// reason, when the program is absent or the platform is not POSIX, and uses t.Setenv (GNUPGHOME, SSH_AUTH_SOCK), so it
// never calls t.Parallel. The signers are not git: they start no git command and are not an exception of
// TestGitExecGuard*, which reads the sites that start git.

// signerTimeout bounds one command of the signing helpers.
const signerTimeout = 30 * time.Second

// GPGPassphrase is the passphrase tests give the throwaway keys they protect.
const GPGPassphrase = "s3cret-for-tests"

// requireProgram skips the test, with the reason, when a program the signing helpers drive is absent.
func requireProgram(t testing.TB, names ...string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the signing helpers drive POSIX gpg, gpg-agent and ssh-keygen: not run on Windows")
	}
	for _, name := range names {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("%s is not installed: the real signing tests need it", name)
		}
	}
}

// signerEnv is the environment of a command of the helpers: nothing of the machine's own (no agent, no terminal, no
// display, no home), English output.
func signerEnv(home string, extra ...string) []string {
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "LC_ALL=C"}
	return append(env, extra...)
}

// signerRun runs a program of the helpers in a session of its own, with no standard input but input, and fails the test
// with its output when it does not succeed.
func signerRun(t testing.TB, env []string, input string, name string, args ...string) string {
	t.Helper()
	out, err := signerTry(env, input, name, args...)
	if err != nil {
		t.Fatalf("gitrepo: %s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return out
}

func signerTry(env []string, input string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), signerTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // gpg, ssh-keygen and their agents, on a throwaway home
	cmd.Env = env
	cmd.Stdin = strings.NewReader(input)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	detach(cmd)
	err := cmd.Run()
	return out.String(), err
}

// GPGHome makes an isolated GNUPGHOME (0700) holding one ed25519 key that signs, protected by passphrase (empty: no
// protection), and returns its directory and the fingerprint of the key. The key is NOT in the agent's cache: the agent
// the key generation started is ended, so the next client starts a fresh one, and UnlockGPG fills the cache. The helper
// sets GNUPGHOME for the test (t.Setenv) and ends the agent when the test does, so every gpg a test or Run starts
// finds this home and nothing of the user's. It writes gpg-agent.conf with allow-loopback-pinentry (UnlockGPG needs it)
// and a long cache time; GPGAgentConf changes it.
func GPGHome(t testing.TB, passphrase string) (home, fingerprint string) {
	t.Helper()
	requireProgram(t, "gpg", "gpgconf", "gpg-connect-agent")
	home = gpgHomeDir(t)
	env := signerEnv(home, "GNUPGHOME="+home)
	// the agent socket lives in the home (a path that must stay under 108 bytes) or under /run/user when it exists:
	// ask gpgconf, which knows
	sock := strings.TrimSpace(signerRun(t, env, "", "gpgconf", "--homedir", home, "--list-dirs", "agent-socket"))
	if len(sock) >= 100 {
		// a skip would hide, in CI, that every signing test of the runner is not running (as HTTPRemote, which fails there)
		if os.Getenv("CI") != "" {
			t.Fatalf("gitrepo: the gpg-agent socket path %q is too long for a unix socket: the temporary directory is too deep", sock)
		}
		t.Skipf("the gpg-agent socket path %q is too long for a unix socket: the temporary directory is too deep", sock)
	}
	t.Cleanup(func() { endGPGAgent(home) })
	GPGAgentConf(t, home)

	params := "%echo generating\nKey-Type: eddsa\nKey-Curve: ed25519\nKey-Usage: sign\nName-Real: DevDesk Signing Test\n" +
		"Name-Email: signing-test@example.invalid\nExpire-Date: 0\n"
	if passphrase == "" {
		params += "%no-protection\n"
	} else {
		params += "Passphrase: " + passphrase + "\n"
	}
	params += "%commit\n"
	signerRun(t, env, params, "gpg", "--batch", "--pinentry-mode", "loopback", "--generate-key")
	out := signerRun(t, env, "", "gpg", "--list-secret-keys", "--with-colons")
	inSec := false
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, ":")
		switch {
		case f[0] == "sec":
			inSec = true
		case f[0] == "fpr" && inSec && len(f) > 9:
			fingerprint = f[9]
		}
		if fingerprint != "" {
			break
		}
	}
	if fingerprint == "" {
		t.Fatalf("gitrepo: no fingerprint in the key listing:\n%s", out)
	}
	endGPGAgent(home) // the generation may have cached the key: the next client starts an agent with an empty cache
	t.Setenv("GNUPGHOME", home)
	return home, fingerprint
}

// GPGEmptyHome makes an empty GNUPGHOME (0700) for a test that needs no key (a program that is not there, a key nobody has),
// sets it for the test (t.Setenv) and ends the agent any gpg of the test started in it when the test ends. It needs no program:
// without gpgconf there is no agent to end. It is for a test that would otherwise point GNUPGHOME at t.TempDir(), which leaves
// the agent it started running, and a mode other than 0700, which gpg complains about.
func GPGEmptyHome(t testing.TB) string {
	t.Helper()
	home := gpgHomeDir(t)
	t.Setenv("GNUPGHOME", home)
	t.Cleanup(func() { endGPGAgent(home) })
	return home
}

// gpgHomeDir makes the directory (0700, symbolic links resolved) of a gpg home. gpg puts the agent's socket in the home
// when there is no /run/user, and a unix socket path holds about 100 bytes: on macOS the temporary directory of a test
// (/private/var/folders/xx/.../T/<TestName><n>/001) is too deep for it, and every signing test failed there with
// "File name too long" (DEVDESK-1057). When the socket would not fit under t.TempDir(), the home is made under /tmp, a
// short directory every unix has, and removed with the test.
func gpgHomeDir(t testing.TB) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "g")
	if real, err := filepath.EvalSymlinks(filepath.Dir(home)); err == nil {
		home = filepath.Join(real, "g")
	}
	if len(filepath.Join(home, "S.gpg-agent.browser")) >= 100 {
		if info, err := os.Stat("/tmp"); err == nil && info.IsDir() {
			dir, err := os.MkdirTemp("/tmp", "ddgpg")
			if err != nil {
				t.Fatalf("gitrepo: %v", err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			if real, err := filepath.EvalSymlinks(dir); err == nil {
				dir = real
			}
			home = filepath.Join(dir, "g")
		}
	}
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatalf("gitrepo: %v", err)
	}
	return home
}

// GPGAgentConf writes the agent's configuration of a GPGHome (replacing it) and ends the running agent, so the next
// client starts one with these lines. allow-loopback-pinentry and a long cache time are always there. A line such as
// "pinentry-program /path" or "pinentry-timeout 2" goes in lines.
func GPGAgentConf(t testing.TB, home string, lines ...string) {
	t.Helper()
	conf := append([]string{"allow-loopback-pinentry", "default-cache-ttl 3600", "max-cache-ttl 3600"}, lines...)
	if err := os.WriteFile(filepath.Join(home, "gpg-agent.conf"), []byte(strings.Join(conf, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("gitrepo: %v", err)
	}
	endGPGAgent(home)
}

// endGPGAgent kills the agent of a gpg home and removes its socket directory under /run/user when gpg put it there
// (d.<hash>: never the user's own directory). It never fails a test: it also runs in a Cleanup.
func endGPGAgent(home string) {
	env := signerEnv(home, "GNUPGHOME="+home)
	if _, err := signerTry(env, "", "gpgconf", "--homedir", home, "--kill", "gpg-agent"); err != nil {
		return
	}
	out, err := signerTry(env, "", "gpgconf", "--homedir", home, "--list-dirs", "socketdir")
	if err != nil {
		return
	}
	dir := strings.TrimSpace(out)
	if filepath.IsAbs(dir) && strings.HasPrefix(filepath.Base(dir), "d.") && filepath.Dir(dir) != "/" {
		time.Sleep(50 * time.Millisecond) // the agent removes its own socket as it ends
		_ = os.RemoveAll(dir)
	}
}

// UnlockGPG fills the agent's cache with the passphrase of the key: a signature made through a loopback pinentry, with
// the passphrase on a descriptor, so nothing is typed anywhere. A commit signed afterwards, with no terminal, succeeds.
func UnlockGPG(t testing.TB, home, fingerprint, passphrase string) {
	t.Helper()
	requireProgram(t, "gpg")
	file := filepath.Join(home, "unlock.txt")
	if err := os.WriteFile(file, []byte("unlock\n"), 0o600); err != nil {
		t.Fatalf("gitrepo: %v", err)
	}
	env := signerEnv(home, "GNUPGHOME="+home)
	signerRun(t, env, passphrase+"\n", "gpg", "--batch", "--yes", "--pinentry-mode", "loopback", "--passphrase-fd", "0",
		"--local-user", fingerprint, "--detach-sign", "--output", filepath.Join(home, "unlock.sig"), file)
	// the cache says it holds the key: in a KEYINFO line (S KEYINFO <grip> <type> <serial> <id> <cached> <protection> ...)
	// the seventh word is 1
	out := signerRun(t, env, "", "gpg-connect-agent", "keyinfo --list", "/bye")
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) > 7 && f[1] == "KEYINFO" && f[6] == "1" {
			return
		}
	}
	t.Fatalf("gitrepo: the agent does not report the key as cached:\n%s", out)
}

// StartGPGAgent starts the agent of a home (and sets its startup terminal from the GPG_TTY of extraEnv: the way a shell
// that exports GPG_TTY starts one) and waits until it answers. The environment of the agent is the minimal one of the
// helpers plus extraEnv, so a test that wants an agent started on a terminal gives it "GPG_TTY=<slave>" and
// "TERM=xterm". The agent ends with the test.
func StartGPGAgent(t testing.TB, home string, extraEnv ...string) {
	t.Helper()
	requireProgram(t, "gpg-connect-agent")
	env := signerEnv(home, append([]string{"GNUPGHOME=" + home}, extraEnv...)...)
	signerRun(t, env, "", "gpg-connect-agent", "updatestartuptty", "/bye")
}

// SSHKey makes a throwaway ed25519 key pair in a directory of the test, protected by passphrase (empty: none), and
// returns the paths of the private key and of the public key.
func SSHKey(t testing.TB, passphrase string) (priv, pub string) {
	t.Helper()
	requireProgram(t, "ssh-keygen")
	dir := t.TempDir()
	priv = filepath.Join(dir, "id_ed25519")
	signerRun(t, signerEnv(dir), "", "ssh-keygen", "-q", "-t", "ed25519", "-N", passphrase, "-C", "devdesk-signing-test", "-f", priv)
	return priv, priv + ".pub"
}

// SSHAgent starts an ssh-agent on a socket of the test, ends it with the test, sets SSH_AUTH_SOCK for the test
// (t.Setenv: never the agent of the machine) and returns the socket path.
func SSHAgent(t testing.TB) string {
	t.Helper()
	requireProgram(t, "ssh-agent", "ssh-add")
	dir, err := os.MkdirTemp("", "ddssh")
	if err != nil {
		t.Fatalf("gitrepo: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "agent.sock")
	if len(sock) >= 100 {
		t.Skipf("the ssh-agent socket path %q is too long for a unix socket", sock)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "ssh-agent", "-D", "-a", sock) //nolint:gosec // the agent of a throwaway socket
	cmd.Env = signerEnv(dir)
	detach(cmd)
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("gitrepo: starting ssh-agent: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("gitrepo: the ssh-agent socket %s never appeared", sock)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Setenv("SSH_AUTH_SOCK", sock)
	return sock
}

// LoadSSHKey adds a key to an agent of SSHAgent, giving its passphrase through an askpass script of the test (forced,
// so no terminal is asked), and checks the agent lists it.
func LoadSSHKey(t testing.TB, sock, priv, passphrase string) {
	t.Helper()
	requireProgram(t, "ssh-add")
	dir := t.TempDir()
	askpass := filepath.Join(dir, "askpass.sh")
	if err := os.WriteFile(askpass, []byte("#!/bin/sh\nprintf '%s\\n' '"+strings.ReplaceAll(passphrase, "'", "")+"'\n"), 0o700); err != nil {
		t.Fatalf("gitrepo: %v", err)
	}
	env := signerEnv(dir, "SSH_AUTH_SOCK="+sock, "SSH_ASKPASS="+askpass, "SSH_ASKPASS_REQUIRE=force", "DISPLAY=:0")
	signerRun(t, env, "", "ssh-add", priv)
	if out := signerRun(t, signerEnv(dir, "SSH_AUTH_SOCK="+sock), "", "ssh-add", "-l"); !strings.Contains(out, "devdesk-signing-test") {
		t.Fatalf("gitrepo: the agent does not list the key:\n%s", out)
	}
}

// FakePinentry writes a pinentry program that never answers a passphrase request: it speaks just enough of the Assuan
// protocol to be started by gpg-agent, appends "PIN-START <pid>" to the log when it starts and "PIN-WAIT <pid>" when the
// agent asks it for the passphrase, then waits for the agent (it reads the connection, so it ends when the agent hangs up:
// the way pinentry-curses does, measured in docs/measurements/2026-12-20-commit-signing.md, section 12). A test points
// the agent at it with GPGAgentConf(t, home, "pinentry-program "+path) and reads the log to know the signature is waiting.
// It returns the program's path and the log's.
func FakePinentry(t testing.TB) (path, log string) {
	t.Helper()
	requireProgram(t, "sh")
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	if !shellSafe(dir) {
		t.Skipf("the temporary directory %s holds a character a shell reads differently: the fake pinentry names its log in a script", dir)
	}
	path, log = filepath.Join(dir, "pinentry-fake"), filepath.Join(dir, "pinentry.log")
	script := "#!/bin/sh\n" +
		"echo \"PIN-START $$\" >> '" + log + "'\n" +
		"echo 'OK Pleased to meet you'\n" +
		"while read line; do\n" +
		"  case \"$line\" in\n" +
		"    GETPIN*) echo \"PIN-WAIT $$\" >> '" + log + "' ;;\n" +
		"    BYE*) echo 'OK closing connection'; echo \"PIN-BYE $$\" >> '" + log + "'; exit 0 ;;\n" +
		"    *) echo OK ;;\n" +
		"  esac\n" +
		"done\n" +
		"echo \"PIN-EOF $$\" >> '" + log + "'\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("gitrepo: writing the fake pinentry: %v", err)
	}
	return path, log
}

// PinentryLog returns the lines the fake pinentry wrote.
func PinentryLog(log string) []string {
	data, err := os.ReadFile(log)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

// WaitForPinentry waits until the fake pinentry says the agent asked it for the passphrase, and fails the test when it
// does not within the time: the signature is then waiting for a person.
func WaitForPinentry(t testing.TB, log string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		for _, l := range PinentryLog(log) {
			if strings.HasPrefix(l, "PIN-WAIT ") {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("gitrepo: the pinentry was never asked for the passphrase; its log: %v", PinentryLog(log))
}

// PinentryProgram returns the path of the real pinentry-curses, or skips the test with the reason.
func PinentryProgram(t testing.TB) string {
	t.Helper()
	requireProgram(t)
	p, err := exec.LookPath("pinentry-curses")
	if err != nil {
		t.Skip("pinentry-curses is not installed: the terminal tests of a signature need it")
	}
	return p
}
