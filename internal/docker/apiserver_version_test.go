package docker

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-97 (DEVDESK-1058): the version the API server of a cluster says it runs, read INSIDE the
// control-plane node like the readiness probe, so the lab can prove which Kubernetes a node image gave.

func apiVersionArgv(id, kubeconfig string) []string {
	return []string{"exec", id, "kubectl", "--kubeconfig", kubeconfig, "get", "--raw", "/version"}
}

func versionAnswer(gitVersion string) string {
	return `{"major":"1","minor":"37","gitVersion":"` + gitVersion + `","platform":"linux/amd64"}` + "\n"
}

func TestReadAPIServerVersionRunsOneExactArgvWithADeadline(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		s := stubStrict(t, reply{argv: apiVersionArgv(probeNodeID, probeKubeconfig), out: versionAnswer("v1.37.0")})

		got, err := ReadAPIServerVersion(context.Background(), probeNodeID, probeKubeconfig)

		if err != nil || got != "v1.37.0" {
			t.Fatalf("ReadAPIServerVersion = (%q, %v), want (v1.37.0, nil)", got, err)
		}
		if len(s.calls) != 1 {
			t.Fatalf("the engine was started %d times, want 1: %v", len(s.calls), s.calls)
		}
		call := s.calls[0]
		if call.Env != nil || call.Stdin != "" || call.Helper != "" || call.Combined {
			t.Errorf("the call carries an environment, stdin, a helper or reads the combined output: %+v", call)
		}
		if call.Ctx == nil {
			t.Fatal("the read carries no context")
		}
		if deadline, ok := call.Ctx.Deadline(); !ok || time.Until(deadline) > probeTimeout {
			t.Errorf("the read deadline is %v (set: %v), want within %v", time.Until(deadline), ok, probeTimeout)
		}
	})
}

func TestReadAPIServerVersionRefusesWhatIsNotAVersion(t *testing.T) {
	tests := []struct {
		name  string
		reply fakecli.Reply
	}{
		{"nothing", fakecli.Reply{}},
		{"not JSON", fakecli.Reply{Stdout: "v1.37.0\n"}},
		{"no gitVersion", fakecli.Reply{Stdout: `{"major":"1","minor":"37"}`}},
		{"gitVersion is a number", fakecli.Reply{Stdout: `{"gitVersion":137}`}},
		{"no leading v", fakecli.Reply{Stdout: versionAnswer("1.37.0")}},
		{"two numbers", fakecli.Reply{Stdout: versionAnswer("v1.37")}},
		{"a suffix", fakecli.Reply{Stdout: versionAnswer("v1.37.0-rc.1")}},
		{"a line feed and more", fakecli.Reply{Stdout: versionAnswer(`v1.37.0\nsecret`)}},
		{"a huge answer", fakecli.Reply{Stdout: `{"gitVersion":"v1.37.0","pad":"` + strings.Repeat("a", 2<<20) + `"}`}},
		{"a failed command with a good answer", fakecli.Reply{Stdout: versionAnswer("v1.37.0"), Exit: 1}},
		{"the server cannot be reached", fakecli.Reply{Stderr: "Unable to connect to the server: dial tcp 127.0.0.1:6443: i/o timeout\n", Exit: 1}},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fakecli.Install(t, fakecli.Scenario{{Tool: shape.Binary, Args: apiVersionArgv(probeNodeID, probeKubeconfig), Reply: tt.reply}}, shape.Binary)
				useRealRunner(t)

				got, err := ReadAPIServerVersion(context.Background(), probeNodeID, probeKubeconfig)

				if err == nil || got != "" {
					t.Errorf("ReadAPIServerVersion = (%q, %v), want (\"\", an error)", got, err)
				}
				if err != nil && strings.Contains(err.Error(), "secret") {
					t.Errorf("the error carries the text of the node: %q", err)
				}
			})
		}
	})
}

func TestReadAPIServerVersionBuildsNothingItCannotTrust(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name       string
		ctx        context.Context
		id         string
		kubeconfig string
		want       error
	}{
		{"an ID that reads as an option", context.Background(), "--help", probeKubeconfig, ErrInvalidContainerID},
		{"a container name", context.Background(), "dev-control-plane", probeKubeconfig, ErrInvalidContainerID},
		{"a relative kubeconfig", context.Background(), probeNodeID, "admin.conf", ErrInvalidNodeKubeconfig},
		{"a kubeconfig with a space", context.Background(), probeNodeID, "/a b", ErrInvalidNodeKubeconfig},
		{"an ended context", cancelled, probeNodeID, probeKubeconfig, context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := stubStrict(t) // no argv declared: any call fails the test

			got, err := ReadAPIServerVersion(tt.ctx, tt.id, tt.kubeconfig)

			if !errors.Is(err, tt.want) || got != "" {
				t.Errorf("ReadAPIServerVersion = (%q, %v), want (\"\", %v)", got, err, tt.want)
			}
			if len(s.calls) != 0 {
				t.Errorf("%d call(s) built: %v", len(s.calls), s.calls)
			}
		})
	}
}

func TestReadAPIServerVersionTypesAnUnavailableEngine(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, answer := range readAnswers[shape.Name] {
			t.Run(answer.name, func(t *testing.T) {
				fakecli.Install(t, fakecli.Scenario{{Tool: shape.Binary, Args: apiVersionArgv(probeNodeID, probeKubeconfig), Reply: fakecli.Reply{Stderr: answer.stderr, Exit: 1}}}, shape.Binary)
				useRealRunner(t)

				_, err := ReadAPIServerVersion(context.Background(), probeNodeID, probeKubeconfig)

				var unavailable *UnavailableError
				if !errors.As(err, &unavailable) || unavailable.Reason != answer.want {
					t.Errorf("ReadAPIServerVersion = %v, want an *UnavailableError of reason %d", err, answer.want)
				}
			})
		}
	})
}
