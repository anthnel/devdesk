package gitexec

import (
	"testing"
)

// A Run of the Read profile starts three processes one after another: the check that the folder
// is the top of a repository, the reading of its configuration, then the command. The git view
// counts the opening of a repository in these (gitread.LaunchesPerRun, GG-37); a change of the
// executor that moves the number changes the constant there and the measure of the opening.
func TestARunOfTheReadProfileStartsThreeProcessesOneAfterAnother(t *testing.T) {
	r := newRepo(t)
	calls := recordGit(t, nil)
	if _, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "for-each-ref", Opts: []string{"--format=x"}, Revs: []string{"refs/heads/"}}); err != nil {
		t.Fatal(err)
	}
	var subs []string
	for _, a := range calls.all() {
		if len(a) == 1 && a[0] == "--version" {
			continue
		}
		subs = append(subs, a[0])
	}
	want := []string{"rev-parse", "config", "for-each-ref"}
	if len(subs) != len(want) {
		t.Fatalf("started %v, want %v", subs, want)
	}
	for i := range want {
		if subs[i] != want[i] {
			t.Fatalf("started %v, want %v", subs, want)
		}
	}
}
