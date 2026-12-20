package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// GG-32 (DEVDESK-933) at the router: N at the Changes level of the git view opens the field of a commit, the field holds the
// keyboard (a letter, ?, : and q are text, a paste reaches the field), and the commit is a run of the registry from the key
// to the result, whose end is routed to the view whether or not it is on screen. A detached HEAD asks first, and a view that
// is dropped takes its field and its question with it.

// committableBench gives the bench's repository an identity (the view reads the configuration alone) and one staged file,
// new.txt, and puts the Changes level in front.
func committableBench(t *testing.T, b *writeBench) {
	t.Helper()
	b.r.SetConfig("user.name", "Ada Lovelace")
	b.r.SetConfig("user.email", "ada@example.invalid")
	b.r.WriteFile("new.txt", "new\n")
	b.r.Git("add", "--", "new.txt")
	b.key(t, "ctrl+r")
	b.key(t, "tab") // Changes
	screen := ansi.Strip(b.view(t).Render())
	if !strings.Contains(screen, "new.txt") || !strings.Contains(screen, "Staged") {
		t.Fatalf("the Changes level does not list new.txt as staged:\n%s", screen)
	}
}

func lastSubject(b *writeBench) string { return strings.TrimSpace(b.r.Git("log", "-1", "--format=%s")) }

func commitsOf(b *writeBench) string {
	return strings.TrimSpace(b.r.Git("rev-list", "--count", "HEAD"))
}

