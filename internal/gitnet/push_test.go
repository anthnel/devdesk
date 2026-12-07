package gitnet

import (
	"strings"
	"testing"
	"unicode/utf8"
)

const (
	src = "refs/heads/main"
	dst = "refs/heads/main"
)

// measuredPush is what `git push --porcelain` printed, as it printed it, for each outcome the view reads.
// Added only after it was observed: git 2.47.3, LC_ALL=C, a bare repository on the same machine as the
// remote, run on 2026-12-07 (the remote-side hook text is the one a pre-receive hook that exits 1 gives).
// The order is git's: the `To` line, one line per reference, `Done`.
var measuredPush = []struct {
	name   string
	stdout string
	want   PushLine
}{
	{"a fast-forward", "To /srv/r.git\n \trefs/heads/main:refs/heads/main\t2f581c7..647e67b\nDone\n", PushLine{Result: PushSent}},
	{"a new branch", "To /srv/r.git\n*\trefs/heads/main:refs/heads/main\t[new branch]\nDone\n", PushLine{Result: PushSent}},
	{"already up to date", "To /srv/r.git\n=\trefs/heads/main:refs/heads/main\t[up to date]\nDone\n", PushLine{Result: PushUpToDate}},
	{"the remote has work the branch lacks (never fetched)", "To /srv/r.git\n!\trefs/heads/main:refs/heads/main\t[rejected] (fetch first)\nDone\n", PushLine{Result: PushBehind}},
	{"the remote has work the branch lacks (fetched)", "To /srv/r.git\n!\trefs/heads/main:refs/heads/main\t[rejected] (non-fast-forward)\nDone\n", PushLine{Result: PushBehind}},
	{"a hook of the server declined", "To /srv/r.git\n!\trefs/heads/main:refs/heads/main\t[remote rejected] (pre-receive hook declined)\nDone\n",
		PushLine{Result: PushRemoteRefused, Reason: "pre-receive hook declined"}},
	{"quiet: nothing but Done", "Done\n", PushLine{Result: PushNoLine}},
	{"a failure before any line", "", PushLine{Result: PushNoLine}},
}

func TestParsePushReadsWhatGitPrinted(t *testing.T) {
	for _, tc := range measuredPush {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParsePush(tc.stdout, src, dst); got != tc.want {
				t.Errorf("ParsePush = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// What a push of this kind never asks for, or any other line, is an anomaly: a forced update, a
// deletion, another reference, two lines, a line that is not of the porcelain shape.
func TestParsePushReadsWhatItDidNotAskForAsUnexpected(t *testing.T) {
	line := func(flag, refs, summary string) string {
		return "To x\n" + flag + "\t" + refs + "\t" + summary + "\nDone\n"
	}
	for name, out := range map[string]string{
		"a forced update":     line("+", "refs/heads/main:refs/heads/main", "a...b (forced update)"),
		"a deletion":          line("-", ":refs/heads/main", "[deleted]"),
		"another reference":   line(" ", "refs/heads/other:refs/heads/other", "a..b"),
		"a tag":               line("*", "refs/tags/v1:refs/tags/v1", "[new tag]"),
		"two lines":           "To x\n \trefs/heads/main:refs/heads/main\ta..b\n \trefs/heads/main:refs/heads/main\ta..b\nDone\n",
		"no tab":              "To x\n refs/heads/main:refs/heads/main a..b\nDone\n",
		"an unknown flag":     line("?", "refs/heads/main:refs/heads/main", "x"),
		"a flag of two bytes": line("!!", "refs/heads/main:refs/heads/main", "x"),
		"a prefix of ours":    line(" ", "refs/heads/main:refs/heads/main2", "a..b"),
	} {
		if got := ParsePush(out, src, dst); got.Result != PushUnexpected {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// The reason of a server is text someone else wrote: escape sequences and invisible characters are
// dropped, the credentials of a URL masked, and it is bounded.
func TestTheReasonOfAServerIsCleanedAndBounded(t *testing.T) {
	hostile := "\x1b]0;pwned\x07see https://user:C4NARY_SECRET@h/x \u202eevil\u200b" + strings.Repeat("é", MaxPushReason)
	got := ParsePush("To x\n!\trefs/heads/main:refs/heads/main\t[remote rejected] ("+hostile+")\nDone\n", src, dst)
	if got.Result != PushRemoteRefused {
		t.Fatalf("%+v", got)
	}
	r := got.Reason
	if strings.Contains(r, "C4NARY_SECRET") || strings.ContainsAny(r, "\x1b\x07\u202e\u200b") || len(r) > MaxPushReason || !utf8.ValidString(r) {
		t.Errorf("reason = %q", r)
	}
}

// A failure of the server and a rejection of git's own are told apart from a rejection for work the
// branch lacks, and none of them says a thing was sent.
func TestOtherRejectionsAreNotTheOneForWorkTheBranchLacks(t *testing.T) {
	line := func(summary string) string {
		return "To x\n!\trefs/heads/main:refs/heads/main\t" + summary + "\nDone\n"
	}
	for summary, want := range map[string]PushResult{
		"[rejected] (stale info)":           PushRejected,
		"[rejected] (already exists)":       PushRejected,
		"[rejected]":                        PushRejected,
		"[remote failure] (unpacker error)": PushRemoteFailure,
		"[remote failure]":                  PushRemoteFailure,
		"[remote rejected]":                 PushRemoteRefused,
		"something else":                    PushRejected,
	} {
		if got := ParsePush(line(summary), src, dst).Result; got != want {
			t.Errorf("%q: %v, want %v", summary, got, want)
		}
	}
}

func FuzzParsePush(f *testing.F) {
	for _, tc := range measuredPush {
		f.Add(tc.stdout)
	}
	f.Add("To x\n!\trefs/heads/main:refs/heads/main\t[remote rejected] (https://u:C4NARY_SECRET@h/\x1b[2K)\n")
	f.Fuzz(func(t *testing.T, out string) {
		got := ParsePush(out, src, dst)
		if got.Result > PushUnexpected {
			t.Fatalf("result %d", got.Result)
		}
		if got.Reason != "" && got.Result != PushRemoteRefused {
			t.Fatalf("a reason on %d", got.Result)
		}
		if len(got.Reason) > MaxPushReason || !utf8.ValidString(got.Reason) || strings.ContainsAny(got.Reason, "\x1b\x00\n\r") {
			t.Fatalf("reason %q", got.Reason)
		}
		if canaryInUserinfo.MatchString(got.Reason) {
			t.Fatalf("a credential survived: %q", got.Reason)
		}
	})
}
