package gitread

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// A core.hooksPath of the user's own files is a root the probe trusts, wherever it is (GG-33a, Q2 b). The root is the folder
// the system would reach, not the text: `/opt/x` that is a link to a mounted network share, or to `/`, would otherwise make
// the refusal of those places a matter of how the path was spelled. The root is resolved first, and the refusals (a network
// or device path, the root of the file system) apply to what it resolves to; a path that cannot be resolved is unknown.

func TestAUsersHooksPathThatIsALinkToTheRootOfTheFileSystemIsNotTrusted(t *testing.T) {
	skip.OnWindows(t, "a symbolic link and a POSIX layout")
	onLinux(t)
	company := t.TempDir() // in no root
	link := filepath.Join(company, "hooks")
	if err := os.Symlink("/", link); err != nil {
		t.Fatal(err)
	}
	userConfig(t, "[core]\n\thooksPath = "+link+"\n")
	r := gitrepo.New(t)
	if got := printOf(t, r); !got.Unknown {
		t.Errorf("CommitHooks = %+v, want unknown: the link leads to /, which is never a root", got)
	}
}

func TestAUsersHooksPathThatResolvesToANetworkPathIsNotTrustedAndNothingIsStatted(t *testing.T) {
	skip.OnWindows(t, "a symbolic link and a POSIX layout")
	onLinux(t)
	company := t.TempDir()
	link := filepath.Join(company, "hooks")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	old := evalHooksPath
	evalHooksPath = func(string) (string, error) { return "//fileserver/share/hooks", nil }
	t.Cleanup(func() { evalHooksPath = old })
	userConfig(t, "[core]\n\thooksPath = "+link+"\n")
	r := gitrepo.New(t)
	calls := countStats(t)
	if got := printOf(t, r); !got.Unknown {
		t.Errorf("CommitHooks = %+v, want unknown: the folder resolves to a network path", got)
	}
	if *calls != 0 {
		t.Errorf("the file system was asked %d times about a network path", *calls)
	}
}

func TestAUsersHooksPathThatCannotBeResolvedIsUnknown(t *testing.T) {
	skip.OnWindows(t, "a POSIX layout")
	onLinux(t)
	company := t.TempDir()
	old := evalHooksPath
	evalHooksPath = func(string) (string, error) { return "", errors.New("permission denied") }
	t.Cleanup(func() { evalHooksPath = old })
	userConfig(t, "[core]\n\thooksPath = "+company+"\n")
	if got := printOf(t, gitrepo.New(t)); !got.Unknown {
		t.Errorf("CommitHooks = %+v, want unknown: the folder could not be resolved", got)
	}
}

// What is not there is not unknown: a folder the user named that does not exist holds no hook (git runs none), and one
// reached through a link is probed in the folder it resolves to.
func TestAUsersHooksPathThroughALinkIsProbedWhereItResolvesAndAMissingOneHoldsNoHook(t *testing.T) {
	skip.OnWindows(t, "the hooks are POSIX shell scripts with an execute bit; a symbolic link")
	onLinux(t)
	company, real := t.TempDir(), t.TempDir()
	writeHookMode(t, filepath.Join(real, HookPreCommit), hookText, 0o755)
	link := filepath.Join(company, "hooks")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	userConfig(t, "[core]\n\thooksPath = "+link+"\n")
	r := gitrepo.New(t)
	got := printOf(t, r)
	if got.Unknown || !got.PreCommit {
		t.Errorf("CommitHooks = %+v, want pre-commit found through the link", got)
	}

	userConfig(t, "[core]\n\thooksPath = "+filepath.Join(company, "not", "there")+"\n")
	if got := printOf(t, gitrepo.New(t)); got.Unknown || got.Any() {
		t.Errorf("CommitHooks = %+v, want no hook and not unknown: the folder does not exist", got)
	}
}
