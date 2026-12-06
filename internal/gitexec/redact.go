package gitexec

import (
	"net/url"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/logredact"
)

// maskStderr hides the credentials a remote URL carries wherever git echoes it. Two layers:
// the userinfo of every URL in the text goes (logredact), and the secrets of the URLs the
// caller gave in Revs go wherever they appear, since git also prints them in shapes that
// are not a URL (`unable to look up user:pass@host`). The user name of a URL with no
// password is a secret too (a token) for http, https and ftp, and not for ssh, where it
// is the account.
func maskStderr(stderr string, revs []string) string {
	// An escape sequence wedged into the user information ends the URL for the mask, which then
	// leaves the password after it; the sequences go first, as the registry of the view does
	// before it masks a name (a terminal would not have shown them as text anyway).
	out := logredact.URLs(ansi.Strip(stderr))
	for _, secret := range urlSecrets(revs) {
		out = strings.ReplaceAll(out, secret, "***")
	}
	return out
}

// configURLs are the URLs the configuration of the repository holds, as the candidates of the mask
// beside the revisions of the Spec: the URL of a remote a Spec names by its name (`fetch origin`,
// which is how a sync and the git view address it) is in `remote.<name>.url` and nowhere in the
// Spec, and git echoes the credentials of a URL such as git://user:pass@host in a shape that is no
// URL (`unable to look up user:pass@host`), which only a secret known beforehand can mask. The
// rewrites (`url.<base>.insteadOf`) are candidates too: their base is what the remote becomes.
func configURLs(entries []configEntry) []string {
	var out []string
	for _, e := range entries {
		key := strings.ToLower(e.key)
		switch {
		case strings.HasPrefix(key, "remote.") && (strings.HasSuffix(key, ".url") || strings.HasSuffix(key, ".pushurl")):
			out = append(out, e.value)
		case strings.HasPrefix(key, "url.") && (strings.HasSuffix(key, ".insteadof") || strings.HasSuffix(key, ".pushinsteadof")):
			// the base is the subsection: url.<base>.insteadOf, and it may hold dots and slashes
			if i := strings.LastIndex(e.key, "."); i > len("url.") {
				out = append(out, e.key[len("url."):i])
			}
			out = append(out, e.value)
		}
	}
	return out
}

// minSecret is the shortest secret that is searched for wherever git echoes it.
const minSecret = 3

func urlSecrets(revs []string) []string {
	var secrets []string
	add := func(v string) {
		// a secret of one or two characters would turn every such letter of git's text into a mask,
		// and hides nothing worth the message it destroys
		if len(v) < minSecret {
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
