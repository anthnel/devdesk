package gitexec

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The executor's half of tracking a remote branch in the git view (GG-30, DEVDESK-932, D239). The contract the tests
// hold, for the code to be written against:
//
//	func ValidRemoteTrackingRef(ref string) bool    // branch.go
//	func checkBranchSetUpstream(s Spec) error       // branch.go, called by checkBranch BEFORE the exemption of branchForms
//
// The view makes the local branch that tracks a remote branch in three commands (D239), never `switch --create
// --track` (measured on git 2.47.3: it writes the index and the work tree of the target BEFORE it sets the tracking
// up, so when the tracking fails git exits 128 with HEAD on the old branch and the index of the new one) and never
// `branch --track` (it creates the branch, then fails):
//
//	branch --no-track --end-of-options <local> <full hash>                              the GG-28 form, unchanged
//	branch --set-upstream-to=refs/remotes/<remote>/<b> --end-of-options <local>         this form
//	switch --no-guess --no-overwrite-ignore --end-of-options <local>                    the GG-26a form, unchanged
//
// A `branch` Spec of the WriteLocal profile that gives `--set-upstream-to` is exactly one shape and no other:
//
//   - Opts is EXACTLY ["--set-upstream-to=<ref>"], the value glued, and <ref> is a ValidRemoteTrackingRef: the prefix
//     `refs/remotes/`, a rest that follows the rules of a reference name (validRefName: no `..`, no `@{`, no `.lock`
//     component, no control or bidirectional character, at most 255 bytes), at least one `/` in the rest (a remote and
//     a branch) and no `*`. Never a short name (`origin/x`: git would read a local branch of that name first, measured:
//     `refname is ambiguous`), never `refs/heads/x` (an upstream that is a local branch) and never a tag;
//   - Revs is exactly ONE name, one CreatableBranch accepts: `git branch --set-upstream-to=<ref>` with no name acts on
//     the CURRENT branch, and a name starting with a dash is literal after `--end-of-options`;
//   - no path, and no other option: not `--track`, `--no-track`, `--unset-upstream`, `--quiet`, `--force`, a listing
//     form or `--delete`.
//
// Before this story `--set-upstream-to` was one of the branchForms that exempt a Spec from the creation shape, so
// `branch --set-upstream-to=anything x` passed with no judgement at all. It is judged now, whatever branchForms holds
// (`--unset-upstream`, which no production code uses, stays exempt: a follow-up removes it).
//
// What git writes, measured on 2.47.3: `branch.<b>.remote` and `branch.<b>.merge` (and `branch.<b>.rebase true` when
// `branch.autoSetupRebase` is `always`, which `--set-upstream-to` does honour; `branch.autoSetupMerge=false` does not
// stop it), and when it fails (ambiguous information, not a branch, a negative refspec, a gone reference) it writes
// nothing at all.

func setUpstreamSpec(root, ref, name string, extra ...string) Spec {
	return Spec{Repo: root, Profile: WriteLocal, Sub: "branch",
		Opts: append([]string{"--set-upstream-to=" + ref}, extra...), Revs: []string{name}}
}

