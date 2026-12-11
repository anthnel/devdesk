package app

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// GG-31 (DEVDESK-923) at the router: space on a file of the Changes level stages it as a run of the registry, from the
// key to the result; the result is routed to the view on screen or not and frees the repository; space on `All changes`
// asks first and a view that is dropped takes its confirmation with it; a repository another run holds refuses the key
// with the registry's sentence.

// stageable gives the bench's repository one untracked file, new.txt, and puts the Changes level in front, the cursor on
// that file: the rows are `All changes (1)` then the file.
func stageable(t *testing.T, b *writeBench) {
	t.Helper()
	b.r.WriteFile("new.txt", "new\n")
	b.key(t, "ctrl+r")
	b.key(t, "tab") // Changes
	b.key(t, "home", "down")
	screen := ansi.Strip(b.view(t).Render())
	if !strings.Contains(screen, "new.txt") || !strings.Contains(screen, "All changes (1)") {
		t.Fatalf("the Changes level does not list new.txt under `All changes (1)`:\n%s", screen)
	}
}

func staged(b *writeBench) string {
	return strings.TrimSpace(b.r.Git("diff", "--cached", "--name-only"))
}

func TestSpaceInTheGitViewIsARunOfTheRegistryFromTheKeyToTheResult(t *testing.T) {
	b := newWriteBench(t)
	stageable(t, b)

	_, cmd := b.a.Update(testutil.Key("space"))
	if len(b.writes()) != 0 || staged(b) != "" {
		t.Fatal("something was staged or registered before the router admitted the run")
	}
	work, ok := admitted(t, b, cmd)
	if !ok {
		t.Fatalf("space started nothing (footer %q)", gitFooter(b.view(t)))
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].Kind != jobs.KindGitWrite || runs[0].Items[0].Target != b.r.Root || runs[0].Items[0].State != jobs.ItemRunning {
		t.Fatalf("runs = %+v, want one running git-write on the repository", runs)
	}
	if len(b.held()) != 1 {
		t.Error("the repository is not held while the file is staged")
	}
	settleKeys(t, b.a, work)

	if staged(b) != "new.txt" {
		t.Errorf("staged = %q", staged(b))
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if len(b.held()) != 0 || b.view(t).Running() {
		t.Error("the repository or the place is still held after the result")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "Staged new.txt") {
		t.Errorf("footer = %q", got)
	}
	if got := ansi.Strip(b.view(t).Render()); !strings.Contains(got, "Staged") {
		t.Errorf("the list was not read again:\n%s", got)
	}
}

// The end of the write is applied to the registry and handed to the view whether or not the view is on screen.
func TestTheResultOfAStageIsRoutedToTheViewOffScreenAndFreesTheRepository(t *testing.T) {
	b := newWriteBench(t)
	stageable(t, b)
	_, cmd := b.a.Update(testutil.Key("space"))
	work, ok := admitted(t, b, cmd)
	if !ok {
		t.Fatalf("space started nothing (footer %q)", gitFooter(b.view(t)))
	}
	b.a.currentView = command.ViewStatus
	settleKeys(t, b.a, work)

	if len(b.held()) != 0 {
		t.Error("the repository is still held after the result of a write whose view was off screen")
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if b.view(t).Running() || staged(b) != "new.txt" {
		t.Errorf("the view still reads the write as running, or the file is not staged (%q)", staged(b))
	}
}

// A view that is dropped (a context switch, the view left) cancels its write; the result, which no view takes, still
// settles the run and frees the repository, and nothing is left half staged.
func TestAStageWhoseViewWasDroppedStillEndsItsRunAndFreesTheRepository(t *testing.T) {
	b := newWriteBench(t)
	stageable(t, b)
	_, cmd := b.a.Update(testutil.Key("space"))
	work, ok := admitted(t, b, cmd)
	if !ok {
		t.Fatalf("space started nothing (footer %q)", gitFooter(b.view(t)))
	}
	b.a.dropGitView()
	settleKeys(t, b.a, work)

	if len(b.held()) != 0 {
		t.Errorf("the repository is still held: %+v", b.held())
	}
	if runs := b.writes(); len(runs) != 1 || !runs[0].Finished() {
		t.Errorf("runs = %+v, want the run settled", runs)
	}
	if got := staged(b); got != "" && got != "new.txt" {
		t.Errorf("staged = %q: a stage is the file or nothing", got)
	}
}

// `All changes` asks, naming the number, and a view that is dropped takes the question with it: the view the router builds
// again has none open and nothing was staged or registered.
func TestTheConfirmationOfStageAllDoesNotSurviveItsView(t *testing.T) {
	b := newWriteBench(t)
	stageable(t, b)
	b.key(t, "home")
	b.key(t, "space")
	if !b.view(t).InEditMode() {
		t.Fatalf("space on All changes did not open the confirmation (footer %q)", gitFooter(b.view(t)))
	}
	if got := ansi.Strip(b.view(t).Render()); !strings.Contains(got, "Stage 1 file?") {
		t.Errorf("the confirmation does not name the number:\n%s", got)
	}
	if len(b.writes()) != 0 || staged(b) != "" {
		t.Fatal("something was staged or registered before the user answered")
	}

	b.a.dropGitView()
	_, cmd := b.a.Update(workspaces.OpenGitGraphMsg{Repo: b.r.Root})
	settleKeys(t, b.a, cmd)
	if b.view(t).InEditMode() {
		t.Error("the confirmation of a dropped view is still open")
	}
	if len(b.writes()) != 0 || staged(b) != "" {
		t.Error("something was staged or registered for a confirmation that was dropped")
	}
}

// While ws syncs the repository space is refused with the registry's sentence and nothing is staged or registered.
func TestSpaceIsRefusedWhileWsSyncsTheRepository(t *testing.T) {
	b := newWriteBench(t)
	stageable(t, b)
	b.a.jobs.Start(jobs.NewImmediateRun(jobs.KindSync, command.ViewWorkspaces, b.a.currentContext, "x", b.r.Root))
	b.a.broadcastJobs()
	_, cmd := b.a.Update(testutil.Key("space"))
	if _, started := admitted(t, b, cmd); started {
		t.Error("a write started on a repository another run holds")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "An operation is already running on this repository") {
		t.Errorf("footer = %q", got)
	}
	if staged(b) != "" || len(b.writes()) != 0 {
		t.Error("something was staged or a write was registered")
	}
}
