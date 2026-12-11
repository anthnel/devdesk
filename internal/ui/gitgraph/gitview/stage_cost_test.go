package gitview

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-31 (DEVDESK-923), review point 1: a stage reads how the repository uses Git LFS only when a program of the `lfs`
// filter is declared. The gate decides on `LFSUse.Active`, which needs the filter, so without one the scan of every tracked
// path (`ls-files`, then `check-attr -a` on up to 250 000 of them) can change nothing, and it ran for every space.

// checkReads are the subcommands the Cmd of a stage ran through gitread, in the order they ended.
func checkReads(t *testing.T, f *flow) (GitOpResultMsg, []string) {
	t.Helper()
	var events []gitreadEvent
	stop := observeReads(&events)
	res := f.run.work().(GitOpResultMsg)
	stop()
	var subs []string
	for _, e := range events {
		if e.Done {
			subs = append(subs, e.Sub)
		}
	}
	return res, subs
}

func TestAStageWithNoLFSFilterDeclaredScansNoPath(t *testing.T) {
	for _, op := range []string{"a file", "all changes"} {
		t.Run(op, func(t *testing.T) {
			r := lfsRepo(t) // paths routed to lfs by the attributes, and no program declared
			skipIfTheMachineDeclaresLFS(t, r)
			m := openedWritable(t, r.Root)
			if op == "a file" {
				m = fileRowAt(t, m, areaUntracked, "plain.txt")
			} else {
				m = allRowAt(t, m)
			}
			f := newFlow(t, m)
			f.key(keymap.Space)
			if op == "all changes" {
				f.key("left", "enter")
			}
			if !f.started() {
				text, _ := f.said()
				t.Fatalf("nothing started: %q", text)
			}
			res, subs := checkReads(t, f)
			if res.Outcome != OutcomeDone {
				t.Fatalf("outcome %v, refusal %+v", res.Outcome, res.Refusal)
			}
			for _, s := range []string{"ls-files", "check-attr"} {
				if slices.Contains(subs, s) {
					t.Errorf("the check ran %q for a repository that declares no lfs program: %q", s, subs)
				}
			}
			if res.LFS != nil {
				t.Errorf("the result carries a reading of LFS the check did not make: %+v", res.LFS)
			}
		})
	}
}

// With a program declared the scan is made, and the decision is the one it always was: refused without git-lfs, made with it.
func TestAStageWithAnLFSFilterDeclaredDecidesAsBefore(t *testing.T) {
	for _, tc := range []struct {
		name      string
		installed bool
		refused   bool
	}{{"without git-lfs", false, true}, {"with git-lfs", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			r := lfsRepo(t)
			m := fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "plain.txt")
			userFile(t, userDeclaresTheLFS)
			m = withTools(t, m, &scan.Report{GitAvailable: true, GitLFSAvailable: tc.installed})
			f := newFlow(t, m)
			f.key(keymap.Space)
			if !f.started() {
				text, _ := f.said()
				t.Fatalf("nothing started: %q", text)
			}
			res, subs := checkReads(t, f)
			if !slices.Contains(subs, "ls-files") || !slices.Contains(subs, "check-attr") {
				t.Errorf("a declared program must be followed by the scan, the check ran %q", subs)
			}
			if tc.refused != (res.Outcome == OutcomeRefused) || (tc.refused && res.Refusal.Code != gitgraph.CodeLFSNotInstalled) {
				t.Errorf("outcome %v, refusal %+v, refused wanted %v", res.Outcome, res.Refusal, tc.refused)
			}
		})
	}
}

func TestTheProductionReaderHoldsTheLFSFilterRead(t *testing.T) {
	if gitReads.lfsFilter == nil {
		t.Fatal("the production reader has no read of the lfs filter: a stage would scan every tracked path")
	}
}

// A question about the filter that cannot be answered is not an answer: the scan is made, and a scan that fails refuses.
func TestAStageWhoseFilterQuestionFailsScansAndRefusesWhenTheScanFails(t *testing.T) {
	r := lfsRepo(t)
	m := fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "plain.txt")
	m = withTools(t, m, &scan.Report{GitAvailable: true, GitLFSAvailable: true})
	m.reads.lfsFilter = func(context.Context, string) (bool, error) { return false, errors.New("boom") }
	m.reads.lfs = func(context.Context, string) (gitread.LFSUse, error) { return gitread.LFSUse{}, errors.New("boom") }
	f := newFlow(t, m)
	f.key(keymap.Space)
	res, _ := checkReads(t, f)
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeCheckFailed {
		t.Errorf("outcome %v, refusal %+v, want the check that failed", res.Outcome, res.Refusal)
	}
}
