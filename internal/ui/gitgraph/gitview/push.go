package gitview

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/git"
	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitnet"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// Z in the view (GG-24a): push the current branch to its upstream and nothing else, fast-forward only.
//
// What a push is, here, is decided in one place and in one shape. The command is
// `git push --porcelain <remote> refs/heads/<branch>:<the reference the upstream names on the remote>`,
// built from what the references say (never from the configuration of the push: the explicit refspec
// makes `remote.<r>.push`, `push.default` and `remote.<r>.mirror` irrelevant, and the executor forces
// `--no-follow-tags`, `--no-recurse-submodules`, the receive-pack program and an empty `push.pushOption`).
// Nothing is forced or deleted and no other branch or tag is sent: no `--force` option exists in the
// executor's list for a push, and no refspec of a different shape passes it. The static guard
// (TestThePushNeverForces) holds this file and the executor to that.
//
// The key opens a confirmation (a ChoiceModal, Cancel focused) that names the commits, the destination and
// the last subject; the pick re-reads the availability and compares the frozen target with what the view
// displays, then startWrite takes over, and the Cmd reads the branch, the push address and the mirror
// setting once more before it starts git. An address on this machine is refused: the repository it names
// would run its own hooks here, which the settings of the executor do not reach (measured).

// pushTarget is what the confirmation names, frozen when it opens: a list, a cursor or a refresh that
// changes meanwhile cannot change what is pushed.
type pushTarget struct {
	gen          int
	branch       string
	head         string
	remote       string
	upstream     string // "origin/main", as the header says it
	upstreamFull string // "refs/remotes/origin/main", the reference the push updates here
	upstreamRef  string // "refs/heads/main", the reference it updates on the remote
	ahead        int
	subject      string
	// hooks are the hooks of a push the repository has, as the view read them when it opened the
	// repository: the confirmation says DevDesk does not run them (GG-24b). They are no part of what is
	// pushed, so a change in them is no reason to refuse the pick.
	hooks gitread.PushHooks
}

// refspec is the one reference pushed and where it goes: the branch, then the upstream's own name on the
// remote. Built by concatenation of fixed parts, never with a sign that forces.
func (t pushTarget) refspec() string { return "refs/heads/" + t.branch + ":" + t.upstreamRef }

// destination is the branch of the remote the push goes to, as the confirmation and the footer say it.
func (t pushTarget) destination() string {
	return gitgraph.Subject(t.remote) + "/" + gitgraph.Subject(strings.TrimPrefix(t.upstreamRef, "refs/heads/"))
}

// sameAs says the target is the one the view displays now, apart from the number and the subject: the
// same branch at the same commit, the same upstream and the same count.
func (t pushTarget) sameAs(o pushTarget) bool {
	t.gen, t.subject, t.hooks, o.gen, o.subject, o.hooks = 0, "", gitread.PushHooks{}, 0, "", gitread.PushHooks{}
	return t == o
}

// pushConfirm is the open confirmation.
type pushConfirm struct {
	target pushTarget
	modal  *components.ChoiceModal
}

// pushGeneration numbers the confirmations of the whole process. It is moved only in Update, and it is the
// package's and not the model's, for the reason opGen is: the router builds the view again on a context
// switch, and a counter restarted at 0 could take the answer of an old confirmation for the new one's.
var pushGeneration atomic.Int64

// pushPickedMsg and pushCancelledMsg are the answers of the confirmation, with the number of its opening:
// one that does not carry the number of the open confirmation does nothing.
type pushPickedMsg struct {
	gen   int
	label string
}

type pushCancelledMsg struct{ gen int }

func (pushPickedMsg) gitviewAnswer()    {}
func (pushCancelledMsg) gitviewAnswer() {}

const pushLabel = "Push"

