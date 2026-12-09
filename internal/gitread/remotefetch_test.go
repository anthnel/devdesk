package gitread

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// The three reads of tracking a remote branch (GG-30, DEVDESK-932, D239). The contract the tests hold, for the code
// to be written against:
//
//	type FetchEntry struct{ Remote, Value string; HasValue bool }
//	type RemoteFetch struct{ Entries []FetchEntry; Complete bool }
//	func ReadRemoteFetch(ctx context.Context, repo string) (RemoteFetch, error)
//	func ReadRemoteTip(ctx context.Context, repo, full string) (tip string, found bool, err error)
//	func ReadLocalBranch(ctx context.Context, repo, name string) (Ref, bool, error)
//	func parseRemoteFetch(out string, truncated bool) (RemoteFetch, error)   // the parser, unexported like the others
//
// ReadRemoteFetch is ONE `config --get-regexp -z` of the Read profile (a regular expression on the key, `config` is
// one of the noFilterForms: 2 processes, no listing of the configuration), capped by maxConfigOutput like every
// configuration read of the package. It gives every `remote.<name>.fetch` value of every scope, in the order git
// prints them, the name of the remote being the key without `remote.` and `.fetch` (dots and slashes kept: the
// subsection `a.b` and `a/b` are remotes of those names). Git prints nothing and exits 1 when there is none: no remote
// is a result, not an error (Complete true). A key with no value (`[remote "v"] fetch`, a boolean to git) is an entry
// with HasValue false, and Complete is false then, as for an output a cap cut: ResolveTrack refuses to decide on
// what it could not read in full. An output that is not in the shape on an uncut output is ErrUnexpectedOutput with
// nothing returned.
//
// ReadRemoteTip is ReadBranchTip for a remote-tracking reference: `rev-parse --verify --quiet <full>^{commit}`, the
// reference being a full `refs/remotes/<remote>/<branch>` (gitexec.ValidRemoteTrackingRef, anything else is
// ErrInvalidRequest and starts nothing); a reference that is not there is a fact, not a failure.
//
// ReadLocalBranch is the first command of ReadPushTarget, extracted: the local branch as `for-each-ref` reads it now,
// found false (and the zero Ref) when it is gone. `for-each-ref refs/heads/x` also lists `refs/heads/x/y`, so only the
// reference whose full name is exactly the one asked for counts.

func fetchOf(t *testing.T, r *gitrepo.Repo) RemoteFetch {
	t.Helper()
	got, err := ReadRemoteFetch(t.Context(), r.Root)
	if err != nil {
		t.Fatalf("ReadRemoteFetch: %v", err)
	}
	return got
}

func sortedEntries(entries []FetchEntry) []FetchEntry {
	out := slices.Clone(entries)
	slices.SortFunc(out, func(a, b FetchEntry) int {
		if c := strings.Compare(a.Remote, b.Remote); c != 0 {
			return c
		}
		return strings.Compare(a.Value, b.Value)
	})
	return out
}

