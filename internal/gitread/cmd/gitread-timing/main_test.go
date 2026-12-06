package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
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
	// 8 commands: 2 (state) + 2 (head) + 1 (commits) + 1 (references) + 1 (stashes) + 1 (status), and
	// 16 processes: 3 + 4 + 2 + 2 + 2 + 3 (the state's one command that checks the repository is
	// one process, the status reads the configuration and so costs three, every other command two)
	if !strings.Contains(out, "commands 8, processes 16") {
		t.Errorf("the opening is not counted as 8 commands and 16 processes:\n%s", out)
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
	for _, args := range [][]string{nil, {"-n", "0", "x"}, {"-n", "99", "x"}, {"a", "b"}, {"-inflight", "-1", "x"}, {"-inflight", "17", "x"}} {
		if _, _, code := measureOf(t, args...); code != 2 {
			t.Errorf("%v: code %d, want 2", args, code)
		}
	}
}

// -inflight changes the bound of the run, says so in the header, and puts the bound back.
func TestInflightComparesBoundsForOneRunOnly(t *testing.T) {
	r := gitrepo.New(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-n", "1", r.Root}, "at most 4 commands at once"},
		{[]string{"-n", "1", "-inflight", "0", r.Root}, "at most 4 commands at once"},
		{[]string{"-n", "1", "-inflight", "6", r.Root}, "at most 6 commands at once"},
		{[]string{"-n", "1", "-inflight", "1", r.Root}, "at most 1 commands at once"},
		{[]string{"-n", "1", "-inflight", "8", r.Root}, "at most 8 commands at once"},
	} {
		out, errText, code := measureOf(t, tc.args...)
		if code != 0 || errText != "" || !strings.Contains(out, tc.want) {
			t.Errorf("%v: code %d, stderr %q, want %q in:\n%s", tc.args, code, errText, tc.want, out)
		}
	}
	if got := gitread.Limit(); got != gitread.MaxInFlight {
		t.Errorf("the bound is %d after the runs, want %d", got, gitread.MaxInFlight)
	}
}

func TestTheUsageNamesTheInflightFlag(t *testing.T) {
	_, errText, code := measureOf(t, "-inflight", "99", "x")
	if code != 2 || !strings.Contains(errText, "-inflight N") || !strings.Contains(errText, "0 or absent") {
		t.Errorf("code %d, usage %q", code, errText)
	}
}
