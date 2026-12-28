package gitexec

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/sameorigin"
)

// tokenSetting is the header that offers a forge token over HTTPS: Basic with `oauth2` as
// the user name, which is GitLab's documented form for a personal access token and is
// accepted by GitHub. It travels in the environment (GIT_CONFIG_*), not in the argument
// list, where anyone on the machine could read it from the process list, and not in the
// URL, which git writes into the configuration of what it clones. It is scoped to the
// origin it was chosen for (`http.<origin>/.extraHeader`): git applies the setting to the
// URLs that start with that base and to no other.
//
// The scope is judged ONCE, on the URL the command was given, and not again after a redirect:
// with git's default (http.followRedirects=initial) a 3xx on the first request moves the base
// URL of every request that follows to wherever the redirect pointed, and the header goes with
// them, to another host, another port, or from https to plain http (curl strips it from the
// redirected request itself, not from the ones git sends next; measured on git 2.47.3,
// DEVDESK-1031). So the token comes with http.followRedirects=false, scoped to the same origin:
// git applies a URL-scoped setting over the generic one, and this one comes from the command,
// so it beats an equal `http.<origin>/.followRedirects` of the user's files. A redirect then
// fails the command instead of being followed: a remote URL the forge redirects (a path
// without `.git`, a renamed project) has to be the final one for a sync with the token.
func tokenSetting(token, origin string) []kv {
	credential := base64.StdEncoding.EncodeToString([]byte("oauth2:" + token))
	return []kv{
		{"http." + origin + "/.extraHeader", "Authorization: Basic " + credential},
		{"http." + origin + "/.followRedirects", "false"},
	}
}

// originOf is the origin of an http or https URL, as git compares them: lower-case scheme and
// host, the port only when it is not the scheme's own. Anything else (an ssh or scp-like
// URL, a path, a URL that does not parse) has none: a token is an HTTPS matter.
func originOf(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", false
	}
	scheme := sameorigin.LowerASCII(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := sameorigin.LowerASCII(u.Hostname())
	if host == "" {
		return "", false
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if port == "" || (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		return scheme + "://" + host, true
	}
	return scheme + "://" + host + ":" + port, true
}

// effectiveURL is the URL git would contact for a remote name or a URL, every rewrite applied
// (`ls-remote --get-url`: it talks to nobody and starts no transport). It also reads a remote
// kept in the legacy `.git/remotes` and `.git/branches` files, which the configuration
// listing does not show.
func effectiveURL(ctx context.Context, dir string, env []string, rev string) (string, error) {
	out, _, _, err := execute(ctx, dir, env, nil, 64<<10, "ls-remote", "--get-url", "--end-of-options", rev)
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	return line, nil
}

// tokenFor decides whether a token is offered to the remote rev, and returns the setting that
// offers it. It is offered only when ALL of these hold, and every refusal that has a cause
// the user could act on is reported as withheld:
//
//   - the URL git would contact (every rewrite applied, a legacy remote file read) is an http
//     or https one; any other (ssh) has no use for it, and nothing is said;
//   - its origin (scheme, host, port) is the one the token was chosen for: the caller decided by
//     the forge's host, and a remote of another origin, the branch's remote that is not the
//     one the caller looked at included, never gets it;
//   - the repository's own configuration (entries; none for a clone) does not rewrite the URL
//     of that remote (rewrittenLocally) and holds no setting that shapes the connection (a
//     proxy, a name resolved elsewhere, a certificate store, a verification switched off, a
//     header or a cookie: connection.go);
//   - git, asked with the environment the command will run with, says it follows no redirect for
//     that URL (followsRedirects): a setting of the user's own files more specific than the origin
//     would otherwise beat the token's http.<origin>/.followRedirects=false.
//
// An empty origin means the token was chosen for the URL itself (a clone): the origin of the
// effective URL is the one.
func tokenFor(ctx context.Context, dir string, env []string, entries []configEntry, revs []string, token, origin string) (settings []kv, withheld bool, err error) {
	effective, err := effectiveURL(ctx, dir, env, revs[0])
	if err != nil {
		// an unknown remote fails the command on its own account
		return nil, false, nil
	}
	got, ok := originOf(effective)
	if !ok {
		return nil, false, nil
	}
	if origin != "" && got != origin {
		return nil, true, nil
	}
	if rewrittenLocally(entries, revs) || shapesTheConnection(entries) {
		return nil, true, nil
	}
	set := tokenSetting(token, got)
	follows, err := followsRedirects(ctx, dir, withConfig(env, set), effective)
	if err != nil {
		return nil, false, err
	}
	if follows {
		// a setting more specific than the origin (a path, a user name) of the user's own files says to follow
		// a redirect, and it beats the one the token comes with: the token would follow it (DEVDESK-1031)
		return nil, true, nil
	}
	return set, false, nil
}

// followsRedirects asks git what http.followRedirects is for the URL it will contact, under the environment
// the command will run with (the token's own settings included): `git config --get-urlmatch`, which applies
// the URL matching git's transport applies, a path or a user name more specific than the origin winning over
// the token's `http.<origin>/.followRedirects=false` (git 2.47.3: a global
// `http.<origin>/<path>/.followRedirects=true` did, measured). Only a false value lets the token go. A
// question that fails for another reason than the end of the context counts as "follows": nothing is
// known, and the token is held back. The form exists since git 1.8.5.
func followsRedirects(ctx context.Context, dir string, env []string, effective string) (bool, error) {
	out, _, _, err := execute(ctx, dir, env, nil, 4<<10, "config", "--get-urlmatch", "http.followredirects", effective)
	if err != nil {
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
		return true, nil
	}
	return !isFalse(strings.TrimSpace(out)), nil
}

// isFalse is git's false for a boolean: `false`, `no`, `off`, `0`, or an empty value.
func isFalse(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "false", "no", "off", "0", "":
		return true
	}
	return false
}

// withConfig is env with the settings added after those it already passes by GIT_CONFIG_COUNT,
// GIT_CONFIG_KEY_n and GIT_CONFIG_VALUE_n (environment): the environment of the command once the token's
// settings are appended, as Run and Clone build it.
func withConfig(env []string, extra []kv) []string {
	out := slices.Clone(env)
	n := 0
	at := -1
	for i, e := range out {
		if v, ok := strings.CutPrefix(e, "GIT_CONFIG_COUNT="); ok {
			n, _ = strconv.Atoi(v)
			at = i
		}
	}
	if at < 0 {
		at = len(out)
		out = append(out, "")
	}
	out[at] = fmt.Sprintf("GIT_CONFIG_COUNT=%d", n+len(extra))
	for i, c := range extra {
		out = append(out,
			fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", n+i, c.key),
			fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n+i, c.value))
	}
	return out
}

// shapesTheConnection says whether the repository's own configuration holds a setting that
// changes where git connects or how it checks the peer (connection.go).
func shapesTheConnection(entries []configEntry) bool {
	for _, e := range entries {
		if !trusted(e.scope) && redirectsConnection(e.key, e.value) {
			return true
		}
	}
	return false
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

// tokenOrigin is the origin of the Spec's token, normalised: validate has checked it parses.
func tokenOrigin(s Spec) string {
	o, _ := originOf(s.TokenOrigin)
	return o
}
