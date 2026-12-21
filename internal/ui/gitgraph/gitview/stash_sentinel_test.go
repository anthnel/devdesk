package gitview

import (
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-35 (DEVDESK-924), criterion 5 of the executor seen from the view: a stash through the view runs no program the
// repository names. The raw command that does the same work is the control: it starts the sentinel on a repository armed
// the same way, and the stash of the view leaves the second silent. The gitexec package holds the same proof for the
// command alone (internal/gitexec/stash_test.go); this one holds it for the whole write, its three starts included.

// stashThroughTheView opens the repository, stashes and returns how it ended. A stash that was refused before git (the audit
// of a repository that names a program) is Refused, which proves the silence all the same.
func stashThroughTheView(t *testing.T, r *gitrepo.Repo) (Outcome, string) {
	t.Helper()
	f := onStash(t, r).stash()
	if !f.started() {
		text, _ := f.said()
		return OutcomeRefused, text
	}
	res := f.result()
	return res.Outcome, f.g.footer
}

func TestAStashRunsNoHookOfTheRepository(t *testing.T) {
	skipNoSentinel(t)
	hooks := []string{"pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "pre-push", "post-checkout",
		"post-merge", "reference-transaction", "post-index-change", "pre-auto-gc"}
	build := func(t *testing.T, name string) (*gitrepo.Repo, *gitrepo.Sentinel) {
		t.Helper()
		r := stashBase(t)
		s := gitrepo.NewSentinel(t)
		r.WriteHook(name, s.ScriptText())
		dirtyStash(t, r)
		s.Reset()
		return r, s
	}
	controlFired := false
	for _, name := range hooks {
		t.Run(name, func(t *testing.T) {
			cr, cs := build(t, name)
			cr.Try("stash", "push", "--include-untracked", "--message=control")
			controlFired = controlFired || len(cs.Calls()) > 0

			r, s := build(t, name)
			if outcome, footer := stashThroughTheView(t, r); outcome != OutcomeDone {
				t.Fatalf("outcome %v, footer %q", outcome, footer)
			}
			s.NoSentinel(t)
		})
	}
	if !controlFired {
		t.Fatal("no hook fired on the raw command: the traps are dead, the silence above proves nothing")
	}
}

// Every vector of the harness, armed on a repository the view stashes in: none starts its program, but the filter drivers,
// which a stash keeps on purpose (it converts the files it takes, as `add` does).
func TestNoVectorRunsDuringAStashThroughTheView(t *testing.T) {
	skipNoSentinel(t)
	keeps := map[gitrepo.Vector]bool{gitrepo.FilterClean: true, gitrepo.FilterSmudge: true, gitrepo.FilterProcess: true}
	for _, v := range gitrepo.Vectors() {
		if keeps[v] {
			continue
		}
		t.Run(string(v), func(t *testing.T) {
			r := stashBase(t)
			tr := r.Arm(v) // arming commits what the index holds: the changes come after
			dirtyStash(t, r)
			tr.Reset()
			outcome, footer := stashThroughTheView(t, r)
			tr.NoSentinel(t)
			if outcome != OutcomeDone && outcome != OutcomeRefused {
				t.Errorf("outcome %v, footer %q", outcome, footer)
			}
		})
	}
}
