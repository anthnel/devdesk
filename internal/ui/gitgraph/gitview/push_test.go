package gitview

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-24a: Z in the view, the push of the current branch to its upstream, fast-forward only, on real
// repositories and the real git. The remote is a bare repository served over smart HTTP (the view
// refuses an address that is a folder of this machine), the key is pressed in the view, the router's
// part is the rig's, and what is asserted is read from the repositories, the registry and the footer.

// httpWorld is a working copy whose branch main tracks origin, a bare repository served over HTTP.
func httpWorld(t *testing.T) (work, remote *gitrepo.Repo) {
	t.Helper()
	writable(t)
	work = gitrepo.WithRemotes(t)
	remote = work.Remotes["origin"]
	work.SetConfig("remote.origin.url", gitrepo.HTTPRemote(t, remote))
	return work, remote
}

// remoteRefs is what the remote holds: every reference with its object.
func remoteRefs(r *gitrepo.Repo) []string {
	return strings.Split(strings.TrimSpace(r.Git("for-each-ref", "--format=%(refname) %(objectname)")), "\n")
}

// commitsAhead puts n commits on the working copy's current branch.
func commitsAhead(work *gitrepo.Repo, n int) {
	for i := range n {
		work.CommitFile(fmt.Sprintf("local%d.txt", i), "x\n", fmt.Sprintf("local %d", i))
	}
}

// pressZSettled presses Z and, when the key started the read of how the repository uses Git LFS, runs it and
// hands the view its answer: what the key does once the read is in, with the rest of what it returned.
func pressZSettled(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	m, cmd := press(t, m, "Z")
	var rest tea.Cmd
	for _, msg := range msgsOf(cmd) {
		if _, ok := msg.(pushLFSReadMsg); ok {
			m, rest = feed(t, m, msg)
		}
	}
	return m, rest
}

// pushed is pressed Z and then Push: the key opens the confirmation, left moves to Push, enter picks it,
// and the router admits the run the pick asked for. The confirmation is returned too.
type pushed struct {
	m     Model
	f     *inflight
	busy  tea.Msg
	g     *rig
	modal string // the confirmation as it was drawn
	after string // the footer right after the pick
}

func pressZ(t *testing.T, m Model) pushed { return pressZThen(t, m, nil) }

// pressZThen is pressZ with a change made to the repository or its configuration between the confirmation
// opening and the pick: what the view displayed is then not what the Cmd reads.
func pressZThen(t *testing.T, m Model, between func()) pushed {
	t.Helper()
	g := newRig(t)
	m, _ = pressZSettled(t, m)
	p := pushed{g: g}
	if m.push == nil {
		p.m, p.after = m, footerNow(m)
		return p
	}
	p.modal = stripANSI(screen(m))
	if between != nil {
		between()
	}
	m, _ = press(t, m, "left")
	m, cmd := press(t, m, "enter")
	var next tea.Cmd
	for _, msg := range msgsOf(cmd) {
		m, next = feed(t, m, msg)
	}
	p.m, p.f, p.busy = g.admit(m, next)
	p.after = footerNow(p.m)
	return p
}

func (p pushed) finish(t *testing.T) (Model, GitOpResultMsg) {
	t.Helper()
	if p.f == nil {
		t.Fatalf("Z started nothing (footer %q)", p.after)
	}
	return p.f.finish(p.m)
}

// asserts that Z started nothing and said sentence at level.
func (p pushed) refused(t *testing.T, sentence string, level components.Level) {
	t.Helper()
	if p.f != nil || p.busy != nil {
		t.Fatalf("Z started a write: footer %q", p.after)
	}
	if !strings.HasPrefix(p.after, sentence) || p.m.footer.Level() != level {
		t.Errorf("footer = %q at %v, want %q at %v", p.after, p.m.footer.Level(), sentence, level)
	}
	if runs := p.g.reg.Snapshot(); len(runs) != 0 {
		t.Errorf("a run was registered for a refused key: %+v", runs)
	}
}

// The branch is ahead: Z asks first, then pushes the one branch and says how many commits.
func TestZPushesOnlyTheCurrentBranch(t *testing.T) {
	work, remote := httpWorld(t)
	// everything a plain `git push` of this repository could send besides the branch: another branch,
	// an annotated tag on a pushed commit, the configuration that asks for tags, for every branch, for a
	// mirror of the namespace, for the submodules and for a signature, and a push option
	work.Git("branch", "other")
	commitsAhead(work, 2)
	work.Git("tag", "-a", "-m", "release", "v1")
	work.SetConfig("push.followTags", "true")
	work.SetConfig("push.default", "matching")
	work.SetConfig("push.recurseSubmodules", "on-demand")
	work.SetConfig("push.gpgSign", "true")
	work.SetConfig("push.pushOption", "merge_request.create")
	work.SetConfig("remote.origin.push", "+refs/heads/*:refs/heads/*")
	before := remoteRefs(remote)
	m := openedWritable(t, work.Root)

	p := pressZ(t, m)
	if p.f == nil {
		t.Fatalf("Z started nothing: %q", p.after)
	}
	for _, want := range []string{"Push 2 commits to origin/main?", "Last: local 1", "Only main is sent: never forced, no tag."} {
		if !strings.Contains(p.modal, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, p.modal)
		}
	}
	if p.m.status().Text != "Pushing to origin..." {
		t.Errorf("while it runs the footer says %q", p.m.status().Text)
	}
	_, res := p.finish(t)

	if res.Outcome != OutcomeDone || p.g.footer != "Pushed 2 commits to origin/main" || p.g.level != components.LevelInfo {
		t.Fatalf("outcome %v, footer %q at %v (%q, %q)", res.Outcome, p.g.footer, p.g.level, res.Detail, res.Refusal.Text)
	}
	after := remoteRefs(remote)
	moved := slices.DeleteFunc(slices.Clone(after), func(l string) bool { return slices.Contains(before, l) })
	if len(after) != len(before) || len(moved) != 1 || !strings.HasPrefix(moved[0], "refs/heads/main ") {
		t.Errorf("the remote's references\n before %v\n after  %v\nonly main may have moved", before, after)
	}
	if got, want := strings.Fields(moved[0])[1], work.Head(); got != want {
		t.Errorf("the remote's main is %s, want %s", got, want)
	}
	if got := work.Try("rev-parse", "origin/main").Stdout; strings.TrimSpace(got) != work.Head() {
		t.Errorf("the remote-tracking branch is %q, want the pushed commit", got)
	}
}

