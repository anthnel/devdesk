package gitexec

import (
	"net/url"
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
	for _, r := range revs {
		if !strings.Contains(r, "://") {
			continue
		}
		u, err := url.Parse(r)
		if err != nil || u.User == nil {
			continue
		}
		pw, hasPW := u.User.Password()
		name := u.User.Username()
		if hasPW && pw != "" {
			secrets = append(secrets, pw)
			if name != "" {
				secrets = append(secrets, name)
			}
			continue
		}
		switch u.Scheme {
		case "http", "https", "ftp", "ftps":
			if name != "" {
				secrets = append(secrets, name)
			}
		}
	}
	return secrets
}
