package gitread

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func ver(major, minor, patch int) gitversion.Version {
	return gitversion.Version{Major: major, Minor: minor, Patch: patch}
}

// answers makes every read the executor would run fail with err.
func answers(t *testing.T, err error) {
	t.Helper()
	old := run
	run = func(context.Context, gitexec.Spec) (gitexec.Result, error) { return gitexec.Result{}, err }
	t.Cleanup(func() { run = old })
}

// The list of worktrees needs git 2.36 (`worktree list -z`): on an older git the read answers a
// typed error the view reads to grey the list and say which version it needs, and not "the
// repository could not be read", which would blame the repository.
func TestTheListOfWorktreesNeedsANewerGitAndSaysWhich(t *testing.T) {
	r := gitrepo.New(t)
	answers(t, gitexec.ErrUnsupportedByGit{Form: "worktree list -z", Needs: ver(2, 36, 0), Have: ver(2, 34, 1)})
	_, err := ReadWorktrees(t.Context(), r.Root)
	if err == nil {
		t.Fatal("no error")
	}
	needs, have, ok := NeedsNewerGit(err)
	if !ok || needs != ver(2, 36, 0) || have != ver(2, 34, 1) {
		t.Fatalf("NeedsNewerGit = %v, %v, %v", needs, have, ok)
	}
	if errors.Is(err, ErrUnreadableRepository) {
		t.Error("an old git is not an unreadable repository")
	}
	var re *ReadError
	if !errors.As(err, &re) || re.Op != "worktrees" {
		t.Fatalf("%T is not the *ReadError of the worktrees read", err)
	}
	for _, bad := range []string{r.Root, "repository could not be read"} {
		if strings.Contains(err.Error(), bad) {
			t.Errorf("the text says %q: %v", bad, err)
		}
	}
	if !strings.Contains(err.Error(), "git") {
		t.Errorf("the text does not say it is about git: %v", err)
	}
}

func TestOnlyAnOldGitIsNeedsNewerGit(t *testing.T) {
	r := gitrepo.New(t)
	for name, err := range map[string]error{
		"a failure of the command": &gitexec.ExitError{Sub: "worktree list", Code: 1},
		"a cancellation":           context.Canceled,
		"an unreadable version":    gitexec.ErrGitVersionUnreadable,
		"a git below the floor":    gitexec.ErrGitTooOld{Have: ver(2, 30, 2)},
	} {
		answers(t, err)
		_, got := ReadWorktrees(t.Context(), r.Root)
		if _, _, ok := NeedsNewerGit(got); ok {
			t.Errorf("%s reads as a form that needs a newer git: %v", name, got)
		}
		if got == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, _, ok := NeedsNewerGit(nil); ok {
		t.Error("nil needs a newer git")
	}
}

// The floor and the unreadable version are classes of their own: the view says the git is too
// old or unreadable instead of blaming the repository, and the text holds no word of git's.
func TestAGitBelowTheFloorIsNotAnUnreadableRepository(t *testing.T) {
	r := gitrepo.New(t)
	answers(t, gitexec.ErrGitTooOld{Have: ver(2, 30, 2)})
	_, err := ReadHead(t.Context(), r.Root)
	var tooOld gitexec.ErrGitTooOld
	if !errors.As(err, &tooOld) || tooOld.Have != ver(2, 30, 2) {
		t.Fatalf("err = %v, want it to wrap ErrGitTooOld{2.30.2}", err)
	}
	if errors.Is(err, ErrUnreadableRepository) {
		t.Error("an old git is not an unreadable repository")
	}
	answers(t, gitexec.ErrGitVersionUnreadable)
	if _, err := ReadHead(t.Context(), r.Root); !errors.Is(err, gitexec.ErrGitVersionUnreadable) || errors.Is(err, ErrUnreadableRepository) {
		t.Errorf("err = %v, want ErrGitVersionUnreadable alone", err)
	}
}

// On the git of this machine the read is whatever it is: a git that has the form lists the
// worktrees, one that does not says so with the version it needs.
func TestTheListOfWorktreesOnThisGit(t *testing.T) {
	r := gitrepo.New(t)
	have := gitrepo.GitVersion(t)
	list, err := ReadWorktrees(t.Context(), r.Root)
	if have.AtLeast(ver(2, 36, 0)) {
		if err != nil || len(list.Entries) != 1 {
			t.Fatalf("git %v: %+v, %v", have, list, err)
		}
		return
	}
	if needs, _, ok := NeedsNewerGit(err); !ok || needs != ver(2, 36, 0) {
		t.Fatalf("git %v: err = %v, want a read that needs 2.36", have, err)
	}
}
