package gitread

import (
	"context"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// What a commit needs to know before the view opens its field (GG-32, D242): the identity git would write on the
// commit and whether it would sign it. ONE `config --get-regexp --show-scope -z`, so two processes, of the Read
// profile (`config` is a form that cannot start a filter driver, noFilterForms).
//
// The identity is the configuration's and nothing else: the executor drops every GIT_AUTHOR_* and GIT_COMMITTER_*
// variable and sets user.useConfigOnly, so git never makes one up from EMAIL, the host name or the gecos field, and
// what this reads is exactly what a commit would use. Every scope git reads counts but `command` (a setting of the
// command line says nothing of the user), the last value of a key wins, and author.* and committer.* win over
// user.* for their own field.

// commitConfigKeys are the keys ReadCommitConfig asks for, as git lists them (lower case).
const commitConfigKeys = `^(user|author|committer)\.(name|email)$|^commit\.gpgsign$`

// CommitConfig is the identity and the signing a commit would have. The values are raw (the repository's and the
// user's own text): a view makes them drawable before it shows them.
type CommitConfig struct {
	AuthorName, AuthorEmail, CommitterName, CommitterEmail string
	// Signs is the effective commit.gpgSign, read as git reads a boolean. A value that is not a boolean counts as
	// true: a refusal that is wrong costs less than a signature nobody asked for.
	Signs bool
}

// IdentitySet reports whether the four values hold something besides white space. Git itself commits with an
// empty e-mail (`N <>`), which is no identity a user means, so this is stricter on purpose.
func (c CommitConfig) IdentitySet() bool {
	for _, v := range []string{c.AuthorName, c.AuthorEmail, c.CommitterName, c.CommitterEmail} {
		if strings.TrimSpace(v) == "" {
			return false
		}
	}
	return true
}

// ReadCommitConfig reads the identity and the signing of a commit in ONE command. No key at all (git exits 1) is
// the zero CommitConfig and no error; any other failure is an error and the zero value, never an identity.
func ReadCommitConfig(ctx context.Context, repo string) (CommitConfig, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "config",
		Opts: []string{"--get-regexp", "--show-scope", "-z"}, Revs: []string{commitConfigKeys}, MaxOut: maxConfigOutput,
	})
	if exitCode(err) == 1 { // no key matches
		return CommitConfig{}, nil
	}
	if err != nil {
		return CommitConfig{}, fail("commit config", err)
	}
	c, err := parseCommitConfig(res.Stdout)
	return c, fail("commit config", err)
}

// parseCommitConfig reads the output of `config --get-regexp --show-scope -z`: records of "<scope> NUL <key> [LF
// <value>] NUL", a key with no value having no line feed.
func parseCommitConfig(out string) (CommitConfig, error) {
	if out == "" {
		return CommitConfig{}, nil
	}
	if !strings.HasSuffix(out, "\x00") {
		return CommitConfig{}, ErrUnexpectedOutput
	}
	fields := strings.Split(out, "\x00")
	fields = fields[:len(fields)-1]
	if len(fields)%2 != 0 {
		return CommitConfig{}, ErrUnexpectedOutput
	}
	last := map[string]string{}
	signs := false
	for i := 0; i < len(fields); i += 2 {
		scope, entry := fields[i], fields[i+1]
		if scope == "command" {
			continue
		}
		key, value, hasValue := strings.Cut(entry, "\n")
		if key == "commit.gpgsign" {
			signs = !hasValue || gitBool(value)
			continue
		}
		last[key] = value
	}
	pick := func(own, user string) string {
		if v, ok := last[own]; ok {
			return v
		}
		return last[user]
	}
	return CommitConfig{
		AuthorName:     pick("author.name", "user.name"),
		AuthorEmail:    pick("author.email", "user.email"),
		CommitterName:  pick("committer.name", "user.name"),
		CommitterEmail: pick("committer.email", "user.email"),
		Signs:          signs,
	}, nil
}

// gitBool reads a boolean value as git does: true, yes and on, any number but 0; false, no, off, 0 and the empty
// string. A value that is none of them is true here (the prudent reading, where git would stop with an error).
func gitBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "yes", "on":
		return true
	case "false", "no", "off", "":
		return false
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
		return n != 0
	}
	return true
}
