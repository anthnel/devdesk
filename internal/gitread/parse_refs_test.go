package gitread

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

// refRecord is one record of the for-each-ref format: fourteen fields, each ended by a NUL, then
// the line feed for-each-ref adds.
func refRecord(f ...string) string {
	for len(f) < refFields {
		f = append(f, "")
	}
	return strings.Join(f, "\x00") + "\x00\n"
}

func TestParseRefsReadsABranch(t *testing.T) {
	out := refRecord("refs/heads/main", h('a'), "commit", "", "", "refs/remotes/origin/main", "[ahead 2, behind 1]", "*", "", "/repo", "origin") +
		refRecord("refs/heads/feature", h('b'), "commit", "", "", "refs/remotes/origin/feature", "", " ", "", "/elsewhere", "origin") +
		refRecord("refs/heads/lone", h('c'), "commit", "", "", "", "", " ", "", "") +
		refRecord("refs/heads/orphaned", h('d'), "commit", "", "", "refs/remotes/origin/gone", "[gone]", " ", "", "", "up/stream")
	refs, total, skipped, err := parseRefs(out, RefBranch, 100, false)
	if err != nil || total != 4 || skipped != 0 || len(refs) != 4 {
		t.Fatalf("total=%d skipped=%d refs=%d err=%v", total, skipped, len(refs), err)
	}
	main := refs[0]
	if main.Name != "main" || main.Full != "refs/heads/main" || main.Kind != RefBranch || main.Commit != h('a') || main.Target != h('a') ||
		!main.Current || main.Worktree != "" || main.Upstream != "origin/main" || main.UpstreamRemote != "origin" || main.Track != (Track{Ahead: 2, Behind: 1}) {
		t.Errorf("main: %+v", main)
	}
	if f := refs[1]; f.Current || f.Worktree != "/elsewhere" || f.Upstream != "origin/feature" || f.Track != (Track{}) {
		t.Errorf("feature checked out elsewhere, in sync: %+v", f)
	}
	if l := refs[2]; l.Upstream != "" || l.UpstreamRemote != "" || l.Track != (Track{}) {
		t.Errorf("no upstream: %+v", l)
	}
	if main.UpstreamFull != "refs/remotes/origin/main" || main.UpstreamRef != "" || main.PushRemote != "" || main.Subject != "" {
		t.Errorf("main, the new fields: %+v", main)
	}
	if g := refs[3]; !g.Track.Gone || g.Upstream != "origin/gone" || g.UpstreamRemote != "up/stream" {
		t.Errorf("gone upstream: %+v", g)
	}
}

func TestParseRefsReadsTracksOfEveryShape(t *testing.T) {
	for in, want := range map[string]Track{
		"":                    {},
		"[ahead 3]":           {Ahead: 3},
		"[behind 4]":          {Behind: 4},
		"[ahead 3, behind 4]": {Ahead: 3, Behind: 4},
		"[gone]":              {Gone: true},
		"[ahead x]":           {},
		"[ahead -1]":          {},
		"ahead 3":             {},
	} {
		if got := parseTrack(in); got != want {
			t.Errorf("parseTrack(%q) = %+v, want %+v", in, got, want)
		}
	}
}

func TestParseRefsPeelsAnAnnotatedTag(t *testing.T) {
	out := refRecord("refs/tags/v1", h('a'), "tag", h('b'), "commit") +
		refRecord("refs/tags/light", h('c'), "commit") +
		refRecord("refs/tags/of-tree", h('d'), "tag", h('e'), "tree") +
		refRecord("refs/tags/blob", h('f'), "blob") +
		refRecord("refs/tags/of-tag", h('1'), "tag", h('2'), "tag")
	refs, _, _, err := parseRefs(out, RefTag, 100, false)
	if err != nil || len(refs) != 5 {
		t.Fatalf("%v %d", err, len(refs))
	}
	if r := refs[0]; !r.Annotated || r.Target != h('a') || r.Commit != h('b') {
		t.Errorf("annotated: %+v", r)
	}
	if r := refs[1]; r.Annotated || r.Commit != h('c') {
		t.Errorf("lightweight: %+v", r)
	}
	for _, i := range []int{2, 3, 4} {
		if refs[i].Commit != "" {
			t.Errorf("%s ends at no commit: %+v", refs[i].Name, refs[i])
		}
	}
}

func TestParseRefsKeepsTheNameAsGitPrintedIt(t *testing.T) {
	names := []string{"-p", "--output=/tmp/x", "unié", "esc\x1b[2J", "bad\xffutf8", ":(top)x", "a/b/c", "bidi\u202e"}
	var out string
	for _, n := range names {
		out += refRecord("refs/heads/"+n, h('a'), "commit")
	}
	refs, _, skipped, err := parseRefs(out, RefBranch, 100, false)
	if err != nil || skipped != 0 || len(refs) != len(names) {
		t.Fatalf("%v %d %d", err, skipped, len(refs))
	}
	for i, n := range names {
		if refs[i].Name != n {
			t.Errorf("name %d = %q, want %q", i, refs[i].Name, n)
		}
	}
}

func TestParseRefsKeepsTheCapAndCountsTheRest(t *testing.T) {
	var out string
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		out += refRecord("refs/heads/"+n, h('a'), "commit")
	}
	refs, total, _, err := parseRefs(out, RefBranch, 2, false)
	if err != nil || len(refs) != 2 || total != 5 || refs[1].Name != "b" {
		t.Errorf("refs=%d total=%d err=%v", len(refs), total, err)
	}
}

