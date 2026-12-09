package gitview

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// measuredTrack is what git printed for the three commands of the tracking of a remote branch, as it printed it (GG-30,
// DEVDESK-932, D239). The texts are the dated measurement docs/measurements/2026-12-09-track-remote-branch.md, taken with
// LC_ALL=C on Linux with git 2.47.3, through the executor (`gitexec.Run`, `WriteLocal`) the way the view starts them, bar
// the one row that the executor must never run (`switch --create --track`: raw, as the proof of why it is not used).
// Rules, the ones of the other measured tables (measured_delete_test.go, measured_switch_test.go):
//
//   - a text is added to this table only after it was observed; a text the design needs and nobody measured is not in
//     it. Nothing here was measured on macOS or Windows, and none on a git other than 2.47.3;
//   - a folder of the machine is written `<path>`;
//   - Config is what `git config --get-regexp ^branch\.<name>\.` printed AFTER the command (the effect that is not a text:
//     a refused command wrote nothing), Upstream what `for-each-ref --format=%(upstream)` said;
//   - TestMeasuredTrackTextsAreInTheMeasurement fails on an anchor or a text the note does not hold (it fails while the note
//     does not exist), and TestMeasuredTrackTextsReplayOnThisGit runs the scenarios on the git of the machine and fails
//     when it words a line otherwise.
var measuredTrack = []struct {
	ID       string
	Scenario string
	Exit     int
	Stdout   string
	Stderr   string
	Config   string
	Upstream string
	Anchors  []string
}{
	{ID: "branch-no-track", Scenario: "the first command: the branch at the commit of the remote branch, no upstream", Exit: 0,
		Anchors: []string{"### branch-no-track"}},
	{ID: "branch-no-track-exists", Scenario: "the first command when the branch is already there", Exit: 128,
		Stderr:  "fatal: a branch named 'feature-x' already exists\n",
		Anchors: []string{"fatal: a branch named 'feature-x' already exists"}},
	{ID: "set-upstream-ok", Scenario: "the second command", Exit: 0,
		Stdout:   "branch 'feature-x' set up to track 'origin/feature-x'.\n",
		Config:   "branch.feature-x.remote origin\nbranch.feature-x.merge refs/heads/feature-x",
		Upstream: "refs/remotes/origin/feature-x",
		Anchors:  []string{"branch 'feature-x' set up to track 'origin/feature-x'."}},
	{ID: "set-upstream-slash", Scenario: "a branch name with a slash", Exit: 0,
		Stdout:   "branch 'feat/x' set up to track 'origin/feat/x'.\n",
		Config:   "branch.feat/x.remote origin\nbranch.feat/x.merge refs/heads/feat/x",
		Upstream: "refs/remotes/origin/feat/x",
		Anchors:  []string{"branch 'feat/x' set up to track 'origin/feat/x'."}},
	{ID: "set-upstream-second-remote", Scenario: "the branch is on both remotes at different commits: the remote of the reference given is the one written", Exit: 0,
		Stdout:   "branch 'feature-x' set up to track 'second/feature-x'.\n",
		Config:   "branch.feature-x.remote second\nbranch.feature-x.merge refs/heads/feature-x",
		Upstream: "refs/remotes/second/feature-x",
		Anchors:  []string{"branch 'feature-x' set up to track 'second/feature-x'."}},
	{ID: "set-upstream-autosetuprebase", Scenario: "branch.autoSetupRebase=always in the user's configuration writes a third key", Exit: 0,
		Stdout:   "branch 'feature-x' set up to track 'origin/feature-x' by rebasing.\n",
		Config:   "branch.feature-x.remote origin\nbranch.feature-x.merge refs/heads/feature-x\nbranch.feature-x.rebase true",
		Upstream: "refs/remotes/origin/feature-x",
		Anchors:  []string{"by rebasing."}},
	{ID: "set-upstream-ambiguous", Scenario: "two remotes map into refs/remotes/origin/*", Exit: 128,
		Stderr: "fatal: not tracking: ambiguous information for ref 'refs/remotes/origin/feature-x'\nhint: There are multiple remotes whose fetch refspecs map to the remote\n" +
			"hint: tracking ref 'refs/remotes/origin/feature-x':\nhint:   origin\nhint:   evil\nhint:\nhint: This is typically a configuration error.\nhint:\n" +
			"hint: To support setting up tracking branches, ensure that\nhint: different remotes' fetch refspecs map into different\nhint: tracking namespaces.\n",
		Anchors: []string{"fatal: not tracking: ambiguous information for ref 'refs/remotes/origin/feature-x'"}},
	{ID: "set-upstream-unmapped", Scenario: "a reference under refs/remotes/ that no remote's refspec maps into", Exit: 128,
		Stderr:  "fatal: cannot set up tracking information; starting point 'refs/remotes/other/thing' is not a branch\n",
		Anchors: []string{"fatal: cannot set up tracking information; starting point 'refs/remotes/other/thing' is not a branch"}},
	{ID: "set-upstream-negative", Scenario: "remote.origin.fetch also holds ^refs/heads/feature-x", Exit: 128,
		Stderr:  "fatal: cannot set up tracking information; starting point 'refs/remotes/origin/feature-x' is not a branch\n",
		Anchors: []string{"fatal: cannot set up tracking information; starting point 'refs/remotes/origin/feature-x' is not a branch"}},
	{ID: "set-upstream-remote-section-removed", Scenario: "the reference of a remote whose section is gone from the configuration", Exit: 128,
		Stderr:  "fatal: cannot set up tracking information; starting point 'refs/remotes/second/feature-x' is not a branch\n",
		Anchors: []string{"fatal: cannot set up tracking information; starting point 'refs/remotes/second/feature-x' is not a branch"}},
	{ID: "set-upstream-gone", Scenario: "the remote-tracking reference does not exist", Exit: 128,
		Stderr: "fatal: the requested upstream branch 'refs/remotes/origin/gone' does not exist\nhint:\nhint: If you are planning on basing your work on an upstream\n" +
			"hint: branch that already exists at the remote, you may need to\nhint: run \"git fetch\" to retrieve it.\nhint:\n" +
			"hint: If you are planning to push out a new local branch that\nhint: will track its remote counterpart, you may want to use\n" +
			"hint: \"git push -u\" to set the upstream config as you push.\nhint: Disable this message with \"git config advice.setUpstreamFailure false\"\n",
		Anchors: []string{"fatal: the requested upstream branch 'refs/remotes/origin/gone' does not exist"}},
	{ID: "set-upstream-no-branch", Scenario: "the local branch is not there", Exit: 128,
		Stderr:  "fatal: branch 'nope' does not exist\n",
		Anchors: []string{"fatal: branch 'nope' does not exist"}},
	{ID: "set-upstream-config-lock", Scenario: ".git/config.lock exists: not the Unable to create shape of gitlock.InText", Exit: 1,
		Stderr: "error: could not lock config file .git/config: File exists\nerror: unable to write upstream branch configuration\nhint:\n" +
			"hint: After fixing the error cause you may try to fix up\nhint: the remote tracking information by invoking:\n" +
			"hint:   git branch --set-upstream-to=origin/refs/heads/feature-x\n",
		Anchors: []string{"error: could not lock config file .git/config: File exists"}},
	{ID: "switch-after-the-upstream", Scenario: "the third command: the switch of GG-26a on the branch the two commands made", Exit: 0,
		Stdout:   "Your branch is up to date with 'origin/feature-x'.\n",
		Stderr:   "Switched to branch 'feature-x'\n",
		Config:   "branch.feature-x.remote origin\nbranch.feature-x.merge refs/heads/feature-x",
		Upstream: "refs/remotes/origin/feature-x",
		Anchors:  []string{"Switched to branch 'feature-x'"}},
	{ID: "switch-overwrite-after-the-upstream", Scenario: "an untracked file is the branch's own: the branch and its upstream exist, HEAD did not move", Exit: 1,
		Stderr:   "error: The following untracked working tree files would be overwritten by checkout:\n\tfeature-x.txt\nPlease move or remove them before you switch branches.\nAborting\n",
		Config:   "branch.feature-x.remote origin\nbranch.feature-x.merge refs/heads/feature-x",
		Upstream: "refs/remotes/origin/feature-x",
		Anchors:  []string{"error: The following untracked working tree files would be overwritten by checkout:"}},
	{ID: "raw-switch-create-track-ambiguous", Scenario: "switch --create --track run RAW with two remotes that map into refs/remotes/origin/*: index and work tree of the target, HEAD unmoved", Exit: 128,
		Stderr: "fatal: not tracking: ambiguous information for ref 'refs/remotes/origin/feature-x'\nhint: There are multiple remotes whose fetch refspecs map to the remote\n" +
			"hint: tracking ref 'refs/remotes/origin/feature-x':\nhint:   origin\nhint:   evil\nhint:\nhint: This is typically a configuration error.\nhint:\n" +
			"hint: To support setting up tracking branches, ensure that\nhint: different remotes' fetch refspecs map into different\nhint: tracking namespaces.",
		Anchors: []string{"status after: \"A  feature-x.txt\"", "branch feature-x exists: true"}},
}

