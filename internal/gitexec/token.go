package gitexec

import (
	"encoding/base64"
	"strings"
)

// tokenSetting is the header that offers a forge token over HTTPS: Basic with `oauth2` as
// the user name, which is GitLab's documented form for a personal access token and is
// accepted by GitHub. It travels in the environment (GIT_CONFIG_*), not in the argument
// list, where anyone on the machine could read it from the process list, and not in the
// URL, which git writes into the configuration of what it clones.
func tokenSetting(token string) kv {
	credential := base64.StdEncoding.EncodeToString([]byte("oauth2:" + token))
	return kv{"http.extraHeader", "Authorization: Basic " + credential}
}

// rewrittenLocally says whether the repository's own configuration (anything but the system
// and global files, which are the user's) rewrites the URL of a remote the command names:
// a url.<base>.insteadOf or pushInsteadOf whose prefix starts a URL of that remote. Then the
// request would go to a host the caller did not decide on, and a token must not follow it.
//
// The URLs are the remote's own (remote.<name>.url, as stored) when revs[0] names a remote,
// else revs[0] itself, else every remote of the repository (a command that names none).
// Any local rule that matches counts, not only the one git would pick: that would need the
// user's rules too, and a repository that rewrites its remote is rare enough to be refused.
func rewrittenLocally(entries []configEntry, revs []string) bool {
	urls := remoteURLs(entries, revs)
	for _, e := range entries {
		if trusted(e.scope) || !isRewriteKey(e.key) {
			continue
		}
		for _, u := range urls {
			if strings.HasPrefix(u, e.value) {
				return true
			}
		}
	}
	return false
}

// isRewriteKey recognises url.<base>.insteadof and url.<base>.pushinsteadof. The variable
// name is lower case in the listing; the base is the repository's own text and may hold dots.
func isRewriteKey(key string) bool {
	rest, ok := strings.CutPrefix(key, "url.")
	if !ok {
		return false
	}
	return strings.HasSuffix(rest, ".insteadof") || strings.HasSuffix(rest, ".pushinsteadof")
}

// remoteURLs is every URL a command that names revs[0] may contact, as configured.
func remoteURLs(entries []configEntry, revs []string) []string {
	var urls []string
	for _, e := range entries {
		name, ok := strings.CutPrefix(e.key, "remote.")
		if !ok {
			continue
		}
		i := strings.LastIndex(name, ".")
		if i <= 0 || name[i+1:] != "url" {
			continue
		}
		if len(revs) == 0 || name[:i] == revs[0] {
			urls = append(urls, e.value)
		}
	}
	if len(urls) == 0 && len(revs) > 0 {
		urls = append(urls, revs[0])
	}
	return urls
}
