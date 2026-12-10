package gitgraph

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-30 (DEVDESK-932, D239): the decision and the words of tracking a remote branch. All of it is pure. The contract
// the tests hold, for the code to be written against:
//
//	type Track struct{ Remote, Local, Upstream, Merge, Tip string }
//	type TrackCandidate struct{ Remote, Local string }
//	func TrackCandidates(name string) []TrackCandidate
//	func ResolveTrack(line gitread.Ref, fetch gitread.RemoteFetch) (Track, Refusal, bool)
//
//	CodeLocalBranchExists  = "local-branch-exists"  Warn   "Local branch %s already exists"                          LocalBranchExists(name)
//	CodeRemoteNotTrackable = "remote-not-trackable" Warn   "%s cannot be tracked: %s" (closed reasons)              RemoteNotTrackable(line, why)
//	CodeCreatedNotTracked  = "created-not-tracked"  Error  "Created %s - its upstream is not %s - not switched: check logs"   CreatedNotTracked(name, upstream)
//	func BranchTrackedAndSwitched(name, upstream string) string  // "Created feature-x tracking origin/feature-x and switched to it"
//
// ResolveTrack redoes, from the refspecs of EVERY remote, the derivation git makes of the remote of a reference
// `refs/remotes/<X>`, and accepts only when it cannot be in doubt (it never guesses a remote). The bool is "accepted":
// then the Refusal is the zero value, and when it is false the Track is the zero value and the Refusal is a
// remote-not-trackable one. It accepts if and only if:
//
//   - the line is a remote-tracking branch (Kind RefRemote) that is not symbolic (`origin/HEAD` points at another
//     remote branch) and names a commit;
//   - the read of the refspecs is Complete;
//   - exactly ONE remote has a refspec whose destination matches the line's full name (the `+` removed; a negative
//     `^...` refspec is no match; a destination with one `*` matches by prefix and suffix, the star may be empty; a
//     destination with no `*` matches by equality; a refspec with no destination matches nothing): none is "no remote
//     fetches into it", more than one is "several remotes fetch into it";
//   - every refspec of that remote that matches is exactly `refs/heads/*:refs/remotes/<remote>/*` (a destination
//     elsewhere, an exact refspec and a source that is not refs/heads/* are "its remote does not fetch it under its own
//     name": the same rule that greys F and Z), and that remote has no negative refspec at all ("its remote excludes
//     some branches from its fetch");
//   - the full name is `refs/remotes/<remote>/<local>` and `<local>` is a gitexec.CreatableBranch ("its local name cannot
//     be a branch name").
//
// Track{Remote, Local, Upstream: line.Full, Merge: "refs/heads/" + Local, Tip: line.Commit}. The remote may hold dots
// and slashes (`a.b`, `a/b`): what the remote is comes from the refspecs and never from where a slash falls.
//
// TrackCandidates(name) is the syntactic half, for Update (no I/O): every cut of the short name `origin/feat/x` at one
// `/` into a remote and a local name, both non-empty: the key can be greyed `local-branch-exists` only when EVERY
// candidate has a local branch of that name, since the refspecs, read in the Cmd, accept at most one of them.

func remoteRef(name string) gitread.Ref {
	return gitread.Ref{Kind: gitread.RefRemote, Name: name, Full: "refs/remotes/" + name, Target: hash40, Commit: hash40}
}

func standard(remote string) gitread.FetchEntry {
	return gitread.FetchEntry{Remote: remote, Value: "+refs/heads/*:refs/remotes/" + remote + "/*", HasValue: true}
}

func fetchEntries(entries ...gitread.FetchEntry) gitread.RemoteFetch {
	return gitread.RemoteFetch{Entries: entries, Complete: true}
}

func entry(remote, value string) gitread.FetchEntry {
	return gitread.FetchEntry{Remote: remote, Value: value, HasValue: true}
}

// The closed reasons ResolveTrack gives and RemoteNotTrackable accepts, as the plan words them.
const (
	planWhySymbolic  = "it only points at another remote branch"
	planWhyNoCommit  = "it does not name a commit"
	planWhyNoRemote  = "no remote fetches into it"
	planWhySeveral   = "several remotes fetch into it"
	planWhyOwnName   = "its remote does not fetch it under its own name"
	planWhyExcludes  = "its remote excludes some branches from its fetch"
	planWhyLocalName = "its local name cannot be a branch name"
)

var planWhys = []string{planWhySymbolic, planWhyNoCommit, planWhyNoRemote, planWhySeveral, planWhyOwnName, planWhyExcludes, planWhyLocalName}