func TestNInTheGitViewCommitsAsARunOfTheRegistryFromTheKeyToTheResult(t *testing.T) {
	b := newWriteBench(t)
	committableBench(t, b)
	before := commitsOf(b)

	b.key(t, "N")
	if !b.view(t).InEditMode() {
		t.Fatalf("N did not open the field (footer %q)", gitFooter(b.view(t)))
	}
	if len(b.writes()) != 0 {
		t.Fatal("opening the field registered a run")
	}
	b.text(t, "add new.txt")
	_, cmd := b.a.Update(testutil.Key("enter"))
	if len(b.writes()) != 0 || commitsOf(b) != before {
		t.Fatal("something was registered or committed before the router admitted the run")
	}
	work, ok := admitted(t, b, cmd)
	if !ok {
		t.Fatalf("enter started nothing (footer %q)", gitFooter(b.view(t)))
	}
	runs := b.writes()
	if len(runs) != 1 || runs[0].Kind != jobs.KindGitWrite || runs[0].Items[0].Target != b.r.Root || runs[0].Items[0].State != jobs.ItemRunning {
		t.Fatalf("runs = %+v, want one running git-write on the repository", runs)
	}
	if runs[0].Kind.Cancellable() || !runs[0].Kind.RefusesCancelOnceStarted() {
		t.Error("the run of a commit can be cancelled from :jobs once git started")
	}
	if len(b.held()) != 1 {
		t.Error("the repository is not held while the commit is made")
	}
	if b.view(t).InEditMode() {
		t.Error("the field is still open while the commit runs")
	}
	settleKeys(t, b.a, work)

	if lastSubject(b) != "add new.txt" || commitsOf(b) == before {
		t.Errorf("the commit was not made: last subject %q", lastSubject(b))
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if len(b.held()) != 0 || b.view(t).Running() {
		t.Error("the repository or the place is still held after the result")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "Committed ") || !strings.Contains(got, " on main") {
		t.Errorf("footer = %q", got)
	}
	if got := ansi.Strip(b.view(t).Render()); strings.Contains(got, "Staged") && strings.Contains(got, "new.txt") {
		t.Errorf("the list was not read again:\n%s", got)
	}
}

func TestTheFieldOfACommitHoldsTheKeyboardThroughTheRouter(t *testing.T) {
	b := newWriteBench(t)
	committableBench(t, b)
	b.key(t, "N")
	if !b.view(t).InEditMode() {
		t.Fatalf("N did not open the field (footer %q)", gitFooter(b.view(t)))
	}
	// q would quit, ? would open the help, : the palette, D, F, Z and P are other actions: here they are text
	b.text(t, "q?:DFZP")
	if !b.view(t).InEditMode() || !strings.Contains(ansi.Strip(b.view(t).Render()), "q?:DFZP") {
		t.Fatalf("the typed keys did not stay in the field:\n%s", ansi.Strip(b.view(t).Render()))
	}
	if b.a.currentView != command.ViewGit {
		t.Errorf("the router left the git view for %v", b.a.currentView)
	}
	if len(b.writes()) != 0 {
		t.Error("a typed letter started a write")
	}
	// a paste reaches the field and fires no key
	_, cmd := b.a.Update(testutil.Paste(" pasted\nover two lines"))
	settleKeys(t, b.a, cmd)
	screen := ansi.Strip(b.view(t).Render())
	if !strings.Contains(screen, "pasted") || !strings.Contains(screen, "over two lines") {
		t.Errorf("the paste did not reach the field:\n%s", screen)
	}
	if len(b.writes()) != 0 {
		t.Error("a paste started a write")
	}
}

// The end of the write is applied to the registry and handed to the view whether or not the view is on screen.
func TestTheResultOfACommitIsRoutedToTheViewOffScreenAndFreesTheRepository(t *testing.T) {
	b := newWriteBench(t)
	committableBench(t, b)
	b.key(t, "N")
	b.text(t, "off screen")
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
	if b.view(t).Running() || lastSubject(b) != "off screen" {
		t.Errorf("the view still reads the write as running, or the commit is missing (%q)", lastSubject(b))
	}
}

// A view that is dropped (a context switch, the view left) takes its field with it; the result, which no view takes, still
// settles the run and frees the repository, and what is left is a whole commit or none.
func TestACommitWhoseViewWasDroppedStillEndsItsRunAndFreesTheRepository(t *testing.T) {
	b := newWriteBench(t)
	committableBench(t, b)
	before := commitsOf(b)
	b.key(t, "N")
	b.text(t, "dropped")
	_, cmd := b.a.Update(testutil.Key("enter"))
	work, ok := admitted(t, b, cmd)
	if !ok {
		t.Fatalf("enter started nothing (footer %q)", gitFooter(b.view(t)))
	}
	b.a.dropGitView()
	settleKeys(t, b.a, work)

	if len(b.held()) != 0 {
		t.Errorf("the repository is still held: %+v", b.held())
	}
	if runs := b.writes(); len(runs) != 1 || !runs[0].Finished() {
		t.Errorf("runs = %+v, want the run settled", runs)
	}
	if got := commitsOf(b); got != before && lastSubject(b) != "dropped" {
		t.Errorf("a commit with another message was made: %q", lastSubject(b))
	}
}

// The field, and the question of a detached HEAD, do not survive their view: the view the router builds again has none open,
// nothing was committed or registered, and no draft is kept.
func TestTheFieldAndTheQuestionDoNotSurviveTheirView(t *testing.T) {
	for name, detach := range map[string]bool{"the field": false, "the question of a detached HEAD": true} {
		t.Run(name, func(t *testing.T) {
			b := newWriteBench(t)
			if detach {
				b.r.Git("checkout", "-q", "--detach")
			}
			committableBench(t, b)
			before := commitsOf(b)
			b.key(t, "N")
			b.text(t, "unfinished")
			if detach {
				b.key(t, "enter")
				if got := ansi.Strip(b.view(t).Render()); !strings.Contains(got, "detached HEAD") {
					t.Fatalf("enter did not ask the question of a detached HEAD:\n%s", got)
				}
			}
			if !b.view(t).InEditMode() {
				t.Fatal("nothing holds the keyboard")
			}

			b.a.dropGitView()
			_, cmd := b.a.Update(workspaces.OpenGitGraphMsg{Repo: b.r.Root})
			settleKeys(t, b.a, cmd)
			if b.view(t).InEditMode() {
				t.Error("the field or the question of a dropped view is still open")
			}
			if len(b.writes()) != 0 || commitsOf(b) != before {
				t.Error("something was committed or registered for a field that was dropped")
			}
			b.key(t, "tab") // Changes
			b.key(t, "N")
			if screen := ansi.Strip(b.view(t).Render()); strings.Contains(screen, "unfinished") {
				t.Errorf("the draft of a dropped view came back:\n%s", screen)
			}
		})
	}
}

// A detached HEAD asks after enter, through the router: the question holds the keyboard, no letter answers it, and the
// button Commit makes the commit on the detached HEAD.
func TestADetachedHeadAsksThroughTheRouterAndCommitsOnTheConfirmation(t *testing.T) {
	b := newWriteBench(t)
	b.r.Git("checkout", "-q", "--detach")
	committableBench(t, b)
	old := strings.TrimSpace(b.r.Head())
	b.key(t, "N")
	b.text(t, "on no branch")
	b.key(t, "enter")
	if len(b.writes()) != 0 || !b.view(t).InEditMode() {
		t.Fatalf("the question was not asked (runs %d, footer %q)", len(b.writes()), gitFooter(b.view(t)))
	}
	b.key(t, "y", "c")
	if len(b.writes()) != 0 {
		t.Fatal("a letter answered the question")
	}
	_, cmd := b.a.Update(testutil.Key("left"))
	settleKeys(t, b.a, cmd)
	_, cmd = b.a.Update(testutil.Key("enter"))
	work, ok := admitted(t, b, cmd)
	if !ok {
		t.Fatalf("the confirmation started nothing (footer %q)", gitFooter(b.view(t)))
	}
	settleKeys(t, b.a, work)
	if lastSubject(b) != "on no branch" || strings.TrimSpace(b.r.Git("rev-parse", "HEAD~1")) != old {
		t.Errorf("the commit is not on the detached head: %q", lastSubject(b))
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "on a detached HEAD") {
		t.Errorf("footer = %q", got)
	}
}

// While ws syncs the repository N is refused with the registry's sentence and no field opens.
func TestNIsRefusedWhileWsSyncsTheRepositoryAtTheChangesLevel(t *testing.T) {
	b := newWriteBench(t)
	committableBench(t, b)
	b.a.jobs.Start(jobs.NewImmediateRun(jobs.KindSync, command.ViewWorkspaces, b.a.currentContext, "x", b.r.Root))
	b.a.broadcastJobs()
	// a running run keeps the router's animation chain going, so the key is fed without waiting for it to settle
	b.a.Update(testutil.Key("N"))
	if b.view(t).InEditMode() {
		t.Error("a field opened over an operation that holds the repository")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "An operation is already running on this repository") {
		t.Errorf("footer = %q", got)
	}
	if len(b.writes()) != 0 {
		t.Error("a write was registered")
	}
}

// A commit while the repository is held by another git-write is refused at the key, so two writes never run at once.
func TestASecondCommitWhileOneRunsIsRefusedAtTheRouter(t *testing.T) {
	b := newWriteBench(t)
	committableBench(t, b)
	b.key(t, "N")
	b.text(t, "first")
	_, cmd := b.a.Update(testutil.Key("enter"))
	work, ok := admitted(t, b, cmd)
	if !ok {
		t.Fatalf("enter started nothing (footer %q)", gitFooter(b.view(t)))
	}
	b.a.Update(testutil.Key("N"))
	if b.view(t).InEditMode() {
		t.Error("a field opened while a commit runs")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "An operation is already running on this repository") {
		t.Errorf("footer = %q", got)
	}
	settleKeys(t, b.a, work)
	if lastSubject(b) != "first" {
		t.Errorf("the first commit is missing: %q", lastSubject(b))
	}
}

// GG-34 (DEVDESK-936): a signature that cannot be made ends the write with a failure whose sentence is the registry's, and, as
// any other end of a write, it is routed to the view whether or not the view is on screen and it frees the repository. The signer
// is a program the user's own configuration names that does not exist (git says it cannot run it): nothing of the machine's keys
// is reached and nothing needs a terminal.
func TestASigningFailureThatComesBackOffScreenFreesTheRepository(t *testing.T) {
	b := newWriteBench(t)
	committableBench(t, b)
	before := commitsOf(b)
	cfg := "[commit]\n\tgpgsign = true\n[user]\n\tsigningkey = x\n[gpg]\n\tprogram = /nonexistent-devdesk-test/gpg-program\n"
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".gitconfig"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	b.key(t, "N")
	if !b.view(t).InEditMode() {
		t.Fatalf("N did not open the field: a setting that signs is no refusal (footer %q)", gitFooter(b.view(t)))
	}
	b.text(t, "unsigned")
	_, cmd := b.a.Update(testutil.Key("enter"))
	work, ok := admitted(t, b, cmd)
	if !ok {
		t.Fatalf("enter started nothing (footer %q)", gitFooter(b.view(t)))
	}
	b.a.currentView = command.ViewStatus
	settleKeys(t, b.a, work)

	if len(b.held()) != 0 {
		t.Error("the repository is still held after a signature that failed, with the view off screen")
	}
	runs := b.writes()
	if len(runs) != 1 || runs[0].State() != jobs.RunFailed {
		t.Fatalf("runs = %+v, want one failed", runs)
	}
	// what :jobs and MCP read is the registry's sentence, never a word of the signing program
	const want = "Signing failed: signing program not found — nothing was committed"
	if items := runs[0].Items; len(items) != 1 || items[0].Detail != want {
		t.Errorf("the registry says %+v, want the detail %q", items, want)
	}
	if commitsOf(b) != before {
		t.Errorf("a commit was made: %q", lastSubject(b))
	}
	if b.view(t).Running() {
		t.Error("the view still reads the write as running")
	}
	// back on screen, the next press opens the field again with the message that was typed: nothing was lost, and nothing grey
	b.a.currentView = command.ViewGit
	b.key(t, "N")
	if !b.view(t).InEditMode() {
		t.Errorf("N did not open the field again (footer %q)", gitFooter(b.view(t)))
	}
}
