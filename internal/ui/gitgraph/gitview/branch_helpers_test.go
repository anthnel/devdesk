package gitview

import (
	"reflect"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-28 (DEVDESK-930): the tests of the creation of a branch drive the form the way the router does, on real
// repositories and the real git, and read the result from the repository, the registry and the footer.
//
// What the production code must provide for these files to compile (the contract the tests hold it to):
//
//	branch_form.go
//	  Model.branchForm *branchForm       // nil while the form is closed; N opens it, esc and a started write close it
//	  branchForm.startRef string         // the FULL hash the branch will be made at, frozen when the form opens
//	  func (m Model) branchAvailability() ...   // optional: the one availability N reads (header, key, Precheck)
//	read.go
//	  reader.branchName   func(ctx context.Context, repo, name string) (bool, error)    // gitread.CheckBranchName
//	  reader.commitExists func(ctx context.Context, repo, hash string) (bool, error)    // gitread.ReadCommitExists
//	switch.go
//	  func prepareSwitch(ctx context.Context, reads reader, repo string, t switchTarget, tool gitgraph.LFSTool) (switchChecks, error)
//	  func execSwitch(ctx context.Context, repo string, reads reader, t switchTarget, set gitread.ChangedSet) (gitexec.Result, error)
//	write.go
//	  Write.Gate keymap.GitAction        // the action recheck/filesFacts read for LFS and the recursion, in place of Op when set
//	operation.go
//	  GitOpResultMsg.switched bool       // the result ends with a switch that ran: takeSwitchLeft reads it, not Op alone
//
// The form is driven only through keys, pastes and the messages the Cmds of the view return, and read through
// Render(), GetShortcuts(), status(), the footer and the repository, so what is pinned is behaviour.

// leafMsgs runs a Cmd and the Cmds it batches and returns what they answer, leaving out what would only make the
// footer forget its message (the expiry) and what keeps a text cursor blinking for ever: the cursor's own Cmds
// are recognized by the package of their code and never run.
func leafMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	if strings.Contains(runtime.FuncForPC(reflect.ValueOf(cmd).Pointer()).Name(), "bubbles/v2/cursor.") {
		return nil
	}
	msg := cmd()
	switch x := msg.(type) {
	case nil:
		return nil
	case tea.BatchMsg:
		var out []tea.Msg
		for _, c := range x {
			out = append(out, leafMsgs(c)...)
		}
		return out
	case components.ClearFooterMsg:
		return nil
	}
	if v := reflect.ValueOf(msg); v.Kind() == reflect.Slice && v.Type().Elem() == reflect.TypeFor[tea.Cmd]() {
		var out []tea.Msg // what tea.Sequence returns
		for i := range v.Len() {
			out = append(out, leafMsgs(v.Index(i).Interface().(tea.Cmd))...)
		}
		return out
	}
	if strings.HasPrefix(reflect.TypeOf(msg).String(), "cursor.") {
		return nil
	}
	return []tea.Msg{msg}
}

// flow is a view, the router's part (the rig), and what the last keys led to: the write the registry admitted,
// if one, and the answer it gave instead when it refused to admit it.
type flow struct {
	t    *testing.T
	g    *rig
	m    Model
	run  *inflight
	busy tea.Msg
	// held are the Cmds of the last keys that were not run: a test that wants an answer late runs them itself.
	held []tea.Cmd
}

func newFlow(t *testing.T, m Model) *flow { return &flow{t: t, g: newRig(t), m: m} }

// settle feeds the answers of the Cmds the view returned, and of the Cmds those answers return, until none is
// left. The start of a write is admitted by the registry of the rig.
func (f *flow) settle(cmds ...tea.Cmd) {
	f.t.Helper()
	queue := cmds
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 100 {
			f.t.Fatal("the view keeps returning commands")
		}
		c := queue[0]
		queue = queue[1:]
		for _, msg := range leafMsgs(c) {
			switch x := msg.(type) {
			case LeaveMsg:
				continue
			case jobs.StartMsg:
				f.m, f.run, f.busy = f.g.admit(f.m, func() tea.Msg { return x })
				continue
			}
			var next tea.Cmd
			f.m, next = feed(f.t, f.m, msg)
			queue = append(queue, next)
		}
	}
}

// key presses keys one after the other, settling after each.
func (f *flow) key(keys ...string) *flow {
	f.t.Helper()
	for _, k := range keys {
		var cmd tea.Cmd
		f.m, cmd = press(f.t, f.m, k)
		f.settle(cmd)
	}
	return f
}

// typ types the text and settles once at the end: the Cmds of the keystrokes are run after the last one, which is
// how a person who types faster than git answers meets the view.
func (f *flow) typ(text string) *flow {
	f.t.Helper()
	var cmds []tea.Cmd
	for _, msg := range testutil.Type(text) {
		var cmd tea.Cmd
		f.m, cmd = feed(f.t, f.m, msg)
		cmds = append(cmds, cmd)
	}
	f.settle(cmds...)
	return f
}