const trackMeasurementFile = "../../../../docs/measurements/2026-12-09-track-remote-branch.md"

func TestMeasuredTrackTextsAreInTheMeasurement(t *testing.T) {
	raw, err := os.ReadFile(trackMeasurementFile)
	if err != nil {
		t.Fatalf("the measurement note: %v", err)
	}
	doc := string(raw)
	for _, m := range measuredTrack {
		if len(m.Anchors) == 0 {
			t.Errorf("%s has no anchor: say where in the note it is", m.ID)
		}
		for _, a := range m.Anchors {
			if !strings.Contains(doc, a) {
				t.Errorf("%s: %q is not in the note", m.ID, a)
			}
		}
		for _, text := range []string{m.Stdout, m.Stderr, m.Config} {
			if text != "" && !strings.Contains(doc, strconv.Quote(text)) {
				t.Errorf("%s: %s is not in the note", m.ID, strconv.Quote(text))
			}
		}
		if !strings.Contains(doc, "### "+m.ID) {
			t.Errorf("%s has no section in the note", m.ID)
		}
	}
	if !strings.Contains(doc, "2.47.3") {
		t.Error("the note does not say which git the texts were measured on")
	}
}

// replayedTrack is what a scenario answered: the command's result, the configuration and the upstream it left.
type replayedTrack struct {
	res      gitexec.Result
	err      error
	folders  []string
	config   string
	upstream string
}

