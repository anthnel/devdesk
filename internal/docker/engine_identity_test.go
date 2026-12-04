package docker

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
)

// What an engine is, asked in production code so that a package other than this one (the contracts of the
// cluster tool, which must not spell an engine argv: guards G2 and G3) can ask it:
//
//	type Identity struct {
//		Version  string // the client version; for Docker the server's, which must be the same
//		Rootless bool
//	}
//	func EngineIdentity(ctx context.Context) (Identity, error)
//
// It asks the engine in use (engine.Current) the two questions the probe of the contracts has always asked
// (probeArgv in contract_support_internal_test.go: the version, then the mode), nothing else, reads stdout only,
// and does not change which engine is in use. The probe of the contracts calls it, so there is one source: a
// change of a template here is a change of that probe, and the strict stub says which argv was sent.

func TestEngineIdentityAsksExactlyTheTwoQuestionsOfItsEngine(t *testing.T) {
	tests := []struct {
		name          string
		tool          enginefixture.Tool
		version, mode string // what the engine answers
		want          Identity
	}{
		{"docker N, rootful", enginefixture.Docker, "29.10.1 29.10.1\n", `["name=seccomp,profile=builtin"]` + "\n", Identity{Version: "29.10.1"}},
		{"docker N-1, rootless", enginefixture.Docker, "28.5.2 28.5.2\n", `["name=seccomp,profile=builtin","name=rootless"]` + "\n", Identity{Version: "28.5.2", Rootless: true}},
		{"docker, a security option that only mentions rootless", enginefixture.Docker, "29.10.1 29.10.1\n", `["name=seccomp,profile=rootless","name=notrootless"]` + "\n", Identity{Version: "29.10.1"}},
		{"podman N, rootless", enginefixture.Podman, "6.2.1\n", "true\n", Identity{Version: "6.2.1", Rootless: true}},
		{"podman N-1, rootful", enginefixture.Podman, "5.8.11\n", "false\n", Identity{Version: "5.8.11"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			versionArgv, modeArgv := probeArgv(tt.tool)
			s := stubStrict(t,
				reply{argv: versionArgv, out: tt.version},
				reply{argv: modeArgv, out: tt.mode},
			)
			useEngine(t, string(tt.tool))

			got, err := EngineIdentity(context.Background())

			if err != nil || got != tt.want {
				t.Errorf("EngineIdentity() = %+v, %v, want %+v", got, err, tt.want)
			}
			if len(s.calls) != 2 {
				t.Errorf("EngineIdentity ran %d invocations, want exactly 2: %v", len(s.calls), s.calls)
			}
			if name := engine.Current().Name; name != string(tt.tool) {
				t.Errorf("engine.Current() = %q after the call, want %q: asking the engine is not choosing it", name, tt.tool)
			}
		})
	}
}

// The engine in use is the only one asked: with Podman in use the Docker questions are never sent.
func TestEngineIdentityTakesItsQuestionsFromTheEngineInUse(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		versionArgv, modeArgv := probeArgv(enginefixture.Tool(shape.Name))
		answers := map[string][2]string{
			engine.Docker: {"29.10.1 29.10.1\n", "[]\n"},
			engine.Podman: {"6.2.1\n", "true\n"},
		}[shape.Name]
		s := stubStrict(t, reply{argv: versionArgv, out: answers[0]}, reply{argv: modeArgv, out: answers[1]})

		got, err := EngineIdentity(context.Background())

		if err != nil || got.Version == "" {
			t.Errorf("EngineIdentity() = %+v, %v, want the version of %s", got, err, shape.Name)
		}
		if len(s.calls) != 2 {
			t.Errorf("EngineIdentity ran %d invocations, want exactly 2: %v", len(s.calls), s.calls)
		}
	})
}

func TestEngineIdentityFailsWhenTheEngineDoesNotAnswer(t *testing.T) {
	tests := []struct {
		name    string
		tool    enginefixture.Tool
		stub    *stubRunner
		wantErr string
	}{
		{"the version call fails", enginefixture.Podman,
			&stubRunner{output: map[string][]byte{"version": []byte("cannot connect")}, err: map[string]error{"version": errExit}}, ""},
		{"the info call fails", enginefixture.Docker,
			&stubRunner{output: map[string][]byte{"version": []byte("29.10.1 29.10.1\n")}, err: map[string]error{"info": errExit}}, ""},
		{"docker client and server differ", enginefixture.Docker,
			&stubRunner{output: map[string][]byte{"version": []byte("29.10.1 28.5.2\n"), "info": []byte("[]")}}, "client and server differ"},
		{"podman answers something that is not a mode", enginefixture.Podman,
			&stubRunner{output: map[string][]byte{"version": []byte("6.2.1\n"), "info": []byte("maybe\n")}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub(t, tt.stub)
			useEngine(t, string(tt.tool))

			got, err := EngineIdentity(context.Background())

			if err == nil {
				t.Fatalf("EngineIdentity() = %+v, want an error", got)
			}
			if tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("EngineIdentity() error = %q, want it to contain %q", err, tt.wantErr)
			}
			if got != (Identity{}) {
				t.Errorf("EngineIdentity() = %+v with an error, want the zero Identity", got)
			}
		})
	}
}

// A context that ended is not an engine that answered: nothing is asked.
func TestEngineIdentityDoesNotAskWithAnEndedContext(t *testing.T) {
	s := stubStrict(t)
	useEngine(t, engine.Docker)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := EngineIdentity(ctx)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("EngineIdentity() error = %v, want context.Canceled", err)
	}
	if len(s.calls) != 0 {
		t.Errorf("EngineIdentity ran %v with a context that had ended", s.calls)
	}
}

// The contracts of this package and the cluster contracts share one reading: probeEngine is EngineIdentity of
// the tool it was asked about, in the shape enginecontract wants.
func TestTheProbeOfTheContractsReadsTheEngineThroughEngineIdentity(t *testing.T) {
	versionArgv, modeArgv := probeArgv(enginefixture.Podman)
	stubStrict(t, reply{argv: versionArgv, out: "6.2.1\n"}, reply{argv: modeArgv, out: "true\n"})
	useEngine(t, engine.Docker) // the engine in use is the other one: the probe pins the one it was asked about

	got, err := probeEngine(enginefixture.Podman)

	if err != nil || got.Version != "6.2.1" || got.Mode != enginefixture.Rootless {
		t.Fatalf("probeEngine(podman) = %+v, %v", got, err)
	}
	source, readErr := readFileForTest("contract_support_test.go")
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(source, "EngineIdentity(") {
		t.Error("contract_support_test.go never calls EngineIdentity: the questions of the probe are asked in two places")
	}
	for _, spelled := range []string{`"{{.Client.Version}}`, `"{{json .SecurityOptions}}"`, `{{.Host.Security.Rootless}}`} {
		if strings.Contains(source, spelled) {
			t.Errorf("contract_support_test.go still spells the probe question %s: it lives in engine_identity.go", spelled)
		}
	}
}

func readFileForTest(name string) (string, error) {
	data, err := os.ReadFile(name)
	return string(data), err
}
