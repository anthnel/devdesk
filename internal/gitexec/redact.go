package gitexec

import (
	"net/url"
	"slices"
	"strings"

	"github.com/anthnel/devdesk/internal/logredact"
)

// maskStderr hides the credentials a remote URL carries wherever git echoes it. Two layers:
// the userinfo of every URL in the text goes (logredact), and the secrets of the URLs the
// caller gave in Revs go wherever they appear, since git also prints them in shapes that
// are not a URL (`unable to look up user:pass@host`). The user name of a URL with no
// password is a secret too (a token) for http, https and ftp, and not for ssh, where it
// is the account.
func maskStderr(stderr string, revs []string) string {
	out := logredact.URLs(stderr)
	for _, secret := range urlSecrets(revs) {
		out = strings.ReplaceAll(out, secret, "***")
	}
	return out
}

func urlSecrets(revs []string) []string {
	var secrets []string
	add := func(v string) {
		if v == "" {
			return
		}
		secrets = append(secrets, v)
		// git echoes what it was given, and sometimes what it decoded
		if dec, err := url.PathUnescape(v); err == nil && dec != v {
			secrets = append(secrets, dec)
		}
	}
	for _, r := range revs {
		scheme, rest, ok := strings.Cut(r, "://")
		if !ok {
			continue
		}
		authority := rest
		if i := strings.IndexAny(authority, "/?#"); i >= 0 {
			authority = authority[:i]
		}
		i := strings.LastIndex(authority, "@")
		if i < 0 {
			continue
		}
		name, pw, hasPW := strings.Cut(authority[:i], ":")
		switch {
		case hasPW && pw != "":
			add(pw)
			add(name)
		case slices.Contains([]string{"http", "https", "ftp", "ftps"}, strings.ToLower(scheme)):
			add(name)
		}
	}
	// the longest first, so a secret that holds another is masked whole
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	return secrets
}
