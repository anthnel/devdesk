// Package forgetoken is how a sync finds the forge token it may offer: the one loader and the one
// host rule that `F` of `ws` and `F` of the git view share (DEVDESK-1030). Both views call
// git.SyncContext, which decides where the token actually goes (D209: an http(s) remote of the
// forge's origin, never one the repository's own configuration rewrites or redirects); this package
// only decides whether the secret store is read at all.
package forgetoken

import (
	"log"
	"strings"
	"sync"

	"github.com/anthnel/devdesk/internal/credentials"
	"github.com/anthnel/devdesk/internal/forge/session"
	"github.com/anthnel/devdesk/internal/git"
)

// Loader returns a function that loads the forge token stored for forgeURL once and then answers
// from memory. It does no I/O itself: the store is read the first time the function is called, which
// a caller does from a Cmd (Rule 110), so Update never reads a secret. A missing token is not an
// error: a public repository fetches without one, and a private one fails with git's own reason.
func Loader(storage credentials.Storage, forgeURL string) func() string {
	if storage == nil || forgeURL == "" {
		return func() string { return "" }
	}
	var once sync.Once
	var token string
	return func() string {
		once.Do(func() {
			loaded, err := session.NewAuth(storage).LoadCredentials(forgeURL)
			if err != nil {
				log.Printf("ERROR [forgetoken] loading the sync token: %v", err)
				return
			}
			token = loaded
		})
		return token
	}
}

// ForRemote returns the token load gives when remoteURL is an http(s) URL on the host of forgeURL, and ""
// otherwise, without calling load.
//
// A personal access token authenticates one host. A working copy may come from anywhere (GitHub, a
// customer's Gitea, a bare path on a network share), and offering DevDesk's forge credential to any
// of them would hand it to a third party over the wire. The host has to match, and a repository
// elsewhere fetches anonymously or fails saying so. The token only ever travels as an HTTP header, so
// an ssh, scp-like or git:// remote on the forge's host gets none and the store is not even read (a
// locked keyring waits). This is the first gate only: git.SyncContext
// still withholds the token from a remote whose URL, every rewrite applied, is not of the forge's
// origin.
func ForRemote(remoteURL, forgeURL string, load func() string) string {
	if !isHTTP(remoteURL) || !git.SameHost(remoteURL, forgeURL) {
		return ""
	}
	return load()
}

// isHTTP says the remote URL, as it is stored, is http or https (the scheme in any case). Its form as git
// would contact it is the executor's to judge: a rewrite that makes an ssh URL https is not followed here.
func isHTTP(remoteURL string) bool {
	scheme, _, ok := strings.Cut(strings.TrimSpace(remoteURL), "://")
	return ok && (strings.EqualFold(scheme, "https") || strings.EqualFold(scheme, "http"))
}
