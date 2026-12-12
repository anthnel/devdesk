package gitexec

import (
	"slices"
	"testing"
)

// subsStarted is the subcommand of every process a Run started for its repository, in order: the
// probe of the version is no part of a Run's own processes.
func subsStarted(c *gitCalls) []string {
	var subs []string
	for _, a := range c.all() {
		if len(a) == 1 && a[0] == "--version" {
			continue
		}
		subs = append(subs, a[0])
	}
	return subs
}

// A Run of the Read profile starts the check that the folder is the top of a repository, then, for
// a form that can start a filter driver, the reading of the configuration, then the command, one
// after another. Result.Processes says how many, and it is what the git view counts an opening in
// (gitread.Event.Processes): a change of the executor that moves the number shows here.
func TestARunOfTheReadProfileStartsThreeProcessesOneAfterAnother(t *testing.T) {
	r := newRepo(t)
	calls := recordGit(t, nil)
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "status", Opts: []string{"--porcelain"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"rev-parse", "config", "status"}
	if got := subsStarted(calls); !slices.Equal(got, want) {
		t.Fatalf("started %v, want %v", got, want)
	}
	if res.Processes != len(want) {
		t.Errorf("Result.Processes = %d, want %d", res.Processes, len(want))
	}
}

// A form that cannot start a filter driver does not pay for the listing of the configuration.
func TestAReadFormWithoutAListingStartsTwoProcesses(t *testing.T) {
	r := newRepo(t)
	calls := recordGit(t, nil)
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "for-each-ref", Opts: []string{"--format=x"}, Revs: []string{"refs/heads/"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"rev-parse", "for-each-ref"}
	if got := subsStarted(calls); !slices.Equal(got, want) {
		t.Fatalf("started %v, want %v", got, want)
	}
	if res.Processes != len(want) {
		t.Errorf("Result.Processes = %d, want %d", res.Processes, len(want))
	}
}

// What Result.Processes counts is what ran, for every form of the table and for the ones that list,
// and it is set when the command fails too.
func TestResultProcessesIsWhatRan(t *testing.T) {
	r := newRepo(t)
	for _, tc := range []struct {
		name string
		spec Spec
		want []string
	}{
		{"a form with no listing", Spec{Profile: Read, Sub: "rev-parse", Opts: []string{"--verify"}, Revs: []string{"HEAD"}}, []string{"rev-parse", "rev-parse"}},
		{"a sub-verb in the table", Spec{Profile: Read, Sub: "stash list"}, []string{"rev-parse", "stash"}},
		{"a form that lists", Spec{Profile: Read, Sub: "diff"}, []string{"rev-parse", "config", "diff"}},
		{"show lists on purpose", Spec{Profile: Read, Sub: "show", Revs: []string{"HEAD"}}, []string{"rev-parse", "config", "show"}},
		{"a write lists too, for the hooks the configuration declares", Spec{Profile: WriteLocal, Sub: "branch", Opts: []string{"--list"}}, []string{"rev-parse", "config", "branch"}},
		{"a failing command", Spec{Profile: Read, Sub: "rev-parse", Opts: []string{"--verify"}, Revs: []string{"no-such-revision"}}, []string{"rev-parse", "rev-parse"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := recordGit(t, nil)
			tc.spec.Repo = r.Root
			res, _ := Run(t.Context(), tc.spec)
			if got := subsStarted(calls); !slices.Equal(got, tc.want) {
				t.Fatalf("started %v, want %v", got, tc.want)
			}
			if res.Processes != len(tc.want) {
				t.Errorf("Result.Processes = %d, want %d", res.Processes, len(tc.want))
			}
		})
	}
}

// A refusal before anything started counts nothing.
func TestResultProcessesIsZeroForARefusedSpec(t *testing.T) {
	r := newRepo(t)
	calls := recordGit(t, nil)
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "push"})
	if err == nil {
		t.Fatal("a push of the Read profile was accepted")
	}
	if res.Processes != 0 || len(subsStarted(calls)) != 0 {
		t.Errorf("Processes = %d, started %v: a refused Spec starts nothing", res.Processes, subsStarted(calls))
	}
}

// Only the Read profile lists less: the others keep what they read. Commit lists too while it turns
// the hooks off (until GG-33a), for the names of the hooks of the configuration; Network
// always lists, for the credential helpers and the ssh command of the user's own files, and
// WriteLocal always lists, for the hooks the configuration declares (git 2.54 turns a hook off by
// its name), whatever the form.
func TestOnlyTheReadProfileLeavesTheListingOut(t *testing.T) {
	for sub := range noFilterForms {
		if !listsConfig(Network, sub) {
			t.Errorf("a Network command of the form %q does not list", sub)
		}
		if !listsConfig(WriteLocal, sub) {
			t.Errorf("a WriteLocal command of the form %q does not list: the table is for the Read profile", sub)
		}
		if !listsConfig(Commit, sub) {
			t.Errorf("a Commit command of the form %q does not list: it turns the hooks of the configuration off by name", sub)
		}
		if listsConfig(Read, sub) {
			t.Errorf("a Read command of the form %q lists", sub)
		}
	}
	for _, sub := range []string{"status", "diff", "show", "ls-files", "archive", "cat-file", "describe", "check-attr", "a-form-nobody-knows"} {
		if !listsConfig(Read, sub) {
			t.Errorf("a Read command of the form %q does not list: a form is listed unless it is proved", sub)
		}
	}
	for _, sub := range []string{"fetch", "push", "ls-remote"} {
		if !listsConfig(Network, sub) {
			t.Errorf("Network %s does not list", sub)
		}
	}
}
