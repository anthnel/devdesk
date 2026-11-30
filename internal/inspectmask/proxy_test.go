package inspectmask_test

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/inspectmask"
)

// OC-63a1 (DEVDESK-880), step 1: the inspect of a cluster node created behind an authenticated
// proxy. The tool copies HTTPS_PROXY, HTTP_PROXY, NO_PROXY into the node's Config.Env; the
// credentials of the URL must never reach the screen (OC-13 masks by name, secretenv decides).

func TestTheProxyOfANodeIsMaskedInItsInspect(t *testing.T) {
	const credential = "s3cr3t-canary"
	raw := `[{"Config":{"Env":["PATH=/usr/bin","HTTPS_PROXY=http://user:` + credential + `@proxy.invalid:3128",` +
		`"http_proxy=http://user:` + credential + `@proxy.invalid:3128","NO_PROXY=localhost,10.0.0.0/8","LOG_LEVEL=info"]}}]`

	out, hidden, err := inspectmask.Container([]byte(raw), nil)
	if err != nil {
		t.Fatalf("Container: %v", err)
	}
	if strings.Contains(string(out), credential) {
		t.Errorf("the credential of the proxy is in the masked inspect:\n%s", out)
	}
	if hidden != 3 {
		t.Errorf("hidden = %d, want 3 (HTTPS_PROXY, http_proxy, NO_PROXY)", hidden)
	}
	for _, kept := range []string{"PATH=/usr/bin", "LOG_LEVEL=info"} {
		if !strings.Contains(string(out), kept) {
			t.Errorf("%q was masked: PROXY is a name pattern, not a switch", kept)
		}
	}
}
