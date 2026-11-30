package secretenv_test

import (
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/secretenv"
)

// OC-63a1 (DEVDESK-880), step 1 (plan 63a X4, lot 5 decision 8.b): a cluster node is created behind
// the proxy of the machine, and the tool copies the proxy variables into the node's Config.Env. A
// proxy with credentials (http://user:secret@proxy:3128) would then be shown by the container
// inspect, which masks by variable NAME only. PROXY joins the default patterns, so HTTPS_PROXY,
// http_proxy, ALL_PROXY and NO_PROXY are masked. NO_PROXY holds no credential and is masked too:
// a harmless value hidden is accepted, as KEYBOARD_LAYOUT is, because the rule is by name only.
//
// Needs, to go green: "PROXY" in defaultPatterns (internal/secretenv/secretenv.go), after the five
// existing patterns.

func TestProxyVariablesAreMasked(t *testing.T) {
	for _, name := range []string{
		"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY",
		"https_proxy", "http_proxy", "all_proxy", "no_proxy",
		"Https_Proxy", "FTP_PROXY", "MY_PROXY_URL",
	} {
		t.Run(name, func(t *testing.T) {
			if !secretenv.Default().Sensitive(name) {
				t.Errorf("Default().Sensitive(%q) = false: a proxy URL may carry credentials", name)
			}
			if !(*secretenv.Matcher)(nil).Sensitive(name) {
				t.Errorf("the nil matcher does not apply the default for %q", name)
			}
		})
	}
}

// The five patterns that existed keep classifying what they did, and an ordinary name stays clear:
// PROXY is a substring pattern, not a switch that masks everything.
func TestTheFiveExistingPatternsAreUnchanged(t *testing.T) {
	for name, want := range map[string]bool{
		"API_TOKEN": true, "DB_PASSWORD": true, "AWS_SECRET_ACCESS_KEY": true, "SSH_KEY": true, "GITHUB_CREDENTIALS": true,
		"LOG_LEVEL": false, "PATH": false, "HOME": false, "HOSTNAME": false, "LANG": false, "KUBECONFIG": false,
	} {
		if got := secretenv.Default().Sensitive(name); got != want {
			t.Errorf("Default().Sensitive(%q) = %v, want %v", name, got, want)
		}
	}
}

// DefaultPatterns lists the five patterns and then PROXY: the list the help and the docs quote.
func TestProxyIsTheSixthDefaultPattern(t *testing.T) {
	got := secretenv.DefaultPatterns()
	want := []string{"TOKEN", "SECRET", "PASSWORD", "KEY", "CREDENTIAL", "PROXY"}
	if !slices.Equal(got, want) {
		t.Errorf("DefaultPatterns() = %v, want %v", got, want)
	}
}

// containers.sensitive_env only ADDS (the matcher of New never removes a default), so a user list
// that does not name the proxy still masks it. (The plan words this "an explicit list replaces the
// defaults"; the code and OC-12 criterion 3 say it adds, and a test cannot assert both.)
func TestAUserListKeepsTheProxyMasked(t *testing.T) {
	m, err := secretenv.New([]string{"^CORP_"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for name, want := range map[string]bool{"HTTPS_PROXY": true, "NO_PROXY": true, "CORP_REGION": true, "LOG_LEVEL": false} {
		if got := m.Sensitive(name); got != want {
			t.Errorf("Sensitive(%q) = %v, want %v", name, got, want)
		}
	}
	// An invalid entry never lowers the masking.
	bad, err := secretenv.New([]string{"["})
	if err == nil {
		t.Fatal("an invalid entry was accepted")
	}
	if !bad.Sensitive("HTTPS_PROXY") {
		t.Error("an invalid entry made the proxy visible")
	}
}
