package gitview

import (
	"errors"
	"fmt"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitnet"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// The failure of a network operation (GG-21). A fetch or a push that fails is named in the words of
// the registry (gitgraph.NetworkFailure): the remote that did not answer and why, an ssh key that
// was not accepted, a credential only a terminal could give, a time limit, or, for a text nothing
// recognizes, the first line of git's own error with the credentials of any URL in it masked. The
// operation is never blocked on any of them: the executor gives git no terminal and switches every
// prompt off (GIT_TERMINAL_PROMPT, GCM_INTERACTIVE, askpass, ssh BatchMode), a stalled transfer is
// stopped by git's low-speed limit and by the profile's time limit, and the processes end with the
// context; what git printed is read by gitnet and nothing else.

// Network says a write talks to a remote: when its command fails, the failure is named by
// networkFailure instead of the generic sentence of FailureDetail. A story that delivers a fetch or
// a push sets it on its Write.
type Network struct {
	// Op is the operation, for the sentences ("run git fetch in a terminal once", "Fetch timed out").
	Op gitnet.Operation
	// Remote is the name of the remote the command addressed, shown in `Cannot reach <remote>`.
	Remote string
	// Timeout is the limit the command's Spec was given, which the timeout sentence states; zero is
	// the default of the Network profile. The Spec of the story's Run is given the same value
	// (NetworkSpec does it), so the sentence never states another limit than the one that ran.
	Timeout time.Duration
	// Tail, set by a push, says for a failure it recognized whether anything was sent; it ends the
	// sentence. Unset, a push says the remote may have taken the branch, the safe thing to say.
	Tail func(f gitnet.Failure) gitgraph.PushTail
}

// limit is the time limit the command ran under.
func (n Network) limit() time.Duration {
	if n.Timeout > 0 {
		return n.Timeout
	}
	return gitexec.DefaultTimeout(gitexec.Network)
}

// seconds is the limit as the sentence says it: whole seconds, at least one.
func (n Network) seconds() int {
	return max(int((n.limit()+time.Second/2)/time.Second), 1)
}

// NetworkSpec is a Spec of the Network profile for the command of this write, with the time limit
// the failure sentence states.
func (n Network) NetworkSpec(s gitexec.Spec) gitexec.Spec {
	s.Profile = gitexec.Network
	s.Timeout = n.limit()
	return s
}

// networkFailure names the failure of a network write, or says it is none of the ones it names (a
// cancellation, a command that printed too much, a signal, a Spec the executor refused, a write that
// talks to no remote): those keep the sentence of FailureDetail. The result is the same as that of a
// lock git met: a failure carrying the registry's sentence, the whole output kept (drawable and
// masked) and everything the write touches to be read again; what git said is in the log.
func networkFailure(gen int, repo string, w Write, res gitexec.Result, err error, r reader) (GitOpResultMsg, bool) {
	n := w.Network
	if n == nil || !n.Op.Valid() {
		return GitOpResultMsg{}, false
	}
	var local *localStepError
	if errors.As(err, &local) {
		return GitOpResultMsg{}, false
	}
	timedOut := errors.Is(err, gitexec.ErrTimeout)
	var exit *gitexec.ExitError
	if !timedOut && (!errors.As(err, &exit) || exit.Signal != "") {
		return GitOpResultMsg{}, false
	}
	failure := gitnet.Classify(gitnet.Input{Stderr: res.Stderr, TimedOut: timedOut})
	windowHelper := res.WindowsHelper && underWSL(r)
	refusal := gitgraph.NetworkFailure(failure, n.Op, n.Remote, n.seconds(), windowHelper)
	if res.TokenRedirected {
		// the token never follows a redirect (DEVDESK-1031): what to do, in fixed words, the remote by its name
		refusal = gitgraph.ForgeRedirected(n.Remote)
	}
	if n.Op == gitnet.Push {
		tail := gitgraph.TailMayHaveReached
		if n.Tail != nil {
			tail = n.Tail(failure)
		}
		refusal = gitgraph.PushNetworkFailure(failure, n.Remote, n.seconds(), windowHelper, tail)
	}
	cause := fmt.Errorf("%s %s: %w (git said: %s)", n.Op, w.Op, err, gitnet.FirstLine(res.Stderr))
	return GitOpResultMsg{Gen: gen, Repo: repo, Op: w.Op, Outcome: OutcomeFailed, Refusal: refusal, Detail: refusal.Text,
		Output: resultOutput(res), Snapshot: Snapshot{Reread: w.touched()}, cause: cause}, true
}

// underWSL says whether this process runs under WSL, whichever version: a Windows program called
// from there opens its window on the Windows desktop.
func underWSL(r reader) bool {
	if r.platform == nil {
		return false
	}
	_, kind := r.platform()
	return kind != wslenv.KindNone
}
