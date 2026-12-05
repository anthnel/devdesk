package gitrepo

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/gitversion"
)

// The oldest git the harness works with is the oldest the git view works with
// (gitversion.Minimum): GIT_CONFIG_GLOBAL and GIT_CONFIG_SYSTEM, which cut a
// command off from the machine's configuration, arrived in 2.32; with an older
// git the isolation would silently not hold.

var gitVersion = sync.OnceValues(func() (string, error) {
	out, err := exec.Command("git", "--version").Output()
	return string(out), err
})

// Require skips the test, with the reason, when git is absent or older than
// 2.32. Every factory calls it first, so a machine that cannot run the harness
// reports skipped tests and never a failure that looks like a bug. The check
// runs git once per test binary.
func Require(t testing.TB) {
	t.Helper()
	out, err := gitVersion()
	requireWith(t, out, err)
}

// localGit is the version of the git the harness runs: a variable only so that a test stands
// on another one.
var localGit = func(testing.TB) gitversion.Version {
	out, err := gitVersion()
	if err != nil {
		return gitversion.Version{}
	}
	v, err := gitversion.Parse(out)
	if err != nil {
		return gitversion.Version{}
	}
	return v
}

// GitVersion is the version of the git the harness runs, or the zero value when it cannot be
// read. A test that depends on the release (a form or a setting a later git added) reads it
// here, never from a second `git --version`.
func GitVersion(t testing.TB) gitversion.Version {
	t.Helper()
	return localGit(t)
}

func requireWith(t testing.TB, out string, err error) {
	t.Helper()
	if reason := unusable(out, err); reason != "" {
		t.Skip(reason)
	}
}

// unusable returns why the answer of `git --version` rules the harness out, or
// "" when git can be used.
func unusable(out string, err error) string {
	if err != nil {
		return fmt.Sprintf("git is not available: %v", err)
	}
	token, ok := versionToken(out)
	if !ok {
		return fmt.Sprintf("could not read the version of git from %q", strings.TrimSpace(out))
	}
	major, minor, _ := parseVersion(out)
	if major < gitversion.Minimum.Major || (major == gitversion.Minimum.Major && minor < gitversion.Minimum.Minor) {
		return fmt.Sprintf("git %s is older than %d.%d, the first version where GIT_CONFIG_GLOBAL isolates the global configuration",
			token, gitversion.Minimum.Major, gitversion.Minimum.Minor)
	}
	return ""
}

// versionToken returns the version word of `git version 2.45.1.windows.1`.
func versionToken(out string) (string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(out), "git version ")
	if !ok {
		return "", false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", false
	}
	return fields[0], true
}

// parseVersion reads the major and minor numbers of the answer of
// `git --version`: "git version 2.47.3", "git version 2.45.1.windows.1" and
// "git version 2.39.5 (Apple Git-154)" are all understood.
func parseVersion(out string) (major, minor int, ok bool) {
	token, ok := versionToken(out)
	if !ok {
		return 0, 0, false
	}
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return 0, 0, false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, false
	}
	minor, err = strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, false
	}
	return major, minor, true
}
