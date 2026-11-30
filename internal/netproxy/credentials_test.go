package netproxy

import (
	"fmt"
	"strings"
	"testing"
)

// OC-59b3a (DEVDESK-970), step A6, first half (plan E27): a creation of a local cluster hands the
// proxy of the user to a tool that copies it into the node, so the confirmation warns when the
// proxy carries credentials. The warning needs one fact from here:
//
//	func (f Forward) HasCredentials() bool
//
// true when a proxy value (NO_PROXY aside) carries credentials, read exactly as Redactor reads them
// (a value Redactor would change is a value that has credentials), the value itself never exposed.
// There is one reading of credentials in the module: no second URL analysis elsewhere.

const credentialCanary = "canary-s3cr3t-7f3a"

func TestHasCredentials(t *testing.T) {
	for _, tt := range []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"user and password", map[string]string{"HTTPS_PROXY": "http://user:" + credentialCanary + "@proxy:3128"}, true},
		{"no credentials", map[string]string{"HTTPS_PROXY": "http://proxy:3128"}, false},
		{"a user name only", map[string]string{"HTTPS_PROXY": "http://user@proxy:3128"}, true},
		{"a value that is not a URL, with an at sign", map[string]string{"HTTPS_PROXY": "user:pa/ss@proxy:3128"}, true},
		{"a bare host and port", map[string]string{"HTTPS_PROXY": "proxy:3128"}, false},
		{"credentials in HTTP_PROXY only", map[string]string{"HTTP_PROXY": "http://user:" + credentialCanary + "@proxy:3128"}, true},
		{"credentials in HTTP_PROXY, none in HTTPS_PROXY", map[string]string{"HTTP_PROXY": "http://u:" + credentialCanary + "@h1:81", "HTTPS_PROXY": "http://h2:82"}, true},
		{"credentials in HTTPS_PROXY, none in HTTP_PROXY", map[string]string{"HTTP_PROXY": "http://h1:81", "HTTPS_PROXY": "http://u:" + credentialCanary + "@h2:82"}, true},
		{"the lower case name", map[string]string{"https_proxy": "http://user:" + credentialCanary + "@proxy:3128"}, true},
		{"the lower case name, no credentials", map[string]string{"https_proxy": "http://proxy:3128"}, false},
		{"credentials only in NO_PROXY", map[string]string{"NO_PROXY": "user:" + credentialCanary + "@host,.local"}, false},
		{"credentials in NO_PROXY, none in the proxy", map[string]string{"HTTPS_PROXY": "http://proxy:3128", "no_proxy": "u:" + credentialCanary + "@h"}, false},
		{"no variable", map[string]string{}, false},
		{"an empty value", map[string]string{"HTTPS_PROXY": ""}, false},
		{"an unrelated variable", map[string]string{"ALL_PROXY": "http://user:" + credentialCanary + "@proxy:3128", "FTP_PROXY": "http://u:p@h"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := forwardOf(tt.env)
			if got := f.HasCredentials(); got != tt.want {
				t.Errorf("HasCredentials = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHasCredentialsOfTheZeroValue(t *testing.T) {
	var f Forward
	if f.HasCredentials() {
		t.Error("the zero Forward reports credentials")
	}
}

// The reading is Redactor's: for every value, "has credentials" is "Redact changes the raw value".
// The edge cases of the redaction tests (an empty userinfo, an empty password, a short password, a
// user name alone, a value that cannot be parsed) are in the table, so a second, different reading
// of credentials cannot pass.
func TestHasCredentialsIsTheReadingOfRedact(t *testing.T) {
	for _, value := range []string{
		"http://user:s3cr3t%40x@proxy:3128",
		"http://proxy:3128",
		"http://@proxy:3128",
		"http://:@proxy:3128",
		"http://tokenvalue:@proxy:3128",
		"http://u:ab@proxy:3128",
		"http://me@proxy:3128",
		"http://us%65r:secretpw@proxy:3128",
		"http://user:secretpw@",
		"user:pa/ss@proxy:3128",
		"proxy:3128",
		"socks5://user:" + credentialCanary + "@proxy:1080",
		"https://proxy.example.com:8443",
		"http://[::1]:3128",
		"http://user:" + credentialCanary + "@[::1]:3128",
	} {
		for _, variable := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
			f := forwardOf(map[string]string{variable: value})
			changed := f.Redact(value) != value
			if got := f.HasCredentials(); got != changed {
				t.Errorf("%s=%q: HasCredentials = %v but Redact changes the value: %v", variable, value, got, changed)
			}
		}
	}
}

// Asking never exposes anything and never changes what is held: the value does not appear in any
// rendering of the Forward before or after the call, and Environ still returns it for the child.
func TestHasCredentialsExposesNothing(t *testing.T) {
	raw := "http://user:" + credentialCanary + "@proxy:3128"
	f := forwardOf(map[string]string{"HTTPS_PROXY": raw})
	before := fmt.Sprint(f)

	got := f.HasCredentials()

	if !got {
		t.Fatal("HasCredentials = false for a proxy with credentials")
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		if text := fmt.Sprintf(verb, f); strings.Contains(text, credentialCanary) {
			t.Errorf("%s of the Forward shows the credential: %q", verb, text)
		}
	}
	if fmt.Sprint(f) != before {
		t.Errorf("the Forward prints differently after the call: %q then %q", before, fmt.Sprint(f))
	}
	env := f.Environ(nil)
	found := false
	for _, kv := range env {
		if kv == "HTTPS_PROXY="+raw {
			found = true
		}
	}
	if !found {
		t.Errorf("Environ = %v, want the raw value still handed to the child", env)
	}
}