func TestASetUpstreamIsTheOneShape(t *testing.T) {
	good := setUpstreamSpec(absentRepo, "refs/remotes/origin/feature/x", "feature/x")
	if err := good.validate(); err != nil {
		t.Fatal(err)
	}
	want := []string{"branch", "--set-upstream-to=refs/remotes/origin/feature/x", "--end-of-options", "feature/x"}
	if got := buildArgv(good); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if got := buildArgv(good); slices.Contains(got, "--") || slices.Contains(got, "--no-recurse-submodules") {
		t.Errorf("a set-upstream carries a delimiter or an option the form does not take: %q", got)
	}

	// what is accepted: the name of the local branch is not tied to the remote branch's (the view ties them)
	for name, s := range map[string]Spec{
		"a remote with a slash":    setUpstreamSpec(absentRepo, "refs/remotes/a/b/feature-x", "feature-x"),
		"another local name":       setUpstreamSpec(absentRepo, "refs/remotes/origin/bar", "foo"),
		"a name that is a branch":  setUpstreamSpec(absentRepo, "refs/remotes/origin/main", "main"),
		"a non-ASCII name":         setUpstreamSpec(absentRepo, "refs/remotes/origin/fonctionnalit\u00e9", "fonctionnalit\u00e9"),
		"origin/HEAD, a ref":       setUpstreamSpec(absentRepo, "refs/remotes/origin/HEAD", "x"),
		"a leading dash upstream":  setUpstreamSpec(absentRepo, "refs/remotes/origin/-x", "x"),
		"a 64-digit hash as name+": setUpstreamSpec(absentRepo, "refs/remotes/origin/"+fullHash64, "a/"+fullHash64),
	} {
		if err := s.validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	rev := func(revs ...string) Spec {
		return Spec{Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--set-upstream-to=refs/remotes/origin/x"}, Revs: revs}
	}
	bad := map[string]Spec{
		// the value
		"no value":              {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--set-upstream-to"}, Revs: []string{"x"}},
		"an empty value":        setUpstreamSpec(absentRepo, "", "x"),
		"a local branch":        setUpstreamSpec(absentRepo, "refs/heads/x", "y"),
		"a tag":                 setUpstreamSpec(absentRepo, "refs/tags/x/y", "y"),
		"a short name":          setUpstreamSpec(absentRepo, "origin/x", "y"),
		"a short remote branch": setUpstreamSpec(absentRepo, "remotes/origin/x", "y"),
		"main":                  setUpstreamSpec(absentRepo, "main", "y"),
		"HEAD":                  setUpstreamSpec(absentRepo, "HEAD", "y"),
		"@{u}":                  setUpstreamSpec(absentRepo, "@{u}", "y"),
		"the prefix alone":      setUpstreamSpec(absentRepo, "refs/remotes/", "y"),
		"a remote and no name":  setUpstreamSpec(absentRepo, "refs/remotes/origin", "y"),
		"an empty remote":       setUpstreamSpec(absentRepo, "refs/remotes//x", "y"),
		"an empty branch":       setUpstreamSpec(absentRepo, "refs/remotes/origin/", "y"),
		"a pattern":             setUpstreamSpec(absentRepo, "refs/remotes/origin/*", "y"),
		"a pattern remote":      setUpstreamSpec(absentRepo, "refs/remotes/*/x", "y"),
		"..":                    setUpstreamSpec(absentRepo, "refs/remotes/origin/a..b", "y"),
		"a component of ..":     setUpstreamSpec(absentRepo, "refs/remotes/origin/..", "y"),
		"@{":                    setUpstreamSpec(absentRepo, "refs/remotes/origin/a@{1}", "y"),
		".lock":                 setUpstreamSpec(absentRepo, "refs/remotes/origin/a.lock", "y"),
		"a dot component":       setUpstreamSpec(absentRepo, "refs/remotes/origin/.a", "y"),
		"a space":               setUpstreamSpec(absentRepo, "refs/remotes/origin/a b", "y"),
		"a colon":               setUpstreamSpec(absentRepo, "refs/remotes/origin/a:b", "y"),
		"a tilde":               setUpstreamSpec(absentRepo, "refs/remotes/origin/a~1", "y"),
		"a control":             setUpstreamSpec(absentRepo, "refs/remotes/origin/a\x1bb", "y"),
		"a bidi mark":           setUpstreamSpec(absentRepo, "refs/remotes/origin/a\u202eb", "y"),
		"a NUL":                 setUpstreamSpec(absentRepo, "refs/remotes/origin/a\x00b", "y"),
		"a newline":             setUpstreamSpec(absentRepo, "refs/remotes/origin/a\nb", "y"),
		"not UTF-8":             setUpstreamSpec(absentRepo, "refs/remotes/origin/a\xffb", "y"),
		"300 bytes":             setUpstreamSpec(absentRepo, "refs/remotes/origin/"+strings.Repeat("x", 300), "y"),
		"a leading slash":       setUpstreamSpec(absentRepo, "/refs/remotes/origin/x", "y"),
		"an upper-case prefix":  setUpstreamSpec(absentRepo, "REFS/remotes/origin/x", "y"),
		// the name of the branch
		"no name":              rev(),
		"two names":            rev("a", "b"),
		"three names":          rev("a", "b", "c"),
		"a name and a hash":    rev("a", fullHash40),
		"a name with a dash":   setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "-x"),
		"a name that is --":    setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "--force"),
		"HEAD as the name":     setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "HEAD"),
		"@ as the name":        setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "@"),
		"@{-1} as the name":    setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "@{-1}"),
		"refs/heads/x":         setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "refs/heads/x"),
		"FETCH_HEAD":           setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "FETCH_HEAD"),
		"a whole hash":         setUpstreamSpec(absentRepo, "refs/remotes/origin/x", fullHash40),
		"a name with a space":  setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "a b"),
		"a name ending .lock":  setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "a.lock"),
		"a name of 300 bytes":  setUpstreamSpec(absentRepo, "refs/remotes/origin/x", strings.Repeat("x", 300)),
		"a path":               {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--set-upstream-to=refs/remotes/origin/x"}, Revs: []string{"x"}, Paths: []string{"f"}},
		"a path and no name":   {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--set-upstream-to=refs/remotes/origin/x"}, Paths: []string{"f"}},
		"the name is the ref":  setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "refs/remotes/origin/x"),
		"the name is the hash": setUpstreamSpec(absentRepo, "refs/remotes/origin/x", fullHash64),
		// the other options of the line: none may come with it
		"--track":            setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--track"),
		"--track=direct":     setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--track=direct"),
		"-t":                 setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "-t"),
		"--no-track":         setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--no-track"),
		"--unset-upstream":   setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--unset-upstream"),
		"--quiet":            setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--quiet"),
		"-q":                 setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "-q"),
		"--force":            setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--force"),
		"-f":                 setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "-f"),
		"-u":                 {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"-u"}, Revs: []string{"refs/remotes/origin/x", "x"}},
		"--set-upstream":     setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--set-upstream"),
		"--list":             setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--list"),
		"--list first":       {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--list", "--set-upstream-to=refs/remotes/origin/x"}, Revs: []string{"x"}},
		"--all":              setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--all"),
		"--remotes":          setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--remotes"),
		"--show-current":     setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--show-current"),
		"--delete":           setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--delete"),
		"--format":           setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--format=%(refname)"),
		"--contains":         setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--contains="+fullHash40),
		"twice":              setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--set-upstream-to=refs/remotes/origin/y"),
		"twice, same":        setUpstreamSpec(absentRepo, "refs/remotes/origin/x", "x", "--set-upstream-to=refs/remotes/origin/x"),
		"an abbreviation":    {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--set-upstream=refs/remotes/origin/x"}, Revs: []string{"x"}},
		"--set-upstream-to=": {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--set-upstream-to="}, Revs: []string{"x"}},
		"the bare creation":  {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--set-upstream-to=refs/remotes/origin/x", "--no-track"}, Revs: []string{"x", fullHash40}},
	}
	for name, s := range bad {
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want ErrInvalidSpec", name, err)
		}
	}
}

// The hole that is closed: a Spec that gives `--set-upstream-to` was exempt from every judgement because the option
// was one of branchForms. It is not any more, and the judgement is the same whatever the other options of branchForms
// say (a deletion is judged first, by its own shape).
func TestSetUpstreamIsNoLongerExemptFromTheShape(t *testing.T) {
	if branchForms["--set-upstream-to"] {
		t.Error("--set-upstream-to is still one of the branchForms that exempt a Spec from every judgement")
	}
	for name, s := range map[string]Spec{
		"a short value":             {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--set-upstream-to=origin/main"}, Revs: []string{"x"}},
		"no name: the current one":  {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--set-upstream-to=refs/remotes/origin/main"}},
		"a value and two names":     {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--set-upstream-to=refs/remotes/origin/main"}, Revs: []string{"x", "y"}},
		"a value that is a branch":  {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--set-upstream-to=main"}, Revs: []string{"x"}},
		"with --delete and a value": {Repo: absentRepo, Profile: WriteLocal, Sub: "branch", Opts: []string{"--delete", "--set-upstream-to=refs/remotes/origin/main"}, Revs: []string{"x"}},
	} {
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want ErrInvalidSpec", name, err)
		}
	}
	// the other forms of the list are what they were: --unset-upstream stays exempt until a follow-up removes it
	if !branchForms["--unset-upstream"] {
		t.Error("--unset-upstream left branchForms in this story: it is a follow-up, with its own test")
	}
}

// The rule on a reference, alone: the prefix, the rules of a name, a remote and a branch, and no pattern.
func TestValidRemoteTrackingRef(t *testing.T) {
	for _, ref := range []string{
		"refs/remotes/origin/main", "refs/remotes/origin/feature/x", "refs/remotes/a/b/c", "refs/remotes/origin/-x",
		"refs/remotes/origin/HEAD", "refs/remotes/origin/\u65e5\u672c\u8a9e", "refs/remotes/o.k/x", "refs/remotes/origin/v1.2",
		"refs/remotes/origin/" + fullHash40, "refs/remotes/origin/" + strings.Repeat("x", 200),
	} {
		if !ValidRemoteTrackingRef(ref) {
			t.Errorf("%.60q is refused", ref)
		}
	}
	for _, ref := range []string{
		"", "refs", "refs/remotes", "refs/remotes/", "refs/remotes/origin", "refs/remotes//x", "refs/remotes/origin/", "refs/remotes/origin//x",
		"refs/remotes/origin/*", "refs/remotes/*/x", "refs/remotes/*", "refs/heads/x", "refs/heads/origin/x", "refs/tags/origin/x",
		"origin/main", "remotes/origin/main", "/refs/remotes/o/x", "refs/remotes/o/x/", "refs/remotes/o/x.lock", "refs/remotes/o/.x",
		"refs/remotes/o/x.", "refs/remotes/o/..", "refs/remotes/o/a..b", "refs/remotes/o/a b", "refs/remotes/o/a\tb", "refs/remotes/o/a~1",
		"refs/remotes/o/a^", "refs/remotes/o/a:b", "refs/remotes/o/a?b", "refs/remotes/o/a[b", "refs/remotes/o/a\\b", "refs/remotes/o/@{1}",
		"refs/remotes/o/a\x00b", "refs/remotes/o/a\x01b", "refs/remotes/o/a\x1bb", "refs/remotes/o/a\x7fb",
		"refs/remotes/o/a\u200bb", "refs/remotes/o/a\u202eb", "refs/remotes/o/a\ufeffb", "refs/remotes/o/a\xffb",
		"refs/remotes/o/" + strings.Repeat("x", 300), "REFS/remotes/o/x", "refs/Remotes/o/x", " refs/remotes/o/x", "refs/remotes/o/x ",
	} {
		if ValidRemoteTrackingRef(ref) {
			t.Errorf("%.60q is accepted", ref)
		}
	}
}

// The rule is never looser than git's: every reference it accepts is one `git check-ref-format` accepts (it is
// allowed to be stricter, and is: it wants a remote and a branch, and refuses a pattern). A count keeps the test from
// passing on a rule that accepts nothing.
func TestTheRemoteTrackingRuleNeverAcceptsWhatGitRefuses(t *testing.T) {
	r := gitrepo.New(t)
	var refs []string
	for c := rune(1); c < 0x80; c++ {
		s := string(c)
		refs = append(refs, "refs/remotes/o/a"+s+"b", "refs/remotes/o/"+s+"ab", "refs/remotes/o/ab"+s, "refs/remotes/"+s+"o/x", "refs/remotes/o"+s+"/x")
	}
	for _, c := range []string{"\u00a0", "\u0085", "\u200b", "\u200d", "\u202e", "\u2060", "\ufeff", "\u00e9", "\u65e5", "\U0001f600", "\u3000", "\u2028"} {
		refs = append(refs, "refs/remotes/o/a"+c+"b", "refs/remotes/o/"+c+"ab", "refs/remotes/o/ab"+c)
	}
	refs = append(refs, "refs/remotes/origin/main", "refs/remotes/a/b/c", "refs/remotes/o/a b", "refs/remotes/o/a..b", "refs/remotes/o/a.lock",
		"refs/remotes/o/.a", "refs/remotes/o/a.", "refs/remotes/o/a@{b", "refs/remotes/o/@", "refs/remotes/o//a", "refs/remotes/o/a/",
		"refs/remotes/o/-", "refs/remotes/o/--", "refs/remotes/o/-a", "refs/remotes/-o/a", "refs/remotes/o/HEAD", "refs/remotes/o/a/./b",
		"refs/remotes/o/a/../b", "refs/remotes/o/...", "refs/remotes/o/a{0}", "refs/remotes/o/@{-1}", "refs/remotes/o/x.lock.y")
	accepted := 0
	for _, ref := range refs {
		if !ValidRemoteTrackingRef(ref) {
			continue
		}
		accepted++
		if out := r.Try("check-ref-format", ref); out.Err != nil {
			t.Errorf("ValidRemoteTrackingRef(%q) is true and git refuses it: %v", ref, out.Err)
		}
	}
	if accepted < 100 {
		t.Errorf("only %d references of the corpus are accepted: the test proves little", accepted)
	}
}

func FuzzValidRemoteTrackingRef(f *testing.F) {
	for _, s := range []string{"refs/remotes/origin/main", "refs/remotes/origin", "refs/remotes//x", "refs/heads/x", "origin/x", "",
		"refs/remotes/o/*", "refs/remotes/o/a..b", "refs/remotes/o/a\x00b", "refs/remotes/o/" + strings.Repeat("x", 300),
		"refs/remotes/o/\u202e", "refs/remotes/a/b/c.lock", "refs/remotes/o/-x", "refs/remotes/o/@{"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, ref string) {
		if !ValidRemoteTrackingRef(ref) {
			return
		}
		rest, ok := strings.CutPrefix(ref, "refs/remotes/")
		if !ok || !strings.Contains(rest, "/") || strings.Contains(ref, "*") || !validRefName(rest) {
			t.Fatalf("%q is accepted and is not a remote and a branch under refs/remotes/", ref)
		}
		if !ValidBranchRef("refs/heads/" + rest) {
			t.Fatalf("%q is accepted and the same name is no branch name", ref)
		}
	})
}

// A Spec is accepted exactly when its reference is a ValidRemoteTrackingRef and its name is one the creation accepts,
// and the argv carries both literally: the value glued, the name after --end-of-options.
func FuzzASetUpstreamSpec(f *testing.F) {
	for _, s := range [][2]string{{"refs/remotes/origin/main", "main"}, {"refs/remotes/origin/feat/x", "feat/x"}, {"refs/heads/x", "x"},
		{"origin/x", "x"}, {"", "x"}, {"refs/remotes/o/x", ""}, {"refs/remotes/o/x", "-x"}, {"refs/remotes/o/x", "--"}, {"refs/remotes/o/x", "HEAD"},
		{"refs/remotes/o/x", "@{-1}"}, {"refs/remotes/o/a=b", "a=b"}, {"refs/remotes/o/*", "x"}, {"refs/remotes/o/x", "a\x00b"},
		{"refs/remotes/o/x", fullHash40}, {"refs/remotes/o/x", "refs/heads/x"}, {"refs/remotes/o/a\u202e", "x"}} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, ref, name string) {
		err := setUpstreamSpec(absentRepo, ref, name).validate()
		want := ValidRemoteTrackingRef(ref) && CreatableBranch(name)
		if (err == nil) != want {
			t.Fatalf("ref %q, name %q: ValidRemoteTrackingRef && CreatableBranch = %v and the Spec says %v", ref, name, want, err)
		}
		if err == nil {
			argv := buildArgv(setUpstreamSpec(absentRepo, ref, name))
			wantArgv := []string{"branch", "--set-upstream-to=" + ref, "--end-of-options", name}
			if !slices.Equal(argv, wantArgv) {
				t.Fatalf("argv = %q, want %q", argv, wantArgv)
			}
		}
	})
}

// config lists the repository's own configuration, one entry a line.
func ownConfig(r *gitrepo.Repo) []string {
	return strings.Split(r.Git("config", "--list", "--local"), "\n")
}

// What the form writes, on real git: the upstream of the branch it names, in the configuration, and nothing else:
// no file, no reference, no HEAD, no index, and no other branch's configuration. The control is plain git, which
// writes the same two keys.
func TestASetUpstreamWritesOnlyTheUpstreamOfTheBranchItNames(t *testing.T) {
	for name, tc := range map[string]struct {
		setup   func(*gitrepo.Repo)
		ref     string
		local   string
		extra   []string // the entries git writes besides remote and merge
		remote  string
		merge   string
		mustTry bool
	}{
		"origin/main": {ref: "refs/remotes/origin/main", local: "nx", remote: "origin", merge: "refs/heads/main"},
		"a slash in the branch": {
			setup: func(r *gitrepo.Repo) { r.Git("update-ref", "refs/remotes/origin/feat/x", r.Head()) },
			ref:   "refs/remotes/origin/feat/x", local: "feat/x", remote: "origin", merge: "refs/heads/feat/x",
		},
		"another remote": {ref: "refs/remotes/second/main", local: "nx", remote: "second", merge: "refs/heads/main"},
		"autoSetupRebase=always writes the rebase key": {
			setup: func(r *gitrepo.Repo) { r.SetConfig("branch.autoSetupRebase", "always") },
			ref:   "refs/remotes/origin/main", local: "nx", remote: "origin", merge: "refs/heads/main", extra: []string{"branch.nx.rebase=true"},
		},
		"autoSetupMerge=false does not stop it": {
			setup: func(r *gitrepo.Repo) { r.SetConfig("branch.autoSetupMerge", "false") },
			ref:   "refs/remotes/origin/main", local: "nx", remote: "origin", merge: "refs/heads/main",
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.WithRemotes(t)
			if tc.setup != nil {
				tc.setup(r)
			}
			head := r.Head()
			r.Git("branch", "--no-track", tc.local, head)
			r.Git("branch", "--no-track", "bystander", head)
			r.WriteFile("README.md", "edited, not staged\n")
			r.WriteFile("untracked.txt", "u\n")
			config, refs := ownConfig(r), r.Git("for-each-ref", "--format=%(refname) %(objectname)")
			headRef, status, index := r.Git("symbolic-ref", "HEAD"), r.Git("status", "--porcelain"), r.Git("ls-files", "-s")

			res, err := Run(t.Context(), setUpstreamSpec(r.Root, tc.ref, tc.local))
			if err != nil {
				t.Fatalf("%v\n%s", err, res.Stderr)
			}

			got := ownConfig(r)
			var added []string
			for _, line := range got {
				if !slices.Contains(config, line) {
					added = append(added, line)
				}
			}
			for _, line := range config {
				if !slices.Contains(got, line) {
					t.Errorf("the configuration lost %q", line)
				}
			}
			slices.Sort(added)
			want := append([]string{"branch." + tc.local + ".remote=" + tc.remote, "branch." + tc.local + ".merge=" + tc.merge}, tc.extra...)
			slices.Sort(want)
			if !slices.Equal(added, want) {
				t.Errorf("the configuration gained %q, want %q", added, want)
			}
			if got := r.Git("for-each-ref", "--format=%(refname) %(objectname)"); got != refs {
				t.Errorf("a reference moved:\n%s\nwas\n%s", got, refs)
			}
			if got := r.Git("symbolic-ref", "HEAD"); got != headRef {
				t.Errorf("HEAD moved to %s", got)
			}
			if got := r.Git("status", "--porcelain"); got != status {
				t.Errorf("the status changed:\n%s\nwas\n%s", got, status)
			}
			if got := r.Git("ls-files", "-s"); got != index {
				t.Error("the index changed")
			}
			if got := readFile(t, r.Path("README.md")); got != "edited, not staged\n" {
				t.Errorf("the work tree changed: %q", got)
			}
			if r.Try("config", "--get", "branch.bystander.merge").Err == nil {
				t.Error("another branch got an upstream")
			}
		})
	}
}