func TestReadRemoteFetchReadsEveryRemoteWithDotsAndSlashes(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	root := r.Remotes["second"].Root
	r.Git("config", "remote.a.b.url", root)
	r.Git("config", "remote.a.b.fetch", "+refs/heads/*:refs/remotes/a.b/*")
	r.Git("config", "remote.a/b.url", root)
	r.Git("config", "remote.a/b.fetch", "+refs/heads/*:refs/remotes/a/b/*")
	r.Git("config", "remote.a.url", root)
	r.Git("config", "remote.a.fetch", "+refs/heads/*:refs/remotes/a/*")
	// a remote with two refspecs, one of them negative, and one with a value that holds a line feed
	r.Git("config", "--add", "remote.origin.fetch", "^refs/heads/hidden")
	r.Git("config", "remote.odd.url", root)
	r.Git("config", "remote.odd.fetch", "+refs/heads/a\nb:refs/remotes/odd/x")

	got := fetchOf(t, r)
	if !got.Complete {
		t.Error("a read in full is not Complete")
	}
	want := []FetchEntry{
		{"a", "+refs/heads/*:refs/remotes/a/*", true},
		{"a.b", "+refs/heads/*:refs/remotes/a.b/*", true},
		{"a/b", "+refs/heads/*:refs/remotes/a/b/*", true},
		{"odd", "+refs/heads/a\nb:refs/remotes/odd/x", true},
		{"origin", "+refs/heads/*:refs/remotes/origin/*", true},
		{"origin", "^refs/heads/hidden", true},
		{"second", "+refs/heads/*:refs/remotes/second/*", true},
	}
	if g := sortedEntries(got.Entries); !reflect.DeepEqual(g, sortedEntries(want)) {
		t.Errorf("entries:\n%v\nwant\n%v", g, sortedEntries(want))
	}
}