// publishAvailability is Z: one reading for the header, the key and the check startWrite makes (Rule 130).
// Beyond what every write meets, a branch is pushed only when it has an upstream that exists, on a remote
// that can be pushed to by name and is the remote a plain push would use too, with commits to send and
// none the remote has that it lacks. Not knowing the remote or the counts yet is not knowing it is a no.
func (m Model) publishAvailability() shortcut.Availability {
	switch {
	case m.bare():
		return gitgraph.ReasonBareRepository.Availability()
	case m.unborn():
		return gitgraph.ReasonNoCommit.Availability()
	case m.detached():
		return gitgraph.ReasonHeadDetached.Availability()
	}
	t := m.tracking()
	switch {
	case t.Known && t.Upstream == "":
		return gitgraph.PushNoUpstream(m.facts.Head.Branch).Availability()
	case t.Known && t.Gone:
		return gitgraph.PushUpstreamGone(t.Upstream).Availability()
	}
	if why, bad := m.notPushable(t); bad {
		return gitgraph.RemoteNotPushable(why).Availability()
	}
	if t.RemoteKnown && t.PushRemote != t.Remote && t.PushRemote != "" {
		return gitgraph.PushRemoteDiffers(m.facts.Head.Branch, t.PushRemote, t.Remote).Availability()
	}
	if a, ok := m.writesRefusal(); ok {
		return a
	}
	if r, ok := m.pushLFSRefusal(); ok {
		return r.Availability()
	}
	if t.HasCounts && t.Ahead > 0 && t.Behind > 0 {
		return gitgraph.PushDiverged(m.facts.Head.Branch, t.Upstream).Availability()
	}
	if t.HasCounts && t.Ahead == 0 {
		return gitgraph.NothingToPush(m.facts.Head.Branch, t.Upstream).Availability()
	}
	return shortcut.Availability{}
}

// notPushable says why the remote of the upstream cannot be pushed to by name, from what the references say:
// the upstream is a local branch, the remote's name is not one a command may take, the upstream is not under
// the remote's own name (a push would then update another reference of the repository than the one shown),
// or the branch it names on the remote is not a name. What needs the configuration (a remote that is not
// configured, a mirror, an address that is a folder) is decided in the Cmd, from fresh reads.
func (m Model) notPushable(t tracking) (string, bool) {
	switch {
	case t.RemoteKnown && t.Remote == ".":
		return gitgraph.WhyUpstreamLocal, true
	case t.RemoteKnown && !git.ValidRemoteName(t.Remote):
		return gitgraph.WhyRemoteNameNotValid, true
	case t.RemoteKnown && !strings.HasPrefix(t.UpstreamFull, "refs/remotes/"+t.Remote+"/"):
		return gitgraph.WhyUpstreamElsewhere, true
	case t.RemoteKnown && !git.ValidBranchRef(t.UpstreamRef):
		return gitgraph.WhyBranchNameNotValid, true
	case t.RemoteKnown && t.PushRemote == "":
		return gitgraph.WhyRemoteUnknown, true
	case t.Known && !t.RemoteKnown && m.haveHead && m.pending&partRefs == 0:
		// the references have answered (or failed) and the branch is not in them: the status header names the
		// upstream and not its remote, so the remote will not be known
		return gitgraph.WhyRemoteUnknown, true
	}
	return "", false
}

// publishPrecheck is the check startWrite makes before it numbers the operation: the availability the header
// and the key read, read again, so a write asked for by another path than the key meets the same refusals.
func publishPrecheck(m Model) (gitgraph.Refusal, bool) {
	if a := m.publishAvailability(); !a.Enabled() {
		return m.publishRefusal(a), true
	}
	return gitgraph.Refusal{}, false
}

// publishRefusal is the reason Z is greyed with, at the level it is said at: a Warn, as every greyed key
// says its reason, except the refusal of a repository that uses Git LFS, which is an Error of the
// registry (the push would leave pointers the server cannot resolve).
func (m Model) publishRefusal(a shortcut.Availability) gitgraph.Refusal {
	if r, ok := m.pushLFSRefusal(); ok && r.Text == a.Reason {
		return r
	}
	return gitgraph.Refusal{Level: components.LevelWarning, Text: a.Reason}
}

// handlePublish is the Z key: it opens the confirmation, after the one read of how the repository uses Git
// LFS when no check has read it yet (lfs.go). It reads nothing itself (Rule 110).
func (m Model) handlePublish(a shortcut.Availability) (tea.Model, tea.Cmd) {
	if m.numberedReadRunning() {
		// a read a key started is still running: one at a time, and the footer says what it does
		return m, nil
	}
	if !a.Enabled() {
		return m, m.publishRefusal(a).Post(&m.footer)
	}
	target, ok := m.pushTargetNow()
	if !ok || m.reading() || m.repoFail != nil {
		return m, reasonStateUnread.Post(&m.footer)
	}
	if r, held := m.heldElsewhere(); held {
		return m, r.Post(&m.footer)
	}
	if !m.lfs.known && m.reads.lfs != nil {
		return m.startPushLFSRead(target)
	}
	return m.openPush(target)
}

// openPush opens the confirmation for a target the view displays.
func (m Model) openPush(target pushTarget) (tea.Model, tea.Cmd) {
	target.gen = int(pushGeneration.Add(1))
	m.push = &pushConfirm{target: target, modal: newPushModal(target)}
	return m, nil
}

