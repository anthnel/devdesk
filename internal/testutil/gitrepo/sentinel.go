package gitrepo

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// goos is the platform the sentinels are armed for (a variable so a test can ask the
// question for another one).
var goos = runtime.GOOS

// A Sentinel is a witness script: an executable that writes a line to a marker file
// each time git (or anything else) starts it, and does nothing else. A test points an
// execution vector at it (a configuration key, a hook) and asserts, once the code
// under test ran, that the marker exists (SentinelExists) or that it does not
// (NoSentinel), without knowing where either file is. Whatever starts the script finds
// a program that succeeds and prints nothing, so no command fails for the script's sake.
//
// The paths go into configuration values that a shell reads and into others that
// are run directly, so they hold no character a shell would read differently
// (shellSafe); a machine whose temporary directory does, and Windows, skip the test
// with the reason.
type Sentinel struct {
	dir    string
	script string
	marker string
	label  string
}

// NewSentinel writes the script in a new temporary directory of the test (never inside
// a repository) and returns it. It skips the test when the platform or the path cannot
// run it.
func NewSentinel(t testing.TB) *Sentinel {
	t.Helper()
	if reason := unsupportedSentinel(goos, t.TempDir()); reason != "" {
		t.Skip(reason)
	}
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	s := &Sentinel{dir: dir, script: filepath.Join(dir, "sentinel.sh"), marker: filepath.Join(dir, "marker"), label: "sentinel"}
	if err := os.WriteFile(s.script, []byte(s.ScriptText()), 0o755); err != nil {
		t.Fatalf("gitrepo: writing the sentinel: %v", err)
	}
	return s
}

// Script is the absolute path of the executable.
func (s *Sentinel) Script() string { return s.script }

// ScriptText is the content of the script, for a hook that has to be a file of its own
// (WriteHook). `$0` is the path the program was started under, so a hook names itself.
func (s *Sentinel) ScriptText() string {
	return "#!/bin/sh\nprintf '%s\\n' \"$0 $*\" >> '" + s.marker + "'\nexit 0\n"
}

// Calls returns what the script recorded: its own name and its arguments, one entry per
// start.
func (s *Sentinel) Calls() []string {
	data, err := os.ReadFile(s.marker)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

// Reset forgets what ran, so one armed repository serves a raw positive control and
// then the command under test.
func (s *Sentinel) Reset() { _ = os.Remove(s.marker) }

// SentinelExists fails the test when the script never ran.
func (s *Sentinel) SentinelExists(t testing.TB) {
	t.Helper()
	if len(s.Calls()) == 0 {
		t.Errorf("the sentinel of %s did not run: the command never started it", s.label)
	}
}

// NoSentinel fails the test, with what ran, when the script ran.
func (s *Sentinel) NoSentinel(t testing.TB) {
	t.Helper()
	if calls := s.Calls(); len(calls) > 0 {
		t.Errorf("the sentinel of %s ran, it was started by git:\n  %s", s.label, strings.Join(calls, "\n  "))
	}
}

// shellSafe reports whether a path can be written, unquoted, into a configuration value
// a shell may read: it has no space, quote, backslash, dollar sign or other character a
// shell reads differently.
func shellSafe(path string) bool {
	for _, r := range path {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("/_.-+:", r):
		default:
			return false
		}
	}
	return path != ""
}

// unsupportedSentinel returns why a sentinel cannot run on this platform at this path, or
// "" when it can.
func unsupportedSentinel(goos, dir string) string {
	if goos == "windows" {
		return windowsReason
	}
	if !shellSafe(dir) {
		return "the temporary directory " + dir + " holds a character a shell reads differently (a space, a quote); the sentinel script path goes into configuration values a shell reads"
	}
	return ""
}

// windowsReason is why no sentinel is armed on Windows. It is a written reason, never a
// silent removal: the scripts are POSIX shell, git for Windows runs hooks and shell-run
// settings through its own sh.exe, and what each vector does there is not measured
// (a later story measures it on the Windows job).
const windowsReason = "sentinel scripts are POSIX shell; how each execution vector starts them through the shell of Git for Windows is not measured yet"
