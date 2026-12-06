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

// maxConfigURLs bounds the candidates the configuration adds to the mask: each is searched for in the
// text of git (at most 64 KiB), and a repository that holds a hundred thousand of them would make
// every failure cost a second.
const maxConfigURLs = 64

// configURLs are the URLs of the configuration that the Spec addresses, as the candidates of the mask
// beside the revisions of the Spec: the URL of a remote a Spec names by its name (`fetch origin`,
// which is how a sync and the git view address it) is in `remote.<name>.url` and nowhere in the
// Spec, and git echoes the credentials of a URL such as git://user:pass@host in a shape that is no
// URL (`unable to look up user:pass@host`), which only a secret known beforehand can mask. Only the
// remotes the Spec names count (a hostile repository holds as many URLs as it likes, and each secret
// is searched for everywhere in the text), then the rewrites (`url.<base>.insteadOf`,
// `pushInsteadOf`) that apply to those URLs: what the remote becomes once git has rewritten it.
func configURLs(entries []configEntry, revs []string) []string {
	addressed := map[string]bool{}
	for _, r := range revs {
		addressed[r] = true
	}
	var urls []string
	for _, e := range entries {
		key := strings.ToLower(e.key)
		if !strings.HasPrefix(key, "remote.") || (!strings.HasSuffix(key, ".url") && !strings.HasSuffix(key, ".pushurl")) {
			continue
		}
		name := e.key[len("remote."):strings.LastIndex(e.key, ".")]
		if addressed[name] {
			urls = append(urls, e.value)
		}
	}
	// the URLs a rewrite makes of them
	out := slices.Clone(urls)
	for _, e := range entries {
		key := strings.ToLower(e.key)
		if !strings.HasPrefix(key, "url.") || (!strings.HasSuffix(key, ".insteadof") && !strings.HasSuffix(key, ".pushinsteadof")) {
			continue
		}
		i := strings.LastIndex(e.key, ".")
		if i <= len("url.") || e.value == "" {
			continue
		}
		base := e.key[len("url."):i]
		for _, u := range urls {
			if rest, ok := strings.CutPrefix(u, e.value); ok {
				out = append(out, base+rest)
			}
		}
	}
	if len(out) > maxConfigURLs {
		out = out[:maxConfigURLs]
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
