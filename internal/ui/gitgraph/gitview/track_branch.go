package gitview

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// `enter` on a remote branch of the Branches level (GG-30, D239): make the local branch of the same name without the
// remote's prefix, at the commit the line showed, set its upstream to the line's own reference, then switch to it. Three
// commands, each read again right before it runs, and never `git switch --create --track`: that command updates the index
// and the work tree BEFORE it sets the tracking, and when the tracking fails (two remotes that fetch into the same
// references, no remote that does, a negative refspec) it leaves HEAD where it was with the other branch's files staged.
//
//  1. the branch, `branch --no-track` at the full hash of the line (branch_create.go, makeBranch);
//  2. its upstream, one command of this file that writes a configuration and nothing else, to the reference of the line;
//  3. the switch of GG-26a (execSwitch), under the rules of switching.
//
// The remote is never guessed: gitgraph.ResolveTrack redoes the derivation git makes from the refspecs of EVERY remote
// (one `config` read, made when the key is pressed and again in the Run) and refuses unless exactly one remote can be
// meant. The sentences of a refusal are the registry's; what git says is in the log only.
//
// The key reads the refspecs on every press, a clean work tree included, then writes at once (a clean tree on a branch)
// or asks the question of a switch (changes that go along, or a detached HEAD). The pick compares the frozen target with
// what the view displays; the Run reads the refspecs, the tip of the line, the name and the unfinished operation again.
// A step that fails leaves a named state: nothing made; the branch with no upstream, or with one that is not the line's, not switched (created-not-tracked);
// or the branch with its upstream, not switched (created-not-switched).

// trackLabel is the button of the confirmation of a tracking.
const trackLabel = "Track and switch"

// trackReadSeq numbers the reads of a tracking: moved only in Update, the package's and not the model's (the router builds
// the view again on a context switch).
var trackReadSeq atomic.Int64

// trackRun starts the second command, the one that sets the upstream. It is the executor in production; a test replaces
// it to make git fail in a way a repository cannot.
var trackRun = gitexec.Run

// trackRead is the read the key of a tracking waits for: the row it was pressed on and what the view displayed of HEAD.
type trackRead struct {
	seq    int
	gen    int
	line   gitread.Ref
	head   Basis
	cancel context.CancelFunc
}

// trackReadMsg is the answer of that read: a refusal the read decided, a failure of the read, or the target with what a
// switch reads about the two commits.
type trackReadMsg struct {
	seq     int
	gen     int
	repo    string
	track   gitgraph.Track
	refusal *gitgraph.Refusal
	checks  switchChecks
	// behind is read in the same Cmd, for a detached HEAD only.
	behind leftBehind
	err    error
}

func (trackReadMsg) gitviewAnswer() {}

// noteCheckingTrack is what the footer says while the read of a tracking runs.
func noteCheckingTrack(line string) string { return "Checking " + gitgraph.Subject(line) + "..." }

// opensTrack says enter on the Branches level is the tracking of a remote branch.
func (m Model) opensTrack() bool {
	return m.level == keymap.GitBranches && m.selection().target == keymap.GitRemoteBranch
}

// remoteRef finds a remote branch of the list the view displays by its whole name.
func (m Model) remoteRef(full string) (gitread.Ref, bool) {
	for _, r := range m.refs.Remotes {
		if r.Full == full {
			return r, true
		}
	}
	return gitread.Ref{}, false
}

