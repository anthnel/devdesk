package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func TestStateOfATrackedCleanFile(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("Dockerfile", "FROM alpine\n")
	commitAll(t, r)

	got, err := StateOf(r.Path("Dockerfile"))
	if err != nil || got != FileClean {
		t.Errorf("StateOf = %v, %v; want FileClean", got, err)
	}
}

func TestStateOfATrackedFileWithUncommittedChanges(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("Dockerfile", "FROM alpine\n")
	commitAll(t, r)
	r.WriteFile("Dockerfile", "FROM alpine:3.18\n")

	got, err := StateOf(r.Path("Dockerfile"))
	if err != nil || got != FileModified {
		t.Errorf("StateOf = %v, %v; want FileModified", got, err)
	}
}

func TestStateOfAFileGitHasNeverSeen(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("README", "x\n")
	commitAll(t, r)
	r.WriteFile("Dockerfile", "FROM alpine\n")

	got, err := StateOf(r.Path("Dockerfile"))
	if err != nil || got != FileUntracked {
		t.Errorf("StateOf = %v, %v; want FileUntracked", got, err)
	}
}

// An ignored file is in the working copy and out of git's history: no safety net.
func TestStateOfAnIgnoredFileIsUntracked(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile(".gitignore", "Dockerfile\n")
	commitAll(t, r)
	r.WriteFile("Dockerfile", "FROM alpine\n")

	if got, err := StateOf(r.Path("Dockerfile")); err != nil || got != FileUntracked {
		t.Errorf("StateOf = %v, %v; want FileUntracked", got, err)
	}
}

func TestStateOfAFileOutsideAnyRepository(t *testing.T) {
	dir := gitrepo.NotARepository(t)
	path := filepath.Join(dir, "Dockerfile")
	if err := os.WriteFile(path, []byte("FROM alpine\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := StateOf(path)
	if err != nil || got != FileOutsideRepo {
		t.Errorf("StateOf = %v, %v; want FileOutsideRepo", got, err)
	}
}

func TestStateOfAFileInASubdirectory(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("svc/api/Dockerfile", "FROM alpine\n")
	commitAll(t, r)

	if got, err := StateOf(r.Path("svc", "api", "Dockerfile")); err != nil || got != FileClean {
		t.Errorf("StateOf = %v, %v; want FileClean", got, err)
	}
}

// The file is looked up by the way git itself found from the directory to the top, so a link to
// the directory leads to the same file.
func TestStateOfAFileReachedThroughALink(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("svc/Dockerfile", "FROM alpine\n")
	commitAll(t, r)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(r.Path("svc"), link); err != nil {
		t.Skip("no symbolic links here:", err)
	}

	if got, err := StateOf(filepath.Join(link, "Dockerfile")); err != nil || got != FileClean {
		t.Errorf("StateOf = %v, %v; want FileClean", got, err)
	}
}

// A name is a path, not a pattern: a file called `*` or `:(top)x` is itself, and the one
// that happens to match the pattern is not the file asked about.
func TestStateOfReadsTheNameLiterally(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("Dockerfile", "FROM alpine\n")
	commitAll(t, r)

	for _, name := range []string{"*", "D*", ":(top)Dockerfile", "[D]ockerfile"} {
		path := r.Path(name)
		if got, err := StateOf(path); err != nil || got != FileUntracked {
			t.Errorf("StateOf(%q) = %v, %v; want FileUntracked: it is no file git tracks", name, got, err)
		}
	}
}

// The scanned repository is not trusted: opening a finding's detail must not run what its
// .git/config names (M1), what its hooks hold, or a filter driver its attributes name. Each
// row is armed on two identical repositories: the raw command fires the trap on the first,
// StateOf must leave it silent on the second.
func TestStateOfRunsNothingTheRepositoryNames(t *testing.T) {
	for _, v := range []gitrepo.Vector{gitrepo.FSMonitor, gitrepo.HookPostIndexChange, gitrepo.FilterClean, gitrepo.FilterProcess} {
		t.Run(string(v), func(t *testing.T) {
			control := gitrepo.New(t).Arm(v)
			control.Fire()
			control.SentinelExists(t)

			r := gitrepo.New(t)
			tr := r.Arm(v)
			r.WriteFile("README.md", "edited\n")
			if got, err := StateOf(r.Path("README.md")); err != nil || got != FileModified {
				t.Fatalf("StateOf = %v, %v; want FileModified", got, err)
			}
			tr.NoSentinel(t)
		})
	}
}

// A git that does not answer is abandoned instead of holding the detail open.
func TestStateOfGivesUpWhenGitDoesNotAnswerInTime(t *testing.T) {
	r := gitrepo.Empty(t)
	r.WriteFile("Dockerfile", "FROM alpine\n")
	commitAll(t, r)
	old := stateTimeout
	stateTimeout = time.Nanosecond
	t.Cleanup(func() { stateTimeout = old })

	if _, err := StateOf(r.Path("Dockerfile")); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("StateOf error = %v; want context.DeadlineExceeded", err)
	}
}