// The scenarios, run on the git of the machine through the executor: the table is not a memory of what git once said,
// it is what this git says, and the test fails on a git that words a line otherwise.
func TestMeasuredTrackTextsReplayOnThisGit(t *testing.T) {
	skipNoSentinel(t)
	if v := gitrepo.GitVersion(t); v.Major != 2 || v.Minor != 47 {
		t.Skipf("the texts were measured on git 2.47.3, this git is %s", v)
	}
	scenarios := trackScenarios()
	for _, m := range measuredTrack {
		t.Run(m.ID, func(t *testing.T) {
			run, ok := scenarios[m.ID]
			if !ok {
				t.Fatalf("no scenario replays %s", m.ID)
			}
			got := run(t)
			if (got.err == nil) != (m.Exit == 0) {
				t.Errorf("err = %v, the measured exit code is %d", got.err, m.Exit)
			}
			var exit *gitexec.ExitError
			if errors.As(got.err, &exit) && exit.Code != m.Exit {
				t.Errorf("exit code %d, measured %d", exit.Code, m.Exit)
			}
			if out := normalized(got.res.Stdout, got.folders...); out != m.Stdout {
				t.Errorf("standard output %q, measured %q", out, m.Stdout)
			}
			if out := normalized(got.res.Stderr, got.folders...); out != m.Stderr {
				t.Errorf("standard error %q, measured %q", out, m.Stderr)
			}
			if got.config != m.Config || got.upstream != m.Upstream {
				t.Errorf("configuration %q and upstream %q, measured %q and %q", got.config, got.upstream, m.Config, m.Upstream)
			}
		})
	}
	if len(scenarios) != len(measuredTrack) {
		t.Errorf("%d scenarios for %d rows", len(scenarios), len(measuredTrack))
	}
}
