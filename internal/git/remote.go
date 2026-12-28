package git

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/sameorigin"
)

// What a git remote points at, in the one form the rest of the application can
// compare and display.
//
// These lived in internal/ui/workspaces, where the sync needed them to decide
// whether DevDesk's token may go to a repository's host (§3.17). §3.42 asks the
// same question for another reason — whether plumber may grade a repository at
// all — and a domain package cannot import a view, so the rule moved here
// rather than being written a second time. Two copies of a host comparison is
// how a repository comes to be trusted by one feature and not by the other.

// NormalizeRemoteURL converts any git remote URL to a plain HTTPS URL, without
// credentials and without the .git suffix — suitable for a browser, and for
// comparing hosts.
func NormalizeRemoteURL(rawURL string) string {
	// SCP-like syntax: git@host:path
	if idx := strings.Index(rawURL, ":"); idx != -1 && !strings.Contains(rawURL[:idx], "/") {
		after := rawURL[idx+1:]
		if !strings.HasPrefix(after, "//") {
			host := rawURL[:idx]
			if at := strings.Index(host, "@"); at != -1 {
				host = host[at+1:]
			}
			return "https://" + host + "/" + strings.TrimSuffix(after, ".git")
		}
	}
	// URL syntax: strip credentials and .git suffix
	if idx := strings.Index(rawURL, "://"); idx != -1 {
		scheme := rawURL[:idx]
		rest := rawURL[idx+3:]
		if at := strings.Index(rest, "@"); at != -1 {
			if slash := strings.Index(rest, "/"); slash == -1 || at < slash {
				rest = rest[at+1:]
			}
		}
		return scheme + "://" + strings.TrimSuffix(rest, ".git")
	}
	return rawURL
}

// HostOf returns a URL's host, A-Z lowercased and without a port.
func HostOf(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return sameorigin.LowerASCII(parsed.Hostname())
}

// SameHost reports whether a repository's remote is on the configured forge.
//
// An empty host on either side is never a match: "I could not tell" must not
// read as "yes". That is what decides whether a credential is offered and, for
// plumber, whether a repository is graded at all — a repository of another
// forge is not scanned anonymously, it is not scannable.
func SameHost(remoteURL, forgeURL string) bool {
	remote := HostOf(NormalizeRemoteURL(remoteURL))
	forge := HostOf(forgeURL)
	if remote == "" || forge == "" {
		return false
	}
	return remote == forge
}

// MaxRemoteNameBytes bounds a remote name a sync accepts. Git has no limit; a name this long is
// not one a person wrote.
const MaxRemoteNameBytes = 255

// ValidRemoteName reports whether a remote name may reach a command of git. It is the rule of
// `git check-ref-format` for the name a remote has in `refs/remotes/<name>/...` (no `..`, no `@{`,
// no character git refuses in a reference, no component that starts with a dot or ends in `.lock`,
// no empty component, no trailing dot), and three rules of DevDesk's own: no name that starts with
// a dash (an option, to any program that reads the name outside the executor's own closing of its
// arguments), no character that is not printable (a control character, an escape, a bidirectional
// mark or a zero-width one would change what the footer shows of it), and at most
// MaxRemoteNameBytes. A name from a repository is the repository's own text: it is only ever a name
// of the executor's Revs, after this check, and shown through the registry's subject.
func ValidRemoteName(name string) bool {
	if name == "" || len(name) > MaxRemoteNameBytes || !utf8.ValidString(name) {
		return false
	}
	if name[0] == '-' || name[0] == '/' || strings.HasSuffix(name, "/") || strings.HasSuffix(name, ".") || name == "@" {
		return false
	}
	if strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.Contains(name, "//") {
		return false
	}
	for _, r := range name {
		if !unicode.IsGraphic(r) || unicode.IsSpace(r) || strings.ContainsRune("~^:?*[\\", r) {
			return false
		}
	}
	for _, component := range strings.Split(name, "/") {
		if strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
			return false
		}
	}
	return true
}

// ValidBranchRef reports whether ref is a full branch reference a push may name: `refs/heads/` and a
// name after it that follows the rules of ValidRemoteName, but for the leading dash, which a branch
// may have (`git update-ref refs/heads/-x` makes one) and which stays literal because a refspec
// always starts with `refs/heads/`. It is gitexec's own rule (the executor judges the refspec of a
// push with it, and is a leaf this package imports), kept here so that the callers of the git view
// find the two name rules side by side; TestValidBranchRefIsValidRemoteNameButForTheDash holds them
// equal.
func ValidBranchRef(ref string) bool { return gitexec.ValidBranchRef(ref) }
