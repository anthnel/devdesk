package gitgraph

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// switchesSometimes are the actions that end with a switch only when the user picks the button that switches
// ("Create and switch", GG-28): their declaration lists the switch, their Write is gated as a switch only then.
var switchesSometimes = map[keymap.GitAction]bool{keymap.ActCreateBranch: true}

var (
	activeLFS = gitread.LFSUse{Files: 3, Complete: true, Filter: true}
	withLFS   = LFSTool{Known: true, Installed: true}
	noLFS     = LFSTool{Known: true}
)

// The actions the gate applies to are the ones whose commands convert files, and no other: the
// declaration follows what the actions run.
func TestTheGateAppliesToTheActionsThatConvertFiles(t *testing.T) {
	converting := map[string]bool{"switch": true, "add": true, "merge": true, "stash push": true, "stash pop": true, "stash apply": true}
	for _, a := range DeclaredActions() {
		runs, ok := ActionRuns(a)
		if !ok {
			if TouchesFiles(a) {
				t.Errorf("%q is not a write and is gated", a)
			}
			continue
		}
		if switchesSometimes[a] {
			// it converts files only when it ends with a switch: the Write names the gate of a switch then (Write.Gate),
			// and the action itself is not gated, so a creation alone is neither refused nor told about LFS
			if !slices.ContainsFunc(runs, func(r Run) bool { return converting[r.Sub] }) || TouchesFiles(a) {
				t.Errorf("%q runs %v: it must declare the switch it may end with, and the table must not gate it (TouchesFiles = %v)", a, runs, TouchesFiles(a))
			}
			continue
		}
		want := slices.ContainsFunc(runs, func(r Run) bool { return converting[r.Sub] })
		if got := TouchesFiles(a); got != want {
			t.Errorf("%q runs %v: TouchesFiles = %v, want %v", a, runs, got, want)
		}
	}
	for a := range filesTouched {
		if _, ok := ActionRuns(a); !ok {
			t.Errorf("%q is gated and declares no command", a)
		}
	}
}

// What the executor forces the recursion off on is what the notice is for.
func TestTheRecursionNoticeIsForTheCommandsTheExecutorForcesItOffOn(t *testing.T) {
	forced := map[string]bool{"switch": true, "fetch": true}
	for _, a := range DeclaredActions() {
		runs, ok := ActionRuns(a)
		if !ok {
			continue
		}
		if switchesSometimes[a] {
			if RecursesSubmodules(a) {
				t.Errorf("%q recurses on its own: only the switch it may end with does", a)
			}
			continue
		}
		want := slices.ContainsFunc(runs, func(r Run) bool { return forced[r.Sub] })
		if got := RecursesSubmodules(a); got != want {
			t.Errorf("%q runs %v: RecursesSubmodules = %v, want %v", a, runs, got, want)
		}
	}
}

func TestEveryActionThatTouchesFilesMeetsTheLFSRefusal(t *testing.T) {
	for _, a := range DeclaredActions() {
		codes, _ := ActionRefusals(a)
		if switchesSometimes[a] {
			// not gated itself, but "Create and switch" can meet the refusal: it is listed
			if !slices.Contains(codes, CodeLFSNotInstalled) || TouchesFiles(a) {
				t.Errorf("%q: lists the LFS refusal = %v, touches files = %v, want listed and not gated", a, slices.Contains(codes, CodeLFSNotInstalled), TouchesFiles(a))
			}
			continue
		}
		if got := slices.Contains(codes, CodeLFSNotInstalled); got != TouchesFiles(a) {
			t.Errorf("%q: lists the LFS refusal = %v, touches files = %v", a, got, TouchesFiles(a))
		}
	}
}

func TestLFSNotInstalledRefusesEveryActionThatTouchesFiles(t *testing.T) {
	for a := range filesTouched {
		g := GateFiles(a, FilesFacts{LFS: activeLFS, Tool: noLFS})
		if !g.Refused || g.Refusal.Text != "Git LFS is not installed: 3 file(s) would not be restored correctly" || len(g.Notices) != 0 {
			t.Errorf("%q: %+v", a, g)
		}
		if g.Refusal.Code != CodeLFSNotInstalled || g.Refusal.Level != components.LevelWarning {
			t.Errorf("%q: %+v", a, g.Refusal)
		}
		if r, ok := g.Refusal.Checked(); !ok || r != g.Refusal {
			t.Errorf("%q: the refusal does not survive Checked: %+v", a, r)
		}
	}
}

func TestLFSInstalledWarnsThatTheActionMayDownload(t *testing.T) {
	g := GateFiles(keymap.ActSwitchBranch, FilesFacts{LFS: activeLFS, Tool: withLFS})
	if g.Refused || len(g.Notices) != 1 || g.Notices[0].Text != "This action may download LFS files from the network" || g.Notices[0].Level != components.LevelInfo {
		t.Errorf("%+v", g)
	}
}

