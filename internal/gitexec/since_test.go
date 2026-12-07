package gitexec

import (
	"errors"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// knownSince are the forms of the lists (or that a story might add back) that a git newer than
// the minimum introduced, with the release that did, read in the release notes of git. A form
// of this table that is listed must say so (`@2.36` in rules.go); a form that nothing calls is
// not listed at all.
var knownSince = []struct {
	profile Profile
	sub     string
	opt     string
	since   gitversion.Version
	note    string
}{
	{Read, "worktree list", "-z", v(2, 36, 0), "RelNotes 2.36.0: `git worktree list -z`"},
	{Read, "ls-tree", "--object-only", v(2, 36, 0), "RelNotes 2.36.0: `ls-tree --oid-only` (named `--object-only` in the final release)"},
	{Read, "cat-file", "-Z", v(2, 42, 0), "RelNotes 2.42.0: `cat-file -Z`"},
	{Read, "check-attr", "--source", v(2, 40, 0), "RelNotes 2.40.0: `git check-attr --source=<tree-ish>`"},
}

// A form the release notes date after the minimum and that is listed carries its version, so
// a git that does not know it is refused by the executor and not left to say "unknown option".
func TestEveryFormAboveTheMinimumDeclaresItsVersion(t *testing.T) {
	t.Run("the table of known versions", func(t *testing.T) {
		for _, k := range knownSince {
			spec, listed := rules[k.profile][k.sub].opts[k.opt]
			if !listed {
				continue // not listed: nobody can send it
			}
			if spec.since.Less(k.since) {
				t.Errorf("%s %s %s is listed with since %v, git added it in %v (%s): declare its version in rules.go",
					k.profile, k.sub, k.opt, spec.since, k.since, k.note)
			}
		}
	})

	// The git on PATH is asked: an option it does not know must be dated after it. On the
	// minimum this proves nothing newer than 2.32 is admitted by mistake; on a recent git it
	// proves the dated forms are dated and nothing else is.
	have := gitrepo.GitVersion(t)
	r := gitrepo.New(t)
	const bogus = "--bogus-option-for-the-probe"
	unknown := regexp.MustCompile("(?i)unknown (option|switch)|unrecognized argument|invalid option")
	var undeclared []string
	for p, subs := range rules {
		for sub, rl := range subs {
			base := strings.Split(sub, " ")
			if control := r.Try(append(slices.Clone(base), bogus)...); control.Err == nil {
				continue // the command ignores an option it does not know: nothing to read
			}
			names := make([]string, 0, len(rl.opts))
			for n := range rl.opts {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, name := range names {
				spec := rl.opts[name]
				args := slices.Clone(base)
				if len(rl.needOne) > 0 && !slices.Contains(rl.needOne, name) {
					args = append(args, rl.needOne[0])
				}
				args = append(append(args, optionForms(name, spec)[0]...), bogus)
				res := r.Try(args...)
				isUnknown := res.Err != nil && unknown.MatchString(res.Stderr) && !strings.Contains(res.Stderr, "bogus-option-for-the-probe")
				if !isUnknown {
					continue
				}
				if !spec.since.IsZero() && have.Less(spec.since) {
					t.Run(p.String()+"/"+sub+"/"+name, func(t *testing.T) {
						t.Skipf("absent before git %s: this git is %s, it does not know %s", spec.since.MajorMinor(), have, name)
					})
					continue
				}
				undeclared = append(undeclared, p.String()+" "+sub+" "+name)
			}
		}
	}
	sort.Strings(undeclared)
	for _, form := range undeclared {
		t.Errorf("git %s does not know %q and rules.go does not date it: declare its version (`name@X.Y`) or remove the form", have, form)
	}
}

// A date at or below the minimum is dead weight and hides a form that should be undated.
func TestEveryDatedFormIsNewerThanTheMinimum(t *testing.T) {
	for p, subs := range rules {
		for sub, rl := range subs {
			if !rl.since.IsZero() && !gitversion.Minimum.Less(rl.since) {
				t.Errorf("%s %s: since %v is not newer than the minimum %v", p, sub, rl.since, gitversion.Minimum)
			}
			for name, spec := range rl.opts {
				if !spec.since.IsZero() && !gitversion.Minimum.Less(spec.since) {
					t.Errorf("%s %s %s: since %v is not newer than the minimum %v", p, sub, name, spec.since, gitversion.Minimum)
				}
			}
		}
	}
}

// What a story does not call is not on the list (a form is added by the story that needs it).
func TestAFormNobodyCallsIsNotListed(t *testing.T) {
	for _, k := range []struct{ sub, opt string }{{"cat-file", "-Z"}, {"ls-tree", "--object-only"}} {
		if _, listed := rules[Read][k.sub].opts[k.opt]; listed {
			t.Errorf("%s %s is listed and has no caller: remove it, the story that needs it adds it with its version", k.sub, k.opt)
		}
	}
	// and the one that is called is dated
	spec, listed := rules[Read]["worktree list"].opts["-z"]
	if !listed || spec.since != v(2, 36, 0) {
		t.Errorf("worktree list -z = %+v (listed %v), want since 2.36", spec, listed)
	}
}

// The dates are written next to the form: `name@X.Y`.
func TestTheOptionTableReadsADate(t *testing.T) {
	m := o("-a", "--b@2.40", "--c=x|y@2.41", "--max-count@2.50")
	if !m["-a"].since.IsZero() {
		t.Errorf("-a is dated: %+v", m["-a"])
	}
	if got := m["--b"]; got.since != v(2, 40, 0) || got.kind != optFlag {
		t.Errorf("--b = %+v", got)
	}
	if got := m["--c"]; got.since != v(2, 41, 0) || got.kind != optValued || !slices.Equal(got.values, []string{"x", "y"}) {
		t.Errorf("--c = %+v", got)
	}
	if got := m["--max-count"]; got.since != v(2, 50, 0) || got.kind != optValued {
		t.Errorf("--max-count = %+v", got)
	}
	for _, bad := range []string{"-x@", "-x@banana", "-x@2", "-x@1.1.1.1"} {
		if panicOf(func() { o(bad) }) == "" {
			t.Errorf("o(%q) accepted a date it cannot read", bad)
		}
	}
}

// The version a Spec needs is the newest of its subcommand and its options; the form it names
// is written by the code, never taken from a repository.
func TestWhatASpecNeedsIsTheNewestOfItsForms(t *testing.T) {
	r := rule(o("-a", "-b@2.36", "-c@2.40")).revs(0, 0)
	r.since = v(2, 33, 0)
	tests := []struct {
		names    []string
		wantNeed gitversion.Version
		wantForm string
	}{
		{nil, v(2, 33, 0), "demo"},
		{[]string{"-a"}, v(2, 33, 0), "demo"},
		{[]string{"-a", "-b"}, v(2, 36, 0), "demo -b"},
		{[]string{"-c", "-b", "-a"}, v(2, 40, 0), "demo -c"},
	}
	for _, tc := range tests {
		need, form := requiredVersion("demo", r, tc.names)
		if need != tc.wantNeed || form != tc.wantForm {
			t.Errorf("%q: need %v for %q, want %v for %q", tc.names, need, form, tc.wantNeed, tc.wantForm)
		}
	}
	// no date, no requirement
	if need, _ := requiredVersion("demo", rule(o("-a")), []string{"-a"}); !need.IsZero() {
		t.Errorf("an undated form needs %v", need)
	}
}

// The check is on the form a caller wrote, so the error says which: and it names no value.
func TestTheRefusedFormIsNamedByTheCodeAndNeverByARepository(t *testing.T) {
	r := newRepo(t)
	recordGit(t, saying(t, "git version 2.35.0\n"))
	s := Spec{Repo: r.Root, Profile: Read, Sub: "worktree list", Opts: []string{"-z"}}
	_, err := Run(t.Context(), s)
	var unsupported ErrUnsupportedByGit
	if !errors.As(err, &unsupported) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), r.Root) {
		t.Errorf("the text names the repository: %v", err)
	}
}
