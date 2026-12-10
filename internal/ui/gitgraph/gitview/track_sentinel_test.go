package gitview

import (
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-30: the three commands of a tracking (`branch --no-track`, `branch --set-upstream-to`, the switch) run no program the
// repository names. Two identical repositories are armed: the raw command that does the same work in one step
// (`git switch --create --track`, never run by the view) starts the sentinel on the first, which is the control, and the
// tracking of the view leaves the second silent. A vector the repository's own configuration holds is refused by the audit
// before git is asked (the outcome is then Refused), the others are switched off by the executor.

// trackThroughTheView presses enter on the remote branch, answers the question when there is one and runs the write, and
// returns how it ended.
func trackThroughTheView(t *testing.T, r *gitrepo.Repo, row string) (Outcome, string) {
	t.Helper()
	m := openedWritable(t, r.Root)
	s := pressTrackOn(t, m, row)
	if s.modal != "" {
		s = s.confirm(t)
	}
	if s.f == nil {
		return OutcomeRefused, s.after
	}
	_, res := s.finish(t)
	return res.Outcome, s.g.footer
}

// rawTrack is the one-step command the story first named, run raw on the repository.
func rawTrack(r *gitrepo.Repo) gitrepo.Result {
	return r.TryWith(identityEnv(r), "switch", "-q", "--create=feature-x", "--track=direct", "--no-guess", "--no-overwrite-ignore", "--end-of-options", "refs/remotes/origin/feature-x")
}

func TestATrackRunsNoHookOfTheRepository(t *testing.T) {
	for _, hook := range []string{"post-checkout", "reference-transaction", "post-index-change"} {
		t.Run(hook, func(t *testing.T) {
			control, prog := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
			raw, _ := trackWorld(t)
			raw.WriteHook(hook, control.ScriptText())
			if out := rawTrack(raw); out.Err != nil {
				t.Fatalf("control: %v\n%s", out.Err, out.Stderr)
			}
			control.SentinelExists(t)

			r, _ := trackWorld(t)
			r.WriteHook(hook, prog.ScriptText())
			if outcome, footer := trackThroughTheView(t, r, "origin/feature-x"); outcome != OutcomeDone || footer != trackedFooter {
				t.Fatalf("outcome %v, footer %q", outcome, footer)
			}
			prog.NoSentinel(t)
		})
	}
}

// Every vector of the harness, armed on a repository the view tracks into: none of them starts its program. The control, a
// raw one-step command on a second armed repository, shows which of them a checkout and a branch creation do reach.
func TestNoVectorRunsDuringATrack(t *testing.T) {
	skipNoSentinel(t)
	reached := map[gitrepo.Vector]bool{}
	for _, v := range gitrepo.Vectors() {
		t.Run(string(v), func(t *testing.T) {
			raw, _ := trackWorld(t)
			control := raw.Arm(v)
			rawTrack(raw)
			reached[v] = len(control.Calls()) > 0

			r, _ := trackWorld(t)
			tr := r.Arm(v)
			outcome, footer := trackThroughTheView(t, r, "origin/feature-x")
			tr.NoSentinel(t)
			if outcome != OutcomeDone && outcome != OutcomeRefused {
				t.Errorf("outcome %v, footer %q", outcome, footer)
			}
		})
	}
	// a checkout reaches these on any git that has them: if the control stops seeing one, the silence above proves nothing
	for _, v := range []gitrepo.Vector{gitrepo.HookPostCheckout, gitrepo.HookReferenceTransaction, gitrepo.HookPostIndexChange, gitrepo.FSMonitor} {
		if !reached[v] {
			t.Errorf("the control: a plain `git switch --create --track` did not start the %s sentinel", v)
		}
	}
	for _, v := range gitrepo.Vectors() {
		if !reached[v] {
			t.Logf("a plain `git switch --create --track` does not reach %s", v)
		}
	}
}
