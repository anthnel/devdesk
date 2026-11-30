//go:build unix

package kind

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b3a, security review (LOW): the log of an I/O error of the file layer holds the errno and
// nothing else. fileFailure wrapped err.Error(), and the text of an *fs.PathError is
// `<operation> <path>: <errno>`: the home of the user, so their name, in a log a user pastes into an
// issue. The cause that reaches LogText() is the errno alone (`permission denied`, `no such file or
// directory`...). The tests make a real failure (a directory without the bit that lets a path through
// it) under a directory with a recognizable name, and look for that name, the directories of the
// test and the name of the user. They cannot run as root, for whom no mode refuses anything.

const sentinelDir = "sentinel-9f3a2c-secret-home"

// forbiddenInLog is what no log of the file layer may hold: the sentinel, the directories of the test
// and the name of the user (when it is not a word of the errno itself).
func forbiddenInLog(t testing.TB, dirs ...string) []string {
	t.Helper()
	out := append([]string{sentinelDir}, dirs...)
	if u, err := user.Current(); err == nil && len(u.Username) >= 3 && !strings.Contains("permission denied no such file or directory", u.Username) {
		out = append(out, u.Username)
	}
	return out
}

func wantOnlyTheErrno(t testing.TB, err error, errno string, forbidden []string) {
	t.Helper()
	classified := wantClass(t, err, cluster.ClassUnknown, "")
	assertNeutral(t, err)
	for what, text := range map[string]string{"LogText()": classified.LogText(), "cluster.LogText(err)": cluster.LogText(err)} {
		if !strings.Contains(text, errno) {
			t.Errorf("%s = %q, want the errno %q in it", what, text, errno)
		}
		for _, f := range forbidden {
			if strings.Contains(text, f) {
				t.Errorf("%s = %q holds %q: a path or a name of the user is not for a log", what, text, f)
			}
		}
	}
}

func skipAsRoot(t testing.TB) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root is refused nothing by a mode: the failures below cannot be made")
	}
}

// blocked removes the bit that lets a path go through dir (and puts it back for the cleanup of the
// temporary directory).
func blocked(t testing.TB, dir string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

func TestTheLogOfAnIOErrorOfTheFileLayerHoldsTheErrnoOnly(t *testing.T) {
	skipAsRoot(t)

	t.Run("the creation of ~/.kube", func(t *testing.T) {
		requireSoundTestRoot(t)
		home, path, made := nestedHome(t, sharedDir{sentinelDir, 0o755})
		blocked(t, home, 0o500) // the user may look in it and not make anything in it

		err := prepareKubeDir(path)

		wantOnlyTheErrno(t, err, "permission denied", forbiddenInLog(t, home, filepath.Dir(made[0]), path))
	})

	t.Run("the reading of a parent", func(t *testing.T) {
		root := t.TempDir()
		inner := filepath.Join(root, sentinelDir, "inner")
		if err := os.MkdirAll(inner, 0o700); err != nil {
			t.Fatal(err)
		}
		blocked(t, filepath.Join(root, sentinelDir), 0o600) // no bit to go through it: inner cannot be read

		err := checkAncestors(filepath.Join(inner, ".kube"))

		wantOnlyTheErrno(t, err, "permission denied", forbiddenInLog(t, root, inner))
	})

	t.Run("the judgement of the dedicated file", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		writeMode(t, path, measuredEmptiedKubeconfig, 0o600)
		blocked(t, dir, 0o600)

		_, err := inspectDedicated(path)

		wantOnlyTheErrno(t, err, "permission denied", forbiddenInLog(t, filepath.Dir(dir), dir, path))
	})

	t.Run("the removal of the dedicated file", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		writeMode(t, path, measuredEmptiedKubeconfig, 0o600)
		blocked(t, dir, 0o600)

		err := removeDedicated(path)

		wantOnlyTheErrno(t, err, "permission denied", forbiddenInLog(t, filepath.Dir(dir), dir, path))
	})

	t.Run("the opening of the created kubeconfig", func(t *testing.T) {
		_, dir, path := kubeFixture(t)
		mkdirMode(t, dir, 0o700)
		writeMode(t, path, "apiVersion: v1\n", 0o000)

		err := secureCreated(path)

		wantOnlyTheErrno(t, err, "permission denied", forbiddenInLog(t, filepath.Dir(dir), dir, path))
	})
}

// The unreadable parent of a missing ~/.kube is the one failure the file layer words itself; it is
// not an I/O error to name and must keep holding no path either.
func TestAParentThatCannotBeResolvedIsNotNamedInTheLog(t *testing.T) {
	requireSoundTestRoot(t)
	home, path, _ := nestedHome(t, sharedDir{sentinelDir, 0o755})
	if err := os.RemoveAll(home); err != nil {
		t.Fatal(err)
	}

	err := prepareKubeDir(path)

	wantUnsafe(t, err)
	classified := wantClass(t, err, cluster.ClassKubeconfigUnsafe, "")
	for _, f := range forbiddenInLog(t, home, path) {
		if strings.Contains(classified.LogText(), f) {
			t.Errorf("LogText = %q holds %q", classified.LogText(), f)
		}
	}
}
