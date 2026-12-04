package netproxy

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// OC-87f (DEVDESK-985): variable names are case insensitive on Windows, and the seam envGOOS
// (runtime.GOOS by default) selects the rule Forward.Environ applies. On "windows" it removes the
// six forwarded names in any case (`Http_Proxy` included) before it writes the pairs; on any other
// value the exact rule applies.

// useEnvGOOS makes Environ follow the naming rules of goos until the test ends.
func useEnvGOOS(t *testing.T, goos string) {
	t.Helper()
	previous := envGOOS
	envGOOS = goos
	t.Cleanup(func() { envGOOS = previous })
}

// names returns the names of the entries, in order.
func names(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		out = append(out, name)
	}
	return out
}

func TestForwardEnvironReplacesLowerCaseProxyOnWindows(t *testing.T) {
	const proxy = "http://user:" + canary.Value + "@proxy:3128"
	const stale = "http://stale:9"
	useEnvGOOS(t, "windows")
	f := forwardOf(map[string]string{"HTTPS_PROXY": proxy, "NO_PROXY": "corp.test"})
	base := []string{
		`Path=C:\bin`,
		"http_proxy=" + stale,
		"Http_Proxy=" + stale,
		"HTTP_PROXY=" + stale,
		"Https_Proxy=" + stale,
		"https_proxy=" + stale,
		"No_Proxy=" + stale,
		"ALL_PROXY=http://kept:5",
		`=C:=C:\keep`,
	}
	snapshot := slices.Clone(base)

	got := f.Environ(base)

	// Every inherited spelling of the six names is gone, the pairs are written once each and
	// what is not a proxy variable stays, the entry with no name included.
	want := []string{
		`Path=C:\bin`, "ALL_PROXY=http://kept:5", `=C:=C:\keep`,
		"HTTPS_PROXY=" + proxy, "https_proxy=" + proxy,
		"NO_PROXY=corp.test", "no_proxy=corp.test",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Environ(base) =\n  %v\nwant\n  %v", names(got), names(want))
	}
	for _, kv := range got {
		if strings.Contains(kv, stale) {
			t.Errorf("a stale proxy variable survived: %q", names(got))
			break
		}
	}
	if !slices.Equal(base, snapshot) {
		t.Errorf("Environ modified its argument: %v, was %v", base, snapshot)
	}
	// S9: the credential is a value of the child's environment and of nothing else: there is no
	// argv here, and no entry but the proxy pair carries it.
	var carriers []string
	for _, kv := range got {
		if strings.Contains(kv, canary.Value) {
			name, _, _ := strings.Cut(kv, "=")
			carriers = append(carriers, name)
		}
	}
	if !slices.Equal(carriers, []string{"HTTPS_PROXY", "https_proxy"}) {
		t.Errorf("the credential is in the entries %v, want HTTPS_PROXY and https_proxy only", carriers)
	}
	canary.AssertPresent(t, canary.Lines("child environment", func() []string { return got }))
}

// On a platform where names are exact, a spelling that is not one of the six is another variable.
func TestForwardEnvironKeepsOtherSpellingsOutsideWindows(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			useEnvGOOS(t, goos)
			f := forwardOf(map[string]string{"HTTPS_PROXY": "http://new:1"})
			base := []string{
				"Http_Proxy=http://kept-a:1",
				"Https_Proxy=http://kept-b:2",
				"No_Proxy=kept-c",
				"HTTP_PROXY=http://stale:9",
				"https_proxy=http://stale:8",
				"PATH=/bin",
			}

			got := f.Environ(base)

			want := []string{
				"Http_Proxy=http://kept-a:1", "Https_Proxy=http://kept-b:2", "No_Proxy=kept-c", "PATH=/bin",
				"HTTPS_PROXY=http://new:1", "https_proxy=http://new:1",
			}
			if !slices.Equal(got, want) {
				t.Errorf("Environ(base) =\n  %v\nwant\n  %v", got, want)
			}
		})
	}
}