// No remote is a repository with nothing to fetch from: git exits 1 with no output, and that is a result.
func TestReadRemoteFetchOfARepositoryWithNoRemoteIsNotAnError(t *testing.T) {
	for name, r := range map[string]*gitrepo.Repo{"a repository": gitrepo.New(t), "an empty one": gitrepo.Empty(t), "a bare one": gitrepo.Bare(t)} {
		got, err := ReadRemoteFetch(t.Context(), r.Root)
		if err != nil || len(got.Entries) != 0 || !got.Complete {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}

// A key with no value is read, and said: the entry is there with HasValue false and the read is not Complete, so a
// decision that needs every refspec can refuse.
func TestReadRemoteFetchOfAKeyWithNoValueIsIncomplete(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	f, err := os.OpenFile(filepath.Join(r.GitDir, "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("[remote \"v\"]\n\tfetch\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	// the control: git itself reads the key and has no value for it
	if out := r.Try("config", "--get-regexp", "-z", `^remote\..+\.fetch$`); out.Err != nil || !strings.Contains(out.Stdout, "remote.v.fetch\x00") {
		t.Fatalf("control: git does not print a key with no value as expected (%v, %q)", out.Err, out.Stdout)
	}
	got := fetchOf(t, r)
	if got.Complete {
		t.Error("a key with no value left the read Complete")
	}
	if !slices.Contains(got.Entries, FetchEntry{Remote: "v", HasValue: false}) {
		t.Errorf("the key with no value is not an entry: %v", got.Entries)
	}
	if !slices.Contains(got.Entries, FetchEntry{"origin", "+refs/heads/*:refs/remotes/origin/*", true}) {
		t.Errorf("the other remotes are lost: %v", got.Entries)
	}
}

// A cap on the output cuts a record: the half record is dropped (never parsed as a shorter refspec), the whole
// ones stay, and the read says it is not Complete. The cap is the one of every configuration read (maxConfigOutput),
// lowered instead of filled.
func TestReadRemoteFetchOfACutOutputIsIncomplete(t *testing.T) {
	r := gitrepo.New(t)
	for _, name := range []string{"aaaa", "bbbb", "cccc", "dddd", "eeee", "ffff", "gggg", "hhhh"} {
		r.Git("config", "remote."+name+".url", "https://example.invalid/"+name)
		r.Git("config", "remote."+name+".fetch", "+refs/heads/*:refs/remotes/"+name+"/*")
	}
	full := fetchOf(t, r)
	if !full.Complete || len(full.Entries) != 8 {
		t.Fatalf("control: %+v", full)
	}

	old := maxConfigOutput
	maxConfigOutput = 120
	t.Cleanup(func() { maxConfigOutput = old })
	got, err := ReadRemoteFetch(t.Context(), r.Root)
	if err != nil {
		t.Fatalf("a cut output is a result, not an error: %v", err)
	}
	if got.Complete {
		t.Error("a cut output is Complete")
	}
	if len(got.Entries) == 0 || len(got.Entries) >= 8 {
		t.Fatalf("%d entries kept of 8: the cap did not cut, or cut everything", len(got.Entries))
	}
	for _, e := range got.Entries {
		if !slices.Contains(full.Entries, e) {
			t.Errorf("the entry %v is not one the whole read gave: a record was parsed half cut", e)
		}
	}
}

func TestReadRemoteFetchCostsOneCommandAndTwoProcesses(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	var events []Event
	stop := Observe(func(e Event) { events = append(events, e) })
	defer stop()
	fetchOf(t, r)
	stop()
	var subs []string
	for _, e := range events {
		if e.Done {
			subs = append(subs, e.Sub)
		}
	}
	if !slices.Equal(subs, []string{"config"}) || ProcessCount(events) != 2 {
		t.Errorf("commands %q and %d processes, want one config and 2", subs, ProcessCount(events))
	}
}

func TestTheRemoteFetchReadIsOneConfigReadOfTheReadProfile(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	rec := recordSpecs(t)
	fetchOf(t, r)
	got := rec.all()
	if len(got) != 1 {
		t.Fatalf("%d commands: %+v", len(got), got)
	}
	s := got[0]
	if s.Sub != "config" || !slices.Contains(s.Opts, "--get-regexp") || !slices.Contains(s.Opts, "-z") || len(s.Revs) != 1 || len(s.Paths) != 0 {
		t.Errorf("the command is %+v", s)
	}
	for _, o := range s.Opts {
		for _, bad := range []string{"--show-origin", "--list", "--global", "--system", "--file", "--includes"} {
			if strings.HasPrefix(o, bad) {
				t.Errorf("the read has the option %s", o)
			}
		}
	}
}

func TestParseRemoteFetch(t *testing.T) {
	for name, tc := range map[string]struct {
		out       string
		truncated bool
		want      RemoteFetch
		err       error
	}{
		"nothing":         {out: "", want: RemoteFetch{Complete: true}},
		"one":             {out: "remote.origin.fetch\n+refs/heads/*:refs/remotes/origin/*\x00", want: RemoteFetch{[]FetchEntry{{"origin", "+refs/heads/*:refs/remotes/origin/*", true}}, true}},
		"a dot":           {out: "remote.a.b.fetch\nX\x00", want: RemoteFetch{[]FetchEntry{{"a.b", "X", true}}, true}},
		"a slash":         {out: "remote.a/b.fetch\nX\x00", want: RemoteFetch{[]FetchEntry{{"a/b", "X", true}}, true}},
		"a dot and slash": {out: "remote.a.b/c.d.fetch\nX\x00", want: RemoteFetch{[]FetchEntry{{"a.b/c.d", "X", true}}, true}},
		"two, one remote": {out: "remote.o.fetch\nA\x00remote.o.fetch\n^B\x00", want: RemoteFetch{[]FetchEntry{{"o", "A", true}, {"o", "^B", true}}, true}},
		"a line feed":     {out: "remote.o.fetch\na\nb\x00", want: RemoteFetch{[]FetchEntry{{"o", "a\nb", true}}, true}},
		"an empty value":  {out: "remote.o.fetch\n\x00", want: RemoteFetch{[]FetchEntry{{"o", "", true}}, true}},
		"no value":        {out: "remote.v.fetch\x00", want: RemoteFetch{[]FetchEntry{{"v", "", false}}, false}},
		"no value, then one": {out: "remote.v.fetch\x00remote.o.fetch\nA\x00",
			want: RemoteFetch{[]FetchEntry{{"v", "", false}, {"o", "A", true}}, false}},
		"cut in a key":             {out: "remote.a.fetch\nX\x00remote.b.fe", truncated: true, want: RemoteFetch{[]FetchEntry{{"a", "X", true}}, false}},
		"cut in a value":           {out: "remote.a.fetch\nX\x00remote.b.fetch\n+refs/he", truncated: true, want: RemoteFetch{[]FetchEntry{{"a", "X", true}}, false}},
		"cut at once":              {out: "remote.a.fe", truncated: true, want: RemoteFetch{nil, false}},
		"cut after a whole record": {out: "remote.a.fetch\nX\x00", truncated: true, want: RemoteFetch{[]FetchEntry{{"a", "X", true}}, false}},
		// what is not the shape on an output that was not cut
		"no final NUL":    {out: "remote.a.fetch\nX", err: ErrUnexpectedOutput},
		"another key":     {out: "foo.bar\nX\x00", err: ErrUnexpectedOutput},
		"a url key":       {out: "remote.a.url\nX\x00", err: ErrUnexpectedOutput},
		"an empty remote": {out: "remote..fetch\nX\x00", err: ErrUnexpectedOutput},
		"no remote":       {out: "remote.fetch\nX\x00", err: ErrUnexpectedOutput},
		"an empty record": {out: "\x00", err: ErrUnexpectedOutput},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseRemoteFetch(tc.out, tc.truncated)
			if tc.err != nil {
				if !errors.Is(err, tc.err) || len(got.Entries) != 0 {
					t.Errorf("got %+v, %v, want %v and nothing", got, err, tc.err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tc.want) && !(len(got.Entries) == 0 && len(tc.want.Entries) == 0 && got.Complete == tc.want.Complete) {
				t.Errorf("got %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
}

// Whatever the bytes: no panic; an entry has a remote; an entry with no value is no entry of a Complete read; a
// cut output is never Complete; every entry the parser gives is in the text it was given.
func FuzzParseRemoteFetch(f *testing.F) {
	for _, s := range []string{"", "remote.o.fetch\nA\x00", "remote.v.fetch\x00", "remote.a.b/c.fetch\nX\x00remote.b.fe", "foo\x00", "\x00\x00",
		"remote.a.fetch\na\nb\x00", "remote..fetch\nX\x00", "remote.o.fetch\n\x00"} {
		f.Add(s, false)
		f.Add(s, true)
	}
	f.Fuzz(func(t *testing.T, out string, truncated bool) {
		got, err := parseRemoteFetch(out, truncated)
		if err != nil {
			if len(got.Entries) != 0 {
				t.Fatalf("an error with entries: %+v", got)
			}
			return
		}
		if truncated && got.Complete {
			t.Fatalf("a cut output is Complete: %q", out)
		}
		for _, e := range got.Entries {
			if e.Remote == "" {
				t.Fatalf("an entry with no remote: %+v from %q", e, out)
			}
			if !e.HasValue && (e.Value != "" || got.Complete) {
				t.Fatalf("an entry with no value: %+v, Complete %v", e, got.Complete)
			}
			if !strings.Contains(out, "remote."+e.Remote+".fetch") || !strings.Contains(out, e.Value) {
				t.Fatalf("the entry %+v is not in %q", e, out)
			}
		}
	})
}

func TestReadRemoteTipOfAGoneReferenceIsNotFound(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	r.Git("update-ref", "refs/remotes/origin/-x", "HEAD")
	r.Git("update-ref", "refs/remotes/origin/feat/x", "HEAD")
	r.Git("update-ref", "refs/remotes/a/b/c", "HEAD")
	r.Git("update-ref", "refs/tags/origin/tagged", "HEAD")
	tree := r.Git("rev-parse", "HEAD^{tree}")
	r.Git("update-ref", "refs/remotes/origin/tree", tree)
	want := r.Git("rev-parse", "refs/remotes/origin/main")

	for _, full := range []string{"refs/remotes/origin/main", "refs/remotes/origin/-x", "refs/remotes/origin/feat/x", "refs/remotes/a/b/c"} {
		tip, found, err := ReadRemoteTip(t.Context(), r.Root, full)
		if err != nil || !found || (full == "refs/remotes/origin/main" && tip != want) || !isHash(tip) {
			t.Errorf("%s: %q, %v, %v", full, tip, found, err)
		}
	}
	// a reference nobody has, a tag of that shape and a reference that is no commit are facts
	for _, full := range []string{"refs/remotes/origin/gone", "refs/remotes/origin/main/x", "refs/remotes/nowhere/main", "refs/remotes/origin/tree"} {
		if tip, found, err := ReadRemoteTip(t.Context(), r.Root, full); err != nil || found || tip != "" {
			t.Errorf("%s: %q, %v, %v", full, tip, found, err)
		}
	}
	// a name that is not a remote-tracking reference starts nothing
	rec := recordSpecs(t)
	for _, bad := range []string{"", "main", "origin/main", "refs/heads/main", "refs/tags/origin/tagged", "refs/remotes/origin", "refs/remotes//x",
		"refs/remotes/o/a..b", "refs/remotes/o/*", "refs/remotes/o/a b", "refs/remotes/o/x^{tree}", "refs/remotes/o/a\x00b"} {
		if _, _, err := ReadRemoteTip(t.Context(), r.Root, bad); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%q: err = %v, want ErrInvalidRequest", bad, err)
		}
	}
	if got := rec.all(); len(got) != 0 {
		t.Errorf("a refused name started %d commands: %+v", len(got), got)
	}
}

func TestReadRemoteTipIsOneRevParseOfTheReadProfile(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	rec := recordSpecs(t)
	if _, _, err := ReadRemoteTip(t.Context(), r.Root, "refs/remotes/origin/main"); err != nil {
		t.Fatal(err)
	}
	got := rec.all()
	if len(got) != 1 || got[0].Sub != "rev-parse" || !slices.Contains(got[0].Opts, "--verify") || !slices.Contains(got[0].Opts, "--quiet") ||
		len(got[0].Revs) != 1 || got[0].Revs[0] != "refs/remotes/origin/main^{commit}" {
		t.Errorf("the command is %+v", got)
	}
}

// The read of the local branch is the first command of the push's: what ReadPushTarget calls its Branch is what this
// returns, so the two cannot drift.
func TestReadLocalBranchIsTheBranchThePushReads(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	r.Git("branch", "--no-track", "feat", r.Head())
	r.Git("update-ref", "refs/heads/-x", r.Head())
	r.Git("branch", "--no-track", "deep/only", r.Head())

	for _, name := range []string{"main", "feat", "-x", "deep/only"} {
		got, found, err := ReadLocalBranch(t.Context(), r.Root, name)
		if err != nil || !found {
			t.Fatalf("%s: %+v, %v, %v", name, got, found, err)
		}
		pt, err := ReadPushTarget(t.Context(), r.Root, name, "origin")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, pt.Branch) {
			t.Errorf("%s: ReadLocalBranch = %+v, the branch of the push target = %+v", name, got, pt.Branch)
		}
		if got.Kind != RefBranch || got.Full != "refs/heads/"+name || got.Name != name || !isHash(got.Commit) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	main, _, _ := ReadLocalBranch(t.Context(), r.Root, "main")
	if main.UpstreamFull != "refs/remotes/origin/main" || main.UpstreamRemote != "origin" || main.UpstreamRef != "refs/heads/main" || !main.Current {
		t.Errorf("main reads no upstream: %+v", main)
	}

	// a branch that is not there, and what only looks like one: `for-each-ref refs/heads/deep` lists deep/only
	for _, name := range []string{"gone", "deep", "fea", "ma*", "feat*", "main/x"} {
		if got, found, err := ReadLocalBranch(t.Context(), r.Root, name); found || got.Full != "" || (err != nil && !errors.Is(err, ErrInvalidRequest)) {
			t.Errorf("%s: %+v, %v, %v", name, got, found, err)
		}
	}
}