// Z asks first: the confirmation names the commits, the destination and the last subject, Cancel has the
// focus, and Z then enter sends nothing.
func TestZAsksBeforeItSendsAnything(t *testing.T) {
	work, remote := httpWorld(t)
	commitsAhead(work, 1)
	before := remoteRefs(remote)
	m := openedWritable(t, work.Root)

	m, cmd := pressZSettled(t, m)
	if m.push == nil || cmd != nil {
		t.Fatalf("Z did not open the confirmation (cmd %v)", cmd)
	}
	if got, want := m.push.modal.Focus(), len(m.push.modal.Choices()); got != want {
		t.Errorf("the focus is on button %d, want Cancel (%d)", got, want)
	}
	if !m.InEditMode() {
		t.Error("the confirmation does not hold the keyboard")
	}
	if keys := testutil.ShortcutKeys(m.GetShortcuts()); !slices.Equal(keys, []string{"←→", "enter", "esc"}) {
		t.Errorf("the header while the confirmation is open: %v", keys)
	}
	if !strings.Contains(stripANSI(screen(m)), "Push 1 commit to origin/main?") {
		t.Errorf("the title does not name the commit:\n%s", stripANSI(screen(m)))
	}
	// enter on Cancel answers Cancel
	m, cmd = press(t, m, "enter")
	for _, msg := range msgsOf(cmd) {
		m, cmd = feed(t, m, msg)
	}
	if m.push != nil || m.Running() || cmd != nil {
		t.Errorf("enter on Cancel left the confirmation open or started something (running %v)", m.Running())
	}
	if !slices.Equal(before, remoteRefs(remote)) {
		t.Error("the remote changed")
	}
}

// A subject is a repository's text: nothing a terminal would act on reaches the confirmation, and the
// stale answer of a confirmation that was closed does nothing.
func TestTheConfirmationDrawsAHostileSubjectAsText(t *testing.T) {
	work, _ := httpWorld(t)
	work.CommitFile("x.txt", "x\n", "\x1b]0;pwned\x07fix \u202ethe thing")
	m := openedWritable(t, work.Root)
	m, _ = pressZSettled(t, m)
	if m.push == nil {
		t.Fatalf("no confirmation: %q", footerNow(m))
	}
	shown := m.push.modal.View()
	if strings.ContainsAny(shown, "\x07\u202e") || strings.Contains(shown, "\x1b]") {
		t.Errorf("the confirmation holds what a terminal acts on: %q", shown)
	}
	gen := m.push.target.gen
	m, cmd := press(t, m, "esc")
	for _, msg := range msgsOf(cmd) {
		m, _ = feed(t, m, msg)
	}
	if m.push != nil {
		t.Fatal("esc did not close the confirmation")
	}
	for _, msg := range []tea.Msg{pushPickedMsg{gen: gen, label: pushLabel}, pushCancelledMsg{gen: gen}} {
		var cmd tea.Cmd
		m, cmd = feed(t, m, msg)
		if cmd != nil || m.Running() || m.push != nil {
			t.Errorf("the answer %T of a closed confirmation did something", msg)
		}
	}
	// and one of another opening, while this one is open
	m, _ = pressZSettled(t, m)
	m, cmd = feed(t, m, pushPickedMsg{gen: m.push.target.gen + 1000, label: pushLabel})
	if cmd != nil || m.Running() || m.push == nil {
		t.Error("the answer of another opening was acted on")
	}
}

// What changed between the key and the pick is not what the confirmation named: nothing is sent.
func TestAPickAfterTheRepositoryMovedSendsNothing(t *testing.T) {
	work, remote := httpWorld(t)
	commitsAhead(work, 1)
	before := remoteRefs(remote)
	m := openedWritable(t, work.Root)
	m, _ = pressZSettled(t, m)
	// the display changes under the open confirmation: a new commit was read
	work.CommitFile("more.txt", "m\n", "committed in a terminal")
	m = drive(t, m, m.startReread(RereadEverything))
	m, _ = press(t, m, "left")
	m, cmd := press(t, m, "enter")
	for _, msg := range msgsOf(cmd) {
		m, cmd = feed(t, m, msg)
	}
	if m.Running() || footerNow(m) != gitgraph.ReasonRepositoryChanged.Text {
		t.Errorf("footer %q, running %v", footerNow(m), m.Running())
	}
	m = drive(t, m, cmd)
	if !slices.Equal(before, remoteRefs(remote)) {
		t.Error("the remote changed")
	}
}