// Without a driver, or without a routed path, git does nothing special: no refusal and no notice,
// installed or not.
func TestLFSThatDoesNothingSaysNothing(t *testing.T) {
	for _, u := range []gitread.LFSUse{
		{}, {Complete: true},
		{Files: 4, Complete: true},                // routed, no driver
		{Complete: true, Filter: true},            // a driver, nothing routed to it
		{Files: 0, Complete: true, Filter: false}, // none
	} {
		for _, tool := range []LFSTool{{}, noLFS, withLFS} {
			if g := GateFiles(keymap.ActFetch, FilesFacts{LFS: u, Tool: tool}); g.Refused || len(g.Notices) != 0 {
				t.Errorf("%+v with %+v: %+v", u, tool, g)
			}
		}
	}
}

// An action that converts no file is never gated, whatever LFS is.
func TestAnActionThatConvertsNoFileIsNotGated(t *testing.T) {
	for _, a := range []keymap.GitAction{keymap.ActCommit, keymap.ActDeleteBranch, keymap.ActUnstage, keymap.ActDrop, keymap.ActPublish, keymap.ActCreateBranch} {
		if g := GateFiles(a, FilesFacts{LFS: activeLFS, Tool: noLFS}); g.Refused || len(g.Notices) != 0 {
			t.Errorf("%q: %+v", a, g)
		}
	}
}

// A detection that has not answered is not the answer "absent": the action is not started on a guess,
// and the sentence is the registry's one for a check that could not be made.
func TestADetectionThatHasNotAnsweredRefusesAnActiveLFS(t *testing.T) {
	g := GateFiles(keymap.ActStage, FilesFacts{LFS: activeLFS, Tool: LFSTool{}})
	if !g.Refused || g.Refusal != ReasonCheckFailed {
		t.Errorf("%+v", g)
	}
	if g := GateFiles(keymap.ActStage, FilesFacts{LFS: gitread.LFSUse{Files: 2, Complete: true}, Tool: LFSTool{}}); g.Refused {
		t.Errorf("no driver, nothing to detect: %+v", g)
	}
}

// Paths that were not all examined give no exact count: the sentence does not say a number.
func TestAnIncompleteExaminationDoesNotSayANumber(t *testing.T) {
	const want = "Git LFS is not installed: some files would not be restored correctly"
	for _, u := range []gitread.LFSUse{{Files: 3, Filter: true}, {Filter: true}} {
		g := GateFiles(keymap.ActSwitchBranch, FilesFacts{LFS: u, Tool: noLFS})
		if !g.Refused || g.Refusal.Text != want {
			t.Errorf("%+v: %+v", u, g)
		}
		if r, ok := g.Refusal.Checked(); !ok || r != g.Refusal {
			t.Errorf("%+v: the refusal does not survive Checked: %+v", u, r)
		}
	}
	if got := LFSNotInstalled(gitread.LFSUse{Files: 1, Complete: true}).Text; got != "Git LFS is not installed: 1 file(s) would not be restored correctly" {
		t.Errorf("an exact count: %q", got)
	}
}

// The user's configuration asked for the recursion: switch and F say it was set aside; the other
// actions do not, and no configuration says nothing.
func TestSubmoduleRecursionIsSaidForTheActionsItReaches(t *testing.T) {
	for _, a := range []keymap.GitAction{keymap.ActSwitchBranch, keymap.ActTrackBranch, keymap.ActFetch} {
		g := GateFiles(a, FilesFacts{Recursion: true})
		if g.Refused || len(g.Notices) != 1 || g.Notices[0].Text != "Submodules are not updated by DevDesk" {
			t.Errorf("%q: %+v", a, g)
		}
		if g := GateFiles(a, FilesFacts{}); len(g.Notices) != 0 {
			t.Errorf("%q with no recursion: %+v", a, g)
		}
	}
	for _, a := range []keymap.GitAction{keymap.ActStage, keymap.ActCommit, keymap.ActStash, keymap.ActPublish, keymap.ActUnstage} {
		if g := GateFiles(a, FilesFacts{Recursion: true}); len(g.Notices) != 0 {
			t.Errorf("%q: %+v", a, g)
		}
	}
}

func TestBothNoticesComeTogetherInOrder(t *testing.T) {
	g := GateFiles(keymap.ActFetch, FilesFacts{LFS: activeLFS, Tool: withLFS, Recursion: true})
	if g.Refused || len(g.Notices) != 2 || g.Notices[0] != ReasonLFSMayDownload || g.Notices[1] != ReasonSubmodulesNotUpdated {
		t.Errorf("%+v", g)
	}
	// a refusal carries no notice
	if g := GateFiles(keymap.ActFetch, FilesFacts{LFS: activeLFS, Tool: noLFS, Recursion: true}); !g.Refused || len(g.Notices) != 0 {
		t.Errorf("%+v", g)
	}
}

