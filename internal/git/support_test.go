package git

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// Every repository of these tests is made by the harness (internal/testutil/gitrepo): the
// executor refuses, in a test binary, a repository no factory made (DEVDESK-GG), and the
// harness is what keeps the machine's own configuration and identity out of them.

// commitAll records everything of the work tree in one commit, raw: nothing is armed on the
// repositories that use it.
func commitAll(t *testing.T, r *gitrepo.Repo) {
	t.Helper()
	r.Git("add", "-A")
	r.Git("commit", "--quiet", "-m", "commit")
}

// clonePair builds an upstream repository and a working copy of it, which is a real clone, so
// it has the upstream tracking ref Sync reads.
func clonePair(t *testing.T) (upstream, working *gitrepo.Repo) {
	t.Helper()
	upstream = gitrepo.New(t)
	return upstream, upstream.Clone("working")
}

// useGlobalGitConfig makes content the user's global git configuration for the test: a home
// directory of its own, which every spelling of the home variables points at. The executor
// drops the GIT_ variables the isolation of the package uses, so this is how a test gives git
// a configuration of the user's.
func useGlobalGitConfig(t *testing.T, content string) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME"} {
		t.Setenv(k, home)
	}
}

// cloneTarget is a path that does not exist yet, under a directory the harness registered:
// where a test of Clone puts its clone.
func cloneTarget(t *testing.T) string {
	t.Helper()
	return filepath.Join(gitrepo.NotARepository(t), "clone")
}