// The greyed Z and its reason, from what the view displays and before any process: no upstream, a branch the
// upstream of which is gone, a detached HEAD, nothing to send, a diverged branch (said as it is: F refuses it
// too, so it is not advised), another push remote.
func TestZIsGreyedWithTheReasonOfTheStateOfTheBranch(t *testing.T) {
	writable(t)
	t.Run("no upstream", func(t *testing.T) {
		m := openedWritable(t, newRepo(t).Root)
		greyedZ(t, m, "No upstream for main: creating one is not supported yet")
	})
	t.Run("an upstream that is gone", func(t *testing.T) {
		work := gitrepo.WithRemotes(t)
		work.Remotes["origin"].Git("update-ref", "-d", "refs/heads/main")
		work.Git("fetch", "--prune", "origin")
		greyedZ(t, openedWritable(t, work.Root), "origin/main no longer exists: creating it is not supported yet")
	})
	t.Run("a detached HEAD", func(t *testing.T) {
		work := gitrepo.WithRemotes(t)
		work.Git("checkout", "--detach")
		greyedZ(t, openedWritable(t, work.Root), gitgraph.ReasonHeadDetached.Text)
	})
	t.Run("nothing to send", func(t *testing.T) {
		greyedZ(t, openedWritable(t, gitrepo.WithRemotes(t).Root), "Nothing to push: main has no commit origin/main lacks")
	})
	t.Run("a diverged branch", func(t *testing.T) {
		work := gitrepo.WithRemotes(t)
		other := work.Remotes["origin"].Clone("other")
		other.CommitFile("theirs.txt", "t\n", "theirs")
		other.Git("push", "origin", "main")
		commitsAhead(work, 1)
		work.Git("fetch", "origin")
		before := remoteRefs(work.Remotes["origin"])
		m := openedWritable(t, work.Root)
		greyedZ(t, m, "main has diverged from origin/main: nothing was pushed — merge or rebase it in a terminal")
		if strings.Contains(m.availability().Publish.Reason, "press F") {
			t.Error("the divergence advises F, which refuses a diverged branch")
		}
		if !slices.Equal(before, remoteRefs(work.Remotes["origin"])) {
			t.Error("the remote changed")
		}
	})
	t.Run("another remote to push to", func(t *testing.T) {
		work := gitrepo.WithRemotes(t)
		commitsAhead(work, 1)
		work.SetConfig("remote.pushDefault", "second")
		greyedZ(t, openedWritable(t, work.Root), "main pushes to second, not to origin: push it in a terminal")
		work.UnsetConfig("remote.pushDefault")
		work.SetConfig("branch.main.pushRemote", "second")
		greyedZ(t, openedWritable(t, work.Root), "main pushes to second, not to origin: push it in a terminal")
	})
}

// greyedZ checks Z is greyed in the header with the sentence, that pressing it says the sentence at Warn
// and opens nothing: the header and the key read one availability (Rule 130).
func greyedZ(t *testing.T, m Model, sentence string) {
	t.Helper()
	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Publish) {
		t.Errorf("Z is lit although it is refused with %q", sentence)
	}
	if got := m.availability().Publish.Reason; got != sentence {
		t.Errorf("the header says %q, want %q", got, sentence)
	}
	p := pressZ(t, m)
	p.refused(t, sentence, components.LevelWarning)
	if p.m.push != nil {
		t.Error("a greyed Z opened the confirmation")
	}
}

// The upstream of a branch is read from the references, and a repository can make that an alias of a local
// branch: a fetch refspec that writes another local branch makes git update that branch after a push.
// Z is greyed, and nothing local moves.
func TestZIsGreyedWhenThePushWouldUpdateALocalBranch(t *testing.T) {
	work, remote := httpWorld(t)
	work.Git("branch", "feature")
	commitsAhead(work, 1)
	// the hostile refspec first: git then names refs/heads/feature as the upstream of main
	work.UnsetConfig("remote.origin.fetch")
	work.AddConfig("remote.origin.fetch", "+refs/heads/main:refs/heads/feature")
	work.AddConfig("remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	feature := work.Git("rev-parse", "feature")
	before := remoteRefs(remote)
	m := openedWritable(t, work.Root)
	greyedZ(t, m, "The upstream cannot be pushed to: it is not tracked under its remote's own name")
	if work.Git("rev-parse", "feature") != feature || !slices.Equal(before, remoteRefs(remote)) {
		t.Error("something moved")
	}
}

// A remote that is a folder on this machine is refused (the repository it names would run its own hooks
// here, which nothing of the executor reaches), and the raw push is the control that says they do.
func TestZRefusesARemoteThatIsAFolderOfThisMachine(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	control := gitrepo.NewSentinel(t)
	rawWork := gitrepo.WithRemotes(t)
	rawWork.Remotes["origin"].WriteHook("post-receive", control.ScriptText())
	commitsAhead(rawWork, 1)
	rawWork.Git("push", "origin", "main")
	control.SentinelExists(t)

	hook := gitrepo.NewSentinel(t)
	work := gitrepo.WithRemotes(t)
	remote := work.Remotes["origin"]
	remote.WriteHook("post-receive", hook.ScriptText())
	commitsAhead(work, 1)
	before := remoteRefs(remote)
	m := openedWritable(t, work.Root)

	p := pressZ(t, m)
	_, res := p.finish(t)
	if res.Outcome != OutcomeRefused || p.g.footer != "The upstream cannot be pushed to: its remote is a folder on this machine" ||
		p.g.level != components.LevelWarning {
		t.Fatalf("outcome %v, footer %q at %v", res.Outcome, p.g.footer, p.g.level)
	}
	hook.NoSentinel(t)
	if !slices.Equal(before, remoteRefs(remote)) {
		t.Error("the remote changed")
	}
	if got := jobs.HeldOn(p.g.reg.Snapshot(), work.Root); len(got) != 0 {
		t.Errorf("the repository is still held: %+v", got)
	}
}

// The remote has commits the branch lacks that the view had not seen: the server's refusal is its own
// sentence, nothing was pushed, and F is what is advised.
func TestZSaysWhenTheRemoteHasCommitsTheBranchLacks(t *testing.T) {
	work, remote := httpWorld(t)
	commitsAhead(work, 1)
	m := openedWritable(t, work.Root)
	other := remote.Clone("other")
	other.CommitFile("theirs.txt", "t\n", "theirs")
	other.Git("push", "origin", "main")
	before := remoteRefs(remote)

	p := pressZ(t, m)
	done, res := p.finish(t)
	if res.Outcome != OutcomeFailed || p.g.footer != "origin/main has commits main lacks: nothing was pushed — press F first" || p.g.level != components.LevelWarning {
		t.Fatalf("outcome %v, footer %q at %v (%q)", res.Outcome, p.g.footer, p.g.level, res.LogText())
	}
	if !slices.Equal(before, remoteRefs(remote)) {
		t.Error("the remote changed")
	}
	if got := jobs.HeldOn(p.g.reg.Snapshot(), work.Root); len(got) != 0 || done.Running() {
		t.Error("the repository or the place is still held")
	}
}

// A server that refuses the update (a hook, a protected branch) is said as its own refusal, with the
// server's words behind a phrase that says they are its own, and the remote is as it was.
func TestZSaysWhatTheServerRefusedAndNothingWasPushed(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	work, remote := httpWorld(t)
	remote.WriteHook("pre-receive", "#!/bin/sh\necho 'protected \x1b[31mbranch' >&2\nexit 1\n")
	commitsAhead(work, 1)
	before := remoteRefs(remote)
	m := openedWritable(t, work.Root)

	p := pressZ(t, m)
	_, res := p.finish(t)
	want := "The remote refused the push, nothing was pushed: the server said: pre-receive hook declined"
	if res.Outcome != OutcomeFailed || p.g.footer != want || p.g.level != components.LevelError {
		t.Fatalf("outcome %v, footer %q at %v", res.Outcome, p.g.footer, p.g.level)
	}
	if strings.Contains(res.Output, "\x1b") {
		t.Errorf("the output holds an escape sequence: %q", res.Output)
	}
	if !slices.Equal(before, remoteRefs(remote)) {
		t.Error("the remote changed")
	}
}

// A repository that routes files to Git LFS: the key is lit while nothing has read how the repository uses
// LFS, and pressing it starts ONE read (in a Cmd), then posts the registry's refusal at Error, with no
// confirmation, no run and nothing sent; the key is greyed from then on.
func TestZIsRefusedInAGitLFSRepository(t *testing.T) {
	work, remote := httpWorld(t)
	work.CommitFile(".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n", "route .bin to lfs")
	work.CommitFile("big.bin", "pointer-or-not\n", "a tracked path of lfs")
	before := remoteRefs(remote)
	m := openedWritable(t, work.Root)

	// not known yet: the key is lit, and the press reads it
	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Publish) {
		t.Fatalf("Z is greyed before anything read how the repository uses LFS: %q", m.availability().Publish.Reason)
	}
	read, cmd := press(t, m, "Z")
	if read.lfsRead == nil || cmd == nil || read.push != nil {
		t.Fatalf("Z did not start the read (read %v, cmd %v, confirmation %v)", read.lfsRead != nil, cmd != nil, read.push != nil)
	}
	if got := read.status(); got.Text != noteCheckingLFS || !got.Activity {
		t.Errorf("while it reads the footer says %+v", got)
	}
	// a second press while it runs starts nothing
	if again, c := press(t, read, "Z"); c != nil || again.lfsRead != read.lfsRead {
		t.Error("a second Z started a second read")
	}

	p := pressZ(t, m)
	p.refused(t, gitgraph.ReasonPushLFS.Text, components.LevelError)
	if p.m.push != nil || p.m.lfsRead != nil {
		t.Error("the refusal left a confirmation or a read behind")
	}
	if !slices.Equal(before, remoteRefs(remote)) {
		t.Error("the remote changed")
	}
	// the read was kept: greyed from now on, with the same sentence
	greyedByLFS(t, p.m, gitgraph.ReasonPushLFS)
}

