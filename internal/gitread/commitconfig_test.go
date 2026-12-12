package gitread

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-32 (DEVDESK-933, D242): what a commit needs to know before the view opens its field, in ONE command. The
// contract the tests hold, for the code to be written against (`internal/gitread/commitconfig.go`):
//
//	type CommitConfig struct {
//		AuthorName, AuthorEmail, CommitterName, CommitterEmail string // resolved with git's precedence, raw
//		Signs                                                  bool   // effective commit.gpgSign; unreadable counts as true
//	}
//	func (c CommitConfig) IdentitySet() bool                         // the four values hold something besides white space
//	func ReadCommitConfig(ctx context.Context, repo string) (CommitConfig, error)
//	func parseCommitConfig(out string) (CommitConfig, error)         // the output of the one command, pure
//
// The command is `config --get-regexp --show-scope -z` of `^(user|author|committer)\.(name|email)$|^commit\.gpgsign$`
// (Read profile, in noFilterForms: 2 processes). Every scope git reads is counted but `command` (the settings the
// executor writes there say nothing of the user), the last value of a key wins, `author.*` and `committer.*` win over
// `user.*` for their own field, a boolean is read as git reads it (a key with no value is true, a value that is not
// a boolean is true: a refusal that is wrong costs less than a signature nobody asked for), and exit 1 (no key at
// all) is an empty CommitConfig and no error. Environment variables count for nothing (the executor drops them).

const identityKeys = `^(user|author|committer)\.(name|email)$|^commit\.gpgsign$`

// cfgRecord builds one record of `config --get-regexp --show-scope -z`: the scope, a NUL, the key, a line feed and the
// value, a NUL. A key with no value has no line feed.
func cfgRecord(scope, key string, value *string) string {
	if value == nil {
		return scope + "\x00" + key + "\x00"
	}
	return scope + "\x00" + key + "\n" + *value + "\x00"
}

func val(s string) *string { return &s }

func TestParseCommitConfig(t *testing.T) {
	for name, tc := range map[string]struct {
		out  string
		want CommitConfig
	}{
		"nothing": {"", CommitConfig{}},
		"user alone": {cfgRecord("global", "user.name", val("Ada")) + cfgRecord("global", "user.email", val("a@x")),
			CommitConfig{"Ada", "a@x", "Ada", "a@x", false}},
		"the last value wins": {cfgRecord("global", "user.name", val("Old")) + cfgRecord("local", "user.name", val("New")) + cfgRecord("global", "user.email", val("a@x")),
			CommitConfig{"New", "a@x", "New", "a@x", false}},
		"author and committer beat user, each its own field": {
			cfgRecord("global", "user.name", val("U")) + cfgRecord("global", "user.email", val("u@x")) +
				cfgRecord("local", "author.name", val("A")) + cfgRecord("local", "committer.email", val("c@x")),
			CommitConfig{"A", "u@x", "U", "c@x", false}},
		"the command scope says nothing of the user": {
			cfgRecord("global", "user.name", val("U")) + cfgRecord("command", "user.name", val("Evil")) + cfgRecord("command", "author.email", val("evil@x")) +
				cfgRecord("global", "user.email", val("u@x")),
			CommitConfig{"U", "u@x", "U", "u@x", false}},
		"an empty value is the last value": {cfgRecord("global", "user.name", val("U")) + cfgRecord("local", "user.name", val("")) + cfgRecord("global", "user.email", val("u@x")),
			CommitConfig{"", "u@x", "", "u@x", false}},
		"a key with no value is an empty value, not a name": {cfgRecord("global", "user.name", nil) + cfgRecord("global", "user.email", val("u@x")),
			CommitConfig{"", "u@x", "", "u@x", false}},
		"signing, valueless is true":     {cfgRecord("global", "commit.gpgsign", nil), CommitConfig{Signs: true}},
		"signing true":                   {cfgRecord("local", "commit.gpgsign", val("true")), CommitConfig{Signs: true}},
		"signing yes":                    {cfgRecord("local", "commit.gpgsign", val("YES")), CommitConfig{Signs: true}},
		"signing on":                     {cfgRecord("local", "commit.gpgsign", val("on")), CommitConfig{Signs: true}},
		"signing 1":                      {cfgRecord("local", "commit.gpgsign", val("1")), CommitConfig{Signs: true}},
		"signing 2 is a number, so true": {cfgRecord("local", "commit.gpgsign", val("2")), CommitConfig{Signs: true}},
		"signing false":                  {cfgRecord("local", "commit.gpgsign", val("false")), CommitConfig{}},
		"signing no":                     {cfgRecord("local", "commit.gpgsign", val("no")), CommitConfig{}},
		"signing off":                    {cfgRecord("local", "commit.gpgsign", val("off")), CommitConfig{}},
		"signing 0":                      {cfgRecord("local", "commit.gpgsign", val("0")), CommitConfig{}},
		"signing empty is false":         {cfgRecord("local", "commit.gpgsign", val("")), CommitConfig{}},
		"signing that is no boolean is true, the prudent reading": {cfgRecord("local", "commit.gpgsign", val("maybe")), CommitConfig{Signs: true}},
		"the last signing wins":                                   {cfgRecord("global", "commit.gpgsign", val("true")) + cfgRecord("local", "commit.gpgsign", val("false")), CommitConfig{}},
		"signing of the command scope is none":                    {cfgRecord("command", "commit.gpgsign", val("true")), CommitConfig{}},
		"a value that holds a line feed keeps it":                 {cfgRecord("local", "user.name", val("a\nb")), CommitConfig{AuthorName: "a\nb", CommitterName: "a\nb"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseCommitConfig(tc.out)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("parseCommitConfig = %+v, want %+v", got, tc.want)
			}
		})
	}

	// output that is not in the shape is an error with nothing returned (fail closed)
	for name, out := range map[string]string{
		"an odd number of fields":    "global\x00user.name\nU",
		"a record cut in the middle": "global\x00user.name\nU\x00local\x00",
	} {
		if got, err := parseCommitConfig(out); err == nil || got != (CommitConfig{}) {
			t.Errorf("%s: got %+v, %v, want the zero value and an error", name, got, err)
		}
	}
}

