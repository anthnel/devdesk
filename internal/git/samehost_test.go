package git

import "testing"

// Only A-Z fold in a host: anything else names another one (DEVDESK-1075).
func TestSameHostDoesNotFoldAHostOutsideASCII(t *testing.T) {
	for remote, forge := range map[string]string{
		"https://gİtlab.test/a.git":      "https://gitlab.test",
		"https://g%C4%B0tlab.test/a.git": "https://gitlab.test",
		"https://K.test/a.git":           "https://k.test",
	} {
		if SameHost(remote, forge) {
			t.Errorf("SameHost(%q, %q) = true", remote, forge)
		}
	}
	if !SameHost("https://GitLab.test/a.git", "https://gitlab.test") {
		t.Error("SameHost must still ignore the case of A-Z")
	}
}
