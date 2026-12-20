package gitrepo

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// GG-34 (DEVDESK-936): a test that signs must never reach ~/.gnupg. The isolation hands every command a gpg home of its own, drops
// the session bus an agent would be started through, and keeps the desktop of the developer from a command of the harness.

func TestEnvGivesGpgAHomeOfItsOwnAndNeitherTheBusNorTheDesktopOfTheMachine(t *testing.T) {
	for k, v := range map[string]string{
		"GNUPGHOME":                "/elsewhere/.gnupg",
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=/elsewhere/bus",
		"DISPLAY":                  ":0",
		"WAYLAND_DISPLAY":          "wayland-elsewhere",
	} {
		t.Setenv(k, v)
	}
	home := t.TempDir()
	got := envMap(t, env(home, home))
	if want := filepath.Join(home, "gnupg"); got["GNUPGHOME"] != want {
		t.Errorf("GNUPGHOME = %q, want %q", got["GNUPGHOME"], want)
	}
	for _, k := range []string{"DBUS_SESSION_BUS_ADDRESS", "DISPLAY", "WAYLAND_DISPLAY"} {
		if v, ok := got[k]; ok {
			t.Errorf("%s=%q reached a command of the harness", k, v)
		}
	}
	// the process keeps what it had: only a command of the harness is cut off from the desktop
	if os.Getenv("DISPLAY") != ":0" {
		t.Error("the environment of the process was changed")
	}
}

func TestTheIsolatedGpgHomeExistsAndIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file modes")
	}
	dir := t.TempDir()
	if err := setIsolation(dir, nil, func(string, string) error { return nil }, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(GnuPGHome(dir))
	if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("the gpg home: %v, %v (want a directory, 0700)", fi, err)
	}
	// and a repository of a factory has it too
	r := New(t)
	if _, err := os.Stat(filepath.Join(r.w.home, "gnupg")); err != nil {
		t.Errorf("a repository's isolated home has no gpg home: %v", err)
	}
}

// The process of this package's tests, which is not isolated like RunIsolated's, still has a gpg home under the temporary
// directory: a gpg a test starts with no GPGHome of its own never finds the user's.
func TestTheProcessOfThisPackageNeverHasTheUsersGpgHome(t *testing.T) {
	home := os.Getenv("GNUPGHOME")
	if home == "" {
		t.Fatal("GNUPGHOME is not set in the test process")
	}
	tmp, _ := filepath.EvalSymlinks(os.TempDir())
	real, _ := filepath.EvalSymlinks(home)
	if !strings.HasPrefix(real, tmp+string(filepath.Separator)) {
		t.Errorf("GNUPGHOME = %q is not under the temporary directory %q", real, tmp)
	}
}

// GPGEmptyHome is the home of a test that needs no key: private, the GNUPGHOME of the test, and the agent a gpg started in it ends
// with the test (a t.TempDir() GNUPGHOME left it running).
func TestAnEmptyGpgHomeEndsTheAgentItStarted(t *testing.T) {
	requireProgram(t, "gpg", "gpgconf", "gpg-connect-agent")
	var home, sock string
	t.Run("the test that starts an agent", func(t *testing.T) {
		home = GPGEmptyHome(t)
		if fi, err := os.Stat(home); err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("the home: %v, %v (want 0700)", fi, err)
		}
		if os.Getenv("GNUPGHOME") != home {
			t.Fatalf("GNUPGHOME = %q, want %q", os.Getenv("GNUPGHOME"), home)
		}
		env := signerEnv(home, "GNUPGHOME="+home)
		sock = strings.TrimSpace(signerRun(t, env, "", "gpgconf", "--homedir", home, "--list-dirs", "agent-socket"))
		signerRun(t, env, "", "gpg-connect-agent", "/bye") // starts the agent
		if _, err := os.Stat(sock); err != nil {
			t.Skipf("the agent left no socket at %s (%v): nothing to prove", sock, err)
		}
	})
	if _, err := os.Stat(sock); err == nil {
		t.Errorf("the agent socket %s is still there after the test: the agent was not ended", sock)
	}
}
