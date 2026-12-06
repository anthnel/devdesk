package gitrepo

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitversion"
)

func gv(major, minor, patch int) gitversion.Version {
	return gitversion.Version{Major: major, Minor: minor, Patch: patch}
}

// A vector is dated only when the setting that carries it was added to git after the minimum:
// the date is the release notes', and a date that the minimum already has would only hide a
// trap that should always fire.
func TestAVectorIsDatedOnlyWhenAGitAddedItsKeyLater(t *testing.T) {
	dated := map[Vector]gitversion.Version{}
	for _, v := range Vectors() {
		if since := v.Since(); !since.IsZero() {
			dated[v] = since
			if !gitversion.Minimum.Less(since) {
				t.Errorf("%s is dated %v, which the minimum %v already has", v, since, gitversion.Minimum)
			}
		}
	}
	if got := dated[GPGSSHProgram]; got != gv(2, 34, 0) {
		t.Errorf("gpg.ssh.program is dated %v, want 2.34 (RelNotes 2.34.0: signing with SSH keys)", got)
	}
	if got := dated[HookConfig]; got != gv(2, 54, 0) {
		t.Errorf("hook.<name>.command is dated %v, want 2.54 (RelNotes 2.54.0: hooks defined in the configuration files)", got)
	}
	if len(dated) != 2 {
		t.Errorf("dated vectors = %v, want gpg.ssh.program and hook.<name>.command alone", dated)
	}
}

func TestAnOlderGitHasNotTheKeyOfADatedVectorAndSaysSo(t *testing.T) {
	for _, tc := range []struct {
		v    Vector
		have gitversion.Version
		want string // a word the reason holds, "" for none
	}{
		{GPGSSHProgram, gv(2, 32, 7), "2.32.7"},
		{GPGSSHProgram, gv(2, 33, 0), "2.34"},
		{GPGSSHProgram, gv(2, 34, 0), ""},
		{GPGSSHProgram, gv(2, 47, 3), ""},
		{GPGSSHProgram, gitversion.Version{}, ""}, // a version that cannot be read does not skip
		{FSMonitor, gv(2, 32, 0), ""},
		{GPGProgram, gv(2, 32, 0), ""},
	} {
		got := absentFrom(tc.v, tc.have)
		switch {
		case tc.want == "" && got != "":
			t.Errorf("absentFrom(%s, %v) = %q, want none", tc.v, tc.have, got)
		case tc.want != "" && !strings.Contains(got, tc.want):
			t.Errorf("absentFrom(%s, %v) = %q, want it to hold %q", tc.v, tc.have, got, tc.want)
		}
		if tc.want != "" && !strings.Contains(got, string(tc.v)) {
			t.Errorf("the reason does not name the vector: %q", got)
		}
	}
}

// On a git older than the key the trap cannot fire, and that is shown, not assumed: the dated
// vectors are armed anyway, the raw command runs and the sentinel stays silent. Without this a
// skipped vector could be a trap that never worked. On a git that has the key the control is
// the ordinary one (TestEveryTrapIsArmedAndFiresOnRawGit) and nothing is skipped.
func TestAVectorAbsentFromThisGitIsProvenInert(t *testing.T) {
	have := GitVersion(t)
	for _, v := range Vectors() {
		reason := absentFrom(v, have)
		if reason == "" {
			continue
		}
		t.Run(string(v), func(t *testing.T) {
			r := New(t)
			tr := r.arm(v)
			tr.Fire()
			tr.NoSentinel(t)
			t.Skip(reason)
		})
	}
}

// Arm skips, with the reason, a vector this git cannot have; it never fails for it.
func TestArmSkipsAVectorThatThisGitDoesNotHave(t *testing.T) {
	old := localGit
	t.Cleanup(func() { localGit = old })
	localGit = func(testing.TB) gitversion.Version { return gv(2, 32, 7) }
	s := &skipper{TB: t}
	defer func() {
		r := recover()
		if _, ok := r.(skipped); !ok {
			t.Fatalf("Arm did not skip (recovered %v)", r)
		}
		if !strings.Contains(s.reason, "gpg.ssh.program") || !strings.Contains(s.reason, "2.34") {
			t.Errorf("reason = %q", s.reason)
		}
	}()
	armCheck(s, GPGSSHProgram)
}

func TestGitVersionIsTheVersionOfTheGitTheHarnessRuns(t *testing.T) {
	Require(t)
	have := GitVersion(t)
	if have.IsZero() || have.TooOld() {
		t.Fatalf("GitVersion = %v on a git the harness accepts", have)
	}
}