func TestIdentitySet(t *testing.T) {
	full := CommitConfig{"A", "a@x", "C", "c@x", false}
	if !full.IdentitySet() {
		t.Error("a full identity is not set")
	}
	for name, c := range map[string]CommitConfig{
		"no author name":     {"", "a@x", "C", "c@x", false},
		"no author e-mail":   {"A", "", "C", "c@x", false},
		"no committer name":  {"A", "a@x", "", "c@x", false},
		"no committer email": {"A", "a@x", "C", "", false},
		// git itself commits with an empty e-mail (`N <>`, measured), but not with a name it reads as empty
		"a name of white space":    {"  ", "a@x", "C", "c@x", false},
		"an e-mail of white space": {"A", "\t", "C", "c@x", false},
	} {
		if c.IdentitySet() {
			t.Errorf("%s: IdentitySet is true", name)
		}
	}
}

// noIdentityOnThisMachine skips a test that needs no identity in the system configuration, which the executor reads
// as git does: a runner that sets one there makes "not set" untestable.
func noIdentityOnThisMachine(t *testing.T, r *gitrepo.Repo) {
	t.Helper()
	env := r.EnvWithout("GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM")
	if res := r.TryWith(env, "config", "--system", "--get-regexp", identityKeys); res.Err == nil && strings.TrimSpace(res.Stdout) != "" {
		t.Skip("the system configuration of this machine sets an identity or commit.gpgSign")
	}
}

func commitConfig(t *testing.T, r *gitrepo.Repo) CommitConfig {
	t.Helper()
	c, err := ReadCommitConfig(t.Context(), r.Root)
	if err != nil {
		t.Fatalf("ReadCommitConfig: %v", err)
	}
	return c
}

func TestReadCommitConfigOfNothingIsEmptyAndNotAnError(t *testing.T) {
	r := gitrepo.New(t)
	userConfig(t, "")
	noIdentityOnThisMachine(t, r)
	if got := commitConfig(t, r); got != (CommitConfig{}) || got.IdentitySet() {
		t.Errorf("ReadCommitConfig = %+v, want the zero value (git exits 1 when no key matches)", got)
	}
}