func TestLFSToolOfCopiesTheDetection(t *testing.T) {
	if got := LFSToolOf(nil); got != (LFSTool{}) {
		t.Errorf("no answer: %+v", got)
	}
	if got := LFSToolOf(&scan.Report{}); got != noLFS {
		t.Errorf("absent: %+v", got)
	}
	if got := LFSToolOf(&scan.Report{GitLFSAvailable: true}); got != withLFS {
		t.Errorf("present: %+v", got)
	}
}

// What the gate decides for is a write the executor can run.
func TestGatedActionsRunCommandsOfTheWriteProfiles(t *testing.T) {
	for a := range filesTouched {
		runs, _ := ActionRuns(a)
		for _, r := range runs {
			if r.Profile != gitexec.WriteLocal && r.Profile != gitexec.Network {
				t.Errorf("%q: %v", a, r)
			}
		}
	}
}

// A push is refused where a path is routed to Git LFS, and a repository too large to be examined that no
// examined path routes to LFS says that instead of claiming it uses LFS.
func TestAPushIsRefusedInAnLFSRepositoryAndSaysSoOnlyWhenItIs(t *testing.T) {
	for name, tc := range map[string]struct {
		facts FilesFacts
		want  *Refusal
	}{
		"not read":                    {FilesFacts{}, nil},
		"no LFS, examined":            {FilesFacts{LFSRead: true, LFS: gitread.LFSUse{Complete: true}}, nil},
		"LFS paths":                   {FilesFacts{LFSRead: true, LFS: gitread.LFSUse{Files: 2, Complete: true}}, &ReasonPushLFS},
		"LFS paths, not all examined": {FilesFacts{LFSRead: true, LFS: gitread.LFSUse{Files: 2}}, &ReasonPushLFS},
		"too large to examine":        {FilesFacts{LFSRead: true, LFS: gitread.LFSUse{}}, &ReasonPushLFSUnchecked},
	} {
		g := GateFiles(keymap.ActPublish, tc.facts)
		if tc.want == nil && g.Refused || tc.want != nil && (!g.Refused || g.Refusal != *tc.want) {
			t.Errorf("%s: %+v", name, g)
		}
	}
	if ReasonPushLFSUnchecked.Text == ReasonPushLFS.Text || strings.Contains(ReasonPushLFSUnchecked.Text, "LFS repository") {
		t.Error("the sentence for a repository that was not examined claims it uses LFS")
	}
}