func TestResolveTrack(t *testing.T) {
	cases := map[string]struct {
		line  gitread.Ref
		fetch gitread.RemoteFetch
		want  Track // zero when refused
		why   string
	}{
		"the standard remote": {
			line: remoteRef("origin/main"), fetch: fetchEntries(standard("origin")),
			want: Track{Remote: "origin", Local: "main", Upstream: "refs/remotes/origin/main", Merge: "refs/heads/main", Tip: hash40},
		},
		"a slash in the branch": {
			line: remoteRef("origin/feat/x"), fetch: fetchEntries(standard("origin")),
			want: Track{Remote: "origin", Local: "feat/x", Upstream: "refs/remotes/origin/feat/x", Merge: "refs/heads/feat/x", Tip: hash40},
		},
		"a remote named with a slash": {
			line: remoteRef("a/b/feature-x"), fetch: fetchEntries(standard("a/b")),
			want: Track{Remote: "a/b", Local: "feature-x", Upstream: "refs/remotes/a/b/feature-x", Merge: "refs/heads/feature-x", Tip: hash40},
		},
		"a remote named with a dot": {
			line: remoteRef("a.b/x"), fetch: fetchEntries(standard("a.b"), standard("origin")),
			want: Track{Remote: "a.b", Local: "x", Upstream: "refs/remotes/a.b/x", Merge: "refs/heads/x", Tip: hash40},
		},
		"the other remote's refs are none of its business": {
			line: remoteRef("second/main"), fetch: fetchEntries(standard("origin"), standard("second")),
			want: Track{Remote: "second", Local: "main", Upstream: "refs/remotes/second/main", Merge: "refs/heads/main", Tip: hash40},
		},
		"a remote a/b next to a remote a, a branch only a reaches": {
			line: remoteRef("a/main"), fetch: fetchEntries(standard("a"), standard("a/b")),
			want: Track{Remote: "a", Local: "main", Upstream: "refs/remotes/a/main", Merge: "refs/heads/main", Tip: hash40},
		},
		"the standard refspec twice": {
			line: remoteRef("origin/main"), fetch: fetchEntries(standard("origin"), standard("origin")),
			want: Track{Remote: "origin", Local: "main", Upstream: "refs/remotes/origin/main", Merge: "refs/heads/main", Tip: hash40},
		},
		"the standard refspec without its plus": {
			line: remoteRef("origin/main"), fetch: fetchEntries(entry("origin", "refs/heads/*:refs/remotes/origin/*")),
			want: Track{Remote: "origin", Local: "main", Upstream: "refs/remotes/origin/main", Merge: "refs/heads/main", Tip: hash40},
		},
		"a refspec with no destination matches nothing": {
			line: remoteRef("origin/main"), fetch: fetchEntries(entry("origin", "refs/heads/main"), standard("origin")),
			want: Track{Remote: "origin", Local: "main", Upstream: "refs/remotes/origin/main", Merge: "refs/heads/main", Tip: hash40},
		},
		"a refspec that matches nothing here is no refspec": {
			line: remoteRef("origin/main"), fetch: fetchEntries(standard("origin"), entry("tags", "+refs/tags/*:refs/tags/*")),
			want: Track{Remote: "origin", Local: "main", Upstream: "refs/remotes/origin/main", Merge: "refs/heads/main", Tip: hash40},
		},
		"a negative refspec of another remote": {
			line: remoteRef("origin/main"), fetch: fetchEntries(standard("origin"), standard("second"), entry("second", "^refs/heads/hidden")),
			want: Track{Remote: "origin", Local: "main", Upstream: "refs/remotes/origin/main", Merge: "refs/heads/main", Tip: hash40},
		},
		"the tip is the commit of the line, not its object": {
			line:  gitread.Ref{Kind: gitread.RefRemote, Name: "origin/main", Full: "refs/remotes/origin/main", Target: strings.Repeat("a", 40), Commit: hash40},
			fetch: fetchEntries(standard("origin")),
			want:  Track{Remote: "origin", Local: "main", Upstream: "refs/remotes/origin/main", Merge: "refs/heads/main", Tip: hash40},
		},

		// what git would do, and the view does not
		"origin/HEAD, symbolic":                  {line: symbolicRef("origin/HEAD"), fetch: fetchEntries(standard("origin")), why: planWhySymbolic},
		"a symbolic reference that has a commit": {line: func() gitread.Ref { r := symbolicRef("origin/other"); r.Commit = hash40; return r }(), fetch: fetchEntries(standard("origin")), why: planWhySymbolic},
		"no commit":                              {line: func() gitread.Ref { r := remoteRef("origin/main"); r.Commit = ""; return r }(), fetch: fetchEntries(standard("origin")), why: planWhyNoCommit},
		"no remote fetches into it":              {line: remoteRef("other/thing"), fetch: fetchEntries(standard("origin")), why: planWhyNoRemote},
		"no remote at all":                       {line: remoteRef("origin/main"), fetch: fetchEntries(), why: planWhyNoRemote},
		"a remote with no refspec":               {line: remoteRef("nf/x"), fetch: fetchEntries(standard("origin")), why: planWhyNoRemote},
		"an empty refspec":                       {line: remoteRef("origin/main"), fetch: fetchEntries(entry("origin", "")), why: planWhyNoRemote},
		"two remotes, the hostile one second": {
			line: remoteRef("origin/main"), fetch: fetchEntries(standard("origin"), entry("evil", "+refs/heads/*:refs/remotes/origin/*")), why: planWhySeveral,
		},
		"two remotes, the hostile one first": {
			line: remoteRef("origin/main"), fetch: fetchEntries(entry("evil", "+refs/heads/*:refs/remotes/origin/*"), standard("origin")), why: planWhySeveral,
		},
		"a remote a and a remote a/b, a branch both reach": {
			line: remoteRef("a/b/feature-x"), fetch: fetchEntries(standard("a"), standard("a/b")), why: planWhySeveral,
		},
		"a mirror refspec next to the standard one": {
			line: remoteRef("origin/main"), fetch: fetchEntries(standard("origin"), entry("m", "+refs/*:refs/*")), why: planWhySeveral,
		},
		"a destination that is every remote": {
			line: remoteRef("origin/main"), fetch: fetchEntries(standard("origin"), entry("all", "+refs/heads/*:refs/remotes/*")), why: planWhySeveral,
		},
		"a mirror refspec alone": {line: remoteRef("m/x"), fetch: fetchEntries(entry("m", "+refs/*:refs/*")), why: planWhyOwnName},
		"a destination elsewhere under the remote": {
			line: remoteRef("n/pfx/x"), fetch: fetchEntries(entry("n", "+refs/heads/*:refs/remotes/n/pfx/*")), why: planWhyOwnName,
		},
		"an exact refspec": {
			line: remoteRef("e/main"), fetch: fetchEntries(entry("e", "+refs/heads/main:refs/remotes/e/main")), why: planWhyOwnName,
		},
		"a source that is not the branches": {
			line: remoteRef("origin/main"), fetch: fetchEntries(entry("origin", "+refs/tags/*:refs/remotes/origin/*")), why: planWhyOwnName,
		},
		"the standard refspec and an exact one": {
			line: remoteRef("origin/main"), fetch: fetchEntries(standard("origin"), entry("origin", "+refs/heads/main:refs/remotes/origin/main")), why: planWhyOwnName,
		},
		"the standard refspec and a wider destination of the same remote": {
			line: remoteRef("origin/main"), fetch: fetchEntries(standard("origin"), entry("origin", "+refs/heads/*:refs/remotes/*")), why: planWhyOwnName,
		},
		"a negative refspec that excludes it": {
			line: remoteRef("origin/main"), fetch: fetchEntries(standard("origin"), entry("origin", "^refs/heads/main")), why: planWhyExcludes,
		},
		"a negative refspec that excludes something else": {
			line: remoteRef("origin/main"), fetch: fetchEntries(standard("origin"), entry("origin", "^refs/heads/hidden")), why: planWhyExcludes,
		},
		"a negative refspec first": {
			line: remoteRef("origin/main"), fetch: fetchEntries(entry("origin", "^refs/heads/hidden"), standard("origin")), why: planWhyExcludes,
		},
		"a local name with a leading dash":    {line: remoteRef("origin/-x"), fetch: fetchEntries(standard("origin")), why: planWhyLocalName},
		"HEAD that is no symbolic reference":  {line: remoteRef("origin/HEAD"), fetch: fetchEntries(standard("origin")), why: planWhyLocalName},
		"a local name that is a lock":         {line: remoteRef("origin/x.lock"), fetch: fetchEntries(standard("origin")), why: planWhyLocalName},
		"a local name that starts with refs/": {line: remoteRef("origin/refs/heads/x"), fetch: fetchEntries(standard("origin")), why: planWhyLocalName},
		"a local name that is a whole hash":   {line: remoteRef("origin/" + hash40), fetch: fetchEntries(standard("origin")), why: planWhyLocalName},
		"a local name of FETCH_HEAD":          {line: remoteRef("origin/FETCH_HEAD"), fetch: fetchEntries(standard("origin")), why: planWhyLocalName},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			before := slices.Clone(tc.fetch.Entries)
			got, refusal, ok := ResolveTrack(tc.line, tc.fetch)
			if !reflect.DeepEqual(tc.fetch.Entries, before) {
				t.Error("ResolveTrack changed the entries it was given")
			}
			if tc.why == "" {
				if !ok || got != tc.want || refusal != (Refusal{}) {
					t.Fatalf("got %+v, %+v, %v, want %+v accepted with no refusal", got, refusal, ok, tc.want)
				}
				return
			}
			if ok || got != (Track{}) {
				t.Fatalf("accepted: %+v", got)
			}
			if refusal.Code != CodeRemoteNotTrackable || refusal.Level != components.LevelWarning ||
				refusal.Text != RemoteNotTrackable(tc.line.Name, tc.why).Text || !strings.HasSuffix(refusal.Text, ": "+tc.why) {
				t.Errorf("refusal = %+v, want remote-not-trackable: %s", refusal, tc.why)
			}
			if c, ok := refusal.Checked(); !ok || c != refusal {
				t.Errorf("the refusal is not one the registry rebuilds: %+v, %v", c, ok)
			}
		})
	}
}

