package enginefixture_test

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
)

// The recorder cannot say which word it refuses without showing it, and it never shows it: LocateUnknownEngineIDs
// gives where each one is (the stream, the line, the column, the length) and nothing of its value.
func TestLocateUnknownEngineIDsSaysWhereAndNeverWhat(t *testing.T) {
	a, b, c := sha256Hex("first"), sha256Hex("second"), sha256Hex("third")
	ex := enginefixture.Exchange{
		Argv:   []string{"create", "cluster", "--name=x" + a},
		Stdin:  []byte("kind: Cluster\nimage: node@sha256:" + b + "\n"),
		Stdout: []byte("ok\n"),
		Stderr: []byte("ERROR: failed\n\nCommand Output: " + c + "\n" + c[:12] + "\n"),
	}
	got := enginefixture.LocateUnknownEngineIDs(ex, enginefixture.Redaction{})
	want := []enginefixture.UnknownID{
		{Stream: "argv[2]", Line: 1, Column: 9, Length: 64},
		{Stream: "stdin", Line: 2, Column: 20, Length: 64},
		{Stream: "stderr", Line: 3, Column: 17, Length: 64},
	}
	if len(got) != len(want) {
		t.Fatalf("LocateUnknownEngineIDs = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("word %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if n := enginefixture.UnknownEngineIDs(ex, enginefixture.Redaction{}); n != len(got) {
		t.Errorf("UnknownEngineIDs = %d, but %d words are located: the two must agree", n, len(got))
	}
}

func TestLocateUnknownEngineIDsSkipsWhatIsKnownAndReadsShortWordsOnlyWhenAnonymous(t *testing.T) {
	id := sha256Hex("public")
	ex := enginefixture.Exchange{Stdout: []byte(id + "\n" + sha256Hex("other")[:12])}
	if got := enginefixture.LocateUnknownEngineIDs(ex, enginefixture.Redaction{Public: []string{id}}); len(got) != 0 {
		t.Errorf("located %+v, want nothing: a public id and a short word with no Anonymous", got)
	}
	got := enginefixture.LocateUnknownEngineIDs(ex, enginefixture.Redaction{Public: []string{id}, Anonymous: 1})
	if len(got) != 1 || got[0] != (enginefixture.UnknownID{Stream: "stdout", Line: 2, Column: 1, Length: 12}) {
		t.Errorf("located %+v, want the short word on line 2 of stdout", got)
	}
}

func TestUnknownIDStringHoldsNoValue(t *testing.T) {
	id := sha256Hex("secret")
	got := enginefixture.LocateUnknownEngineIDs(enginefixture.Exchange{Stderr: []byte(id)}, enginefixture.Redaction{})
	if len(got) != 1 {
		t.Fatalf("located %+v", got)
	}
	s := got[0].String()
	if strings.Contains(s, id[:8]) || !strings.Contains(s, "stderr") || !strings.Contains(s, "line 1") || !strings.Contains(s, "64") {
		t.Errorf("String() = %q, want the stream, the line and the length and no part of the word", s)
	}
}