// pushTargetNow is what a push would send, from what the view displays, and whether the view displays all of it.
func (m Model) pushTargetNow() (pushTarget, bool) {
	t := m.tracking()
	if !t.Known || !t.RemoteKnown || !m.haveHead || !t.HasCounts || m.facts.Head.Commit == "" {
		return pushTarget{}, false
	}
	return pushTarget{
		branch: m.facts.Head.Branch, head: m.facts.Head.Commit, remote: t.Remote, upstream: t.Upstream,
		upstreamFull: t.UpstreamFull, upstreamRef: t.UpstreamRef, ahead: t.Ahead, subject: t.Subject, hooks: m.facts.State.Hooks,
	}, true
}

// The cells the confirmation gives a name: the modal is not wrapped, so each line is kept short enough to
// fit 80 columns with its border and padding (74 cells of text): "Push 5000 commits to " is 21, the remote 16,
// the slash, the branch 30 and the question mark make 69.
const (
	pushRemoteCells      = 16
	pushBranchCells      = 30
	pushSubjectCells     = 60
	pushNoSubject        = "(no subject)"
	pushNeverForcedFmt   = "Only %s is sent: never forced, no tag."
	pushLastSubjectLabel = "Last: "
)

// newPushModal is the confirmation: what is sent, where and the last subject, then Push and Cancel, Cancel
// having the focus (a push cannot be undone without a force, which DevDesk never does).
func newPushModal(t pushTarget) *components.ChoiceModal {
	title := fmt.Sprintf("Push %s to %s?", components.Plural(t.ahead, "commit", "commits"),
		cut(components.Printable(t.remote), pushRemoteCells)+"/"+cut(components.Printable(strings.TrimPrefix(t.upstreamRef, "refs/heads/")), pushBranchCells))
	last := cut(components.Printable(t.subject), pushSubjectCells)
	if strings.TrimSpace(last) == "" {
		last = pushNoSubject
	}
	message := pushLastSubjectLabel + last + "\n\n" + fmt.Sprintf(pushNeverForcedFmt, cut(components.Printable(t.branch), pushBranchCells))
	for _, name := range hookNames(t.hooks) {
		message += "\n" + fmt.Sprintf(pushHookNoticeFmt, name)
	}
	return components.NewChoiceModal(title, message, pushLabel)
}

// pushHookNoticeFmt is the line the confirmation adds for each hook of the push the repository has: the
// push is started with every hook switched off, so the hook that checks or prepares the push (the one
// that uploads LFS objects, a test run before a push) does not run, and the user is told before the push
// leaves instead of finding out after.
const pushHookNoticeFmt = "This repository's %s hook does not run from DevDesk"

// hookNames are the hooks of a push the repository has, in the order git would start them.
func hookNames(h gitread.PushHooks) []string {
	var names []string
	if h.PrePush {
		names = append(names, gitread.HookPrePush)
	}
	if h.ReferenceTransaction {
		names = append(names, gitread.HookReferenceTransaction)
	}
	return names
}

// closePush drops the confirmation, whichever way it ended.
func (m *Model) closePush() { m.push = nil }

// updatePushModal hands a key to the confirmation and tags its answer with the number of its opening.
func (m Model) updatePushModal(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.push.modal, cmd = m.push.modal.Update(msg)
	gen := m.push.target.gen
	if cmd == nil {
		return m, nil
	}
	return m, func() tea.Msg {
		switch answer := cmd().(type) {
		case components.ChoiceModalPickedMsg:
			return pushPickedMsg{gen: gen, label: answer.Label}
		case components.ChoiceModalCancelledMsg:
			return pushCancelledMsg{gen: gen}
		default:
			return answer
		}
	}
}

// handlePushCancelled closes the confirmation of that opening and does nothing else.
func (m Model) handlePushCancelled(msg pushCancelledMsg) (tea.Model, tea.Cmd) {
	if m.push == nil || m.push.target.gen != msg.gen {
		return m, nil
	}
	m.closePush()
	return m, nil
}