func symbolicRef(name string) gitread.Ref {
	r := remoteRef(name)
	r.Symbolic = "refs/remotes/origin/main"
	return r
}

// A line that is no remote branch, and a read of the refspecs that is not whole, are refused: a decision is never
// made on what could not be read in full or on a branch or a tag.
func TestResolveTrackRefusesWhatItCouldNotJudge(t *testing.T) {
	std := fetchEntries(standard("origin"))
	incomplete := gitread.RemoteFetch{Entries: std.Entries, Complete: false}
	valueless := gitread.RemoteFetch{Entries: []gitread.FetchEntry{standard("origin"), {Remote: "v"}}}
	branch := gitread.Ref{Kind: gitread.RefBranch, Name: "main", Full: "refs/heads/main", Target: hash40, Commit: hash40}
	tag := gitread.Ref{Kind: gitread.RefTag, Name: "v1", Full: "refs/tags/v1", Target: hash40, Commit: hash40}
	for name, tc := range map[string]struct {
		line  gitread.Ref
		fetch gitread.RemoteFetch
	}{
		"an incomplete read, whose entries decide":    {remoteRef("origin/main"), incomplete},
		"a key with no value":                         {remoteRef("origin/main"), valueless},
		"a cut read with the standard refspec of it":  {remoteRef("origin/main"), gitread.RemoteFetch{Entries: std.Entries}},
		"a local branch":                              {branch, std},
		"a tag":                                       {tag, std},
		"the zero line":                               {gitread.Ref{}, std},
		"a remote kind with no name":                  {gitread.Ref{Kind: gitread.RefRemote, Commit: hash40}, std},
		"a remote kind whose full name is not remote": {gitread.Ref{Kind: gitread.RefRemote, Name: "origin/main", Full: "refs/heads/origin/main", Commit: hash40}, std},
	} {
		got, refusal, ok := ResolveTrack(tc.line, tc.fetch)
		if ok || got != (Track{}) {
			t.Errorf("%s: accepted %+v", name, got)
			continue
		}
		if refusal.Code != CodeRemoteNotTrackable || refusal.Level != components.LevelWarning || refusal.Text == "" {
			t.Errorf("%s: refusal = %+v", name, refusal)
		}
		// a name that has nothing drawable gives a sentence with an empty subject, which no sentence of the registry
		// rebuilds (BranchExists("") has the same limit): it is not asked of the zero line
		if c, ok := refusal.Checked(); (!ok || c != refusal) && tc.line.Name != "" {
			t.Errorf("%s: the registry does not rebuild %+v (%+v, %v)", name, refusal, c, ok)
		}
	}
}

