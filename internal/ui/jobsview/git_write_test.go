package jobsview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-11 (DEVDESK-915): `:jobs` lists a write of the git view as a run of type `git-write` on the path of
// the repository. It cannot be stopped from here once it has started: the git view is the one place that
// knows what a stopped write made (esc, D220), and the key says where.

func gitWrite(id jobs.JobID, state jobs.ItemState) jobs.Run {
	r := jobs.NewRun(jobs.KindGitWrite, command.ViewGit, testContext, "app", "/home/dev/app")
	r.Items[0].State = state
	r.ID = id
	r.StartedAt = startedAt
	return r
}

func TestARunningGitWriteCannotBeStoppedFromJobsAndTheKeySaysWhere(t *testing.T) {
	m := withRuns(t, gitWrite(7, jobs.ItemRunning))
	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Kill) {
		t.Fatal("K is offered on a git write that has started")
	}
	m, cmd := step(t, m, testutil.Key(keymap.Kill))
	if _, asked := testutil.MsgOf[jobs.CancelMsg](cmd); asked {
		t.Error("a started git write was asked to stop from :jobs")
	}
	if got, want := m.footer.Text(), "A git write is stopped with esc in the git view"; got != want {
		t.Errorf("the refusal says %q, want %q", got, want)
	}
}

// Once esc in the view marked the run, the key says it is already stopping, as for any run.
func TestAGitWriteThatWasAskedToStopIsStopping(t *testing.T) {
	r := jobs.New()
	id := r.Start(jobs.NewImmediateRun(jobs.KindGitWrite, command.ViewGit, testContext, "app", "/home/dev/app"))
	r.Cancel(id)
	m := withRuns(t, r.Snapshot()[0])
	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Kill) {
		t.Fatal("K is offered on a git write that is stopping")
	}
	m, _ = step(t, m, testutil.Key(keymap.Kill))
	if got := m.footer.Text(); got != reasonRunStopping {
		t.Errorf("the refusal says %q, want %q", got, reasonRunStopping)
	}
}

func TestTheTableNamesAGitWriteAndTheHelpListsTheType(t *testing.T) {
	m := withRuns(t, gitWrite(1, jobs.ItemRunning))
	if rendered := ansi.Strip(m.Render()); !strings.Contains(rendered, "git-write") || !strings.Contains(rendered, "app") {
		t.Errorf("the table does not show the type and the label:\n%s", rendered)
	}
	if detail := m.status().Detail; detail.Lead != "Writing " {
		t.Errorf("the footer of the run says %q, want the verb Writing", detail.Lead)
	}
	var typeLine string
	for _, s := range m.GetHelpContent().Sections {
		if s.Title != "Runs" {
			continue
		}
		for _, line := range strings.Split(s.Body, "\n") {
			if strings.HasPrefix(line, "Type:") {
				typeLine = line
			}
		}
	}
	if !strings.Contains(typeLine, "git-write (a change made from the git view)") {
		t.Errorf("the Type line of the help lacks git-write: %s", typeLine)
	}
}
