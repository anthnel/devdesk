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

// cc builds the identity and the signing boolean of a CommitConfig, the fields of GG-32 (GG-34 added Format and
// LocalProgram, which a test of those names itself).
func cc(authorName, authorEmail, committerName, committerEmail string, signs bool) CommitConfig {
	return CommitConfig{AuthorName: authorName, AuthorEmail: authorEmail, CommitterName: committerName, CommitterEmail: committerEmail, Signs: signs}
}

func TestParseCommitConfig(t *testing.T) {
	for name, tc := range map[string]struct {
		out  string
		want CommitConfig
	}{
		"nothing": {"", CommitConfig{}},
		"user alone": {cfgRecord("global", "user.name", val("Ada")) + cfgRecord("global", "user.email", val("a@x")),
			cc("Ada", "a@x", "Ada", "a@x", false)},
		"the last value wins": {cfgRecord("global", "user.name", val("Old")) + cfgRecord("local", "user.name", val("New")) + cfgRecord("global", "user.email", val("a@x")),
			cc("New", "a@x", "New", "a@x", false)},
		"author and committer beat user, each its own field": {
			cfgRecord("global", "user.name", val("U")) + cfgRecord("global", "user.email", val("u@x")) +
				cfgRecord("local", "author.name", val("A")) + cfgRecord("local", "committer.email", val("c@x")),
			cc("A", "u@x", "U", "c@x", false)},
		"the command scope says nothing of the user": {
			cfgRecord("global", "user.name", val("U")) + cfgRecord("command", "user.name", val("Evil")) + cfgRecord("command", "author.email", val("evil@x")) +
				cfgRecord("global", "user.email", val("u@x")),
			cc("U", "u@x", "U", "u@x", false)},
		"an empty value is the last value": {cfgRecord("global", "user.name", val("U")) + cfgRecord("local", "user.name", val("")) + cfgRecord("global", "user.email", val("u@x")),
			cc("", "u@x", "", "u@x", false)},
		"a key with no value is an empty value, not a name": {cfgRecord("global", "user.name", nil) + cfgRecord("global", "user.email", val("u@x")),
			cc("", "u@x", "", "u@x", false)},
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
	full := cc("A", "a@x", "C", "c@x", false)
	if !full.IdentitySet() {
		t.Error("a full identity is not set")
	}
	for name, c := range map[string]CommitConfig{
		"no author name":     cc("", "a@x", "C", "c@x", false),
		"no author e-mail":   cc("A", "", "C", "c@x", false),
		"no committer name":  cc("A", "a@x", "", "c@x", false),
		"no committer email": cc("A", "a@x", "C", "", false),
		// git itself commits with an empty e-mail (`N <>`, measured), but not with a name it reads as empty
		"a name of white space":    cc("  ", "a@x", "C", "c@x", false),
		"an e-mail of white space": cc("A", "\t", "C", "c@x", false),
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
	if got, want := commitConfig(t, r), (cc("Global Name", "global@example.invalid", "Global Name", "global@example.invalid", true)); got != want {
		t.Fatalf("global: %+v, want %+v", got, want)
	}

	// local beats global, field by field
	r.SetConfig("user.name", "Local Name")
	r.SetConfig("commit.gpgSign", "false")
	if got, want := commitConfig(t, r), (cc("Local Name", "global@example.invalid", "Local Name", "global@example.invalid", false)); got != want {
		t.Errorf("local: %+v, want %+v", got, want)
	}

	// a file the local configuration includes
	inc := filepath.Join(t.TempDir(), "included.cfg")
	if err := os.WriteFile(inc, []byte("[user]\n\temail = included@example.invalid\n[committer]\n\tname = Included Committer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.SetConfig("include.path", inc)
	if got, want := commitConfig(t, r), (cc("Local Name", "included@example.invalid", "Included Committer", "included@example.invalid", false)); got != want {
		t.Errorf("include.path: %+v, want %+v", got, want)
	}

	// a conditional include
	cond := filepath.Join(t.TempDir(), "conditional.cfg")
	if err := os.WriteFile(cond, []byte("[author]\n\temail = conditional@example.invalid\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.SetConfig("includeIf.gitdir:"+gitDirCondition(t, r)+".path", cond)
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
	if got, want := commitConfig(t, r), (cc("A", "u@example.invalid", "U", "c@example.invalid", false)); got != want {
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
	if s.Sub != "config" || !slices.Equal(s.Opts, []string{"--get-regexp", "--show-scope", "-z"}) || len(s.Revs) != 1 || len(s.Paths) != 0 {
		t.Errorf("spec = %+v, want config --get-regexp --show-scope -z with one pattern", s)
	}
	// GG-34: the same command also asks for the format and the signing programs (the keys git lists in lower case),
	// without dropping what GG-32 asked for
	for _, want := range []string{identityKeys, `gpg\.format`, `gpg\.program`, `program`, `defaultkeycommand`} {
		if len(s.Revs) == 1 && !strings.Contains(s.Revs[0], want) {
			t.Errorf("the pattern %q does not hold %q", s.Revs[0], want)
		}
	}
}

// GG-34 (DEVDESK-936, D245): the same ONE command also says which signature format git would use and whether the
// repository's OWN configuration names a program a signature would run. The contract the tests hold:
//
//	type CommitConfig struct {
//		...                                   // what GG-32 had
//		Format       string // the effective gpg.format: "openpgp", "ssh" or "x509"; "" is openpgp (the key is unset or has a value git would refuse)
//		LocalProgram string // the closed shape of the first signing-program key of the `local` or `worktree` scope, "" when none
//	}
//
// The keys that name a program are gpg.program, gpg.<format>.program and gpg.ssh.defaultKeyCommand. LocalProgram is
// never the raw key: the subsection of a key is the repository's own text, so only openpgp, x509 and ssh are kept
// and any other is the shape `gpg.<name>.program`. A program of the system, global or command scope is the user's
// own (criterion 4 of the story allows it) and is no LocalProgram; the command scope says nothing of the user at all.
// Still ONE command and 2 processes.

// signingShapes is the closed set LocalProgram is drawn from.
var signingShapes = []string{"", "gpg.program", "gpg.openpgp.program", "gpg.x509.program", "gpg.ssh.program",
	"gpg.ssh.defaultKeyCommand", "gpg.<name>.program"}

func TestParseCommitConfigSaysTheFormatAndALocalSigningProgram(t *testing.T) {
	for name, tc := range map[string]struct {
		out    string
		format string
		local  string
	}{
		"nothing":                  {"", "", ""},
		"gpg.format ssh":           {cfgRecord("global", "gpg.format", val("ssh")), "ssh", ""},
		"gpg.format x509":          {cfgRecord("local", "gpg.format", val("x509")), "x509", ""},
		"gpg.format openpgp":       {cfgRecord("local", "gpg.format", val("openpgp")), "openpgp", ""},
		"the last gpg.format wins": {cfgRecord("global", "gpg.format", val("ssh")) + cfgRecord("local", "gpg.format", val("openpgp")), "openpgp", ""},
		"gpg.format of the command scope says nothing": {cfgRecord("command", "gpg.format", val("ssh")), "", ""},
		"a gpg.format git would refuse is no format":   {cfgRecord("local", "gpg.format", val("\x1b[31mevil")), "", ""},
		"a gpg.format with no value is no format":      {cfgRecord("local", "gpg.format", nil), "", ""},

		"a local gpg.program":                  {cfgRecord("local", "gpg.program", val("/tmp/x")), "", "gpg.program"},
		"a worktree gpg.program":               {cfgRecord("worktree", "gpg.program", val("/tmp/x")), "", "gpg.program"},
		"a local gpg.ssh.program":              {cfgRecord("local", "gpg.ssh.program", val("/tmp/x")), "", "gpg.ssh.program"},
		"a local gpg.openpgp.program":          {cfgRecord("local", "gpg.openpgp.program", val("/tmp/x")), "", "gpg.openpgp.program"},
		"a local gpg.x509.program":             {cfgRecord("local", "gpg.x509.program", val("/tmp/x")), "", "gpg.x509.program"},
		"a local gpg.ssh.defaultkeycommand":    {cfgRecord("local", "gpg.ssh.defaultkeycommand", val("/tmp/x")), "", "gpg.ssh.defaultKeyCommand"},
		"an empty value still names a program": {cfgRecord("local", "gpg.ssh.program", val("")), "", "gpg.ssh.program"},
		"a key with no value still names one":  {cfgRecord("local", "gpg.program", nil), "", "gpg.program"},
		"the first of two local keys":          {cfgRecord("local", "gpg.ssh.program", val("a")) + cfgRecord("local", "gpg.program", val("b")), "", "gpg.ssh.program"},

		// the user's own programs are allowed and grey nothing
		"a system gpg.program":                       {cfgRecord("system", "gpg.program", val("/usr/bin/gpg2")), "", ""},
		"a global gpg.ssh.program":                   {cfgRecord("global", "gpg.ssh.program", val("op-ssh-sign")), "", ""}, // a program says nothing of the format: only gpg.format does
		"a global gpg.ssh.defaultkeycommand":         {cfgRecord("global", "gpg.ssh.defaultkeycommand", val("ssh-add -L")), "", ""},
		"a program of the command scope is none":     {cfgRecord("command", "gpg.program", val("/tmp/x")), "", ""},
		"a global program does not hide a local one": {cfgRecord("global", "gpg.ssh.program", val("op-ssh-sign")) + cfgRecord("local", "gpg.ssh.program", val("/tmp/x")), "", "gpg.ssh.program"},

		// the subsection is the repository's text: it never comes out
		"an unknown subsection":                {cfgRecord("local", "gpg.evil.program", val("/tmp/x")), "", "gpg.<name>.program"},
		"a subsection with an escape sequence": {cfgRecord("local", "gpg.\x1b[31mred.program", val("/tmp/x")), "", "gpg.<name>.program"},
		"a subsection with a dot":              {cfgRecord("local", "gpg.a.b.program", val("/tmp/x")), "", "gpg.<name>.program"},
		"a subsection with a space":            {cfgRecord("local", "gpg.a b.program", val("/tmp/x")), "", "gpg.<name>.program"},
		// git lower-cases the section and the variable and keeps the subsection as written: gpg.SSH is not gpg.ssh
		"a subsection of another case": {cfgRecord("local", "gpg.SSH.program", val("/tmp/x")), "", "gpg.<name>.program"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseCommitConfig(tc.out)
			if err != nil {
				t.Fatal(err)
			}
			if got.Format != tc.format || got.LocalProgram != tc.local {
				t.Errorf("Format = %q, LocalProgram = %q, want %q and %q", got.Format, got.LocalProgram, tc.format, tc.local)
			}
		})
	}
}

// What GG-32 read is read as before when the new keys are there too.
func TestSigningKeysDoNotDisturbTheIdentityNorSigns(t *testing.T) {
	out := cfgRecord("global", "user.name", val("Ada")) + cfgRecord("global", "user.email", val("a@x")) +
		cfgRecord("local", "gpg.format", val("ssh")) + cfgRecord("local", "gpg.ssh.program", val("/tmp/x")) +
		cfgRecord("local", "commit.gpgsign", val("true"))
	got, err := parseCommitConfig(out)
	if err != nil {
		t.Fatal(err)
	}
	want := CommitConfig{AuthorName: "Ada", AuthorEmail: "a@x", CommitterName: "Ada", CommitterEmail: "a@x", Signs: true,
		Format: "ssh", LocalProgram: "gpg.ssh.program"}
	if got != want {
		t.Errorf("parseCommitConfig = %+v, want %+v", got, want)
	}
}

// On real repositories: the scopes, an include, a hostile subsection and the user's own program.
func TestReadCommitConfigSaysTheFormatAndALocalSigningProgram(t *testing.T) {
	t.Run("nothing set", func(t *testing.T) {
		userConfig(t, "")
		r := gitrepo.New(t)
		noIdentityOnThisMachine(t, r)
		if got := commitConfig(t, r); got.Format != "" || got.LocalProgram != "" {
			t.Errorf("%+v, want no format and no program", got)
		}
	})
	t.Run("the format of the global file and the user's own program", func(t *testing.T) {
		userConfig(t, "[gpg]\n\tformat = ssh\n[gpg \"ssh\"]\n\tprogram = op-ssh-sign\n\tdefaultKeyCommand = ssh-add -L\n")
		r := gitrepo.New(t)
		noIdentityOnThisMachine(t, r)
		got := commitConfig(t, r)
		if got.Format != "ssh" || got.LocalProgram != "" {
			t.Errorf("%+v, want format ssh and NO local program: the user's own program greys nothing", got)
		}
	})
	t.Run("a local program of each kind", func(t *testing.T) {
		for key, shape := range map[string]string{
			"gpg.program": "gpg.program", "gpg.openpgp.program": "gpg.openpgp.program", "gpg.x509.program": "gpg.x509.program",
			"gpg.ssh.program": "gpg.ssh.program", "gpg.ssh.defaultKeyCommand": "gpg.ssh.defaultKeyCommand",
		} {
			t.Run(key, func(t *testing.T) {
				userConfig(t, "")
				r := gitrepo.New(t)
				noIdentityOnThisMachine(t, r)
				r.SetConfig(key, "/tmp/never-run")
				r.SetConfig("gpg.format", "ssh")
				got := commitConfig(t, r)
				if got.LocalProgram != shape || got.Format != "ssh" {
					t.Errorf("LocalProgram = %q, Format = %q, want %q and ssh", got.LocalProgram, got.Format, shape)
				}
			})
		}
	})
	t.Run("a program of the work tree configuration", func(t *testing.T) {
		userConfig(t, "")
		r := gitrepo.New(t)
		noIdentityOnThisMachine(t, r)
		r.SetConfig("extensions.worktreeConfig", "true")
		r.Git("config", "--worktree", "gpg.program", "/tmp/never-run")
		if got := commitConfig(t, r); got.LocalProgram != "gpg.program" {
			t.Errorf("LocalProgram = %q, want gpg.program", got.LocalProgram)
		}
	})
	t.Run("a program written in a file the local configuration includes", func(t *testing.T) {
		userConfig(t, "")
		r := gitrepo.New(t)
		noIdentityOnThisMachine(t, r)
		inc := filepath.Join(t.TempDir(), "included.cfg")
		if err := os.WriteFile(inc, []byte("[gpg \"ssh\"]\n\tprogram = /tmp/never-run\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		r.SetConfig("include.path", inc)
		if got := commitConfig(t, r); got.LocalProgram != "gpg.ssh.program" {
			t.Errorf("LocalProgram = %q, want gpg.ssh.program: an included file is the repository's own", got.LocalProgram)
		}
	})
	t.Run("a hostile subsection never comes out", func(t *testing.T) {
		userConfig(t, "")
		r := gitrepo.New(t)
		noIdentityOnThisMachine(t, r)
		hostile := "\x1b[31mevil\x1b[0m sub.section"
		r.SetConfig("gpg."+hostile+".program", "/tmp/never-run")
		got := commitConfig(t, r)
		if got.LocalProgram != "gpg.<name>.program" {
			t.Errorf("LocalProgram = %q, want the shape gpg.<name>.program", got.LocalProgram)
		}
		if strings.Contains(got.LocalProgram, "evil") || strings.ContainsRune(got.LocalProgram, 0x1b) {
			t.Errorf("the subsection leaked: %q", got.LocalProgram)
		}
	})
	t.Run("a value git would refuse is no format", func(t *testing.T) {
		userConfig(t, "")
		r := gitrepo.New(t)
		noIdentityOnThisMachine(t, r)
		r.SetConfig("gpg.format", "\x1b[31mevil")
		if got := commitConfig(t, r); got.Format != "" {
			t.Errorf("Format = %q: only openpgp, x509 and ssh are kept", got.Format)
		}
	})
	t.Run("one command, two processes, for all of it", func(t *testing.T) {
		userConfig(t, "[gpg]\n\tformat = ssh\n")
		r := gitrepo.New(t)
		r.SetConfig("gpg.program", "/tmp/never-run")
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
			t.Errorf("commands %q, %d processes, want [config] and 2", subs, ProcessCount(events))
		}
	})
}

// Reading the program of a repository starts nothing: the sentinel of a signing program stays silent.
func TestReadingTheSigningConfigurationOfARepositoryStartsNothing(t *testing.T) {
	userConfig(t, "")
	r := gitrepo.New(t)
	tr := r.Arm(gitrepo.GPGProgram)
	commitConfig(t, r)
	tr.NoSentinel(t)
}

func FuzzParseCommitConfig(f *testing.F) {
	f.Add(cfgRecord("global", "user.name", val("Ada")) + cfgRecord("local", "commit.gpgsign", nil))
	f.Add(cfgRecord("command", "user.name", val("x")))
	f.Add("global\x00user.name\nA")
	f.Add("a\x00b\x00c\x00")
	f.Add(cfgRecord("local", "author.email", val("\x1b[31m")) + cfgRecord("local", "commit.gpgsign", val("maybe")))
	// GG-34: the format and the programs, with a subsection that is the repository's own text
	f.Add(cfgRecord("local", "gpg.format", val("ssh")) + cfgRecord("local", "gpg.ssh.program", val("x")))
	f.Add(cfgRecord("local", "gpg.\x1b[31mred.program", val("x")) + cfgRecord("global", "gpg.program", nil))
	f.Add(cfgRecord("local", "gpg.a.b.program", val("x")) + cfgRecord("worktree", "gpg.ssh.defaultkeycommand", val("")))
	f.Add(cfgRecord("local", "gpg.format", val("\x1b]0;x\x07")) + cfgRecord("command", "gpg.program", val("x")))
	f.Fuzz(func(t *testing.T, out string) {
		got, err := parseCommitConfig(out)
		if err != nil {
			if got != (CommitConfig{}) {
				t.Fatalf("an error and a value: %+v", got)
			}
			return
		}
		// GG-34: whatever the output, the format and the program are drawn from closed sets, and nothing of a
		// subsection (the repository's own text) comes out
		if !slices.Contains([]string{"", "openpgp", "x509", "ssh"}, got.Format) {
			t.Fatalf("Format %q is not one of the three formats", got.Format)
		}
		if !slices.Contains(signingShapes, got.LocalProgram) {
			t.Fatalf("LocalProgram %q is not a closed shape", got.LocalProgram)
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