// trackRefusal is the reason a remote branch cannot be tracked, from what the view displays and without a process: the
// one computation the header, the key and the check of startWrite read (Rule 130). In this order: the platform, a bare
// repository, the state of the repository (an unfinished operation, conflicts, a partial clone), a line that only points at
// another remote branch or names no commit, and a short name every reading of which has a local branch. A remote may hold
// a slash, so a name has several readings; the refspecs, read when the key is pressed, say which is the remote, and this
// refuses only when it is certain.
func (m Model) trackRefusal(ref gitread.Ref) (gitgraph.Refusal, bool) {
	// the candidates come shortest remote first, so the first is the longest local name, the most probable reading
	// (`origin/a/b` is `a/b` of `origin`): the sentences that name a branch before the refspecs are read name that one,
	// the same one every time
	candidates := gitgraph.TrackCandidates(ref.Name)
	name := ref.Name
	if len(candidates) > 0 {
		name = candidates[0].Local
	}
	if _, ok := m.writesRefusal(); ok {
		return gitgraph.ReasonWritesNeedLinux, true
	}
	if m.bare() {
		return gitgraph.ReasonBareRepository, true
	}
	if r, refused := m.switchStateRefusal(name); refused {
		return r, true
	}
	switch {
	case ref.Symbolic != "":
		return gitgraph.RemoteNotTrackable(ref.Name, gitgraph.WhyTrackSymbolic), true
	case ref.Commit == "":
		return gitgraph.RemoteNotTrackable(ref.Name, gitgraph.WhyTrackNoCommit), true
	}
	if len(candidates) > 0 && !slices.ContainsFunc(candidates, func(c gitgraph.TrackCandidate) bool {
		_, exists := m.localBranch(c.Local)
		return !exists
	}) {
		return gitgraph.LocalBranchExists(name), true
	}
	return gitgraph.Refusal{}, false
}

// trackAvailability is enter on a remote branch of the Branches level.
func (m Model) trackAvailability(s selection) shortcut.Availability {
	if r, refused := m.trackRefusal(s.ref); refused {
		return r.Availability()
	}
	return shortcut.Availability{}
}

// handleTrack is enter on a remote branch. It reads nothing itself (Rule 110): it numbers ONE read, whose Cmd reads the
// refspecs of every remote (and, with changes in the work tree or a detached HEAD, what a switch reads).
func (m Model) handleTrack() (tea.Model, tea.Cmd) {
	if m.numberedReadRunning() {
		// a read a key started is still running: one at a time, and the footer says what it does
		return m, nil
	}
	ref := m.selection().ref
	basis, ok := m.basis()
	if !ok || m.reading() || m.repoFail != nil {
		return m, reasonStateUnread.Post(&m.footer)
	}
	if r, held := m.heldElsewhere(); held {
		return m, r.Post(&m.footer)
	}
	return m.startTrackRead(ref, basis)
}

// startTrackRead starts the one read the tracking waits for.
func (m Model) startTrackRead(line gitread.Ref, head Basis) (tea.Model, tea.Cmd) {
	base := m.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	seq := int(trackReadSeq.Add(1))
	m.trackPre = &trackRead{seq: seq, gen: m.gen, line: line, head: head, cancel: cancel}
	reads, repo, gen, tool := m.reads, m.repo, m.gen, gitgraph.LFSToolOf(m.tools)
	names := make([]string, 0, len(m.refs.Branches))
	for _, b := range m.refs.Branches {
		names = append(names, b.Name)
	}
	checks := m.dirty() || head.Detached
	return m, func() tea.Msg {
		msg := readTrack(ctx, reads, repo, line, head, names, tool, checks)
		msg.seq, msg.gen, msg.repo = seq, gen, repo
		return msg
	}
}

// dropTrackRead ends the read of a tracking that runs, if any: its answer, when it comes, is not waited for.
func (m *Model) dropTrackRead() {
	if m.trackPre != nil {
		m.trackPre.cancel()
		m.trackPre = nil
	}
}

// resolveTrack reads the refspecs of every remote and decides the remote of the line: the Track, a refusal the decision
// made, or the error of a read that could not be made (a reader without the read included: never a yes).
func resolveTrack(ctx context.Context, reads reader, repo string, line gitread.Ref) (gitgraph.Track, *gitgraph.Refusal, error) {
	if reads.remoteFetch == nil {
		return gitgraph.Track{}, nil, errNoReader
	}
	fetch, err := reads.remoteFetch(ctx, repo)
	if err != nil {
		return gitgraph.Track{}, nil, err
	}
	track, refusal, ok := gitgraph.ResolveTrack(line, fetch)
	if !ok {
		return gitgraph.Track{}, &refusal, nil
	}
	return track, nil, nil
}