// The order the plan fixes: what the line is, then what was read, then the refspecs, then the name.
func TestResolveTrackJudgesInTheOrderOfThePlan(t *testing.T) {
	std := fetchEntries(standard("origin"))
	// symbolic before no commit, no commit before an incomplete read, an incomplete read before the refspecs
	both := symbolicRef("origin/HEAD")
	both.Commit = ""
	if _, r, _ := ResolveTrack(both, std); !strings.HasSuffix(r.Text, planWhySymbolic) {
		t.Errorf("a symbolic reference with no commit: %q", r.Text)
	}
	noCommit := remoteRef("origin/main")
	noCommit.Commit = ""
	if _, r, _ := ResolveTrack(noCommit, gitread.RemoteFetch{}); !strings.HasSuffix(r.Text, planWhyNoCommit) {
		t.Errorf("no commit and an incomplete read: %q", r.Text)
	}
	// several remotes before the name of the remote's own refspec, and the name last
	hostile := fetchEntries(standard("origin"), entry("evil", "+refs/heads/*:refs/remotes/origin/*"), entry("origin", "^refs/heads/x"))
	if _, r, _ := ResolveTrack(remoteRef("origin/-x"), hostile); !strings.HasSuffix(r.Text, planWhySeveral) {
		t.Errorf("several remotes and a refused name: %q", r.Text)
	}
	if _, r, _ := ResolveTrack(remoteRef("origin/-x"), fetchEntries(standard("origin"), entry("origin", "^refs/heads/x"))); !strings.HasSuffix(r.Text, planWhyExcludes) {
		t.Errorf("an excluding refspec and a refused name: %q", r.Text)
	}
}

