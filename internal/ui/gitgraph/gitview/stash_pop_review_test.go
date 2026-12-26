package gitview

import (
	"context"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// popApplies pops the entry and wants it done.
func popApplies(t *testing.T, r *gitrepo.Repo, sha string) {
	t.Helper()
	f := openStash(t, r).askPop(sha).pickApply()
	text, _, res := popOutcome(t, f)
	if res == nil || res.Outcome != OutcomeDone {
		t.Fatalf("result %+v, footer %q", res, text)
	}
}

// A path that left HEAD after the stash and that the entry never changed is not one git writes: the ignored file left
// there is not in the way.
func TestAPopIgnoresAPathTheEntryNeverChanged(t *testing.T) {
	isolated(t)
	r := stashBase(t)
	commitFileAs(r, "conf", "tracked\n")
	r.WriteFile("a.txt", "popped a\n")
	sha := stashNow(t, r, "main", r.Root, "without conf")
	r.Git("rm", "-q", "--cached", "--", "conf")
	r.WriteFile(".gitignore", "conf\n")
	literalAdd(t, r, ".gitignore")
	r.Git("commit", "-q", "-m", "untrack conf")
	r.WriteFile("conf", "mine\n")

	popApplies(t, r, sha)

	if got := readFileOf(t, r, "conf"); got != "mine\n" {
		t.Errorf("conf is %q", got)
	}
}

// What the entry removes is not in the way of what it puts there.
func TestAPopTurnsAFileIntoAFolderAndBack(t *testing.T) {
	for name, tc := range map[string]struct {
		base, stashed map[string]string
		removed       string
		staged        bool
	}{
		"file to folder, staged":    {map[string]string{"p": "file\n"}, map[string]string{"p/b": "in\n"}, "p", true},
		"file to folder, untracked": {map[string]string{"p": "file\n"}, map[string]string{"p/b": "in\n"}, "p", false},
		"folder to file, staged":    {map[string]string{"d/x": "x\n", "d/s/y": "y\n"}, map[string]string{"d": "file\n"}, "d", true},
		"folder to file, untracked": {map[string]string{"d/x": "x\n"}, map[string]string{"d": "file\n"}, "d", false},
	} {
		t.Run(name, func(t *testing.T) {
			isolated(t)
			r := stashBase(t)
			for path, body := range tc.base {
				commitFileAs(r, path, body)
			}
			r.Git("rm", "-q", "-r", "--", tc.removed)
			for path, body := range tc.stashed {
				r.WriteFile(path, body)
				if tc.staged {
					literalAdd(t, r, path)
				}
			}
			sha := stashNow(t, r, "main", r.Root, "type change")

			popApplies(t, r, sha)

			for path, body := range tc.stashed {
				if got := readFileOf(t, r, path); got != body {
					t.Errorf("%s is %q", path, got)
				}
			}
		})
	}
}

// Anything in a removed folder that the entry does not remove, and a removed path HEAD changed since (git would move a
// side to another name), are still refused.
func TestAPopStillRefusesWhatTheEntryDoesNotRemove(t *testing.T) {
	for name, after := range map[string]func(r *gitrepo.Repo){
		"an ignored file in the folder": func(r *gitrepo.Repo) {
			r.WriteFile(".git/info/exclude", "keep\n")
			r.WriteFile("d/keep", "precious\n")
		},
		"a file HEAD added to the folder": func(r *gitrepo.Repo) { commitFileAs(r, "d/new", "head\n") },
		"a file HEAD changed": func(r *gitrepo.Repo) {
			commitFileAs(r, "d/x", "head\n")
			r.WriteFile(".git/info/exclude", "d~*\n")
			r.WriteFile("d~Stashed changes", "precious\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			isolated(t)
			r := stashBase(t)
			commitFileAs(r, "d/x", "x\n")
			r.Git("rm", "-q", "-r", "--", "d")
			r.WriteFile("d", "file\n")
			literalAdd(t, r, "d")
			sha := stashNow(t, r, "main", r.Root, "folder to file")
			after(r)
			f := openStash(t, r)
			spies := countStash(t)
			f.askPop(sha).pickApply()

			want := []string{"d"}
			if readFileOf(t, r, "d~Stashed changes") != "" {
				want = append(want, "d~Stashed changes")
			}
			expectSaid(t, f, gitgraph.StashIgnoredInWay(want, len(want)))
			if got := writeSpecs(spies); len(got) != 0 {
				t.Errorf("git was asked to write %v", got)
			}
		})
	}
}

// onApplyDone runs then after git applied the entry.
func onApplyDone(t *testing.T, then func()) *commitSpies {
	t.Helper()
	return onApply(t, func(run func(context.Context, gitexec.Spec) (gitexec.Result, error), ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		res, err := run(ctx, s)
		then()
		return res, err
	})
}

func TestAnEntryGoneAfterTheApplyIsASuccessSaidAtWarn(t *testing.T) {
	for name, forget := range map[string]bool{"from the stack": false, "from the stack and the record": true} {
		t.Run(name, func(t *testing.T) {
			w := newPopWorld(t)
			f := openStash(t, w.r)
			spies := onApplyDone(t, func() {
				w.r.Git("stash", "drop", "stash@{0}")
				if forget {
					if err := stashmem.RemoveOwned(commonDirOf(w.r), w.sha); err != nil {
						t.Error(err)
					}
				}
			})
			f.askPop(w.sha).pickApply()

			text, level, res := popOutcome(t, f)
			want := gitgraph.ReasonStashAppliedEntryGone.Text
			if res == nil || res.Outcome != OutcomeDone || text != want || level != components.LevelWarning {
				t.Fatalf("result %+v, footer %q at %v, want %q at Warn", res, text, level, want)
			}
			if got := dropSpecs(spies); len(got) != 0 {
				t.Errorf("a drop was started: %v", got)
			}
			if got := recordedSHAs(t, w.r); len(got) != 0 {
				t.Errorf("the record still names %v", got)
			}
		})
	}
}
