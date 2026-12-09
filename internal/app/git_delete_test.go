package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-29 (DEVDESK-931) at the router: D on a local branch of the Branches level reads, asks, and deletes as a run of the
// registry, from the key to the result; a repository another run holds refuses it with the registry's sentence.

// quickLeaves is leaves for the Cmds a router returns: the one that waits for the next frame of the animation is left
// to its timer instead of being waited for.
func quickLeaves(cmd tea.Cmd) []tea.Msg {
	out := make(chan []tea.Msg, 1)
	go func() { out <- leaves(cmd) }()
	select {
	case msgs := <-out:
		return msgs
	case <-time.After(300 * time.Millisecond):
		return nil
	}
}

func onTheBranchesRow(t *testing.T, b *writeBench, name string) {
	t.Helper()
	b.key(t, "ctrl+r")
	b.key(t, "tab", "tab") // Branches
	b.key(t, "home")
	for i := 0; i < 10 && !strings.Contains(ansi.Strip(b.view(t).Render()), name); i++ {
		b.key(t, "down")
	}
}

func TestDeleteInTheGitViewIsARunOfTheRegistryFromTheKeyToTheResult(t *testing.T) {
	b := newWriteBench(t)
	b.r.Git("branch", "aaa-merged")
	tip := strings.TrimSpace(b.r.Git("rev-parse", "aaa-merged"))
	onTheBranchesRow(t, b, "aaa-merged")

	b.key(t, "D")
	if !b.view(t).InEditMode() {
		t.Fatalf("D did not open the confirmation (footer %q)", gitFooter(b.view(t)))
	}
	if got := ansi.Strip(b.view(t).Render()); !strings.Contains(got, "(was "+tip[:8]+")?") || !strings.Contains(got, "Cancel") {
		t.Errorf("the confirmation does not say what it deletes:\n%s", got)
	}
	if len(b.writes()) != 0 || !branchExists(b.r, "aaa-merged") {
		t.Fatal("something was deleted or registered before the user answered")
	}

	b.key(t, "left")
	_, cmd := b.a.Update(testutil.Key("enter"))
	// the pick is a message of the view's own: the router carries it to the view, which asks for the write
	var work tea.Cmd
	admitted := false
	queue := []tea.Cmd{cmd}
	for steps := 0; steps < 20 && len(queue) > 0 && !admitted; steps++ {
		c := queue[0]
		queue = queue[1:]
		for _, msg := range quickLeaves(c) {
			if start, ok := msg.(jobs.StartMsg); ok {
				admitted = true
				_, work = b.a.Update(start)
				continue
			}
			_, next := b.a.Update(msg)
			queue = append(queue, next)
		}
	}
	if !admitted {
		t.Fatalf("Delete started nothing (footer %q)", gitFooter(b.view(t)))
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].Items[0].Target != b.r.Root || runs[0].Items[0].State != jobs.ItemRunning {
		t.Fatalf("runs = %+v", runs)
	}
	if len(b.held()) != 1 {
		t.Error("the repository is not held while the branch is deleted")
	}
	settleKeys(t, b.a, work)

	if branchExists(b.r, "aaa-merged") {
		t.Error("the branch is still there")
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if len(b.held()) != 0 || b.view(t).Running() {
		t.Error("the repository or the place is still held after the result")
	}
	want := "Deleted aaa-merged (was " + tip[:8] + ") — N creates it back"
	// the sentence is the message, then the line the view keeps without a timer
	if got := gitFooter(b.view(t)); strings.Count(got, want) != 1 {
		t.Errorf("the footer says %q %d times:\n%s", want, strings.Count(got, want), got)
	}
}

// While ws syncs the repository D is refused with the registry's sentence and no confirmation opens, no read starts.
func TestDIsRefusedWhileWsSyncsTheRepository(t *testing.T) {
	b := newWriteBench(t)
	b.r.Git("branch", "aaa-merged")
	onTheBranchesRow(t, b, "aaa-merged")
	b.a.jobs.Start(jobs.NewImmediateRun(jobs.KindSync, command.ViewWorkspaces, b.a.currentContext, "x", b.r.Root))
	b.a.broadcastJobs()
	b.a.Update(testutil.Key("D"))
	if b.view(t).InEditMode() {
		t.Error("a confirmation opened over an operation that holds the repository")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "An operation is already running on this repository") {
		t.Errorf("footer = %q", got)
	}
	if !branchExists(b.r, "aaa-merged") {
		t.Error("the branch is gone")
	}
}

// The answer of the read reaches the view wherever the user is: a confirmation that opens while the view is not on
// screen is not offered over another view, and nothing is deleted.
func TestTheAnswerOfTheReadOfDDoesNotOpenAConfirmationWhenTheViewWasLeft(t *testing.T) {
	b := newWriteBench(t)
	b.r.Git("branch", "aaa-merged")
	onTheBranchesRow(t, b, "aaa-merged")
	_, cmd := b.a.Update(testutil.Key("D"))
	b.a.Update(testutil.Key("esc")) // esc ends the read and leaves nothing open
	settleKeys(t, b.a, cmd)
	if b.view(t).InEditMode() {
		t.Error("the answer of a read that esc ended opened the confirmation")
	}
	if !branchExists(b.r, "aaa-merged") || len(b.writes()) != 0 {
		t.Error("something was deleted or registered")
	}
}