func TestTrackCandidates(t *testing.T) {
	for name, want := range map[string][]TrackCandidate{
		"origin/main":   {{"origin", "main"}},
		"origin/feat/x": {{"origin", "feat/x"}, {"origin/feat", "x"}},
		"a/b/c/d":       {{"a", "b/c/d"}, {"a/b", "c/d"}, {"a/b/c", "d"}},
		"a.b/x":         {{"a.b", "x"}},
		"main":          nil,
		"":              nil,
		"/":             nil,
		"/x":            nil,
		"x/":            nil,
	} {
		got := slices.Clone(TrackCandidates(name))
		slices.SortFunc(got, func(a, b TrackCandidate) int { return len(a.Remote) - len(b.Remote) })
		if len(got) != len(want) || (len(want) > 0 && !slices.Equal(got, want)) {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
	// whatever the text: every candidate is a cut of the name at one slash, and neither side is empty
	for _, name := range []string{"a//b", "a/b/", "/a/b", "///", "a/./b", "\u65e5\u672c/\u8a9e", "a b/c d", "a\x00/b", strings.Repeat("a/", 50)} {
		for _, c := range TrackCandidates(name) {
			if c.Remote == "" || c.Local == "" || c.Remote+"/"+c.Local != name {
				t.Errorf("%q: the candidate %+v is not a cut of it", name, c)
			}
		}
		if n := len(TrackCandidates(name)); n > strings.Count(name, "/") {
			t.Errorf("%q: %d candidates for %d slashes", name, n, strings.Count(name, "/"))
		}
	}
}

// The reference of the rule of git, written here and not shared with the code: the remotes of the refspecs of the
// repository whose destination matches a reference, a star matching by prefix and suffix.
func matchingRemotes(fetch gitread.RemoteFetch, full string) []string {
	var out []string
	for _, e := range fetch.Entries {
		if !e.HasValue || !destinationMatches(e.Value, full) || slices.Contains(out, e.Remote) {
			continue
		}
		out = append(out, e.Remote)
	}
	return out
}

func destinationMatches(value, full string) bool {
	v := strings.TrimPrefix(value, "+")
	if strings.HasPrefix(v, "^") {
		return false
	}
	_, dst, ok := strings.Cut(v, ":")
	if !ok || dst == "" {
		return false
	}
	if before, after, star := strings.Cut(dst, "*"); star {
		return len(full) >= len(before)+len(after) && strings.HasPrefix(full, before) && strings.HasSuffix(full, after)
	}
	return dst == full
}

// Whatever the refspecs and the name: a line is accepted only when ONE remote has a refspec that matches it, that
// remote's matching refspecs are all the standard one, it has no negative refspec, and the pieces add up to the line.
func FuzzResolveTrack(f *testing.F) {
	for _, s := range [][5]string{
		{"origin/main", "origin", "+refs/heads/*:refs/remotes/origin/*", "second", "+refs/heads/*:refs/remotes/second/*"},
		{"origin/main", "origin", "+refs/heads/*:refs/remotes/origin/*", "evil", "+refs/heads/*:refs/remotes/origin/*"},
		{"a/b/x", "a", "+refs/heads/*:refs/remotes/a/*", "a/b", "+refs/heads/*:refs/remotes/a/b/*"},
		{"a/b/x", "a/b", "+refs/heads/*:refs/remotes/a/b/*", "o", ""},
		{"origin/-x", "origin", "+refs/heads/*:refs/remotes/origin/*", "o", ""},
		{"origin/main", "origin", "+refs/heads/*:refs/remotes/origin/*", "origin", "^refs/heads/x"},
		{"origin/main", "origin", "+refs/heads/main:refs/remotes/origin/main", "o", ""},
		{"m/x", "m", "+refs/*:refs/*", "o", ""},
		{"origin/main", "", "", "", ""},
		{"origin/main", "origin", "refs/heads/*:refs/remotes/origin/*", "origin", "refs/heads/*:refs/remotes/origin/*"},
		{"o/a*b", "o", "+refs/heads/*:refs/remotes/o/*", "o", "+refs/heads/*:refs/remotes/o/*"},
		{"origin/\u202e", "origin", "+refs/heads/*:refs/remotes/origin/*", "o", ""},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4])
	}
	f.Fuzz(func(t *testing.T, name, r1, v1, r2, v2 string) {
		// a destination with two stars is no refspec git accepts: what a rule does with it is not specified
		for _, v := range []string{v1, v2} {
			if _, dst, _ := strings.Cut(v, ":"); strings.Count(dst, "*") > 1 {
				t.Skip()
			}
		}
		fetch := fetchEntries(entry(r1, v1), entry(r2, v2))
		line := remoteRef(name)
		got, refusal, ok := ResolveTrack(line, fetch)
		if !ok {
			if got != (Track{}) || refusal.Code != CodeRemoteNotTrackable || refusal.Level != components.LevelWarning || refusal.Text == "" {
				t.Fatalf("refused with %+v and %+v", got, refusal)
			}
			// (an empty drawable subject is rebuilt by no sentence of the registry, BranchExists("\xb0") included)
			if c, ok := refusal.Checked(); (!ok || c != refusal) && subject(name) != "" {
				t.Fatalf("the registry does not rebuild %+v", refusal)
			}
			return
		}
		if refusal != (Refusal{}) {
			t.Fatalf("accepted with a refusal: %+v", refusal)
		}
		if remotes := matchingRemotes(fetch, line.Full); !slices.Equal(remotes, []string{got.Remote}) {
			t.Fatalf("accepted %+v and the remotes that match %q are %q", got, line.Full, remotes)
		}
		if got.Upstream != line.Full || got.Remote+"/"+got.Local != name || got.Merge != "refs/heads/"+got.Local || got.Tip != hash40 || !gitexec.CreatableBranch(got.Local) {
			t.Fatalf("the pieces of %+v do not add up to %q", got, name)
		}
		for _, e := range fetch.Entries {
			if e.Remote != got.Remote {
				continue
			}
			v := strings.TrimPrefix(e.Value, "+")
			if strings.HasPrefix(v, "^") {
				t.Fatalf("accepted a remote with a negative refspec: %+v", fetch)
			}
			if destinationMatches(e.Value, line.Full) && v != "refs/heads/*:refs/remotes/"+got.Remote+"/*" {
				t.Fatalf("accepted a remote whose matching refspec %q is not the standard one", e.Value)
			}
		}
	})
}