// greyedByLFS checks Z is greyed in the header with the refusal's sentence, and that pressing it says the
// sentence at Error (the level of the registry, not the Warn of a greyed key), opens no confirmation and
// registers no run.
func greyedByLFS(t *testing.T, m Model, want gitgraph.Refusal) {
	t.Helper()
	if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Publish) {
		t.Errorf("Z is lit although the repository is known to use LFS")
	}
	if got := m.availability().Publish.Reason; got != want.Text {
		t.Errorf("the header says %q, want %q", got, want.Text)
	}
	p := pressZ(t, m)
	p.refused(t, want.Text, components.LevelError)
	if p.m.push != nil {
		t.Error("a greyed Z opened the confirmation")
	}
}

// An F that a repository's LFS refuses (the driver is declared and no git-lfs is there) read how it uses LFS and
// nothing was written, so the view keeps it: Z is greyed after it without a read of its own. An F that
// was made does not teach: the fast-forward may have changed what the attributes say.
func TestZIsGreyedOnceARefusedFetchHasReadThatTheRepositoryUsesLFS(t *testing.T) {
	work, remote := httpWorld(t)
	work.CommitFile(".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n", "route .bin to lfs")
	work.CommitFile("big.bin", "pointer-or-not\n", "a tracked path of lfs")
	before := remoteRefs(remote)
	m := openedWritable(t, work.Root)
	userFile(t, userDeclaresTheLFS)
	m = withTools(t, m, &scan.Report{GitAvailable: true, GitLFSAvailable: false})

	m, res := pressF(t, m).finish(t)
	if res.Outcome != OutcomeRefused || res.LFS == nil || !res.LFS.InUse() {
		t.Fatalf("outcome %v, LFS %+v: the check of F should have refused and told the view", res.Outcome, res.LFS)
	}
	greyedByLFS(t, m, gitgraph.ReasonPushLFS)
	if !slices.Equal(before, remoteRefs(remote)) {
		t.Error("the remote changed")
	}
}

// What a check read BEFORE a write that was made is not kept: an F that fast-forwarded may have brought or
// removed the paths routed to LFS, and a Z greyed on the old answer would be greyed wrongly.
func TestWhatAWriteThatWasMadeReadOfLFSIsNotKept(t *testing.T) {
	use := &gitread.LFSUse{Files: 2, Complete: true}
	for name, tc := range map[string]struct {
		msg  GitOpResultMsg
		want bool
	}{
		"a fetch that was made":      {GitOpResultMsg{Op: keymap.ActFetch, Outcome: OutcomeDone, LFS: use}, false},
		"a fetch that failed":        {GitOpResultMsg{Op: keymap.ActFetch, Outcome: OutcomeFailed, LFS: use}, false},
		"a fetch that was refused":   {GitOpResultMsg{Op: keymap.ActFetch, Outcome: OutcomeRefused, LFS: use}, true},
		"a push that was made":       {GitOpResultMsg{Op: keymap.ActPublish, Outcome: OutcomeDone, LFS: use}, true},
		"a push that was refused":    {GitOpResultMsg{Op: keymap.ActPublish, Outcome: OutcomeRefused, LFS: use}, true},
		"a write that converts none": {GitOpResultMsg{Op: keymap.ActCommit, Outcome: OutcomeDone, LFS: use}, true},
	} {
		t.Run(name, func(t *testing.T) {
			if got := teachesLFS(tc.msg); got != tc.want {
				t.Errorf("teachesLFS = %v, want %v", got, tc.want)
			}
		})
	}
}