func TestParseRefsSkipsAReferenceOfAnotherNamespaceOrABadRecord(t *testing.T) {
	out := refRecord("refs/tags/t", h('a'), "commit") + // not a branch
		refRecord("refs/heads/", h('a'), "commit") + // no name
		refRecord("refs/heads/ok", h('a'), "commit") +
		refRecord("refs/heads/nohash", "zz", "commit") +
		refRecord("HEAD", h('a'), "commit")
	refs, total, skipped, err := parseRefs(out, RefBranch, 100, false)
	if err != nil || len(refs) != 1 || total != 1 || skipped != 4 || refs[0].Name != "ok" {
		t.Errorf("refs=%v total=%d skipped=%d err=%v", refs, total, skipped, err)
	}
}

func TestParseRefsRefusesAnOutputThatIsNotTheFormat(t *testing.T) {
	for name, out := range map[string]string{
		"a record short of a field": "refs/heads/a\x00" + h('a') + "\x00commit\x00\n",
		"text after the last NUL":   refRecord("refs/heads/a", h('a'), "commit") + "stray",
	} {
		refs, _, _, err := parseRefs(out, RefBranch, 10, false)
		if !errors.Is(err, ErrUnexpectedOutput) || refs != nil {
			t.Errorf("%s: %v %v", name, refs, err)
		}
	}
}

func TestParseRefsDropsTheRecordACutLeftHalfWritten(t *testing.T) {
	whole := refRecord("refs/heads/a", h('a'), "commit") + refRecord("refs/heads/b", h('b'), "commit")
	third := refRecord("refs/heads/c", h('c'), "commit")
	for n := 0; n < len(third)-1; n++ {
		refs, total, _, err := parseRefs(whole+third[:n], RefBranch, 100, true)
		if err != nil || len(refs) != 2 || total != 2 {
			t.Fatalf("cut at %d: %d refs, total %d, err %v", n, len(refs), total, err)
		}
	}
}

func TestByCommitGroupsTheLabelsOfACommit(t *testing.T) {
	l := RefList{
		Branches: []Ref{{Kind: RefBranch, Name: "main", Commit: h('a')}, {Kind: RefBranch, Name: "dev", Commit: h('b')}},
		Remotes:  []Ref{{Kind: RefRemote, Name: "origin/main", Commit: h('a')}},
		Tags:     []Ref{{Kind: RefTag, Name: "v1", Commit: h('a')}, {Kind: RefTag, Name: "blob"}},
	}
	got := l.ByCommit()
	if names(got[h('a')]) != "main origin/main v1" || names(got[h('b')]) != "dev" || len(got) != 2 {
		t.Errorf("%v", got)
	}
}

func names(refs []Ref) string {
	var out []string
	for _, r := range refs {
		out = append(out, r.Name)
	}
	return strings.Join(out, " ")
}

func FuzzParseRefs(f *testing.F) {
	f.Add(refRecord("refs/heads/a", h('a'), "commit", "", "", "refs/remotes/o/a", "[ahead 1]", "*", "", "/p", "o"), 1, false)
	f.Add(refRecord("refs/tags/a", h('a'), "tag", h('b'), "commit")+"refs/tags/b\x00", 5, true)
	f.Fuzz(func(t *testing.T, out string, keep int, truncated bool) {
		if keep < 0 || keep > 20 {
			keep = 3
		}
		for _, kind := range []RefKind{RefBranch, RefRemote, RefTag} {
			refs, total, skipped, err := parseRefs(out, kind, keep, truncated)
			if err != nil {
				if !errors.Is(err, ErrUnexpectedOutput) || refs != nil {
					t.Fatalf("%v %v", refs, err)
				}
				continue
			}
			if len(refs) > keep || total < len(refs) || skipped < 0 {
				t.Fatalf("refs=%d keep=%d total=%d", len(refs), keep, total)
			}
			for _, r := range refs {
				if r.Name == "" || r.Full == "" || !isHash(r.Target) {
					t.Fatalf("bad ref %+v", r)
				}
			}
		}
	})
}

// Where a push of a branch goes and what its tip says: the reference the upstream names on the remote,
// the whole name of the upstream, the remote a plain push would use and the subject, raw and bounded.
func TestParseRefsReadsWhereAPushGoesAndTheSubject(t *testing.T) {
	long := strings.Repeat("é", MaxSubjectBytes) // two bytes each: the cut falls inside one
	out := refRecord("refs/heads/main", h('a'), "commit", "", "", "refs/remotes/origin/main", "[ahead 2]", "*", "", "", "origin",
		"refs/heads/trunk", "fork", "Fix the \x1b[31mthing") +
		refRecord("refs/heads/long", h('b'), "commit", "", "", "", "", " ", "", "", "", "", "", long) +
		refRecord("refs/remotes/origin/main", h('c'), "commit", "", "", "", "", "", "", "", "", "", "", "a remote branch")
	refs, _, _, err := parseRefs(out, RefBranch, 100, false)
	if err != nil || len(refs) != 2 {
		t.Fatalf("%v %d", err, len(refs))
	}
	m := refs[0]
	if m.UpstreamFull != "refs/remotes/origin/main" || m.UpstreamRef != "refs/heads/trunk" || m.PushRemote != "fork" || m.Subject != "Fix the \x1b[31mthing" {
		t.Errorf("main: %+v", m)
	}
	if got := refs[1].Subject; len(got) > MaxSubjectBytes || !utf8.ValidString(got) || got == "" {
		t.Errorf("a long subject is cut at a character: %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
}
