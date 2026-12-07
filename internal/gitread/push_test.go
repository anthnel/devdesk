package gitread

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func TestClassifyPushURL(t *testing.T) {
	for url, want := range map[string]PushURLKind{
		"https://example.com/x.git":    PushURLNetwork,
		"HTTP://example.com/x.git":     PushURLNetwork,
		"ssh://git@example.com/x.git":  PushURLNetwork,
		"git://example.com/x.git":      PushURLNetwork,
		"git@example.com:x/y.git":      PushURLNetwork,
		"example.com:x.git":            PushURLNetwork,
		"/srv/git/x.git":               PushURLLocal,
		"./x.git":                      PushURLLocal,
		"../x.git":                     PushURLLocal,
		"~/x.git":                      PushURLLocal,
		"x.git":                        PushURLLocal,
		"file:///srv/x.git":            PushURLLocal,
		"FILE:///srv/x.git":            PushURLLocal,
		"file:/srv/x.git":              PushURLLocal,
		`C:\repos\x.git`:               PushURLLocal,
		"c:/repos/x.git":               PushURLLocal,
		`\\server\share\x.git`:         PushURLLocal,
		"./host:x.git":                 PushURLLocal,
		"ext::sh -c 'touch /tmp/x' %S": PushURLOther,
		"transport::address":           PushURLOther,
		"ftp://example.com/x.git":      PushURLOther,
		"gopher://example.com/x":       PushURLOther,
		"":                             PushURLUnknown,
		"  ":                           PushURLUnknown,
		"https://example.com/\nx":      PushURLUnknown,
	} {
		if got := ClassifyPushURL(url); got != want {
			t.Errorf("ClassifyPushURL(%q) = %d, want %d", url, got, want)
		}
	}
}

func FuzzClassifyPushURL(f *testing.F) {
	for _, s := range []string{"https://h/x", "/x", "file:///x", "ext::x", "a:b", "C:\\x", "", "::"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		got := ClassifyPushURL(raw)
		lower := strings.ToLower(strings.TrimSpace(raw))
		if strings.HasPrefix(lower, "file:") && got != PushURLLocal && got != PushURLUnknown {
			t.Fatalf("%q read as %d", raw, got)
		}
		if got == PushURLNetwork && (strings.Contains(raw, "::") || strings.HasPrefix(lower, "file:")) {
			t.Fatalf("%q read as a network address", raw)
		}
	})
}

func TestReadPushTargetSaysWhatTheRemoteIsAndWhetherTheBranchIsThere(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	got, err := ReadPushTarget(t.Context(), r.Root, "main", "origin")
	if err != nil {
		t.Fatal(err)
	}
	if got.Branch.Full != "refs/heads/main" || got.Branch.UpstreamRef != "refs/heads/main" || !got.Configured || got.URL != PushURLLocal || got.Mirror {
		t.Errorf("origin: %+v", got)
	}

	// the address a push goes to is the rewritten one: pushInsteadOf and pushurl move it
	rawGit(t, r, "config", "url.https://example.invalid/.pushInsteadOf", r.Remotes["origin"].Root)
	got, err = ReadPushTarget(t.Context(), r.Root, "main", "origin")
	if err != nil || got.URL != PushURLNetwork {
		t.Errorf("a push rewritten to https: %+v, %v", got, err)
	}
	rawGit(t, r, "config", "--unset", "url.https://example.invalid/.pushInsteadOf")
	rawGit(t, r, "config", "remote.origin.pushurl", "ext::sh -c x")
	if got, _ = ReadPushTarget(t.Context(), r.Root, "main", "origin"); got.URL != PushURLOther {
		t.Errorf("a pushurl that is a helper: %+v", got)
	}

	rawGit(t, r, "config", "remote.second.mirror", "true")
	if got, _ = ReadPushTarget(t.Context(), r.Root, "main", "second"); !got.Mirror || !got.Configured {
		t.Errorf("a mirror: %+v", got)
	}

	// git pushes to every address of a remote: a first address on another machine says nothing of the second
	rawGit(t, r, "config", "--unset-all", "remote.origin.pushurl")
	rawGit(t, r, "config", "--add", "remote.origin.pushurl", "https://example.invalid/a.git")
	if got, _ = ReadPushTarget(t.Context(), r.Root, "main", "origin"); got.Addresses != 1 || got.URL != PushURLNetwork {
		t.Errorf("one address on another machine: %+v", got)
	}
	rawGit(t, r, "config", "--add", "remote.origin.pushurl", r.Remotes["origin"].Root)
	if got, _ = ReadPushTarget(t.Context(), r.Root, "main", "origin"); got.Addresses != 2 || got.URL != PushURLLocal {
		t.Errorf("a second address that is a folder of this machine: %+v", got)
	}
	rawGit(t, r, "config", "--unset-all", "remote.origin.pushurl")
	rawGit(t, r, "config", "--add", "remote.origin.url", "https://example.invalid/b.git")
	if got, _ = ReadPushTarget(t.Context(), r.Root, "main", "origin"); got.Addresses != 2 {
		t.Errorf("two urls and no pushurl: %+v", got)
	}

	got, err = ReadPushTarget(t.Context(), r.Root, "main", "nowhere")
	if err != nil || got.Configured || got.Branch.Full != "refs/heads/main" {
		t.Errorf("a remote that is not configured: %+v, %v", got, err)
	}
	got, err = ReadPushTarget(t.Context(), r.Root, "gone", "origin")
	if err != nil || got.Branch.Full != "" {
		t.Errorf("a branch that is not there: %+v, %v", got, err)
	}
}

// On Windows a drive letter and a colon is a path whatever follows (`C:dir` is relative to the drive), and
// elsewhere it is the scp-like address of a host with a one-letter name.
func TestClassifyPushURLReadsADriveOnWindows(t *testing.T) {
	old := pushGOOS
	t.Cleanup(func() { pushGOOS = old })
	for goos, want := range map[string]PushURLKind{"windows": PushURLLocal, "linux": PushURLNetwork} {
		pushGOOS = goos
		if got := ClassifyPushURL("C:foo"); got != want {
			t.Errorf("%s: C:foo is %d, want %d", goos, got, want)
		}
		if got := ClassifyPushURL(`C:\foo`); got != PushURLLocal {
			t.Errorf("%s: C:\\foo is %d", goos, got)
		}
	}
}