// readTrack is the Cmd of the key: the refspecs, the decision, the names of the local branches, and, when the question of
// a switch may be asked (changes in the work tree or a detached HEAD), what the two commits differ on and the commits a
// detached HEAD would leave behind. It touches nothing of the model.
func readTrack(ctx context.Context, reads reader, repo string, line gitread.Ref, head Basis, names []string,
	tool gitgraph.LFSTool, checks bool) trackReadMsg {
	track, refusal, err := resolveTrack(ctx, reads, repo, line)
	switch {
	case err != nil:
		return trackReadMsg{err: err}
	case refusal != nil:
		return trackReadMsg{refusal: refusal}
	}
	msg := trackReadMsg{track: track}
	if slices.Contains(names, track.Local) {
		r := gitgraph.LocalBranchExists(track.Local)
		msg.refusal = &r
		return msg
	}
	for _, other := range names {
		if _, conflict := gitgraph.BranchConflict(track.Local, []string{other}); conflict {
			r := gitgraph.BranchNameConflict(track.Local, other)
			msg.refusal = &r
			return msg
		}
	}
	if !checks {
		return msg
	}
	msg.checks, msg.err = inspectSwitch(ctx, reads, repo, track.Local, head.Head, track.Tip, tool)
	if msg.err == nil && msg.checks.refusal == nil && head.Detached && track.Tip != head.Head {
		var readErr error
		msg.behind, readErr = readLeftBehind(ctx, reads, repo, head.Head)
		logLeftBehindFailure(ctx, readErr)
	}
	return msg
}

// trackTarget is what a tracking is for, from what was read and frozen when the key was pressed: the branch it makes, the
// commit it makes it at, and what the view displayed of HEAD and the status.
func trackTarget(track gitgraph.Track, head Basis) switchTarget {
	return switchTarget{branch: track.Local, tip: track.Tip, head: head, create: true, track: track}
}

// handleTrackRead takes the answer of the read: a refusal the decision or the checks made, or the question of a switch,
// or the write when nothing is to be asked. An answer of another read, another generation or another repository does
// nothing.
func (m Model) handleTrackRead(msg trackReadMsg) (tea.Model, tea.Cmd) {
	r := m.trackPre
	if r == nil || r.seq != msg.seq || r.gen != msg.gen || msg.gen != m.gen || msg.repo != m.repo {
		return m, nil
	}
	m.dropTrackRead()
	switch {
	case errors.Is(msg.err, context.Canceled):
		return m, nil
	case msg.err != nil:
		log.Printf("ERROR [ui/gitgraph] track: the remotes or the branches could not be read: %s", gitgraph.Drawable(logText(msg.err)))
		return m, gitgraph.ReasonCheckFailed.Post(&m.footer)
	case msg.refusal != nil:
		return m, msg.refusal.Post(&m.footer)
	}
	t := trackTarget(msg.track, r.head)
	if refusal, reread, refused := m.trackCheck(t); refused {
		return m, tea.Batch(refusal.Post(&m.footer), m.startReread(reread))
	}
	read := switchReadMsg{checks: msg.checks, behind: msg.behind}
	if refusal, refused := m.switchReadRefusal(t.branch, read); refused {
		return m, refusal.Post(&m.footer)
	}
	t = t.withRead(read)
	if !m.dirty() && !t.behind.asks() {
		// nothing of the work tree goes along and every commit is carried: there is nothing to ask
		return m.startWrite(m.trackWrite(t))
	}
	return m.openSwitch(t)
}

