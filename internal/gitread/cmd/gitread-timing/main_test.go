package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func TestMain(m *testing.M) { os.Exit(gitrepo.RunIsolated(m)) }

func measureOf(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return out.String(), errb.String(), code
}

// The report is durations, counts and the kind of repository: no path, no name of a branch, no
// subject, no hash, however the repository is named.
func TestTheReportHoldsDurationsAndCountsAndNothingOfTheRepository(t *testing.T) {
	r := gitrepo.New(t)
	r.Git("branch", "-m", "SECRETBRANCH")
	r.CommitFile("SECRETFILE.txt", "x\n", "SECRETSUBJECT")
	r.Git("tag", "SECRETTAG")
	r.WriteFile("SECRETUNTRACKED.txt", "x\n")

	out, errText, code := measureOf(t, "-n", "2", r.Root)
	if code != 0 || errText != "" {
		t.Fatalf("code %d, stderr %q", code, errText)
	}
	for _, want := range []string{"ordinary work tree", "at most 4 commands at once", "state", "commits", "refs", "status", "The opening", "all"} {
		if !strings.Contains(out, want) {
			t.Errorf("the report lacks %q:\n%s", want, out)
		}
	}
	for _, leak := range []string{r.Root, "SECRET", r.Head(), r.Head()[:12]} {
		if strings.Contains(out, leak) || strings.Contains(errText, leak) {
			t.Errorf("the report holds %q of the repository:\n%s", leak, out)
		}
	}
	// 11 commands: 2 + 2 + 2 + 3 + 1 + 1, and 33 processes
	if !strings.Contains(out, "commands 11, processes 33") {
		t.Errorf("the opening is not counted as 11 commands and 33 processes:\n%s", out)
	}
}

func TestABareRepositoryHasNoStatusStep(t *testing.T) {
	r := gitrepo.Bare(t)
	out, _, code := measureOf(t, "-n", "1", r.Root)
	if code != 0 {
		t.Fatalf("code %d", code)
	}
	if !strings.Contains(out, "bare repository") || strings.Contains(out, "status ") {
		t.Errorf("a bare repository is measured with a status:\n%s", out)
	}
}

func TestAFolderThatIsNotARepositoryIsRefusedWithoutNamingIt(t *testing.T) {
	dir := gitrepo.NotARepository(t)
	out, errText, code := measureOf(t, dir)
	if code == 0 || out != "" || strings.Contains(errText, dir) {
		t.Errorf("code %d, stdout %q, stderr %q", code, out, errText)
	}
}

func TestTheArgumentsAreChecked(t *testing.T) {
	for _, args := range [][]string{nil, {"-n", "0", "x"}, {"-n", "99", "x"}, {"a", "b"}} {
		if _, _, code := measureOf(t, args...); code != 2 {
			t.Errorf("%v: code %d, want 2", args, code)
		}
	}
}