// --- the words ---

func TestTheTrackReasonsAreInTheRegistry(t *testing.T) {
	want := map[Code]struct {
		id    string
		level components.Level
	}{
		CodeLocalBranchExists:  {"local-branch-exists", components.LevelWarning},
		CodeRemoteNotTrackable: {"remote-not-trackable", components.LevelWarning},
		CodeCreatedNotTracked:  {"created-not-tracked", components.LevelError},
	}
	listed, ok := ActionRefusals(keymap.ActTrackBranch)
	if !ok {
		t.Fatal("tracking a remote branch has no declaration")
	}
	for code, w := range want {
		if string(code) != w.id {
			t.Errorf("code %q, want %q", code, w.id)
		}
		e, found := Lookup(code)
		if !found {
			t.Errorf("%s is not in the registry", w.id)
			continue
		}
		if e.Level != w.level {
			t.Errorf("%s is at level %v, want %v", w.id, e.Level, w.level)
		}
		if e.Fixed() {
			t.Errorf("%s names a branch: its sentence is not fixed", w.id)
		}
		if s := e.Sample(); s.Text == "" || s.Code != code {
			t.Errorf("%s: sample %+v", w.id, s)
		}
		if !slices.Contains(listed, code) {
			t.Errorf("ActionRefusals(track) does not list %s", w.id)
		}
		// and no other action meets them
		for _, a := range DeclaredActions() {
			if a == keymap.ActTrackBranch {
				continue
			}
			if others, _ := ActionRefusals(a); slices.Contains(others, code) {
				t.Errorf("%q lists %s, which is the track's", a, w.id)
			}
		}
	}
}

// Tracking ends with a switch and starts with a creation: it can meet every reason of both, and none of the creation's
// own name conflicts is renamed for it. A branch of that name is `local-branch-exists`, never `branch-exists`.
func TestTheTrackListsTheReasonsOfTheSwitchAndOfTheCreation(t *testing.T) {
	track, ok := ActionRefusals(keymap.ActTrackBranch)
	if !ok {
		t.Fatal("no declaration")
	}
	sw, _ := ActionRefusals(keymap.ActSwitchBranch)
	for _, code := range sw {
		if !slices.Contains(track, code) {
			t.Errorf("the switch can meet %s and tracking, which switches, does not list it", code)
		}
	}
	for _, code := range []Code{CodeBranchNameConflict, CodeBranchNameRefused, CodeBranchNotCreated, CodeCreatedNotSwitched, CodeLFSNotInstalled,
		CodeLocalBranchExists, CodeRemoteNotTrackable, CodeCreatedNotTracked} {
		if !slices.Contains(track, code) {
			t.Errorf("tracking does not list %s", code)
		}
	}
	for _, code := range writeRefusals {
		if !slices.Contains(track, code) {
			t.Errorf("a write meets %s and tracking does not list it", code)
		}
	}
	if slices.Contains(track, CodeBranchExists) {
		t.Error("tracking lists branch-exists: a branch of that name is local-branch-exists here (Q2)")
	}
	// the creation does not list the tracking's own
	create, _ := ActionRefusals(keymap.ActCreateBranch)
	for _, code := range []Code{CodeLocalBranchExists, CodeRemoteNotTrackable, CodeCreatedNotTracked} {
		if slices.Contains(create, code) {
			t.Errorf("the creation lists %s", code)
		}
	}
}