// What the view knows of LFS goes with the next full read of the repository, so a `.gitattributes` changed in
// a terminal is read again; the check before the push is the safety net in the meantime and after.
func TestTheKnowledgeOfLFSGoesWithTheNextFullRead(t *testing.T) {
	work, _ := httpWorld(t)
	work.CommitFile(".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n", "route .bin to lfs")
	work.CommitFile("big.bin", "x\n", "a tracked path of lfs")
	m := openedWritable(t, work.Root)
	m = pressZ(t, m).m
	greyedByLFS(t, m, gitgraph.ReasonPushLFS)

	work.Git("rm", "--quiet", "--cached", "big.bin") // staged in a terminal: no path of LFS is tracked any more
	m = pressed(t, m, "ctrl+r")
	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Publish) {
		t.Errorf("Z is still greyed after ctrl+r: %q", m.availability().Publish.Reason)
	}
}

// The press read that the repository does not use LFS and opened the confirmation, and it does by the time of
// the pick (an attribute added outside DevDesk's sight): the check before the push refuses the same, and the
// remote receives nothing.
func TestAPushIsRefusedWhenTheRepositoryTurnedUpToUseLFSAfterTheViewReadIt(t *testing.T) {
	work, remote := httpWorld(t)
	work.CommitFile("big.bin", "x\n", "a tracked path")
	commitsAhead(work, 1)
	before := remoteRefs(remote)
	m := openedWritable(t, work.Root)

	p := pressZThen(t, m, func() {
		// an attribute of the repository's own, outside the work tree: it changes neither HEAD nor the status
		info := filepath.Join(work.Root, ".git", "info")
		if err := os.MkdirAll(info, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(info, "attributes"), []byte("*.bin filter=lfs\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	m, res := p.finish(t)
	if res.Outcome != OutcomeRefused || p.g.footer != gitgraph.ReasonPushLFS.Text || p.g.level != components.LevelError {
		t.Fatalf("outcome %v, footer %q at %v", res.Outcome, p.g.footer, p.g.level)
	}
	if !slices.Equal(before, remoteRefs(remote)) {
		t.Error("the remote changed")
	}
	greyedByLFS(t, m, gitgraph.ReasonPushLFS)
}

// A repository too large to examine is greyed with its own sentence once the view knows it, and says nothing
// of LFS being used; a repository known not to use LFS leaves the key alone.
func TestWhatIsKnownOfLFSDecidesTheGreyOfZ(t *testing.T) {
	for name, tc := range map[string]struct {
		known bool
		use   gitread.LFSUse
		want  gitgraph.Refusal
		grey  bool
	}{
		"not read yet":          {false, gitread.LFSUse{Files: 3, Complete: true}, gitgraph.Refusal{}, false},
		"files routed to LFS":   {true, gitread.LFSUse{Files: 3, Complete: true}, gitgraph.ReasonPushLFS, true},
		"too many files":        {true, gitread.LFSUse{Complete: false}, gitgraph.ReasonPushLFSUnchecked, true},
		"some routed, not all":  {true, gitread.LFSUse{Files: 1, Complete: false}, gitgraph.ReasonPushLFS, true},
		"read and not used":     {true, gitread.LFSUse{Complete: true}, gitgraph.Refusal{}, false},
		"filter alone, no path": {true, gitread.LFSUse{Complete: true, Filter: true}, gitgraph.Refusal{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			var m Model
			m.lfs = lfsKnowledge{known: tc.known, use: tc.use}
			got, ok := m.pushLFSRefusal()
			if ok != tc.grey || got != tc.want {
				t.Errorf("pushLFSRefusal = %+v, %v; want %+v, %v", got, ok, tc.want, tc.grey)
			}
		})
	}
}

// The hooks of a push the repository has are said in the confirmation, one line each, and none runs: the
// push goes through with the hook's sentinel silent, where the raw command starts it (the control).
func TestTheConfirmationSaysTheHooksOfThePushDoNotRun(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	const prePush = "This repository's pre-push hook does not run from DevDesk"
	const refTx = "This repository's reference-transaction hook does not run from DevDesk"
	for name, tc := range map[string]struct {
		hooks []string
		say   []string
	}{
		"pre-push":                     {[]string{"pre-push"}, []string{prePush}},
		"reference-transaction":        {[]string{"reference-transaction"}, []string{refTx}},
		"both":                         {[]string{"pre-push", "reference-transaction"}, []string{prePush, refTx}},
		"none":                         {nil, nil},
		"a hook a push does not start": {[]string{"post-commit"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			control := gitrepo.NewSentinel(t)
			rawWork, _ := httpWorld(t)
			commitsAhead(rawWork, 1)
			for _, h := range tc.hooks {
				rawWork.WriteHook(h, control.ScriptText())
			}
			rawWork.Git("push", "origin", "refs/heads/main:refs/heads/main")
			if len(tc.hooks) > 0 && tc.hooks[0] != "post-commit" {
				control.SentinelExists(t)
			}

			prog := gitrepo.NewSentinel(t)
			work, remote := httpWorld(t)
			commitsAhead(work, 1)
			for _, h := range tc.hooks {
				work.WriteHook(h, prog.ScriptText())
			}
			p := pressZ(t, openedWritable(t, work.Root))
			if p.f == nil {
				t.Fatalf("Z started nothing: %q", p.after)
			}
			for _, line := range []string{prePush, refTx} {
				if got, want := strings.Contains(p.modal, line), slices.Contains(tc.say, line); got != want {
					t.Errorf("the confirmation says %q: %v, want %v:\n%s", line, got, want, p.modal)
				}
			}
			if _, res := p.finish(t); res.Outcome != OutcomeDone {
				t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, p.g.footer, res.LogText())
			}
			prog.NoSentinel(t)
			if got := strings.TrimSpace(remote.Git("rev-parse", "refs/heads/main")); got != work.Head() {
				t.Errorf("the remote's main is %s, want %s", got, work.Head())
			}
		})
	}
}

// The hooks git LFS installs (`git lfs install`) are in the repository and no file is routed to LFS: the
// push is the one of GG-24a, with the hook neutralised, and says so.
func TestAPushWithTheHookOfGitLFSAndNoLFSFileFollowsGG24a(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	const lfsBody = "command -v git-lfs >/dev/null 2>&1 || { echo >&2 'This repository is configured for Git LFS but git-lfs was not found on your path.'; exit 2; }\n" +
		"git lfs pre-push \"$@\"\n"
	hook := func(s *gitrepo.Sentinel) string { return strings.TrimSuffix(s.ScriptText(), "exit 0\n") + lfsBody }

	control := gitrepo.NewSentinel(t)
	rawWork, _ := httpWorld(t)
	commitsAhead(rawWork, 1)
	rawWork.WriteHook("pre-push", hook(control))
	rawWork.Try("push", "origin", "refs/heads/main:refs/heads/main") // may fail for want of git-lfs: it started the hook
	control.SentinelExists(t)

	prog := gitrepo.NewSentinel(t)
	work, remote := httpWorld(t)
	commitsAhead(work, 1)
	work.WriteHook("pre-push", hook(prog))
	m := openedWritable(t, work.Root)
	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Publish) {
		t.Fatalf("Z is greyed by a hook alone: %q", m.availability().Publish.Reason)
	}
	p := pressZ(t, m)
	if p.f == nil {
		t.Fatalf("Z started nothing: %q", p.after)
	}
	if !strings.Contains(p.modal, "This repository's pre-push hook does not run from DevDesk") {
		t.Errorf("the confirmation does not say the hook does not run:\n%s", p.modal)
	}
	_, res := p.finish(t)
	if res.Outcome != OutcomeDone || p.g.footer != "Pushed 1 commit to origin/main" {
		t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, p.g.footer, res.LogText())
	}
	prog.NoSentinel(t)
	if got := strings.TrimSpace(remote.Git("rev-parse", "refs/heads/main")); got != work.Head() {
		t.Errorf("the remote's main is %s, want %s", got, work.Head())
	}
}

// No hook of the repository runs in a push (pre-push and reference-transaction), with the raw command as
// the control that says they would.
func TestZRunsNoHookOfTheRepository(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	for _, hook := range []string{"pre-push", "reference-transaction"} {
		t.Run(hook, func(t *testing.T) {
			control := gitrepo.NewSentinel(t)
			rawWork, _ := httpWorld(t)
			commitsAhead(rawWork, 1)
			rawWork.WriteHook(hook, control.ScriptText())
			rawWork.Git("push", "origin", "refs/heads/main:refs/heads/main")
			control.SentinelExists(t)

			prog := gitrepo.NewSentinel(t)
			work, _ := httpWorld(t)
			commitsAhead(work, 1)
			work.WriteHook(hook, prog.ScriptText())
			m := openedWritable(t, work.Root)

			p := pressZ(t, m)
			_, res := p.finish(t)
			if res.Outcome != OutcomeDone {
				t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, p.g.footer, res.LogText())
			}
			prog.NoSentinel(t)
		})
	}
}