// handlePushPicked is the Push button. The answer is the one of the open confirmation or it does nothing; the
// availability is read again, the frozen target is compared with what the view displays now, and only then
// does the write start (which checks the repository itself before it runs git).
func (m Model) handlePushPicked(msg pushPickedMsg) (tea.Model, tea.Cmd) {
	if m.push == nil || m.push.target.gen != msg.gen {
		return m, nil
	}
	target := m.push.target
	m.closePush()
	if msg.label != pushLabel {
		return m, nil
	}
	if a := m.publishAvailability(); !a.Enabled() {
		return m, m.publishRefusal(a).Post(&m.footer)
	}
	now, ok := m.pushTargetNow()
	if !ok || !target.sameAs(now) {
		return m, tea.Batch(gitgraph.ReasonRepositoryChanged.Post(&m.footer), m.startReread(RereadEverything))
	}
	return m.startWrite(m.pushWrite(target))
}

// pushWrite is the Write of Z, from copies of what the confirmation named (Rule 110).
func (m Model) pushWrite(t pushTarget) Write {
	reads := m.reads
	n := &Network{Op: gitnet.Push, Remote: t.remote}
	o := &pushOutcome{}
	n.Tail = o.tail
	return Write{
		Op:       keymap.ActPublish,
		Refs:     []string{"refs/heads/" + t.branch, t.upstreamFull},
		Touched:  RereadRefs | RereadCommits | RereadStatus,
		Network:  n,
		Running:  "Pushing to " + gitgraph.Subject(t.remote) + "...",
		Precheck: publishPrecheck,
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return o.run(ctx, repo, reads, n, t)
		},
		Say:      func() string { return o.say(t) },
		OnCancel: o.cancelNote,
	}
}

// pushOutcome is what Run learned and Say tells. It lives in the closure of one Write and is read and
// written by the one Cmd of that write, one step after the other.
type pushOutcome struct {
	// started says git push was started: before that a stop sent nothing.
	started bool
	line    gitnet.PushLine
}

// DetailCancelledPush is the sentence of a push that was stopped once git had started it: the remote may
// have taken the branch before the processes ended.
const DetailCancelledPush = "Cancelled — " + gitgraph.MayHaveReached

// cancelNote is the sentence of a stop: the push that was never started sent nothing.
func (o *pushOutcome) cancelNote() string {
	if o.started {
		return DetailCancelledPush
	}
	return ""
}

// tail says, for a failure of git push that printed no line for the branch, whether anything was sent: not
// when it ended before any reference was updated (the host did not answer, no key was taken, a credential
// only a terminal could give), possibly when it ended at a moment the remote may have taken the branch
// (a time limit, a transfer that stopped, text no pattern knows).
func (o *pushOutcome) tail(f gitnet.Failure) gitgraph.PushTail {
	switch f.Class {
	case gitnet.ClassSSHKey, gitnet.ClassInteraction:
		return gitgraph.TailNothingPushed
	case gitnet.ClassCannotReach:
		if f.Reason == gitnet.ReasonTooSlow {
			return gitgraph.TailMayHaveReached
		}
		return gitgraph.TailNothingPushed
	}
	return gitgraph.TailMayHaveReached
}

// run reads the branch and the remote once more and, when they are what the confirmation named, pushes.
func (o *pushOutcome) run(ctx context.Context, repo string, reads reader, n *Network, t pushTarget) (gitexec.Result, error) {
	cur, err := reads.pushTarget(ctx, repo, t.branch, t.remote)
	if err != nil {
		return gitexec.Result{}, &localStepError{err: err}
	}
	if refusal := pushRefusal(cur, t); refusal != nil {
		return gitexec.Result{}, refusal
	}
	o.started = true
	res, err := gitexec.Run(ctx, n.NetworkSpec(gitexec.Spec{
		Repo: repo, Sub: "push", Opts: []string{"--porcelain"}, Revs: []string{t.remote, t.refspec()},
	}))
	o.line = gitnet.ParsePush(res.Stdout, "refs/heads/"+t.branch, t.upstreamRef)
	return res, o.judge(err, n, t)
}