func TestReadCommitConfigFollowsTheScopesAndTheIncludes(t *testing.T) {
	userConfig(t, "[user]\n\tname = Global Name\n\temail = global@example.invalid\n[commit]\n\tgpgsign\n")
	r := gitrepo.New(t)
	noIdentityOnThisMachine(t, r)

	// global only
	if got, want := commitConfig(t, r), (CommitConfig{"Global Name", "global@example.invalid", "Global Name", "global@example.invalid", true}); got != want {
		t.Fatalf("global: %+v, want %+v", got, want)
	}

	// local beats global, field by field
	r.SetConfig("user.name", "Local Name")
	r.SetConfig("commit.gpgSign", "false")
	if got, want := commitConfig(t, r), (CommitConfig{"Local Name", "global@example.invalid", "Local Name", "global@example.invalid", false}); got != want {
		t.Errorf("local: %+v, want %+v", got, want)
	}

	// a file the local configuration includes
	inc := filepath.Join(t.TempDir(), "included.cfg")
	if err := os.WriteFile(inc, []byte("[user]\n\temail = included@example.invalid\n[committer]\n\tname = Included Committer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.SetConfig("include.path", inc)
	if got, want := commitConfig(t, r), (CommitConfig{"Local Name", "included@example.invalid", "Included Committer", "included@example.invalid", false}); got != want {
		t.Errorf("include.path: %+v, want %+v", got, want)
	}

	// a conditional include
	cond := filepath.Join(t.TempDir(), "conditional.cfg")
	if err := os.WriteFile(cond, []byte("[author]\n\temail = conditional@example.invalid\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.SetConfig("includeIf.gitdir:"+r.GitDir+".path", cond)
	if got := commitConfig(t, r); got.AuthorEmail != "conditional@example.invalid" || got.CommitterEmail != "included@example.invalid" {
		t.Errorf("includeIf: %+v, want the author e-mail of the conditional file and the committer's of the included one", got)
	}
}

func TestReadCommitConfigReadsTheConfigurationOfTheWorkTree(t *testing.T) {
	userConfig(t, "[user]\n\tname = Global\n\temail = g@example.invalid\n")
	r := gitrepo.New(t)
	noIdentityOnThisMachine(t, r)
	r.SetConfig("extensions.worktreeConfig", "true")
	r.Git("config", "--worktree", "user.name", "Worktree Name")
	if got := commitConfig(t, r); got.AuthorName != "Worktree Name" || got.CommitterName != "Worktree Name" {
		t.Errorf("%+v, want the name of the worktree configuration", got)
	}
}

func TestAuthorAndCommitterBeatUser(t *testing.T) {
	userConfig(t, "")
	r := gitrepo.New(t)
	noIdentityOnThisMachine(t, r)
	r.SetConfig("user.name", "U")
	r.SetConfig("user.email", "u@example.invalid")
	r.SetConfig("author.name", "A")
	r.SetConfig("committer.email", "c@example.invalid")
	if got, want := commitConfig(t, r), (CommitConfig{"A", "u@example.invalid", "U", "c@example.invalid", false}); got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
	// the same answer as git's: the raw `var` is the control
	if got := r.Git("var", "GIT_AUTHOR_IDENT"); !strings.HasPrefix(got, "A <u@example.invalid> ") {
		t.Skipf("git itself reads the author as %q: the precedence of this git differs", got)
	}
}

func TestAnEmptyNameIsNotAnIdentity(t *testing.T) {
	userConfig(t, "[user]\n\tname = Global\n\temail = g@example.invalid\n")
	r := gitrepo.New(t)
	noIdentityOnThisMachine(t, r)
	r.SetConfig("user.name", "")
	got := commitConfig(t, r)
	if got.AuthorName != "" || got.IdentitySet() {
		t.Errorf("%+v: an empty user.name later than a full one is the value, and not an identity", got)
	}
}

func TestAnIdentityInTheEnvironmentIsNotOne(t *testing.T) {
	userConfig(t, "")
	for k, val := range map[string]string{"GIT_AUTHOR_NAME": "Env", "GIT_AUTHOR_EMAIL": "env@example.invalid", "GIT_COMMITTER_NAME": "Env",
		"GIT_COMMITTER_EMAIL": "env@example.invalid", "EMAIL": "env@example.invalid"} {
		t.Setenv(k, val)
	}
	r := gitrepo.New(t)
	noIdentityOnThisMachine(t, r)
	if got := commitConfig(t, r); got.IdentitySet() {
		t.Errorf("%+v: the environment is no identity (Q3: configuration only)", got)
	}
}

func TestTheBooleanOfSigningIsReadAsGitReadsIt(t *testing.T) {
	userConfig(t, "")
	for value, want := range map[string]bool{"true": true, "yes": true, "on": true, "1": true, "2": true,
		"false": false, "no": false, "off": false, "0": false, "": false, "maybe": true} {
		t.Run("["+value+"]", func(t *testing.T) {
			r := gitrepo.New(t)
			noIdentityOnThisMachine(t, r)
			r.SetConfig("commit.gpgSign", value)
			if got := commitConfig(t, r).Signs; got != want {
				t.Errorf("Signs = %v for commit.gpgSign = %q, want %v", got, value, want)
			}
		})
	}
	t.Run("no value", func(t *testing.T) {
		r := gitrepo.New(t)
		noIdentityOnThisMachine(t, r)
		cfg := filepath.Join(r.GitDir, "config")
		f, err := os.OpenFile(cfg, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString("[commit]\n\tgpgsign\n"); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if !commitConfig(t, r).Signs {
			t.Error("a key with no value is true for git, so signing is on")
		}
	})
}

func TestReadCommitConfigCostsOneCommandAndTwoProcesses(t *testing.T) {
	userConfig(t, "")
	r := gitrepo.New(t)
	var events []Event
	stop := Observe(func(e Event) { events = append(events, e) })
	defer stop()
	commitConfig(t, r)
	stop()
	var subs []string
	for _, e := range events {
		if e.Done {
			subs = append(subs, e.Sub)
		}
	}
	if !slices.Equal(subs, []string{"config"}) || ProcessCount(events) != 2 {
		t.Errorf("commands %q, %d processes, want [config] and 2: the read is ONE command", subs, ProcessCount(events))
	}
}

// The command is the one the contract says, and a value of the repository never becomes an option.
func TestReadCommitConfigAsksOneClosedQuestion(t *testing.T) {
	userConfig(t, "")
	r := gitrepo.New(t)
	rec := recordSpecs(t)
	commitConfig(t, r)
	all := rec.all()
	if len(all) != 1 {
		t.Fatalf("%d specs: %+v", len(all), all)
	}
	s := all[0]
	if s.Sub != "config" || !slices.Equal(s.Opts, []string{"--get-regexp", "--show-scope", "-z"}) || len(s.Revs) != 1 || s.Revs[0] != identityKeys || len(s.Paths) != 0 {
		t.Errorf("spec = %+v, want config --get-regexp --show-scope -z with the identity and signing keys", s)
	}
}

func FuzzParseCommitConfig(f *testing.F) {
	f.Add(cfgRecord("global", "user.name", val("Ada")) + cfgRecord("local", "commit.gpgsign", nil))
	f.Add(cfgRecord("command", "user.name", val("x")))
	f.Add("global\x00user.name\nA")
	f.Add("a\x00b\x00c\x00")
	f.Add(cfgRecord("local", "author.email", val("\x1b[31m")) + cfgRecord("local", "commit.gpgsign", val("maybe")))
	f.Fuzz(func(t *testing.T, out string) {
		got, err := parseCommitConfig(out)
		if err != nil {
			if got != (CommitConfig{}) {
				t.Fatalf("an error and a value: %+v", got)
			}
			return
		}
		for _, s := range []string{got.AuthorName, got.AuthorEmail, got.CommitterName, got.CommitterEmail} {
			if strings.ContainsRune(s, 0) {
				t.Fatalf("a NUL in %q", s)
			}
			// a value is kept raw, but it is the text of a field and never half a character of the output
			if utf8.ValidString(out) && !utf8.ValidString(s) {
				t.Fatalf("the field %q is not valid UTF-8 for an output that is", s)
			}
		}
		if got.IdentitySet() {
			for _, s := range []string{got.AuthorName, got.AuthorEmail, got.CommitterName, got.CommitterEmail} {
				if strings.TrimSpace(s) == "" {
					t.Fatalf("IdentitySet with the empty field in %+v", got)
				}
			}
		}
	})
}