// What tracking starts, in order: the branch, the upstream, the switch. (If the table "what runs" refuses a repeated
// command, the two `branch` become one and the document says so: that is a change of this test, with the reason.)
func TestTheTrackDeclaresTheBranchTheUpstreamAndTheSwitch(t *testing.T) {
	runs, ok := ActionRuns(keymap.ActTrackBranch)
	want := []Run{{gitexec.WriteLocal, "branch"}, {gitexec.WriteLocal, "branch"}, {gitexec.WriteLocal, "switch"}}
	if !ok || !slices.Equal(runs, want) {
		t.Errorf("ActionRuns(track) = %v, %v, want %v", runs, ok, want)
	}
	for _, r := range runs {
		if !gitexec.Allows(r.Profile, r.Sub) {
			t.Errorf("the %s profile does not list %q", r.Profile, r.Sub)
		}
	}
}

func TestTheTrackSentencesTheStoryFixes(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{LocalBranchExists("feature-x").Text, "Local branch feature-x already exists"},
		{RemoteNotTrackable("origin/HEAD", planWhySymbolic).Text, "origin/HEAD cannot be tracked: it only points at another remote branch"},
		{RemoteNotTrackable("a/b/x", planWhySeveral).Text, "a/b/x cannot be tracked: several remotes fetch into it"},
		{CreatedNotTracked("feat", "origin/feat").Text, "Created feat \u2014 its upstream is not origin/feat \u2014 not switched: check logs"},
		{BranchTrackedAndSwitched("feature-x", "origin/feature-x"), "Created feature-x tracking origin/feature-x and switched to it"},
		{BranchTrackedAndSwitched("feat/x", "a/b/feat/x"), "Created feat/x tracking a/b/feat/x and switched to it"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
	for code, r := range map[Code]Refusal{
		CodeLocalBranchExists:  LocalBranchExists("x"),
		CodeRemoteNotTrackable: RemoteNotTrackable("origin/x", planWhyNoRemote),
		CodeCreatedNotTracked:  CreatedNotTracked("x", "origin/x"),
	} {
		if r.Code != code {
			t.Errorf("%s: the refusal carries %s", code, r.Code)
		}
		if en, _ := Lookup(code); r.Level != en.Level {
			t.Errorf("%s: level %v, the entry's %v", code, r.Level, en.Level)
		}
	}
}

// The closed list of the reasons a remote branch cannot be tracked: each reason of the plan builds a sentence the
// registry rebuilds; a word outside the list is refused when it is built and when it comes back through Checked.
func TestRemoteNotTrackableHasAClosedList(t *testing.T) {
	for _, why := range planWhys {
		r := RemoteNotTrackable("origin/x", why)
		if c, ok := r.Checked(); !ok || c != r || r.Text != "origin/x cannot be tracked: "+why {
			t.Errorf("%q: %+v, %v", why, c, ok)
		}
	}
	for _, forged := range []Refusal{
		{Code: CodeRemoteNotTrackable, Level: components.LevelWarning, Text: "origin/x cannot be tracked: because I said so"},
		{Code: CodeRemoteNotTrackable, Level: components.LevelWarning, Text: "origin/x cannot be tracked: whatever git said https://u:pw@h"},
		{Code: CodeRemoteNotTrackable, Level: components.LevelWarning, Text: "origin/x cannot be tracked"},
		{Code: CodeRemoteNotTrackable, Level: components.LevelError, Text: "origin/x cannot be tracked: " + planWhyNoRemote},
	} {
		if got, ok := forged.Checked(); ok {
			t.Errorf("%+v was accepted: %q", forged, got.Text)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("a reason outside the closed list was built")
		}
	}()
	RemoteNotTrackable("origin/x", "whatever git said")
}

// A name is the repository's own text: the sentences draw it safely, mask what a URL holds and keep the fact and the
// end of the sentence whole whatever the length, since the footer is cut from its end.
func TestTheTrackSentencesDrawAHostileNameSafely(t *testing.T) {
	hostile := "feat\x1b[31m\u202e https://user:hunter2@example.com/p"
	for name, r := range map[string]Refusal{
		"exists":        LocalBranchExists(hostile),
		"not trackable": RemoteNotTrackable(hostile, planWhySeveral),
		"not tracked":   CreatedNotTracked(hostile, hostile),
	} {
		for _, c := range r.Text {
			if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
				t.Errorf("%s: U+%04X reaches the screen in %q", name, c, r.Text)
			}
		}
		if strings.Contains(r.Text, "hunter2") {
			t.Errorf("%s: a password leaks in %q", name, r.Text)
		}
		if got, ok := r.Checked(); !ok || got.Text != r.Text || got.Code != r.Code || got.Level != r.Level {
			t.Errorf("%s: Checked() = %+v, %v, want the refusal back", name, got, ok)
		}
	}
	if s := BranchTrackedAndSwitched(hostile, hostile); strings.ContainsAny(s, "\x1b\u202e") || strings.Contains(s, "hunter2") {
		t.Errorf("the success sentence is not drawable: %q", s)
	}
}

