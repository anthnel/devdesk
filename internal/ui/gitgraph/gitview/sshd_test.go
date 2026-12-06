package gitview

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/loopback"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// sshServer is a real OpenSSH server of the test, on a loopback port, run as the user that runs the
// test: it accepts one key (Authorized), and the test holds two more that it does not accept (Passphrase
// is a key protected by a passphrase, which the server WOULD accept, Stranger is one it does not know).
// It serves nothing: the tests only need to see what ssh says when the authentication fails. The
// test skips when no sshd or ssh-keygen is installed, or the platform cannot run it.
type sshServer struct {
	Port       int
	User       string
	KnownHosts string
	// Passphrase is a key whose public half the server accepts and which is encrypted with a passphrase
	// (a space in it, so a prompt that would read it is not a word it could guess).
	Passphrase string
	// Stranger is a key without a passphrase that the server does not accept.
	Stranger string
}

func startSSHServer(t *testing.T) *sshServer {
	t.Helper()
	skip.OnWindows(t, "the test runs the OpenSSH server of the machine")
	sshd := ""
	for _, c := range []string{"/usr/sbin/sshd", "/usr/local/sbin/sshd", "/sbin/sshd"} {
		if _, err := os.Stat(c); err == nil {
			sshd = c
			break
		}
	}
	keygen, errKeygen := exec.LookPath("ssh-keygen")
	scan, errScan := exec.LookPath("ssh-keyscan")
	if _, err := exec.LookPath("ssh"); sshd == "" || errKeygen != nil || errScan != nil || err != nil {
		t.Skip("no OpenSSH server or client on this machine")
	}
	dir := t.TempDir()
	gen := func(name, passphrase string) string {
		path := filepath.Join(dir, name)
		if out, err := exec.Command(keygen, "-q", "-t", "ed25519", "-N", passphrase, "-f", path).CombinedOutput(); err != nil { //nolint:gosec // the tool of the test
			t.Fatalf("ssh-keygen: %v: %s", err, out)
		}
		return path
	}
	host, pass, stranger := gen("host", ""), gen("pass", "pass phrase"), gen("stranger", "")
	pub, err := os.ReadFile(pass + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	authorized := filepath.Join(dir, "authorized_keys")
	if err := os.WriteFile(authorized, pub, 0o600); err != nil {
		t.Fatal(err)
	}
	port := loopback.ReservePort(t)
	config := fmt.Sprintf("Port %d\nListenAddress 127.0.0.1\nHostKey %s\nAuthorizedKeysFile %s\n"+
		"PasswordAuthentication no\nKbdInteractiveAuthentication no\nUsePAM no\nStrictModes no\nPidFile %s\nLogLevel ERROR\n"+
		"PerSourcePenalties no\nMaxStartups 100:30:200\n", port, host, authorized, filepath.Join(dir, "sshd.pid"))
	cfgPath := filepath.Join(dir, "sshd_config")
	if err := os.WriteFile(cfgPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, sshd, "-f", cfgPath, "-D", "-e") //nolint:gosec // the server of the test, its own configuration
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		stop()
		t.Skipf("sshd cannot be started here: %v", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() { stop(); <-exited })
	addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(port))
	deadline := time.Now().Add(10 * time.Second)
	for {
		select {
		case <-exited:
			// a server that cannot start as this user (no privilege separation directory, no host key
			// it accepts) is no failure of the code under test
			t.Skipf("sshd ended at once: %s", stderr.String())
		default:
		}
		c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			stop()
			<-exited
			t.Skipf("sshd did not listen here: %s", stderr.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	known := filepath.Join(dir, "known_hosts")
	out, err := exec.Command(scan, "-p", fmt.Sprint(port), "-t", "ed25519", "127.0.0.1").Output() //nolint:gosec // the tool of the test
	if err != nil || len(out) == 0 {
		t.Skipf("ssh-keyscan found no host key: %v", err)
	}
	if err := os.WriteFile(known, out, 0o600); err != nil {
		t.Fatal(err)
	}
	return &sshServer{Port: port, User: currentUser(t), KnownHosts: known, Passphrase: pass, Stranger: stranger}
}

func currentUser(t *testing.T) string {
	t.Helper()
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	out, err := exec.Command("id", "-un").Output()
	if err != nil {
		t.Skip("cannot tell the user's name")
	}
	return string(bytes.TrimSpace(out))
}

// command is the ssh command a user puts in core.sshCommand to use one key and no other, the
// server's host key and no agent; the executor adds BatchMode to it.
func (s *sshServer) command(key string) string {
	return fmt.Sprintf("ssh -F /dev/null -i %s -o IdentitiesOnly=yes -o IdentityAgent=none -o UserKnownHostsFile=%s -o PreferredAuthentications=publickey",
		key, s.KnownHosts)
}

// url is a remote on the server.
func (s *sshServer) url() string {
	return fmt.Sprintf("ssh://%s@127.0.0.1:%d/nothing.git", s.User, s.Port)
}