// A file called like the branch is no path to a set-upstream: `git branch --set-upstream-to=... x` never reads a
// pathspec, and a branch called like a file of the work tree is set up all the same.
func TestASetUpstreamNamedLikeAFileLeavesTheFileAlone(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	r.Git("branch", "--no-track", "feat", r.Head())
	r.WriteFile("feat", "a file called like the branch\n")
	res, err := Run(t.Context(), setUpstreamSpec(r.Root, "refs/remotes/origin/main", "feat"))
	if err != nil {
		t.Fatalf("%v\n%s", err, res.Stderr)
	}
	if got := r.Config("branch.feat.remote"); got != "origin" {
		t.Errorf("branch.feat.remote = %q", got)
	}
	if got := readFile(t, r.Path("feat")); got != "a file called like the branch\n" {
		t.Errorf("the file changed: %q", got)
	}
}

// What git refuses, it refuses by writing nothing: the view relies on it (a branch that is made and not set up is a
// state it names, and not a half-written configuration). Measured on git 2.47.3: two remotes whose refspecs both
// reach the reference (`ambiguous information`), a reference no remote fetches into (`is not a branch`), a negative
// refspec that excludes it, and a reference that is not there. The exit is git's own (an ExitError), not a refusal
// of the Spec, which is well formed in every case.
func TestASetUpstreamThatGitRefusesWritesNothing(t *testing.T) {
	for name, setup := range map[string]func(*gitrepo.Repo) string{
		"two remotes fetch into the reference": func(r *gitrepo.Repo) string {
			r.Git("config", "remote.evil.url", r.Remotes["second"].Root)
			r.Git("config", "remote.evil.fetch", "+refs/heads/*:refs/remotes/origin/*")
			return "refs/remotes/origin/main"
		},
		"no remote fetches into it": func(r *gitrepo.Repo) string {
			r.Git("update-ref", "refs/remotes/other/thing", r.Head())
			return "refs/remotes/other/thing"
		},
		"the remote was removed from the configuration": func(r *gitrepo.Repo) string {
			r.Git("update-ref", "refs/remotes/old/x", r.Head())
			r.Git("config", "remote.old.url", r.Remotes["second"].Root)
			r.Git("config", "remote.old.fetch", "+refs/heads/*:refs/remotes/old/*")
			r.Git("config", "--remove-section", "remote.old")
			return "refs/remotes/old/x"
		},
		"a negative refspec excludes it": func(r *gitrepo.Repo) string {
			r.AddConfig("remote.origin.fetch", "^refs/heads/main")
			return "refs/remotes/origin/main"
		},
		"the reference is gone": func(*gitrepo.Repo) string { return "refs/remotes/origin/gone" },
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.WithRemotes(t)
			ref := setup(r)
			r.Git("branch", "--no-track", "nx", r.Head())
			before, refs := ownConfig(r), r.Git("for-each-ref", "--format=%(refname) %(objectname)")
			status := r.Git("status", "--porcelain")

			// the control: plain git refuses it too, and writes nothing
			if out := r.Try("branch", "--set-upstream-to="+ref, "--end-of-options", "nx"); out.Err == nil {
				t.Fatalf("control: git accepted the upstream, so the test proves nothing (%s)", out.Stdout)
			}

			_, err := Run(t.Context(), setUpstreamSpec(r.Root, ref, "nx"))
			var exit *ExitError
			if !errors.As(err, &exit) {
				t.Fatalf("err = %v, want git's refusal as an ExitError (the Spec is well formed)", err)
			}
			if got := ownConfig(r); !slices.Equal(got, before) {
				t.Errorf("the configuration changed:\n%q\nwas\n%q", got, before)
			}
			if got := r.Git("for-each-ref", "--format=%(refname) %(objectname)"); got != refs {
				t.Errorf("a reference changed:\n%s\nwas\n%s", got, refs)
			}
			if got := r.Git("status", "--porcelain"); got != status {
				t.Errorf("the status changed:\n%s\nwas\n%s", got, status)
			}
		})
	}
}