func TestTheSentencesOfATrackFitEightyColumns(t *testing.T) {
	names := map[string]string{
		"60 cells":        strings.Repeat("n", 60),
		"300 cells":       strings.Repeat("n", 300),
		"wide characters": strings.Repeat("\u65e5\u672c\u8a9e", 40),
		"a path":          "feature/" + strings.Repeat("deeply/nested/", 8) + "name",
	}
	for label, name := range names {
		upstream := "origin/" + name
		for what, tc := range map[string]struct {
			text string
			end  string
		}{
			"exists":        {LocalBranchExists(name).Text, "already exists"},
			"not tracked":   {CreatedNotTracked(name, upstream).Text, "\u2014 not switched: check logs"},
			"tracked":       {BranchTrackedAndSwitched(name, upstream), "and switched to it"},
			"tracked, both": {BranchTrackedAndSwitched(name, name), "and switched to it"},
		} {
			if w := ansi.StringWidth(tc.text); w > 80 {
				t.Errorf("%s, %s: %d cells: %q", label, what, w, tc.text)
			}
			if !strings.HasSuffix(tc.text, tc.end) {
				t.Errorf("%s, %s: %q does not end with %q", label, what, tc.text, tc.end)
			}
		}
		for _, why := range planWhys {
			r := RemoteNotTrackable(upstream, why)
			if w := ansi.StringWidth(r.Text); w > 80 {
				t.Errorf("%s, %s: %d cells: %q", label, why, w, r.Text)
			}
			if !strings.HasSuffix(r.Text, ": "+why) {
				t.Errorf("%s: %q lost its reason %q", label, r.Text, why)
			}
			if got, ok := r.Checked(); !ok || got.Text != r.Text {
				t.Errorf("%s, %s: %q is not rebuilt by the registry (%q, %v)", label, why, r.Text, got.Text, ok)
			}
		}
		for _, r := range []Refusal{LocalBranchExists(name), CreatedNotTracked(name, upstream)} {
			if got, ok := r.Checked(); !ok || got.Text != r.Text {
				t.Errorf("%s: %q is not rebuilt by the registry (%q, %v)", label, r.Text, got.Text, ok)
			}
		}
	}
	// The plan words this sentence "Created %s - its upstream is not %s - not switched: check logs" with a name of at most 30
	// cells and the upstream giving way, but the words around the two names are 57 cells, so a name of 30 cells and an
	// upstream of one is already 88: the footer holds 80 and is cut from its end, which would lose "check logs". The
	// two names share the 23 cells that are left (a short name is kept whole, the upstream gives way first).
	// the name of the new branch comes first and is whole when it is short, the upstream is what gives way
	r := CreatedNotTracked("feature/x", "origin/"+strings.Repeat("u", 300))
	if !strings.HasPrefix(r.Text, "Created feature/x \u2014 its upstream is not origin/") || !strings.HasSuffix(r.Text, "\u2026 \u2014 not switched: check logs") {
		t.Errorf("the upstream was not the one to give way: %q", r.Text)
	}
	long := CreatedNotTracked(strings.Repeat("n", 300), "origin/x").Text
	if !strings.HasPrefix(long, "Created nnnn") || strings.Count(long, "n") > 60 || !strings.Contains(long, "its upstream is not origin/x") {
		t.Errorf("a long name of the new branch: %q", long)
	}
	// short names are untouched
	if got := LocalBranchExists("feat").Text; got != "Local branch feat already exists" {
		t.Errorf("%q", got)
	}
}
