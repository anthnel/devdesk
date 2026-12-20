package gitrepo

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixed identity and date of everything the harness commits. A fixed date
// and identity, with a fixed content, make two builds of the same factory
// produce the same history.
const (
	AuthorName  = "DevDesk Test"
	AuthorEmail = "devdesk-test@example.invalid"
	// BaseDate is the date of a command that does not move the clock. The
	// commits the harness makes itself come one minute after the previous one
	// of the same build.
	BaseDate = "2020-01-01T00:00:00Z"
)

// Isolation returns the NAME=VALUE entries that cut a git command off from the
// machine's configuration, for a home directory that holds an empty file
// named gitconfig: the global and system files are that empty file, the system
// one is also switched off, and HOME, USERPROFILE and XDG_CONFIG_HOME are the
// directory, so a git older than 2.32 finds no file of the user either. An
// empty file rather than the null device, which does not exist on Windows.
// GNUPGHOME is a directory of the build too (GnuPGHome), so a gpg started by git
// or by a test never reaches the user's keyring, nor starts an agent there.
func Isolation(home string) []string {
	empty := filepath.Join(home, "gitconfig")
	return []string{
		"GNUPGHOME=" + GnuPGHome(home),
		"GIT_CONFIG_GLOBAL=" + empty,
		"GIT_CONFIG_SYSTEM=" + empty,
		"GIT_CONFIG_NOSYSTEM=1",
		"HOME=" + home,
		"USERPROFILE=" + home,
		"XDG_CONFIG_HOME=" + home,
	}
}

// GnuPGHome is the gpg home of an isolated environment: a directory of its own under the isolated home, created private by
// setIsolation. A test that signs makes its own with GPGHome; this one is what every other command and every test of a package
// that starts git itself sees, so no gpg of the harness can touch ~/.gnupg.
func GnuPGHome(home string) string { return filepath.Join(home, "gnupg") }

// setIsolation makes the process of a package's tests own its git environment:
// every variable of the given environment that env would drop (dropped: the
// GIT_*, GCM_* and XDG_* families, the agents, the editors, the locale) is
// unset, then the empty configuration file is created in dir and every variable
// of Isolation is handed to setenv. One rule decides what the machine may
// influence, here and in env.
func setIsolation(dir string, environ []string, setenv func(key, value string) error, unsetenv func(key string) error) error {
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		if dropped(k) {
			if err := unsetenv(k); err != nil {
				return fmt.Errorf("unsetting %s: %w", k, err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "gitconfig"), nil, 0o600); err != nil {
		return fmt.Errorf("creating the empty git config: %w", err)
	}
	if err := os.MkdirAll(GnuPGHome(dir), 0o700); err != nil {
		return fmt.Errorf("creating the isolated gpg home: %w", err)
	}
	if err := os.Chmod(GnuPGHome(dir), 0o700); err != nil {
		return fmt.Errorf("making the isolated gpg home private: %w", err)
	}
	for _, kv := range Isolation(dir) {
		k, v, _ := strings.Cut(kv, "=")
		if err := setenv(k, v); err != nil {
			return fmt.Errorf("setting %s: %w", k, err)
		}
	}
	return nil
}

// RunIsolated is the body of a TestMain for a package whose code under test
// starts git itself and so inherits the process environment (internal/git):
//
//	func TestMain(m *testing.M) { os.Exit(gitrepo.RunIsolated(m)) }
//
// It unsets what the machine could steer git with (what env drops, GIT_* and
// the rest) and points the six variables of Isolation at a temporary directory
// for the whole run. It is the only place the harness changes the environment of the
// process; the repositories of the factories never need it, because each
// command carries its own environment (Repo.Env), which is also what keeps
// t.Parallel possible. Nothing in the package under test may write under that
// home, since it is shared by every test and removed when the run ends.
func RunIsolated(m *testing.M) int {
	dir, err := os.MkdirTemp("", "devdesk-git-test-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "creating the isolated git home: %v\n", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := setIsolation(dir, os.Environ(), os.Setenv, os.Unsetenv); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	return m.Run()
}

// env builds the environment of every command of one build: the process
// environment without what could steer git (the GIT_ and GCM_ families, the
// home variables, the agents, the editors, the locale), then the isolation,
// the fixed identity and date, no prompt, no pager, an empty template
// directory and a ceiling above which git never looks for a repository.
func env(home, ceiling string) []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !dropped(k) && !desktop(k) {
			out = append(out, kv)
		}
	}
	out = append(out, Isolation(home)...)
	return append(out,
		"GIT_AUTHOR_NAME="+AuthorName,
		"GIT_AUTHOR_EMAIL="+AuthorEmail,
		"GIT_COMMITTER_NAME="+AuthorName,
		"GIT_COMMITTER_EMAIL="+AuthorEmail,
		"GIT_AUTHOR_DATE="+BaseDate,
		"GIT_COMMITTER_DATE="+BaseDate,
		"GIT_TEMPLATE_DIR="+filepath.Join(home, "templates"),
		"GIT_CEILING_DIRECTORIES="+ceiling,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=",
		"SSH_ASKPASS=",
		"GIT_EDITOR=false",
		"GIT_PAGER=cat",
		"LC_ALL=C",
	)
}

// desktop reports whether an environment variable names the graphical session of the machine. A command of the harness never
// gets it (a gpg or an ssh-keygen a command starts would draw a window of the developer's desktop), but the process keeps it: the
// tests that hold that the Commit profile hands it on read the environment of the test process, not of a repository.
func desktop(name string) bool {
	switch strings.ToUpper(name) {
	case "DISPLAY", "WAYLAND_DISPLAY":
		return true
	}
	return false
}

// dropped reports whether the machine's value of an environment variable must
// not reach a command. Names are compared without regard to case: Windows
// environment names are.
func dropped(name string) bool {
	u := strings.ToUpper(name)
	switch {
	case strings.HasPrefix(u, "GIT_"), strings.HasPrefix(u, "GCM_"), strings.HasPrefix(u, "XDG_"):
		return true
	}
	switch u {
	case "HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH",
		"SSH_ASKPASS", "SSH_AUTH_SOCK", "GPG_AGENT_INFO", "GPG_TTY", "GNUPGHOME", "DBUS_SESSION_BUS_ADDRESS",
		"EDITOR", "VISUAL", "PAGER",
		"LC_ALL", "LANG", "LANGUAGE":
		return true
	}
	return false
}
