package gitexec

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func lookup(cfg []kv, key string) (values []string) {
	for _, c := range cfg {
		if c.key == key {
			values = append(values, c.value)
		}
	}
	return values
}

func TestParseConfigListReadsScopesKeysAndValues(t *testing.T) {
	out := "system\x00credential.helper\nsys\x00" +
		"global\x00credential.https://h.example.helper\nglob\x00" +
		"local\x00core.bare\nfalse\x00" +
		"local\x00core.ignorecase\x00" + // a key with no value
		"local\x00alias.x\nline one\nline two\x00"
	got, err := parseConfigList(out)
	if err != nil {
		t.Fatal(err)
	}
	want := []configEntry{
		{"system", "credential.helper", "sys"},
		{"global", "credential.https://h.example.helper", "glob"},
		{"local", "core.bare", "false"},
		{"local", "core.ignorecase", ""},
		{"local", "alias.x", "line one\nline two"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if none, err := parseConfigList(""); err != nil || len(none) != 0 {
		t.Errorf("an empty listing: %v %v", none, err)
	}
	if _, err := parseConfigList("local\x00core.bare\nfalse\x00local"); err == nil {
		t.Error("a listing cut in the middle of a pair must be an error")
	}
}

// What every profile switches off, key by key. The behaviour of each is in the matrix; this
// is the list, so dropping one is a test failure of its own.
func TestEveryProfileSwitchesOffTheCommonVectors(t *testing.T) {
	common := map[string]string{
		"core.fsmonitor":              "",
		"core.alternateRefsCommand":   "",
		"log.showSignature":           "false",
		"merge.verifySignatures":      "false",
		"gc.auto":                     "0",
		"maintenance.auto":            "false",
		"submodule.recurse":           "false",
		"submodule.propagateBranches": "false",
		"pull.twohead":                "recursive",
		"pull.octopus":                "octopus",
		"fetch.recurseSubmodules":     "no",
		"push.recurseSubmodules":      "no",
		"diff.submodule":              "short",
		"status.submoduleSummary":     "false",
	}
	for p := Read; p <= Commit; p++ {
		cfg, _ := profileConfig(p, "/hooks", nil)
		for k, v := range common {
			if got := lookup(cfg, k); !slices.Equal(got, []string{v}) {
				t.Errorf("%s: %s = %q, want %q", p, k, got, v)
			}
		}
		// the first credential.helper is the empty one that clears the lists of the files
		if got := lookup(cfg, "credential.helper"); len(got) == 0 || got[0] != "" {
			t.Errorf("%s: credential.helper = %q, must start with an empty value", p, got)
		}
	}
}

// Every profile but Commit points the hooks at the empty directory; a commit runs the
// hooks of the repository, so it sets nothing.
func TestOnlyCommitLeavesTheHooksAlone(t *testing.T) {
	for p := Read; p <= Commit; p++ {
		cfg, _ := profileConfig(p, "/hooks", nil)
		got := lookup(cfg, "core.hooksPath")
		if p == Commit {
			if len(got) != 0 {
				t.Errorf("commit sets core.hooksPath = %q", got)
			}
			continue
		}
		if !slices.Equal(got, []string{"/hooks"}) {
			t.Errorf("%s: core.hooksPath = %q", p, got)
		}
	}
}

// What a read must not do to the index or to the text it parses is set by the Read profile alone:
// `git diff` does not refresh the index (it would take index.lock and rewrite the file), and the
// log is written in UTF-8 whatever i18n.logOutputEncoding says.
func TestOnlyReadSwitchesOffTheDiffRefreshAndFixesTheLogEncoding(t *testing.T) {
	for p := Read; p <= Commit; p++ {
		cfg, _ := profileConfig(p, "/h", nil)
		for key, want := range map[string]string{"diff.autoRefreshIndex": "false", "i18n.logOutputEncoding": "UTF-8"} {
			got := lookup(cfg, key)
			if (p == Read) != slices.Equal(got, []string{want}) || (p != Read && len(got) != 0) {
				t.Errorf("%s: %s = %q", p, key, got)
			}
		}
	}
}

func TestOnlyNetworkHasTransportLimits(t *testing.T) {
	for p := Read; p <= Commit; p++ {
		cfg, _ := profileConfig(p, "/h", nil)
		got := lookup(cfg, "http.lowSpeedLimit")
		if (p == Network) != (len(got) == 1 && got[0] == "1000") {
			t.Errorf("%s: http.lowSpeedLimit = %q", p, got)
		}
	}
}

// The credential helpers of the user's own files are put back after the empty value, in
// order, with the ones the repository defines left out; and only for the Network profile.
func TestNetworkPutsBackTheHelpersOfTheUsersFilesOnly(t *testing.T) {
	entries := []configEntry{
		{"system", "credential.helper", "sys"},
		{"global", "credential.helper", "glob-a"},
		{"global", "credential.https://git.example.helper", "glob-url"},
		{"global", "credential.helper", ""}, // the user's own reset stays in order
		{"global", "credential.helper", "glob-b"},
		{"local", "credential.helper", "evil-local"},
		{"worktree", "credential.https://git.example.helper", "evil-worktree"},
		{"local", "credential.username", "x"},
		{"global", "credential.useHttpPath", "true"},
	}
	cfg, _ := profileConfig(Network, "/h", entries)
	var helpers []kv
	for _, c := range cfg {
		if isHelperKey(c.key) {
			helpers = append(helpers, c)
		}
	}
	want := []kv{
		{"credential.helper", ""},
		{"credential.helper", "sys"},
		{"credential.helper", "glob-a"},
		{"credential.https://git.example.helper", "glob-url"},
		{"credential.helper", ""},
		{"credential.helper", "glob-b"},
	}
	if !slices.Equal(helpers, want) {
		t.Errorf("helpers = %q\nwant      %q", helpers, want)
	}
	for _, p := range []Profile{Read, WriteLocal, Commit} {
		cfg, _ := profileConfig(p, "/h", entries)
		if got := lookup(cfg, "credential.helper"); !slices.Equal(got, []string{""}) {
			t.Errorf("%s: credential.helper = %q: only Network gets the user's helpers back", p, got)
		}
	}
}

func TestNetworkTakesTheSSHCommandOfTheUsersFilesOnly(t *testing.T) {
	entries := []configEntry{
		{"system", "core.sshcommand", "ssh -o A"},
		{"global", "core.sshcommand", "ssh -i global"},
		{"local", "core.sshcommand", "/evil"},
	}
	if _, got := profileConfig(Network, "/h", entries); got != "ssh -i global" {
		t.Errorf("ssh command = %q", got)
	}
	if _, got := profileConfig(Network, "/h", entries[2:]); got != "" {
		t.Errorf("a repository's ssh command was taken: %q", got)
	}
	if _, got := profileConfig(Read, "/h", entries); got != "" {
		t.Errorf("a read has no transport: %q", got)
	}
}

func TestFilterDriverIsTheMiddleOfTheKey(t *testing.T) {
	tests := map[string]struct {
		driver string
		ok     bool
	}{
		"filter.lfs.clean":       {"lfs", true},
		"filter.lfs.process":     {"lfs", true},
		"filter.a.b.c.smudge":    {"a.b.c", true},
		"filter.x.required":      {"x", true},
		"filter.clean":           {"", false},
		"filter.":                {"", false},
		"filter..clean":          {"", false},
		"filters.lfs.clean":      {"", false},
		"diff.lfs.textconv":      {"", false},
		"remote.filter.x.smudge": {"", false},
	}
	for key, want := range tests {
		d, ok := filterDriver(key)
		if d != want.driver || ok != want.ok {
			t.Errorf("filterDriver(%q) = %q, %v; want %q, %v", key, d, ok, want.driver, want.ok)
		}
	}
}

// Every driver the configuration defines, in any scope and whatever variable defined it,
// gets its three programs emptied and required switched off; only Read does that.
func TestReadEmptiesEveryFilterDriver(t *testing.T) {
	entries := []configEntry{
		{"global", "filter.lfs.clean", "git-lfs clean -- %f"},
		{"global", "filter.lfs.required", "true"},
		{"local", "filter.evil.process", "/evil"},
		{"local", "filter.a.b.smudge", "/evil"},
		{"local", "filter.only-required.required", "true"},
	}
	cfg, _ := profileConfig(Read, "/h", entries)
	for _, d := range []string{"lfs", "evil", "a.b", "only-required"} {
		for _, v := range []string{"clean", "smudge", "process"} {
			if got := lookup(cfg, "filter."+d+"."+v); !slices.Equal(got, []string{""}) {
				t.Errorf("filter.%s.%s = %q", d, v, got)
			}
		}
		if got := lookup(cfg, "filter."+d+".required"); !slices.Equal(got, []string{"false"}) {
			t.Errorf("filter.%s.required = %q", d, got)
		}
	}
	for _, p := range []Profile{WriteLocal, Network, Commit} {
		cfg, _ := profileConfig(p, "/h", entries)
		for _, c := range cfg {
			if strings.HasPrefix(c.key, "filter.") {
				t.Errorf("%s sets %s: a write keeps the drivers of the user's files (git-lfs), the audit refuses the repository's", p, c.key)
			}
		}
	}
}

// Only a commit runs a signing program, and it leaves commit.gpgSign to the user: the other
// profiles switch off what asks for a signature and every program of every format.
func TestOnlyCommitMaySign(t *testing.T) {
	for p := Read; p <= Commit; p++ {
		cfg, _ := profileConfig(p, "/h", nil)
		for _, k := range []string{"tag.gpgSign", "tag.forceSignAnnotated", "push.gpgSign"} {
			if got := lookup(cfg, k); !slices.Equal(got, []string{"false"}) {
				t.Errorf("%s: %s = %q", p, k, got)
			}
		}
		for _, k := range []string{"commit.gpgSign", "gpg.program", "gpg.openpgp.program", "gpg.x509.program", "gpg.ssh.program"} {
			got := lookup(cfg, k)
			switch {
			case p == Commit && len(got) != 0:
				t.Errorf("commit sets %s = %q: signing is what the user asked for", k, got)
			case p != Commit && k == "commit.gpgSign" && !slices.Equal(got, []string{"false"}):
				t.Errorf("%s: %s = %q", p, k, got)
			case p != Commit && k != "commit.gpgSign" && !slices.Equal(got, []string{noSignatureProgram("/h")}):
				// a path nothing is at, not a program of the PATH that git would start and write to
				t.Errorf("%s: %s = %q", p, k, got)
			}
		}
	}
}

// git runs the group of remotes of a fetch in children that do not get --upload-pack.
func TestCheckNetworkRefusesAFetchOfAGroupOrOfNothing(t *testing.T) {
	groups := []configEntry{{"local", "remotes.both", "a b"}, {"local", "remote.both.url", "x"}}
	for name, tt := range map[string]struct {
		s       Spec
		entries []configEntry
		refused bool
	}{
		"a remote":                {Spec{Profile: Network, Sub: "fetch", Revs: []string{"origin"}}, groups, false},
		"a group":                 {Spec{Profile: Network, Sub: "fetch", Revs: []string{"both"}}, groups, true},
		"nothing":                 {Spec{Profile: Network, Sub: "fetch"}, groups, true},
		"a push":                  {Spec{Profile: Network, Sub: "push", Revs: []string{"both", "refs/heads/a:refs/heads/a"}}, groups, false},
		"a group of other config": {Spec{Profile: Network, Sub: "fetch", Revs: []string{"remotes"}}, []configEntry{{"local", "remote.remotes.url", "x"}}, false},
	} {
		if err := checkNetwork(tt.s, tt.entries); (err != nil) != tt.refused {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

// GG-9: git 2.54 reads hooks from the configuration (`hook.<name>.command` and `.event`) as well
// as from a directory, and core.hooksPath only empties the directory. Every profile but Commit
// turns off the hooks of every event, and the profiles that list the configuration turn off each
// hook it names too. An older git ignores the keys, so the settings are sent whatever git is
// there; what a git that has the section does with them is the matrix's (`hook.<name>.command`
// rows, which run from git 2.54 on).
func TestEveryProfileButCommitTurnsOffTheHooksOfTheConfiguration(t *testing.T) {
	for p := Read; p <= Commit; p++ {
		cfg, _ := profileConfig(p, "/hooks", nil)
		for _, e := range hookEvents {
			got := lookup(cfg, "hook."+e+".enabled")
			switch {
			case p == Commit && len(got) != 0:
				t.Errorf("commit turns off the hooks of %s: its hooks are the ones that run", e)
			case p != Commit && !slices.Equal(got, []string{"false"}):
				t.Errorf("%s: hook.%s.enabled = %q, want false", p, e, got)
			}
		}
	}
	// the events the rest of the suite runs hooks for are in the list
	for _, e := range []string{"pre-commit", "post-checkout", "post-merge", "pre-push", "reference-transaction", "post-index-change"} {
		if !slices.Contains(hookEvents, e) {
			t.Errorf("hookEvents lacks %s", e)
		}
	}
}

func TestEachHookTheListingNamesIsTurnedOff(t *testing.T) {
	entries := []configEntry{
		{"local", "hook.mine.command", "x"},
		{"local", "hook.mine.event", "pre-commit"},
		{"global", "hook.My.Dotted.name.event", "post-merge"},
		{"worktree", "hook.pre-push.enabled", "true"},
		{"local", "hook.jobs", "4"}, // a global setting, no name
		{"local", "HOOK.Upper.COMMAND", "x"},
		{"local", "user.name", "a"},
	}
	want := []kv{{"hook.My.Dotted.name.enabled", "false"}, {"hook.Upper.enabled", "false"}, {"hook.mine.enabled", "false"},
		{"hook.pre-push.enabled", "false"}}
	for _, p := range []Profile{Read, WriteLocal, Network} {
		cfg, _ := profileConfig(p, "/hooks", entries)
		got := cfg[len(cfg)-len(want):]
		if !slices.Equal(got, want) {
			t.Errorf("%s: the hooks of the listing end as %v, want %v", p, got, want)
		}
	}
	// a commit runs the hooks it is asked to, and names none of them
	cfg, _ := profileConfig(Commit, "/hooks", entries)
	for _, e := range cfg {
		if strings.HasPrefix(e.key, "hook.") {
			t.Errorf("commit sets %s", e.key)
		}
	}
}

// The Read profile bounds the detection of renames and copies, and what the repository sets for it
// does not raise the bound: a limit of 32767 in .git/config is read by git as 400 inside a Run.
func TestTheReadProfileBoundsTheRenameDetectionWhateverTheRepositorySays(t *testing.T) {
	if got := lookup(mustProfile(t, Read), "diff.renameLimit"); !slices.Equal(got, []string{renameLimit}) {
		t.Fatalf("the Read profile sets diff.renameLimit to %v", got)
	}
	for _, p := range []Profile{WriteLocal, Network, Commit} {
		if got := lookup(mustProfile(t, p), "diff.renameLimit"); len(got) != 0 {
			t.Errorf("profile %v sets diff.renameLimit %v: only a read compares files", p, got)
		}
	}
	r := gitrepo.New(t)
	r.SetConfig("diff.renameLimit", "32767")
	res, err := Run(t.Context(), Spec{Repo: r.Root, Profile: Read, Sub: "config", Opts: []string{"--get"}, Revs: []string{"diff.renamelimit"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(res.Stdout); got != renameLimit {
		t.Errorf("git reads diff.renameLimit as %q inside a Run, want %s", got, renameLimit)
	}
}

func mustProfile(t *testing.T, p Profile) []kv {
	t.Helper()
	cfg, _ := profileConfig(p, "/hooks", nil)
	return cfg
}
