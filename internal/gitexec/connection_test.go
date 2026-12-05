package gitexec

import "testing"

func TestRedirectsConnection(t *testing.T) {
	for _, tt := range []struct {
		key, value string
		want       bool
	}{
		{"http.proxy", "http://p", true},
		{"http.https://forge.example/.proxy", "http://p", true},
		{"remote.origin.proxy", "http://p", true},
		{"remote.origin.proxyauthmethod", "basic", true},
		{"http.curloptresolve", "a:1:127.0.0.1", true},
		{"http.extraheader", "X: 1", true},
		{"http.sslcainfo", "/x", true},
		{"http.cookiefile", "/x", true},
		{"http.followredirects", "true", true},
		{"http.proactiveauth", "basic", true},
		{"http.sslverify", "false", true},
		{"http.sslverify", "0", true},
		{"http.sslverify", "", true},
		{"http.sslverify", "true", false},
		{"http.sslverify", "Yes", false},
		{"http.https://forge.example/.sslverify", "off", true},
		{"http.proxysslverify", "no", true},
		{"http.lowspeedlimit", "1", false},
		{"http.postbuffer", "1", false},
		{"remote.origin.url", "https://x", false},
		{"remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*", false},
		{"core.sshcommand", "ssh", false},
		{"url.https://x/.insteadof", "y", false},
	} {
		if got := redirectsConnection(tt.key, tt.value); got != tt.want {
			t.Errorf("redirectsConnection(%q, %q) = %v, want %v", tt.key, tt.value, got, tt.want)
		}
	}
}
