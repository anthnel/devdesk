package forgetoken

import "testing"

// ── The credential ───────────────────────────────────────────────────────────

// A working copy may come from anywhere (`F` of `ws` and of the git view). A personal access
// token authenticates one host, and offering DevDesk's GitLab credential to
// anything else hands it to a third party over the wire.
func TestTheTokenGoesToTheConfiguredGitLabHostAndNowhereElse(t *testing.T) {
	load := func() string { return "glpat-secret" }

	tests := []struct {
		name      string
		remote    string
		gitlabURL string
		want      string
	}{
		{"the configured host over https", "https://gitlab.example.com/g/p.git", "https://gitlab.example.com", "glpat-secret"},
		{"the configured host over scp-like ssh", "git@gitlab.example.com:g/p.git", "https://gitlab.example.com", ""},
		{"the configured host over ssh://", "ssh://git@gitlab.example.com/g/p.git", "https://gitlab.example.com", ""},
		{"the configured host over git://", "git://gitlab.example.com/g/p.git", "https://gitlab.example.com", ""},
		{"the configured host over plain http", "http://gitlab.example.com/g/p.git", "https://gitlab.example.com", "glpat-secret"},
		{"a scheme in capitals", "HTTPS://gitlab.example.com/g/p.git", "https://gitlab.example.com", "glpat-secret"},
		{"the configured host with a port", "https://gitlab.example.com:8443/g/p.git", "https://gitlab.example.com", "glpat-secret"},
		{"a different case", "https://GitLab.Example.COM/g/p.git", "https://gitlab.example.com", "glpat-secret"},
		{"another forge", "https://github.com/anthnel/devdesk.git", "https://gitlab.example.com", ""},
		{"a host that merely ends the same way", "https://evil-gitlab.example.com.attacker.net/g/p.git", "https://gitlab.example.com", ""},
		{"a local path with no host at all", "/srv/git/bare.git", "https://gitlab.example.com", ""},
		{"no GitLab configured", "https://gitlab.example.com/g/p.git", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ForRemote(tt.remote, tt.gitlabURL, load); got != tt.want {
				t.Errorf("ForRemote(%q, %q) = %q, want %q", tt.remote, tt.gitlabURL, got, tt.want)
			}
		})
	}
}

// countingStore records how often the secret store is read.
type countingStore struct {
	token string
	reads int
}

func (s *countingStore) Save(string, string) error { return nil }
func (s *countingStore) Delete(string) error       { return nil }
func (s *countingStore) Load(string) (string, error) {
	s.reads++
	return s.token, nil
}

// The keyring is not free, and a batch of a dozen repositories must not read it
// a dozen times — the same reason the clone pipeline loads its token once.
func TestTheSyncTokenIsReadFromTheStoreOnlyOnce(t *testing.T) {
	store := &countingStore{token: "glpat-secret"}
	load := Loader(store, "https://gitlab.example.com")

	for range 5 {
		if got := load(); got != "glpat-secret" {
			t.Fatalf("load() = %q, want the stored token", got)
		}
	}

	if store.reads != 1 {
		t.Errorf("the store was read %d times, want once for the whole batch", store.reads)
	}
}

// A foreign remote must not even reach the loader: no read, no token.
func TestAForeignRemoteNeverTouchesTheSecretStore(t *testing.T) {
	store := &countingStore{token: "glpat-secret"}
	load := Loader(store, "https://gitlab.example.com")

	if got := ForRemote("https://github.com/anthnel/devdesk.git", "https://gitlab.example.com", load); got != "" {
		t.Errorf("ForRemote() = %q for a foreign remote", got)
	}
	if store.reads != 0 {
		t.Errorf("the store was read %d times for a remote the token is not for", store.reads)
	}
}

func TestTokenLoaderWithoutAStoreAnswersEmpty(t *testing.T) {
	if got := Loader(nil, "https://gitlab.example.com")(); got != "" {
		t.Errorf("Loader(nil, …) = %q, want no token", got)
	}
}

// The token only ever travels over http(s): an ssh remote on the forge's host would never be sent it, so the
// secret store is not even read for one (the keyring is not free, and a locked one waits).
func TestAnSSHRemoteOnTheForgeHostNeverTouchesTheSecretStore(t *testing.T) {
	for _, remote := range []string{"git@gitlab.example.com:g/p.git", "ssh://git@gitlab.example.com/g/p.git"} {
		store := &countingStore{token: "glpat-secret"}
		load := Loader(store, "https://gitlab.example.com")
		if got := ForRemote(remote, "https://gitlab.example.com", load); got != "" {
			t.Errorf("ForRemote(%q) = %q, want no token", remote, got)
		}
		if store.reads != 0 {
			t.Errorf("the store was read %d times for %q", store.reads, remote)
		}
	}
}
