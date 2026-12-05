package gitread

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// brokenRepository has a branch whose object is missing and a tag in packed-refs that points to an
// object that is not there: two ways one element of a repository makes git refuse to list the rest.
func brokenRepository(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.New(t)
	if err := os.WriteFile(filepath.Join(r.GitDir, "refs", "heads", "leak-NAME-IN-ERROR"), []byte(strings.Repeat("c", 40)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	packed := filepath.Join(r.GitDir, "packed-refs")
	old, _ := os.ReadFile(packed)
	extra := fmt.Sprintf("%s refs/tags/tag-NAME-IN-ERROR\n", strings.Repeat("b", 40))
	if err := os.WriteFile(packed, append(old, extra...), 0o644); err != nil {
		t.Fatal(err)
	}
	return r
}

// An error of a read says what failed and in which read, in words of the package, and never a line of
// git's own: that line names a branch, a tag or a path of the repository. The line is kept in LogText,
// for the log of the view, which makes it drawable first.
func TestAnErrorOfAReadNamesNothingOfTheRepository(t *testing.T) {
	r := brokenRepository(t)
	reads := map[string]func() error{
		"commits": func() error { _, e := ReadCommits(t.Context(), r.Root, CommitsRequest{}); return e },
		"refs":    func() error { _, e := ReadRefs(t.Context(), r.Root, RefsRequest{}); return e },
	}
	for name, read := range reads {
		err := read()
		if name == "commits" && err == nil && gitrepo.GitVersion(t).Less(gitversion.Version{Major: 2, Minor: 33}) {
			// measured on git 2.32.7 (the `Git 2.32 (minimum)` job): `log --branches` skips a reference
			// whose object is missing, with a warning, and lists the rest, where git 2.47 refuses to list
			// anything. The read is what git says; the limit is written in docs/architecture/git-graph.md.
			page, _ := ReadCommits(t.Context(), r.Root, CommitsRequest{})
			if len(page.Commits) == 0 {
				t.Errorf("commits: git skipped the bad reference and the page is empty")
			}
			continue
		}
		if err == nil {
			t.Fatalf("%s: no error on a repository git cannot list", name)
		}
		if strings.Contains(err.Error(), "NAME-IN-ERROR") || strings.Contains(err.Error(), "exit") {
			t.Errorf("%s: the text of the error holds git's: %q", name, err)
		}
		if !errors.Is(err, ErrUnreadableRepository) {
			t.Errorf("%s: %v is not ErrUnreadableRepository", name, err)
		}
		var re *ReadError
		if !errors.As(err, &re) || re.Op == "" {
			t.Fatalf("%s: %T is not a *ReadError", name, err)
		}
		if !strings.Contains(re.LogText(), "NAME-IN-ERROR") {
			t.Errorf("%s: LogText lost the cause: %q", name, re.LogText())
		}
		var ee *gitexec.ExitError
		if errors.As(err, &ee) {
			t.Errorf("%s: the line of git is reachable through errors.As", name)
		}
		if got := fmt.Sprintf("%v %s %+v", err, err, err); strings.Contains(got, "NAME-IN-ERROR") {
			t.Errorf("%s: a verb printed the name: %q", name, got)
		}
	}
}

func TestErrorsOfTheCallerAndOfTheExecutorKeepTheirIdentity(t *testing.T) {
	r := gitrepo.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadStatus(ctx, r.Root, StatusRequest{}); !errors.Is(err, context.Canceled) || errors.Is(err, ErrUnreadableRepository) {
		t.Errorf("a cancelled read: %v", err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 1)
	defer stop()
	<-ctx.Done()
	if _, err := ReadStatus(ctx, r.Root, StatusRequest{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a read past its deadline: %v", err)
	}
	// the errors of the package itself are fixed already and pass as they are
	if _, err := ReadCommits(t.Context(), r.Root, CommitsRequest{Cursor: Cursor{Skip: -1}}); err != ErrInvalidCursor {
		t.Errorf("%v", err)
	}
	if _, err := ReadDiff(t.Context(), r.Root, DiffRequest{}); err != ErrInvalidRequest {
		t.Errorf("%v", err)
	}
	if _, err := ReadStatus(t.Context(), gitrepo.Bare(t).Root, StatusRequest{}); !errors.Is(err, ErrUnreadableRepository) {
		t.Errorf("a bare repository has no status: %v", err)
	}
}
