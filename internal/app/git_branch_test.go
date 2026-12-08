package app

import (
	"reflect"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-28 (DEVDESK-930) at the router: N opens the form of a branch in the git view, the form holds the keyboard
// (a letter, ?, : and q are text, a paste reaches the field), and Create is a run of the registry from the key
// to the result.

// leaves runs a Cmd and the Cmds it batches, leaving out the Cmds of the text cursor (they blink for ever) and the
// expiry of the footer.
func leaves(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	if strings.Contains(runtime.FuncForPC(reflect.ValueOf(cmd).Pointer()).Name(), "bubbles/v2/cursor.") {
		return nil
	}
	msg := cmd()
	switch x := msg.(type) {
	case nil, components.ClearFooterMsg:
		return nil
	case tea.BatchMsg:
		var out []tea.Msg
		for _, c := range x {
			out = append(out, leaves(c)...)
		}
		return out
	}
	if strings.HasPrefix(reflect.TypeOf(msg).String(), "cursor.") {
		return nil
	}
	return []tea.Msg{msg}
}

// settleKeys feeds the answers of a Cmd to the router until none is left.
func settleKeys(t *testing.T, a *App, cmd tea.Cmd) {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 100 {
			t.Fatal("the router's messages never settled")
		}
		c := queue[0]
		queue = queue[1:]
		for _, msg := range leaves(c) {
			_, next := a.Update(msg)
			queue = append(queue, next)
		}
	}
}

func (b *writeBench) key(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		_, cmd := b.a.Update(testutil.Key(k))
		settleKeys(t, b.a, cmd)
	}
}

func (b *writeBench) text(t *testing.T, s string) {
	t.Helper()
	var cmds []tea.Cmd
	for _, msg := range testutil.Type(s) {
		_, cmd := b.a.Update(msg)
		cmds = append(cmds, cmd)
	}
	for _, c := range cmds {
		settleKeys(t, b.a, c)
	}
}

func TestNOpensTheFormAndTheFormHoldsTheKeyboardThroughTheRouter(t *testing.T) {
	b := newWriteBench(t)
	b.r.CommitFile("alpha.txt", "a\n", "add alpha")
	b.key(t, "ctrl+r")     // the view reads the commit just made
	b.key(t, "tab", "tab") // Branches
	b.key(t, "N")
	if !b.view(t).InEditMode() {
		t.Fatalf("N did not open the form (footer %q)", gitFooter(b.view(t)))
	}
	// q would quit, ? would open the help, : the palette, D and F and Z are other actions: here they are text
	b.text(t, "q?:DFZ")
	if !b.view(t).InEditMode() || !strings.Contains(ansi.Strip(b.view(t).Render()), "q?:DFZ") {
		t.Fatalf("the typed keys did not stay in the field:\n%s", ansi.Strip(b.view(t).Render()))
	}
	if b.a.currentView != command.ViewGit {
		t.Errorf("the router left the git view for %v", b.a.currentView)
	}
	// a paste reaches the field and fires no key
	b.key(t, "esc")
	b.key(t, "N")
	_, cmd := b.a.Update(testutil.Paste("feature/pasted"))
	settleKeys(t, b.a, cmd)
	if !strings.Contains(ansi.Strip(b.view(t).Render()), "feature/pasted") {
		t.Errorf("the paste did not reach the field:\n%s", ansi.Strip(b.view(t).Render()))
	}
}

func TestCreateInTheGitViewIsARunOfTheRegistryFromTheKeyToTheResult(t *testing.T) {
	b := newWriteBench(t)
	b.key(t, "tab", "tab") // Branches
	b.key(t, "N")
	if !b.view(t).InEditMode() {
		t.Fatalf("N did not open the form (footer %q)", gitFooter(b.view(t)))
	}
	b.text(t, "feature/x")
	b.key(t, "down")

	_, cmd := b.a.Update(testutil.Key("enter"))
	var work tea.Cmd
	admitted := false
	for _, msg := range leaves(cmd) {
		if start, ok := msg.(jobs.StartMsg); ok {
			admitted = true
			_, work = b.a.Update(start)
		}
	}
	if !admitted {
		t.Fatalf("Create started nothing (footer %q)", gitFooter(b.view(t)))
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].Items[0].Target != b.r.Root || runs[0].Items[0].State != jobs.ItemRunning {
		t.Fatalf("runs = %+v", runs)
	}
	if len(b.held()) != 1 {
		t.Error("the repository is not held while the branch is made")
	}
	if b.view(t).InEditMode() {
		t.Error("the form is still open while the write runs")
	}
	settleKeys(t, b.a, work)

	if !branchExists(b.r, "feature/x") || strings.TrimSpace(b.r.Git("rev-parse", "feature/x")) != b.r.Head() {
		t.Error("the branch is not on HEAD")
	}
	if runs := b.writes(); len(runs) != 1 || runs[0].State() != jobs.RunDone {
		t.Errorf("runs = %+v, want one done", runs)
	}
	if len(b.held()) != 0 || b.view(t).Running() {
		t.Error("the repository or the place is still held after the result")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "Created feature/x at ") {
		t.Errorf("footer = %q", got)
	}
}

// While ws syncs the repository N is refused with the registry's sentence and no form opens.
func TestNIsRefusedWhileWsSyncsTheRepository(t *testing.T) {
	b := newWriteBench(t)
	b.a.jobs.Start(jobs.NewImmediateRun(jobs.KindSync, command.ViewWorkspaces, b.a.currentContext, "x", b.r.Root))
	b.a.broadcastJobs()
	// a running run keeps the router's animation chain going, so the keys are fed without waiting for it to settle
	for _, k := range []string{"tab", "tab", "N"} {
		b.a.Update(testutil.Key(k))
	}
	if b.view(t).InEditMode() {
		t.Error("a form opened over an operation that holds the repository")
	}
	if got := gitFooter(b.view(t)); !strings.Contains(got, "An operation is already running on this repository") {
		t.Errorf("footer = %q", got)
	}
}