// The control that says why the three commands exist (D239): `switch --create --track` of the same remote branch
// leaves, when the tracking cannot be set up, the index of the target on the old branch. The executor refuses to build
// that command at all (checkSwitch takes no creation), and the form of this story writes the configuration only.
//
// The two last rows are a hole found while writing this test (git 2.47.3): `switch --no-guess --no-overwrite-ignore
// --track refs/remotes/origin/x` (and `-t`) CREATES the branch `x` and tracks it, and checkSwitch accepts it, since
// `--track` and `-t` are in the switch rule and a full remote reference passes SwitchableBranch. The plan said
// checkSwitch stays as it is: it must refuse `--track`, `-t` and `--no-track` (a plain switch has no use for them)
// or the claim "the executor refuses any switch that creates" is false.
func TestNoFormOfTheTrackingCreatesABranchBySwitching(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	r.Git("config", "remote.evil.url", r.Remotes["second"].Root)
	r.Git("config", "remote.evil.fetch", "+refs/heads/*:refs/remotes/origin/*")
	other := r.Remotes["origin"].Clone("other")
	other.CommitFile("b", "b\n", "a file only the remote branch has")
	other.Git("push", "origin", "HEAD:refs/heads/feature-x")
	r.Git("fetch", "origin")
	before := r.Git("status", "--porcelain")

	// the control: git makes the dangerous state the decision rests on
	if out := r.Try("switch", "--create=feature-x", "--track=direct", "--no-guess", "--end-of-options", "refs/remotes/origin/feature-x"); out.Err == nil {
		t.Fatal("control: git did not fail on the ambiguous tracking, so the premise of D239 is gone")
	}
	if r.Git("status", "--porcelain") == before {
		if !beforeMeasured(t) {
			t.Fatal("control: git left the index as it was: the measurement D239 rests on does not hold on this git")
		}
		// git 2.32.7 refuses the tracking before it touches the index (DEVDESK-1057): the state D239 avoids is the one
		// of a later git (measured on 2.47.3). The refusals below are the executor's and hold on every git.
		t.Logf("on git %s the refused switch left the index as it was: the danger D239 measured is a later git's", gitrepo.GitVersion(t))
	}
	r.Git("reset", "--hard", "-q", "HEAD")
	_ = r.Try("branch", "-D", "feature-x")

	for _, opts := range [][]string{
		{"--create=feature-x", "--track=direct", "--no-guess", "--no-overwrite-ignore"},
		{"--create=feature-x", "--no-guess", "--no-overwrite-ignore"},
		{"-c", "--no-guess", "--no-overwrite-ignore"},
		{"--no-guess", "--no-overwrite-ignore", "--track"},
		{"--no-guess", "--no-overwrite-ignore", "--track=direct"},
	} {
		s := Spec{Repo: r.Root, Profile: WriteLocal, Sub: "switch", Opts: opts, Revs: []string{"refs/remotes/origin/feature-x"}}
		if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("switch %q: err = %v, want ErrInvalidSpec", opts, err)
		}
	}
	if got := r.Git("status", "--porcelain"); got != "" {
		t.Errorf("the status is not clean: %q", got)
	}
}