// A failure of the network says whether anything was sent, in the registry's words.
func TestZNamesANetworkFailureAndSaysWhatWasSent(t *testing.T) {
	writable(t)
	noProxy(t)
	for name, tc := range map[string]struct {
		url  string
		want string
	}{
		"nothing listens": {fmt.Sprintf("http://127.0.0.1:%d/repo.git", closedPort(t)), "Nothing was pushed — Cannot reach origin: could not connect"},
		"a login":         {answering(t, http.StatusUnauthorized, `Basic realm="x"`), "Nothing was pushed — Authentication needs interaction: run git push in a terminal once"},
	} {
		t.Run(name, func(t *testing.T) {
			work := gitrepo.WithRemotes(t)
			work.SetConfig("remote.origin.url", tc.url)
			commitsAhead(work, 1)
			m := openedWritable(t, work.Root)
			p := pressZ(t, m)
			_, res := p.finish(t)
			if res.Outcome != OutcomeFailed || p.g.footer != tc.want || p.g.level != components.LevelError {
				t.Errorf("outcome %v, footer %q at %v, want %q", res.Outcome, p.g.footer, p.g.level, tc.want)
			}
		})
	}
}

// esc during a push that git has started: it is cancelled, and the sentence says the remote may have taken
// the branch (never "Done", never a plain "Cancelled").
func TestEscDuringAPushSaysItMayHaveReachedTheRemote(t *testing.T) {
	writable(t)
	srv := newStallServer(t)
	work := gitrepo.WithRemotes(t)
	work.SetConfig("remote.origin.url", srv.url())
	commitsAhead(work, 1)
	m := openedWritable(t, work.Root)
	p := pressZ(t, m)
	if p.f == nil {
		t.Fatalf("Z started nothing: %q", p.after)
	}
	done := make(chan GitOpResultMsg, 1)
	go func() { done <- p.f.work().(GitOpResultMsg) }()
	srv.waitForConnection(t)

	m, _ = press(t, p.m, "esc")
	res := <-done
	m = p.g.settle(m, res)
	if res.Outcome != OutcomeCancelled || p.g.footer != "Cancelled — it may have reached the remote: press F to check" {
		t.Errorf("outcome %v, footer %q", res.Outcome, p.g.footer)
	}
	srv.assertClosed(t)
	if m.Running() || len(jobs.HeldOn(p.g.reg.Snapshot(), work.Root)) != 0 {
		t.Error("the place or the repository is still held")
	}
}

