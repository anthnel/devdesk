package gitexec

import "strings"

// The settings of a repository that change where git connects or how it checks who answers:
// a proxy, a certificate store, a name resolved to another address, a header or a cookie of
// the repository's choosing. A forge token must not be offered over a connection one of
// them shapes (token.go), and the audit of the local configuration refuses them for a write
// (internal/gitaudit builds its list from these, so there is one list and not two:
// TestTheAuditAndTheTokenRuleShareTheirConnectionList keeps them equal).
//
// The names are lower case, as `git config --list` prints a section and a variable.

// HTTPConnectionVariables are the variables of the `http` section that exist on their own
// and per URL (`http.proxy`, `http.<url>.proxy`), whatever their value.
var HTTPConnectionVariables = []string{
	"proxy", "proxyauthmethod", "sslcainfo", "sslcapath", "sslcert", "sslkey",
	"sslcertpasswordprotected", "proxysslcainfo", "proxysslcert", "proxysslkey", "cookiefile",
	"extraheader", "curloptresolve", "followredirects", "pinnedpubkey", "sslbackend", "proactiveauth",
}

// HTTPVerifyVariables are the variables that weaken the connection when they are not true
// (`http.sslVerify`, `http.<url>.sslVerify`, `http.proxySSLVerify`).
var HTTPVerifyVariables = []string{"sslverify", "proxysslverify"}

// RemoteConnectionVariables are the variables of `remote.<name>` that send that remote's
// traffic through a proxy.
var RemoteConnectionVariables = []string{"proxy", "proxyauthmethod"}

// redirectsConnection says whether a key of the repository's own configuration, with its
// value, shapes the connection to a remote (see above). A boolean is true only when it is
// spelled so: a key with no value, which git reads as true, counts as a refusal here, the
// safe direction.
func redirectsConnection(key, value string) bool {
	section, rest, ok := strings.Cut(key, ".")
	if !ok {
		return false
	}
	variable := rest[strings.LastIndex(rest, ".")+1:]
	hasSub := strings.Contains(rest, ".")
	switch section {
	case "http":
		for _, v := range HTTPConnectionVariables {
			if variable == v {
				return true
			}
		}
		for _, v := range HTTPVerifyVariables {
			if variable == v {
				return !isTrue(value)
			}
		}
	case "remote":
		if hasSub {
			for _, v := range RemoteConnectionVariables {
				if variable == v {
					return true
				}
			}
		}
	}
	return false
}

func isTrue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "yes", "on", "1":
		return true
	}
	return false
}

// ConnectionShapes is every shape (the audit's notation: `http.proxy`, `http.<name>.proxy`,
// `remote.<name>.proxy`) the lists above stand for, for the test that keeps the audit and
// this package equal.
func ConnectionShapes() []string {
	var out []string
	for _, v := range HTTPConnectionVariables {
		out = append(out, "http."+v, "http.<name>."+v)
	}
	for _, v := range HTTPVerifyVariables {
		out = append(out, "http."+v, "http.<name>."+v)
	}
	for _, v := range RemoteConnectionVariables {
		out = append(out, "remote.<name>."+v)
	}
	return out
}