// typHeld is typ without running anything: the Cmds are kept in held.
func (f *flow) typHeld(text string) *flow {
	f.t.Helper()
	for _, msg := range testutil.Type(text) {
		var cmd tea.Cmd
		f.m, cmd = feed(f.t, f.m, msg)
		f.held = append(f.held, cmd)
	}
	return f
}

// pasteText delivers a paste and settles.
func (f *flow) pasteText(text string) *flow {
	f.t.Helper()
	var cmd tea.Cmd
	f.m, cmd = feed(f.t, f.m, testutil.Paste(text))
	f.settle(cmd)
	return f
}

// answers runs the held Cmds and returns what they answered, without feeding it.
func (f *flow) answers() []tea.Msg {
	f.t.Helper()
	var out []tea.Msg
	for _, c := range f.held {
		out = append(out, leafMsgs(c)...)
	}
	f.held = nil
	return out
}

// feedAll hands messages to the view and settles what it returns.
func (f *flow) feedAll(msgs ...tea.Msg) *flow {
	f.t.Helper()
	for _, msg := range msgs {
		var cmd tea.Cmd
		f.m, cmd = feed(f.t, f.m, msg)
		f.settle(cmd)
	}
	return f
}

// said is what the footer says now and at which level: the message when there is one, else the derived line.
func (f *flow) said() (string, components.Level) { return said(f.m) }

func said(m Model) (string, components.Level) {
	if text := m.footer.Text(); text != "" {
		return text, m.footer.Level()
	}
	s := m.status()
	return s.Text, s.Level
}

func (f *flow) screen() string { return stripANSI(f.m.Render()) }

// result runs the Cmd of the write the registry admitted and settles its result.
func (f *flow) result() GitOpResultMsg {
	f.t.Helper()
	if f.run == nil {
		text, _ := f.said()
		f.t.Fatalf("no write was started (footer %q)", text)
	}
	m, res := f.run.finish(f.m)
	f.m, f.run = m, nil
	return res
}

// started says a write was admitted and has not ended.
func (f *flow) started() bool { return f.run != nil }

// branchesAt puts the view on the Branches level, the cursor wherever it was.
func branchesAt(t *testing.T, m Model) Model { return onLevel(t, m, keymap.GitBranches) }

// graphRow puts the cursor of the Graph level on the commit with this subject.
func graphRow(t *testing.T, m Model, subject string) Model {
	t.Helper()
	m = onLevel(t, m, keymap.GitGraph)
	for i, row := range m.graph.Visible() {
		if row.Commit.Subject == subject {
			m.graph.SetCursor(i)
			return m
		}
	}
	t.Fatalf("no commit %q on the Graph level", subject)
	return m
}

// opensTheForm presses N on the level the model is on and returns the flow with the form open.
func opensTheForm(t *testing.T, m Model) *flow {
	t.Helper()
	f := newFlow(t, m)
	f.key("N")
	if f.m.branchForm == nil {
		text, level := f.said()
		t.Fatalf("N did not open the form (footer %q at %v)", text, level)
	}
	return f
}

// branchOf is the commit a local branch is on.
func branchOf(r *gitrepo.Repo, name string) string {
	return strings.TrimSpace(r.Git("rev-parse", "refs/heads/"+name))
}

// subjectOf is the subject of a commit.
func subjectOf(r *gitrepo.Repo, rev string) string {
	return strings.TrimSpace(r.Git("log", "-1", "--format=%s", rev))
}

// namedBranches are the local branches of the repository.
func namedBranches(r *gitrepo.Repo) string {
	return strings.TrimSpace(r.Git("for-each-ref", "--format=%(refname:short)", "refs/heads/"))
}

// curlyUnderline is the SGR of the curly underline of theme.StyleInvalidField (Rule 140).
const curlyUnderline = "4:3"

// shortOfHash is the abbreviation the view draws a commit with.
func shortOfHash(h string) string { return h[:shortHashCells] }

// createdAll presses Create (the field, then the Create button) and settles. The write, if one started, is in run.
func (f *flow) pickCreate() *flow {
	f.t.Helper()
	return f.key("enter", "enter")
}

// pickCreateAndSwitch moves to the second button and answers it.
func (f *flow) pickCreateAndSwitch() *flow {
	f.t.Helper()
	return f.key("down", "right", "enter")
}

// leaves the form without creating anything.
func (f *flow) formIsOpen() bool { return f.m.branchForm != nil }

// pressCmd presses a key and returns the Cmd without running it.
func (f *flow) pressCmd(k string) tea.Cmd {
	f.t.Helper()
	var cmd tea.Cmd
	f.m, cmd = press(f.t, f.m, k)
	return cmd
}

// hasLeave says the answers hold the router's request to leave the view.
func hasLeave(msgs []tea.Msg) bool {
	for _, m := range msgs {
		if _, ok := m.(LeaveMsg); ok {
			return true
		}
	}
	return false
}

// skipNoSentinel skips a test whose proof is a sentinel trap: the harness arms none on Windows.
func skipNoSentinel(t *testing.T) {
	t.Helper()
	skip.OnWindows(t, "no sentinel trap is armed on Windows: its scripts are POSIX shell and how each vector starts them through Git for Windows is not measured (gitrepo windowsReason)")
}