// trackCheck is what is checked of a frozen target against what the view displays now, the one function the pick and the
// check of startWrite share: the line is still there, the key is still available, the local name is still free and the
// commit and the picture of the repository are the ones the question was asked on. reread is what the view reads again
// for a refusal that says the picture is stale.
func (m Model) trackCheck(t switchTarget) (refusal gitgraph.Refusal, reread Reads, refused bool) {
	line, ok := m.remoteRef(t.track.Upstream)
	if !ok {
		return gitgraph.ReasonBranchNotFound, RereadRefs, true
	}
	if r, no := m.trackRefusal(line); no {
		return r, 0, true
	}
	if _, exists := m.localBranch(t.track.Local); exists {
		return gitgraph.LocalBranchExists(t.track.Local), RereadRefs, true
	}
	basis, ok := m.basis()
	if !ok || !t.sameAs(switchTarget{branch: t.track.Local, tip: line.Commit, head: basis}) {
		return gitgraph.ReasonRepositoryChanged, RereadEverything, true
	}
	return gitgraph.Refusal{}, 0, false
}

// handleTrackPicked is the Track and switch button: the availability is read again, the frozen target is compared with
// what the view displays now, and only then does the write start (which checks the repository itself before it runs git).
func (m Model) handleTrackPicked(t switchTarget) (tea.Model, tea.Cmd) {
	if refusal, reread, refused := m.trackCheck(t); refused {
		return m, tea.Batch(refusal.Post(&m.footer), m.startReread(reread))
	}
	return m.startWrite(m.trackWrite(t))
}

// trackWrite is the Write of the tracking, from copies of what was frozen (Rule 110). Everything is read again when it
// ends: the branch, the graph, the status and the stashes all change with HEAD, and a failure that left the branch is
// read again by the references (its error says so).
func (m Model) trackWrite(t switchTarget) Write {
	reads, tool := m.reads, gitgraph.LFSToolOf(m.tools)
	upstream := strings.TrimPrefix(t.track.Upstream, "refs/remotes/")
	switched := false
	var notes []gitgraph.Refusal // what the checks of the switch read about the files it writes, said with the result
	return Write{
		Op:              keymap.ActTrackBranch,
		Refs:            []string{"refs/heads/" + t.track.Local},
		Touched:         RereadEverything,
		Done:            gitgraph.BranchTrackedAndSwitched(t.track.Local, upstream),
		Running:         "Tracking " + gitgraph.Subject(upstream) + "...",
		Uninterruptible: true,
		Notes:           func() []gitgraph.Refusal { return notes },
		Switched:        func() bool { return switched },
		Precheck: func(m Model) (gitgraph.Refusal, bool) {
			refusal, _, refused := m.trackCheck(t)
			return refusal, refused
		},
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return runTrack(ctx, repo, reads, t, tool, &switched, &notes)
		},
	}
}

// runTrack is the Run of the tracking. In this order: the context, the commit of the line and the refspecs of every
// remote read again (what the question was asked on must still be true), the checks of the creation, the checks of the
// switch, then the three commands; each failure of a command leaves the state its sentence names. switched is set once
// the switch is attempted, and notes receives what the checks of the switch noticed.
func runTrack(ctx context.Context, repo string, reads reader, t switchTarget, tool gitgraph.LFSTool,
	switched *bool, notes *[]gitgraph.Refusal) (gitexec.Result, error) {
	track := t.track
	if err := ctx.Err(); err != nil {
		return gitexec.Result{}, &localStepError{err: err}
	}
	if err := trackStillHolds(ctx, reads, repo, track); err != nil {
		return gitexec.Result{}, err
	}
	if err := createChecks(ctx, reads, repo, t); err != nil {
		return gitexec.Result{}, err
	}
	checks, err := prepareSwitch(ctx, reads, repo, t, tool)
	if err != nil {
		return gitexec.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return gitexec.Result{}, &localStepError{err: err}
	}
	res, err := makeBranch(ctx, repo, track.Local, track.Tip)
	if err != nil {
		err = commandFailure(ctx, repo, track.Local, res, err)
		var refused *refusalError
		if errors.As(err, &refused) && refused.refusal.Code == gitgraph.CodeBranchExists {
			refused.refusal = gitgraph.LocalBranchExists(track.Local)
		}
		return res, err
	}
	if res, err = setUpstream(ctx, repo, reads, track); err != nil {
		return res, err
	}
	*notes = checks.notices
	*switched = true
	res, err = execSwitch(ctx, repo, reads, t, checks.set)
	if err != nil {
		err = afterTheBranchWasMade(ctx, repo, track.Local, res, err, switched)
	}
	return res, err
}