// Why there is no row for the form in the matrix of TestProfilesNeutraliseTheVectorsTheyMean: a matrix row needs a
// raw control that reaches the vector, and `branch --set-upstream-to` writes configuration only. It updates no
// reference (so no reference-transaction hook), writes no file of the work tree or the index (so no filter, no
// fsmonitor, no post-index-change), and reaches no remote. On git 2.47.3 no vector of the harness is reached by it:
// the raw command leaves every sentinel silent, and so does the executor. A git that makes it run something fails
// this test, and the matrix gets the row then. (hook.<name>.command, git 2.54, cannot be armed on an older git.)
func TestNoVectorOfTheHarnessIsReachedByASetUpstream(t *testing.T) {
	for _, v := range gitrepo.Vectors() {
		t.Run(string(v), func(t *testing.T) {
			useGlobalConfig(t, "[user]\n\tname = DevDesk Test\n\temail = devdesk-test@example.invalid\n")
			control := gitrepo.WithRemotes(t)
			control.Git("branch", "--no-track", "nx", control.Head())
			ctr := control.Arm(v)
			ctr.Reset()
			if out := control.Try("branch", "--set-upstream-to=refs/remotes/origin/main", "--end-of-options", "nx"); out.Err != nil {
				t.Fatalf("control: %v\n%s", out.Err, out.Stderr)
			}
			ctr.NoSentinel(t)

			r := gitrepo.WithRemotes(t)
			r.Git("branch", "--no-track", "nx", r.Head())
			tr := r.Arm(v)
			tr.Reset()
			if res, err := Run(t.Context(), setUpstreamSpec(r.Root, "refs/remotes/origin/main", "nx")); err != nil {
				t.Fatalf("%v\n%s", err, res.Stderr)
			}
			tr.NoSentinel(t)
		})
	}
}