// pushRefusal decides from fresh reads whether the push still is the one the confirmation named and may
// start: a branch or an upstream that moved, a remote that cannot be pushed to by name, a state that makes
// the answer another one. Each is a reason of the registry and nothing was sent.
func pushRefusal(cur gitread.PushTarget, t pushTarget) *refusalError {
	changed := &refusalError{refusal: gitgraph.ReasonRepositoryChanged, reread: RereadEverything}
	notPushable := func(why string) *refusalError {
		return &refusalError{refusal: gitgraph.RemoteNotPushable(why), reread: RereadRefs}
	}
	b := cur.Branch
	switch {
	case b.Full != "refs/heads/"+t.branch || b.Upstream == "" || b.Track.Gone || b.Commit != t.head,
		b.UpstreamFull != t.upstreamFull || b.UpstreamRemote != t.remote || b.UpstreamRef != t.upstreamRef:
		return changed
	case b.PushRemote != t.remote:
		return &refusalError{refusal: gitgraph.PushRemoteDiffers(t.branch, b.PushRemote, t.remote), reread: RereadRefs}
	case !cur.Configured:
		return notPushable(gitgraph.WhyRemoteNotConfigured)
	case cur.Mirror:
		return notPushable(gitgraph.WhyRemoteIsMirror)
	case cur.Addresses > 1:
		// git pushes to every address of a remote, and the first one says nothing of the others
		return notPushable(gitgraph.WhyRemoteSeveralAddresses)
	case cur.URL == gitread.PushURLLocal:
		return notPushable(gitgraph.WhyRemoteIsFolder)
	case cur.URL != gitread.PushURLNetwork:
		return notPushable(gitgraph.WhyRemoteKind)
	case b.Track.Ahead > 0 && b.Track.Behind > 0:
		return &refusalError{refusal: gitgraph.PushDiverged(t.branch, t.upstream), reread: RereadRefs | RereadCommits}
	case b.Track.Ahead == 0:
		return &refusalError{refusal: gitgraph.NothingToPush(t.branch, t.upstream), reread: RereadRefs | RereadCommits}
	case b.Track.Ahead != t.ahead:
		return changed
	}
	return nil
}

// judge turns what git answered into what the result says. The decision is read from the porcelain line of
// the refspec and never from the exit code alone: a rejection exits 1, and so does a failure. A failure
// that is not one of the lines (a connection, an authentication, a time limit) goes up raw, so it is named
// as a network failure and told apart (network.go); a line of a rejection is a sentence of its own.
func (o *pushOutcome) judge(err error, n *Network, t pushTarget) error {
	var exit *gitexec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.Signal != "") {
		return err
	}
	switch o.line.Result {
	case gitnet.PushSent, gitnet.PushUpToDate:
		if err == nil {
			return nil
		}
		return o.failed(err, n, t, "git exited with a failure after it reported the branch", gitgraph.TailMayHaveReached)
	case gitnet.PushBehind:
		return &refusalError{refusal: gitgraph.PushRejectedBehind(t.upstream, t.branch), reread: RereadRefs | RereadCommits, failed: true, cause: err}
	case gitnet.PushRemoteRefused:
		return &refusalError{refusal: gitgraph.PushRemoteRefused(o.line.Reason), reread: RereadRefs | RereadCommits, failed: true, cause: err}
	case gitnet.PushRejected:
		return o.failed(err, n, t, "git refused to update the reference", gitgraph.TailNothingPushed)
	case gitnet.PushRemoteFailure:
		return o.failed(err, n, t, "the server failed while it updated the reference", gitgraph.TailMayHaveReached)
	case gitnet.PushUnexpected:
		return o.failed(err, n, t, "git printed a line this push did not ask for", gitgraph.TailMayHaveReached)
	}
	if err == nil {
		// exit 0 and no line for the branch: not what a push prints, and what was sent is not known
		return o.failed(err, n, t, "git printed no line for the branch", gitgraph.TailMayHaveReached)
	}
	return err
}

// failed is a failure whose words are the registry's: the "authentication or network" sentence with a
// fixed first line (no word of git's) and the tail that says whether anything was sent.
func (o *pushOutcome) failed(cause error, n *Network, t pushTarget, why string, tail gitgraph.PushTail) error {
	r := gitgraph.PushNetworkFailure(gitnet.Failure{Class: gitnet.ClassOther, Line: why}, n.Remote, n.seconds(), false, tail)
	if cause == nil {
		cause = errors.New(why)
	}
	return &refusalError{refusal: r, reread: RereadRefs | RereadCommits, failed: true, cause: fmt.Errorf("push %s: %s: %w", t.refspec(), why, cause)}
}

// say is the sentence of a success.
func (o *pushOutcome) say(t pushTarget) string {
	if o.line.Result == gitnet.PushUpToDate {
		return t.destination() + " was already up to date"
	}
	return "Pushed " + components.Plural(t.ahead, "commit", "commits") + " to " + t.destination()
}

// Render of the confirmation: centered over the body, like every modal of the application.
func (m Model) renderPush() string {
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.push.modal.View(),
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)))
}

// pushShortcuts is the header while the confirmation holds the keyboard.
func pushShortcuts() shortcut.Shortcuts {
	return shortcut.Shortcuts{
		{Key: "←→", Description: "Choose"},
		{Key: "enter", Description: "Confirm"},
		{Key: "esc", Description: "Cancel"},
	}
}
