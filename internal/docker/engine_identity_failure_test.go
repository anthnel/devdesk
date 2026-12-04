package docker

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// A failed question is built like the failure of any read: an engine that could not be asked is an
// *UnavailableError, and what the engine printed on stderr reaches LogText() and never Error().
func TestEngineIdentityFailureKeepsTheEnginesWordsOutOfError(t *testing.T) {
	const secret = "token-ghp-canary"
	stub(t, &stubRunner{err: map[string]error{"version": &exec.ExitError{
		Stderr: []byte("Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running? " + secret + "\n"),
	}}})
	useEngine(t, engine.Docker)

	_, err := EngineIdentity(context.Background())

	var unavailable *UnavailableError
	if !errors.As(err, &unavailable) || unavailable.Reason != EngineUnreachable {
		t.Fatalf("EngineIdentity() error = %v, want an *UnavailableError of reason unreachable", err)
	}
	if strings.Contains(err.Error(), "daemon") || strings.Contains(err.Error(), secret) {
		t.Errorf("Error() = %q, want none of the engine's words", err.Error())
	}
	if sentence, ok := UnavailableMessage(err); !ok || !strings.Contains(sentence, "Docker") {
		t.Errorf("UnavailableMessage() = %q, %v, want the fixed sentence of the class", sentence, ok)
	}
}

// An unclassified failure still keeps stderr out of Error().
func TestEngineIdentityUnclassifiedFailureKeepsStderrInTheLogText(t *testing.T) {
	stub(t, &stubRunner{
		output: map[string][]byte{"version": []byte("29.10.1 29.10.1\n")},
		err:    map[string]error{"info": &exec.ExitError{Stderr: []byte("something odd happened\n")}},
	})
	useEngine(t, engine.Docker)

	_, err := EngineIdentity(context.Background())

	if err == nil {
		t.Fatal("EngineIdentity() = nil, want an error")
	}
	if strings.Contains(err.Error(), "something odd") {
		t.Errorf("Error() = %q holds the engine's stderr", err.Error())
	}
	if text := LogText(err); !strings.Contains(text, "something odd") {
		t.Errorf("LogText() = %q, want the engine's line", text)
	}
}
