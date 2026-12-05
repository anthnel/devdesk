package gitaudit

import (
	"slices"
	"sort"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// The audit and the rule that holds a forge token back from a repository that shapes its
// connection (internal/gitexec, token.go) read one list, which gitexec owns: the audit imports
// it, the executor cannot import the audit. This test keeps the two from drifting: every shape
// the executor stands for is Refused by the audit whatever its value (a boolean, a variable
// that has no good value), and the audit refuses on the network grounds no other `http` or
// `remote` shape than those it lists beside them.
func TestTheAuditAndTheTokenRuleShareTheirConnectionList(t *testing.T) {
	want := gitexec.ConnectionShapes()
	for _, shape := range want {
		r, ok := exact[shape]
		if !ok {
			t.Errorf("%s is a setting that holds the token back and the audit has no rule for it", shape)
			continue
		}
		if r.refine != nil {
			continue // the verification switches: Safe only when true, Refused otherwise
		}
		if r.class != Refused || r.reason != ReasonNetwork {
			t.Errorf("%s: the audit says %v / %v, want Refused for the network", shape, r.class, r.reason)
		}
	}
	// the other direction: the network refusals of the http and remote sections are the list
	var audit []string
	for shape, r := range exact {
		if r.class == Refused && r.reason == ReasonNetwork && (hasPrefix(shape, "http.") || hasPrefix(shape, "remote.")) {
			audit = append(audit, shape)
		}
	}
	extras := map[string]bool{"remote.<name>.lfsurl": true, "remote.<name>.lfspushurl": true}
	var unexpected []string
	for _, shape := range audit {
		if !slices.Contains(want, shape) && !extras[shape] {
			unexpected = append(unexpected, shape)
		}
	}
	sort.Strings(unexpected)
	if len(unexpected) > 0 {
		t.Errorf("the audit refuses %q for the network and the token rule does not know them: add them to gitexec's list or give them another reason", unexpected)
	}
}

func hasPrefix(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }
