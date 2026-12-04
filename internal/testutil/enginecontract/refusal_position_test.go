package enginecontract_test

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/enginecontract"
)

// A recording refused for an id nobody announced says where the word is (the stream, the line, the column,
// the length) so the one who reads the failure can find it in the tool's output, and never what it is.
func TestRecordRefusalLocatesTheUnknownIDAndNeverShowsIt(t *testing.T) {
	t.Setenv(enginecontract.ImageEnv, anonImage+recHex("the pinned image"))
	s, _ := recordingSession(t, enginecontract.Record)
	stranger := recHex("a container nobody knows")
	ex := enginefixture.Exchange{
		Argv:   []string{"create", "cluster"},
		Stderr: []byte("ERROR: failed\n\nCommand Output: " + stranger + "\n"),
	}

	rt := record(t, s, "cluster-tool", "create-port-taken", ex, enginefixture.Redaction{RunID: recRun})

	if len(rt.fatals) != 1 {
		t.Fatalf("fatals = %q, want one", rt.fatals)
	}
	msg := rt.fatals[0]
	for _, want := range []string{enginefixture.RuleUnknownEngineID, "stderr", "line 3", "column 17", "64 characters"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal %q does not say %q", msg, want)
		}
	}
	if strings.Contains(msg, stranger[:8]) {
		t.Errorf("the refusal shows part of the word: %q", msg)
	}
}