// trackStillHolds reads the commit of the line and the refspecs of every remote again, and refuses (the repository
// changed, with everything read again) when the decision is no longer the one the question was asked on.
func trackStillHolds(ctx context.Context, reads reader, repo string, track gitgraph.Track) error {
	changed := &refusalError{refusal: gitgraph.ReasonRepositoryChanged, reread: RereadEverything}
	if reads.remoteTip == nil {
		return checkRefusal(ctx, errNoReader)
	}
	tip, found, err := reads.remoteTip(ctx, repo, track.Upstream)
	switch {
	case err != nil:
		return checkRefusal(ctx, err)
	case !found || tip != track.Tip:
		return changed
	}
	line := gitread.Ref{Kind: gitread.RefRemote, Name: strings.TrimPrefix(track.Upstream, "refs/remotes/"), Full: track.Upstream, Commit: tip}
	got, refusal, err := resolveTrack(ctx, reads, repo, line)
	switch {
	case err != nil:
		return checkRefusal(ctx, err)
	case refusal != nil || got != track:
		return changed
	}
	return nil
}

// setUpstream is the second command: it writes the configuration of the branch that was just made (`branch.<b>.remote`
// and `branch.<b>.merge`, and `branch.<b>.rebase` when the user's configuration asks for it) and nothing else, then reads
// the branch back and compares its upstream with the line. A command that fails, or an upstream that is not the line's,
// is the failure of a branch made and not tracked: it exists at the commit of the line with no upstream or one that is not the line's, HEAD, the index
// and the work tree are as they were, and the switch never starts. Git's words are in the log only.
func setUpstream(ctx context.Context, repo string, reads reader, track gitgraph.Track) (gitexec.Result, error) {
	upstream := strings.TrimPrefix(track.Upstream, "refs/remotes/")
	notTracked := func(res gitexec.Result, err error) (gitexec.Result, error) {
		text := res.Stderr
		var exit *gitexec.ExitError
		if errors.As(err, &exit) {
			text += "\n" + exit.Detail
		}
		cause := fmt.Errorf("set upstream: %w: git said: %s", err, strings.Join(saidLines(boundedText(text)), "; "))
		state := gitgraph.CreatedNotTracked(track.Local, upstream)
		if held, locked := gitlock.InText(ctx, repo, strings.TrimSpace(boundedText(text))); locked {
			// another process took the lock of the configuration between the check and the command: git wrote nothing. The
			// sentence is the machinery's, and the state the lock left (the branch made, no upstream, not switched) is said
			// on the line the footer keeps
			return res, &refusalError{refusal: gitgraph.LockHeld(held.Rel), reread: RereadRefs, failed: true, cause: cause, keep: state.Text}
		}
		return res, &refusalError{refusal: state, reread: RereadRefs, failed: true, cause: cause}
	}
	res, err := trackRun(context.WithoutCancel(ctx), gitexec.Spec{
		Repo: repo, Profile: gitexec.WriteLocal, Sub: "branch",
		Opts: []string{"--set-upstream-to=" + track.Upstream}, Revs: []string{track.Local},
	})
	if err != nil {
		return notTracked(res, err)
	}
	if reads.localBranch == nil {
		return notTracked(res, errNoReader)
	}
	ref, found, err := reads.localBranch(context.WithoutCancel(ctx), repo, track.Local)
	switch {
	case err != nil:
		return notTracked(res, fmt.Errorf("the branch could not be read back: %w", err))
	case !found:
		return notTracked(res, errors.New("the branch is not there to be read back"))
	case ref.UpstreamFull != track.Upstream || ref.UpstreamRemote != track.Remote || ref.UpstreamRef != track.Merge:
		return notTracked(res, errors.New("the upstream read back is not the one of the line"))
	}
	return res, nil
}