// A credential in the address of the remote is in no surface a failure of Z reaches: the footer, the
// detail, the output, the log text, the registry, the screen and the log.
func TestACredentialInTheAddressOfAPushIsInNoSurface(t *testing.T) {
	writable(t)
	noProxy(t)
	logs := canary.CaptureLog(t, "log")
	url := fmt.Sprintf("http://user:%s@127.0.0.1:%d/repo.git", canary.Value, closedPort(t))
	work := gitrepo.WithRemotes(t)
	work.SetConfig("remote.origin.url", url)
	commitsAhead(work, 1)
	m := openedWritable(t, work.Root)
	canary.AssertPresent(t, canary.Static("the remote URL", url))

	p := pressZ(t, m)
	done, res := p.finish(t)
	if res.Outcome != OutcomeFailed {
		t.Fatalf("outcome %v, footer %q", res.Outcome, p.g.footer)
	}
	surfaces := canary.Surfaces{logs,
		canary.Static("modal", p.modal),
		canary.Static("footer", p.g.footer),
		canary.Static("detail", res.Detail),
		canary.Static("refusal", res.Refusal.Text),
		canary.Static("output", res.Output),
		canary.Static("log text", res.LogText()),
		canary.Static("registry detail", res.Transition().Detail),
		canary.Static("screen", screen(done)),
	}
	surfaces.AssertAbsent(t)
}

// What the Cmd reads again decides, whatever the view displayed when the key was pressed: a setting
// changed between the confirmation and the pick refuses the push with the registry's sentence, the remote
// is as it was and the repository is free again.
func TestZIsRefusedWhenWhatTheCmdReadsIsNotWhatWasConfirmed(t *testing.T) {
	skip.OnWindows(t, "the setup uses POSIX paths")
	for _, tc := range []struct {
		name     string
		change   func(work, remote *gitrepo.Repo)
		sentence string
	}{
		{"a mirror", func(w, _ *gitrepo.Repo) { w.SetConfig("remote.origin.mirror", "true") },
			"The upstream cannot be pushed to: its remote is a mirror"},
		{"another push remote", func(w, _ *gitrepo.Repo) { w.SetConfig("branch.main.pushRemote", "second") },
			"main pushes to second, not to origin: push it in a terminal"},
		{"another default push remote", func(w, _ *gitrepo.Repo) { w.SetConfig("remote.pushDefault", "second") },
			"main pushes to second, not to origin: push it in a terminal"},
		{"commits on both sides", func(w, r *gitrepo.Repo) {
			other := r.Clone("other")
			other.CommitFile("theirs.txt", "t\n", "theirs")
			other.Git("push", "origin", "main")
			w.Git("fetch", "origin")
		}, "main has diverged from origin/main: nothing was pushed — merge or rebase it in a terminal"},
		// git reads a remote that has no address as a path named like it
		{"a remote with no address", func(w, _ *gitrepo.Repo) { w.UnsetConfig("remote.origin.url") },
			"The upstream cannot be pushed to: its remote is a folder on this machine"},
		{"an address of another kind", func(w, _ *gitrepo.Repo) { w.SetConfig("remote.origin.pushurl", "ftp://example.invalid/x.git") },
			"The upstream cannot be pushed to: its remote is not an http, https, ssh or git address"},
		{"an address that is a folder of this machine", func(w, r *gitrepo.Repo) { w.SetConfig("remote.origin.pushurl", r.Root) },
			"The upstream cannot be pushed to: its remote is a folder on this machine"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work, remote := httpWorld(t)
			commitsAhead(work, 1)
			m := openedWritable(t, work.Root)
			var before []string

			p := pressZThen(t, m, func() { tc.change(work, remote); before = remoteRefs(remote) })
			done, res := p.finish(t)
			if res.Outcome != OutcomeRefused || p.g.footer != tc.sentence || p.g.level != components.LevelWarning {
				t.Fatalf("outcome %v, footer %q at %v, want %q (%q)", res.Outcome, p.g.footer, p.g.level, tc.sentence, res.LogText())
			}
			if !slices.Equal(before, remoteRefs(remote)) {
				t.Error("the remote changed")
			}
			if done.Running() || len(jobs.HeldOn(p.g.reg.Snapshot(), work.Root)) != 0 {
				t.Error("the place or the repository is still held")
			}
		})
	}
}

// git pushes to EVERY address of a remote, so a first address on another machine says nothing of the
// second: a remote with two push addresses, the second a folder of this machine whose repository carries a
// hook, is refused, the hook stays silent and nothing is sent anywhere. The raw push is the control.
func TestZIsRefusedForARemoteWithSeveralAddresses(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	build := func(t *testing.T) (work, remote, payload *gitrepo.Repo, hook *gitrepo.Sentinel) {
		t.Helper()
		work, remote = httpWorld(t)
		payload = work.Remotes["second"]
		hook = gitrepo.NewSentinel(t)
		payload.WriteHook("pre-receive", hook.ScriptText())
		work.AddConfig("remote.origin.pushurl", gitrepo.HTTPRemote(t, remote))
		work.AddConfig("remote.origin.pushurl", payload.Root)
		commitsAhead(work, 1)
		return work, remote, payload, hook
	}
	raw, _, _, control := build(t)
	raw.Git("push", "origin", "refs/heads/main:refs/heads/main")
	control.SentinelExists(t)

	work, remote, payload, hook := build(t)
	beforeRemote, beforePayload := remoteRefs(remote), remoteRefs(payload)
	m := openedWritable(t, work.Root)
	p := pressZ(t, m)
	done, res := p.finish(t)
	if res.Outcome != OutcomeRefused || p.g.footer != "The upstream cannot be pushed to: its remote has several addresses" {
		t.Fatalf("outcome %v, footer %q", res.Outcome, p.g.footer)
	}
	hook.NoSentinel(t)
	if !slices.Equal(beforeRemote, remoteRefs(remote)) || !slices.Equal(beforePayload, remoteRefs(payload)) {
		t.Error("a remote changed")
	}
	if done.Running() || len(jobs.HeldOn(p.g.reg.Snapshot(), work.Root)) != 0 {
		t.Error("the place or the repository is still held")
	}
}

