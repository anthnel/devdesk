package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitview"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-30 (DEVDESK-932) at the router: enter on a remote branch of the Branches level reads the refspecs of the remotes,
// then tracks as a run of the registry, from the key to the result; the result is routed to the view on screen or not and
// frees the repository; a repository another run holds refuses it with the registry's sentence.

// trackable gives the repository of the bench a remote branch `origin/feat` at a commit of its own, with no server: the
// tracking reads the reference and the remote's section of the configuration, and contacts nothing.
func trackable(b *writeBench) string {
	r := b.r
	r.Git("switch", "-q", "--create", "tmp")
	tip := r.CommitFile("feat.txt", "feat\n", "add feat")
	r.Git("switch", "-q", "main")
	r.Git("remote", "add", "origin", "/nonexistent/origin.git")
	r.Git("update-ref", "refs/remotes/origin/feat", tip)
	r.Git("branch", "-q", "-D", "tmp")
	return tip
}

// onTheRemoteRow puts the cursor of the Branches level on the only remote branch of the bench: the rows are the local
// branches, then the remote ones, so after main the next row is origin/feat (the cursor cannot be read from a stripped
// screen, and the name is on the screen whichever row it is on).
func onTheRemoteRow(t *testing.T, b *writeBench) {
	t.Helper()
	b.key(t, "ctrl+r")
	b.key(t, "tab", "tab") // Branches
	b.key(t, "home", "down")
	if !strings.Contains(ansi.Strip(b.view(t).Render()), "origin/feat") {
		t.Fatalf("the Branches level does not list origin/feat:\n%s", ansi.Strip(b.view(t).Render()))
	}
}

// admitted feeds the answers of a Cmd to the router until the start of a run comes, admits it and returns its work.
func admitted(t *testing.T, b *writeBench, cmd tea.Cmd) (work tea.Cmd, ok bool) {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for steps := 0; steps < 20 && len(queue) > 0 && !ok; steps++ {
		c := queue[0]
		queue = queue[1:]
		for _, msg := range quickLeaves(c) {
			if start, isStart := msg.(jobs.StartMsg); isStart {
				ok = true
				_, work = b.a.Update(start)
				continue
			}
			_, next := b.a.Update(msg)
			queue = append(queue, next)
		}
	}
	return work, ok
}

func TestTrackInTheGitViewIsARunOfTheRegistryFromTheKeyToTheResult(t *testing.T) {
	b := newWriteBench(t)
	tip := trackable(b)
	onTheRemoteRow(t, b)

	_, cmd := b.a.Update(testutil.Key("enter"))
	if len(b.writes()) != 0 || branchExists(b.r, "feat") {
		t.Fatal("something was made or registered before the read answered")
	}
	work, ok := admitted(t, b, cmd)
	if !ok {
		t.Fatalf("enter started nothing (footer %q)", gitFooter(b.view(t)))
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].Items[0].Target != b.r.Root || runs[0].Items[0].State != jobs.ItemRunning {
		t.Fatalf("runs = %+v", runs)
	}
	if len(b.held()) != 1 {
		t.Error("the repository is not held while the branch is tracked")
	}
	settleKeys(t, b.a, work)

	if !branchExists(b.r, "feat") || strings.TrimSpace(b.r.Git("rev-parse", "feat")) != tip {
		t.Error("the local branch is not at the commit of the remote one")
	}
	if got := strings.TrimSpace(b.r.Git("for-each-ref", "--format=%(upstream)", "refs/heads/feat")); got != "refs/remotes/origin/feat" {
		t.Errorf("the upstream is %q", got)
	}
	if got := strings.TrimSpace(b.r.Git("symbolic-ref", "HEAD")); got != "refs/heads/feat" {
		t.Errorf("HEAD = %q", got)
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if len(b.held()) != 0 || b.view(t).Running() {
		t.Error("the repository or the place is still held after the result")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "Created feat tracking origin/feat and switched to it") {
		t.Errorf("footer = %q", got)
	}
}

// The end of the write is applied to the registry and handed to the view whether or not the view is on screen: the user
// who walked away while the branch was being made finds the repository free and the view up to date.
func TestTheResultOfATrackIsRoutedToTheViewOffScreenAndFreesTheRepository(t *testing.T) {
	b := newWriteBench(t)
	trackable(b)
	onTheRemoteRow(t, b)
	_, cmd := b.a.Update(testutil.Key("enter"))
	work, ok := admitted(t, b, cmd)
	if !ok {
		t.Fatalf("enter started nothing (footer %q)", gitFooter(b.view(t)))
	}
	b.a.currentView = command.ViewStatus
	settleKeys(t, b.a, work)

	if len(b.held()) != 0 {
		t.Error("the repository is still held after the result of a write whose view was off screen")
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if b.view(t).Running() || !branchExists(b.r, "feat") {
		t.Error("the view still reads the write as running, or the branch is not there")
	}
}

// While ws syncs the repository enter is refused with the registry's sentence and nothing is made or registered.
func TestEnterOnARemoteBranchIsRefusedWhileWsSyncsTheRepository(t *testing.T) {
	b := newWriteBench(t)
	trackable(b)
	onTheRemoteRow(t, b)
	b.a.jobs.Start(jobs.NewImmediateRun(jobs.KindSync, command.ViewWorkspaces, b.a.currentContext, "x", b.r.Root))
	b.a.broadcastJobs()
	_, cmd := b.a.Update(testutil.Key("enter"))
	if _, started := admitted(t, b, cmd); started {
		t.Error("a write started on a repository another run holds")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "An operation is already running on this repository") {
		t.Errorf("footer = %q", got)
	}
	if branchExists(b.r, "feat") || len(b.writes()) != 0 {
		t.Error("the branch was made or a write was registered")
	}
}

// The answer of the read reaches the view wherever the user is: one that esc ended starts nothing.
func TestTheAnswerOfTheReadOfATrackStartsNothingWhenEscEndedIt(t *testing.T) {
	b := newWriteBench(t)
	trackable(b)
	onTheRemoteRow(t, b)
	_, cmd := b.a.Update(testutil.Key("enter"))
	b.a.Update(testutil.Key("esc")) // esc ends the read and leaves nothing open
	answered := false
	for _, msg := range quickLeaves(cmd) {
		if _, ok := msg.(gitview.Answer); ok {
			answered = true
		}
		_, next := b.a.Update(msg)
		if _, started := admitted(t, b, next); started {
			t.Error("the answer of a read that esc ended started a write")
		}
	}
	if !answered {
		t.Fatal("enter returned no read: the test proves nothing")
	}
	if branchExists(b.r, "feat") || len(b.writes()) != 0 {
		t.Error("something was made or registered")
	}
}