// The decision on the drivers the branch a switch goes to would put in play, on the facts alone: it holds on any
// machine, whatever its own configuration declares.
func TestTheTargetOfASwitchIsJudgedByItsDrivers(t *testing.T) {
	lfs, crypt := []string{"lfs"}, []string{"crypt"}
	both := []string{"crypt", "lfs"}
	for name, tt := range map[string]struct {
		f      TargetFacts
		tool   LFSTool
		code   Code // the refusal, "" for none
		notice bool
	}{
		"nothing declared, nothing runs":                     {TargetFacts{Routed: lfs, Judged: true}, withLFS, "", false},
		"nothing routed":                                     {TargetFacts{Declared: lfs, Judged: true, AttributesChanged: true}, noLFS, "", false},
		"routed but not declared":                            {TargetFacts{Declared: lfs, Routed: crypt, Judged: true}, withLFS, "", false},
		"lfs routed, git-lfs there":                          {TargetFacts{Declared: lfs, Routed: lfs, Judged: true}, withLFS, "", true},
		"lfs routed, no git-lfs":                             {TargetFacts{Declared: lfs, Routed: lfs, Judged: true}, noLFS, CodeLFSNotInstalled, false},
		"lfs routed, detection unanswered":                   {TargetFacts{Declared: lfs, Routed: lfs, Judged: true}, LFSTool{}, CodeCheckFailed, false},
		"lfs routed, the server changes":                     {TargetFacts{Declared: lfs, Routed: lfs, Judged: true, LFSConfigChanged: true}, withLFS, CodeSwitchLFSConfig, false},
		"the server changes, nothing routed":                 {TargetFacts{Declared: lfs, Judged: true, LFSConfigChanged: true}, withLFS, "", false},
		"another driver routed":                              {TargetFacts{Declared: crypt, Routed: crypt, Judged: true}, withLFS, CodeSwitchFilter, false},
		"another driver beside lfs":                          {TargetFacts{Declared: both, Routed: both, Judged: true}, withLFS, CodeSwitchFilter, false},
		"another driver, lfs only declared":                  {TargetFacts{Declared: lfs, Routed: both, Judged: true}, withLFS, "", true},
		"unjudged, attributes, lfs declared":                 {TargetFacts{Declared: lfs, AttributesChanged: true}, withLFS, CodeSwitchLFSConfig, false},
		"unjudged, server, lfs declared":                     {TargetFacts{Declared: lfs, LFSConfigChanged: true}, withLFS, CodeSwitchLFSConfig, false},
		"unjudged, attributes, crypt":                        {TargetFacts{Declared: crypt, AttributesChanged: true}, withLFS, CodeSwitchFilter, false},
		"unjudged, nothing changed":                          {TargetFacts{Declared: lfs}, withLFS, "", false},
		"unjudged, only the server, crypt":                   {TargetFacts{Declared: crypt, LFSConfigChanged: true}, withLFS, "", false},
		"cut output that found lfs, no tool":                 {TargetFacts{Declared: lfs, Routed: lfs}, noLFS, CodeLFSNotInstalled, false},
		"cut output that found another":                      {TargetFacts{Declared: both, Routed: crypt}, withLFS, CodeSwitchFilter, false},
		"attributes changed, one tracked nowhere":            {TargetFacts{Declared: lfs, Judged: true, AttributesChanged: true, UntrackedAttributes: true}, withLFS, CodeSwitchAttributes, false},
		"attributes changed, one tracked nowhere, no driver": {TargetFacts{Judged: true, AttributesChanged: true, UntrackedAttributes: true}, withLFS, "", false},
		"attributes kept, one tracked nowhere":               {TargetFacts{Declared: lfs, Judged: true, UntrackedAttributes: true}, withLFS, "", false},
		"attributes kept, one tracked nowhere, routed":       {TargetFacts{Declared: lfs, Routed: lfs, Judged: true, UntrackedAttributes: true}, noLFS, CodeLFSNotInstalled, false},
		"unjudged, attributes, both declared":                {TargetFacts{Declared: both, AttributesChanged: true}, withLFS, CodeSwitchFilter, false},
	} {
		g := GateTarget("feat", tt.f, tt.tool)
		switch {
		case tt.code == "" && g.Refused, tt.code != "" && (!g.Refused || g.Refusal.Code != tt.code):
			t.Errorf("%s: refused %v as %q, want %q", name, g.Refused, g.Refusal.Code, tt.code)
		case tt.notice != (len(g.Notices) == 1 && g.Notices[0].Code == CodeLFSMayDownload):
			t.Errorf("%s: notices %v, want the download notice: %v", name, g.Notices, tt.notice)
		case g.Refused && len(g.Notices) > 0:
			t.Errorf("%s: a refusal with notices", name)
		}
	}
}

func TestTheTargetGateSaysSomeFilesWhenItCannotCount(t *testing.T) {
	g := GateTarget("feat", TargetFacts{Declared: []string{"lfs"}, Routed: []string{"lfs"}, Judged: true}, noLFS)
	if g.Refusal.Text != "Git LFS is not installed: some files would not be restored correctly" {
		t.Error(g.Refusal.Text)
	}
}

// GG-28: creating a branch alone writes no file: nothing is converted, so the action is not gated, no LFS is read for it
// and no notice about LFS or the submodules describes a switch that does not happen. "Create and switch" does switch:
// its Write is gated as a switch is (Write.Gate = ActSwitchBranch), which the same gate then decides.
func TestCreatingABranchAloneIsNotGatedAndCreatingAndSwitchingIsGatedAsASwitch(t *testing.T) {
	if TouchesFiles(keymap.ActCreateBranch) || RecursesSubmodules(keymap.ActCreateBranch) || NeedsLFSFacts(keymap.ActCreateBranch) {
		t.Fatalf("create branch: TouchesFiles %v, RecursesSubmodules %v, NeedsLFSFacts %v, want all false",
			TouchesFiles(keymap.ActCreateBranch), RecursesSubmodules(keymap.ActCreateBranch), NeedsLFSFacts(keymap.ActCreateBranch))
	}
	if g := GateFiles(keymap.ActCreateBranch, FilesFacts{LFS: activeLFS, Tool: noLFS, Recursion: true}); g.Refused || len(g.Notices) != 0 {
		t.Errorf("a creation alone is gated: %+v", g)
	}
	// the switch that "Create and switch" ends with is what is gated
	g := GateFiles(keymap.ActSwitchBranch, FilesFacts{LFS: activeLFS, Tool: noLFS})
	if !g.Refused || g.Refusal.Code != CodeLFSNotInstalled {
		t.Errorf("an active LFS with no git-lfs: %+v", g)
	}
	if g := GateFiles(keymap.ActSwitchBranch, FilesFacts{Recursion: true}); g.Refused || len(g.Notices) != 1 || g.Notices[0].Text != "Submodules are not updated by DevDesk" {
		t.Errorf("the recursion notice: %+v", g)
	}
}