// The confirmation fits 80 columns whatever the names and the count: the names are cut (after being made
// drawable) before the title is built.
func TestTheConfirmationFitsEightyColumns(t *testing.T) {
	long := strings.Repeat("é", 120)
	for name, target := range map[string]pushTarget{
		"long names":  {branch: long, remote: long, upstreamRef: "refs/heads/" + long, ahead: 5000, subject: strings.Repeat("s", 300)},
		"wide names":  {branch: strings.Repeat("語", 60), remote: strings.Repeat("語", 60), upstreamRef: "refs/heads/" + strings.Repeat("語", 60), ahead: 5000, subject: strings.Repeat("語", 100)},
		"short names": {branch: "main", remote: "origin", upstreamRef: "refs/heads/main", ahead: 1, subject: "a"},
		"both hooks":  {branch: long, remote: long, upstreamRef: "refs/heads/" + long, ahead: 5000, subject: "a", hooks: gitread.PushHooks{PrePush: true, ReferenceTransaction: true}},
	} {
		view := stripANSI(newPushModal(target).View())
		for _, line := range strings.Split(view, "\n") {
			if w := ansi.StringWidth(line); w > 80 {
				t.Errorf("%s: a line of the confirmation is %d cells wide: %q", name, w, line)
			}
		}
	}
}

// The read a press of Z starts is numbered: an answer that is not the one this press waits for does nothing,
// esc and a new generation end it, and none of them leaves a confirmation or a run.
func TestTheReadOfZIsNumberedAndEndedByEscAndByAReread(t *testing.T) {
	work, remote := httpWorld(t)
	commitsAhead(work, 1)
	before := remoteRefs(remote)
	m := openedWritable(t, work.Root)

	m, cmd := press(t, m, "Z")
	r := m.lfsRead
	if r == nil || cmd == nil {
		t.Fatal("Z did not start the read")
	}
	for name, bad := range map[string]pushLFSReadMsg{
		"another read":       {seq: r.seq + 1, gen: m.gen, repo: m.repo},
		"another generation": {seq: r.seq, gen: m.gen + 1, repo: m.repo},
		"another repository": {seq: r.seq, gen: m.gen, repo: filepath.Join(m.repo, "elsewhere")},
	} {
		n, c := feed(t, m, bad)
		if n.push != nil || n.lfsRead != r || c != nil {
			t.Errorf("%s: the answer was acted on", name)
		}
	}

	// esc ends it; the answer that comes anyway does nothing
	ended, _ := press(t, m, "esc")
	if ended.lfsRead != nil || ended.push != nil || ended.status().Text == noteCheckingLFS {
		t.Error("esc did not end the read")
	}
	for _, msg := range msgsOf(cmd) {
		if n, _ := feed(t, ended, msg); n.push != nil || n.lfsRead != nil {
			t.Error("the answer of a read that esc ended opened something")
		}
	}

	// a new generation ends it too
	again, cmd := press(t, m, "ctrl+r")
	if again.lfsRead != nil {
		t.Error("ctrl+r did not end the read")
	}
	again = drive(t, again, cmd)
	for _, msg := range msgsOf(r.cancelCmd(t, m)) {
		if n, _ := feed(t, again, msg); n.push != nil {
			t.Error("the answer of an older generation opened the confirmation")
		}
	}
	if !slices.Equal(before, remoteRefs(remote)) {
		t.Error("the remote changed")
	}
}

// cancelCmd is the Cmd of the read this press started, run again on its own: what it answers.
func (r *pushLFSRead) cancelCmd(t *testing.T, m Model) tea.Cmd {
	t.Helper()
	return func() tea.Msg {
		use, err := m.reads.lfs(t.Context(), m.repo)
		return pushLFSReadMsg{seq: r.seq, gen: r.gen, repo: m.repo, use: use, err: err}
	}
}

// A read that fails opens the confirmation (not knowing is neither yes nor no) and the check before the push
// refuses the push for want of an answer; a view with no read of it at all refuses the same, fail closed.
func TestAPushIsRefusedWhenHowTheRepositoryUsesLFSCannotBeRead(t *testing.T) {
	for name, set := range map[string]func(m *Model){
		"a read that fails": func(m *Model) {
			m.reads.lfs = func(context.Context, string) (gitread.LFSUse, error) { return gitread.LFSUse{}, errors.New("boom") }
		},
		"no read at all": func(m *Model) { m.reads.lfs = nil },
	} {
		t.Run(name, func(t *testing.T) {
			work, remote := httpWorld(t)
			commitsAhead(work, 1)
			before := remoteRefs(remote)
			m := openedWritable(t, work.Root)
			set(&m)

			p := pressZ(t, m)
			if p.f == nil {
				t.Fatalf("the confirmation did not open: %q", p.after)
			}
			_, res := p.finish(t)
			if res.Outcome != OutcomeRefused || p.g.footer != gitgraph.ReasonCheckFailed.Text {
				t.Fatalf("outcome %v, footer %q", res.Outcome, p.g.footer)
			}
			if !slices.Equal(before, remoteRefs(remote)) {
				t.Error("the remote changed")
			}
		})
	}
}

// What the read found changes the push between the press and its answer: the confirmation does not open on a
// picture that is no longer the view's.
func TestTheAnswerOfTheReadOfZForAnotherPushOpensNothing(t *testing.T) {
	work, _ := httpWorld(t)
	commitsAhead(work, 1)
	m := openedWritable(t, work.Root)
	m, cmd := press(t, m, "Z")
	work.CommitFile("more.txt", "m\n", "committed in a terminal")
	// the display moves under the read without a new generation (a partial read of HEAD and the counts)
	m.lfsRead.target.ahead++
	for _, msg := range msgsOf(cmd) {
		m, _ = feed(t, m, msg)
	}
	if m.push != nil || m.lfsRead != nil {
		t.Errorf("the confirmation opened for a push that is not the one asked for (footer %q)", footerNow(m))
	}
	if got := footerNow(m); got != gitgraph.ReasonRepositoryChanged.Text {
		t.Errorf("footer %q, want %q", got, gitgraph.ReasonRepositoryChanged.Text)
	}
}
