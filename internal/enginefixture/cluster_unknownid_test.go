package enginefixture_test

import (
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
)

// The configuration a cluster tool reads on its stdin can name a node image by digest: the
// recorder counts the 64-hex words of the stdin like the ones of the argv, and the contract
// declares the digest of its node image public.
func TestUnknownEngineIDsReadsTheStdin(t *testing.T) {
	digest := sha256Hex("the node image")
	stranger := sha256Hex("a container of another run")
	config := "nodes:\n- role: control-plane\n  image: kindest/node:v1.37.0@sha256:" + digest + "\n"
	tests := []struct {
		name string
		ex   enginefixture.Exchange
		r    enginefixture.Redaction
		want int
	}{
		{"a stranger in the stdin", enginefixture.Exchange{Argv: []string{"create"}, Stdin: []byte("id: " + stranger)}, enginefixture.Redaction{}, 1},
		{"a node image digest nobody declared", enginefixture.Exchange{Stdin: []byte(config)}, enginefixture.Redaction{}, 1},
		{"the same digest declared public", enginefixture.Exchange{Stdin: []byte(config)}, enginefixture.Redaction{Public: []string{digest}}, 0},
		{"a declared digest and a stranger", enginefixture.Exchange{Stdin: []byte(config + stranger)}, enginefixture.Redaction{Public: []string{digest}}, 1},
		{"the digest in the argv and in the stdin", enginefixture.Exchange{Argv: []string{"--image", "x@sha256:" + digest}, Stdin: []byte(config)}, enginefixture.Redaction{}, 2},
		{"no stdin", enginefixture.Exchange{Argv: []string{"get", "clusters"}}, enginefixture.Redaction{}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := enginefixture.UnknownEngineIDs(tt.ex, tt.r); got != tt.want {
				t.Errorf("UnknownEngineIDs = %d, want %d", got, tt.want)
			}
		})
	}
}

// Anonymous ids are replaced in the argv and the answer, never in the stdin: an unknown word
// of 12 there is counted like anywhere else.
func TestUnknownEngineIDsCountsShortWordsOfTheStdinWhenAnonymous(t *testing.T) {
	short := sha256Hex("a short id")[:12]
	ex := enginefixture.Exchange{Stdin: []byte("name: " + short)}
	if got := enginefixture.UnknownEngineIDs(ex, enginefixture.Redaction{Anonymous: 1}); got != 1 {
		t.Errorf("UnknownEngineIDs = %d, want 1", got)
	}
	if got := enginefixture.UnknownEngineIDs(ex, enginefixture.Redaction{}); got != 0 {
		t.Errorf("UnknownEngineIDs without Anonymous = %d, want 0", got)
	}
}

// Whatever the stdin differs by, two fixtures of one tool and one argv are one key.
func TestReplayRefusesTwoFixturesThatDifferOnlyByTheirStdin(t *testing.T) {
	a := parseCluster(t, defaultCl())
	other := defaultCl()
	other.stdin = []byte(clusterConfig + "- role: worker\n")
	b := parseCluster(t, other)
	b.Name = "other-" + b.Name

	if _, err := enginefixture.NewReplay(a, b); err == nil {
		t.Fatal("NewReplay accepted two fixtures with the same tool and argv and another stdin")
	}
}
