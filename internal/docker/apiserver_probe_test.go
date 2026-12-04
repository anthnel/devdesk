package docker

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-70 (DEVDESK-888): the probe that says "the API server of this cluster answers", run INSIDE the control-plane
// node, so no credential leaves it and no port of the host is involved. A connection to the published port
// proves nothing (the engine's proxy accepts it before the API server listens) and a TLS handshake needs the
// CA of the kubeconfig DevDesk never reads. The probe asks the node's own client for /readyz, which answers
// 200 "ok" only once the API server is ready, RBAC bootstrap included.
//
// Needs, in internal/docker/apiserver_probe.go (a new file):
//
//	// ProbeAPIReady runs `exec <id> kubectl --kubeconfig <kubeconfig> get --raw /readyz` in a container of a
//	// local cluster: ready is true only for exit 0 with stdout "ok" (after a trim). Any other exit of a command
//	// that ran is "not yet" (false, nil). A malformed ID or kubeconfig builds nothing; an engine that cannot be
//	// asked returns its *UnavailableError; an ended context returns its error. Each probe is bounded by its own
//	// deadline (10 s), below the one of the context.
//	func ProbeAPIReady(ctx context.Context, id, kubeconfig string) (ready bool, err error)
//	var ErrInvalidNodeKubeconfig = errors.New("invalid node kubeconfig path") // absolute, [A-Za-z0-9._/-], no leading "-"
//
// The argv is constant: no -t, no -i, no -u, no environment, the two words --kubeconfig and the path apart.

const (
	probeNodeID     = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	probeKubeconfig = "/etc/kubernetes/admin.conf"
)

func apiProbeArgv(id, kubeconfig string) []string {
	return []string{"exec", id, "kubectl", "--kubeconfig", kubeconfig, "get", "--raw", "/readyz"}
}

func TestProbeAPIReadyRunsOneExactArgv(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		s := stubStrict(t, reply{argv: apiProbeArgv(probeNodeID, probeKubeconfig), out: "ok\n"})

		ready, err := ProbeAPIReady(context.Background(), probeNodeID, probeKubeconfig)

		if err != nil || !ready {
			t.Fatalf("ProbeAPIReady = (%v, %v), want (true, nil)", ready, err)
		}
		if len(s.calls) != 1 {
			t.Fatalf("the engine was started %d times, want 1: %v", len(s.calls), s.calls)
		}
		call := s.calls[0]
		if call.Env != nil || call.Stdin != "" || call.Helper != "" {
			t.Errorf("the call carries an environment, stdin or a helper: %+v", call)
		}
		if call.Combined {
			t.Error("the probe reads the combined output: stderr noise (a warning) would turn ok into not ready")
		}
	})
}

// Each probe is bounded: a node that stops answering must not hold the wait for the API server for good. The
// caller's own deadline, shorter, stays the one that counts.
func TestProbeAPIReadyBoundsEachProbe(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		s := stubStrict(t, reply{argv: apiProbeArgv(probeNodeID, probeKubeconfig), out: "ok\n"})

		if _, err := ProbeAPIReady(context.Background(), probeNodeID, probeKubeconfig); err != nil {
			t.Fatal(err)
		}

		if len(s.calls) != 1 || s.calls[0].Ctx == nil {
			t.Fatalf("calls = %v, want one carrying a context (a cancelled wait must leave no process behind)", s.calls)
		}
		deadline, ok := s.calls[0].Ctx.Deadline()
		if !ok {
			t.Fatal("the probe has no deadline of its own")
		}
		if left := time.Until(deadline); left <= 0 || left > 10*time.Second {
			t.Errorf("the probe deadline is in %v, want within 10 s", left)
		}
	})

	t.Run("a shorter deadline of the caller wins", func(t *testing.T) {
		s := stubStrict(t, reply{argv: apiProbeArgv(probeNodeID, probeKubeconfig), out: "ok\n"})
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		if _, err := ProbeAPIReady(ctx, probeNodeID, probeKubeconfig); err != nil {
			t.Fatal(err)
		}

		if len(s.calls) != 1 || s.calls[0].Ctx == nil {
			t.Fatalf("calls = %v, want one carrying a context", s.calls)
		}
		deadline, ok := s.calls[0].Ctx.Deadline()
		if left := time.Until(deadline); !ok || left > 2*time.Second {
			t.Errorf("the probe deadline is in %v (set: %v), want no later than the caller's 2 s", left, ok)
		}
	})
}

// Ready is exit 0 AND "ok": the exit code alone is not the answer of /readyz, and a text alone is not an exit.
// A command that ran and failed is "not yet", never an error: the API server is still starting, and
// kubectl says so in as many ways as the server has reasons. Exit codes are real (fakecli), not stubbed.
func TestProbeAPIReadyIsReadyOnlyOnExitZeroAndOk(t *testing.T) {
	const forbidden = "Error from server (Forbidden): forbidden: User \"system:anonymous\" cannot get path \"/readyz\"\n"
	const notReady = "Error from server (InternalError): an error on the server (\"[-]poststarthook/rbac/bootstrap-roles failed: reason withheld\\nreadyz check failed\") has prevented the request from succeeding\n"
	tests := []struct {
		name   string
		reply  fakecli.Reply
		wantOK bool
	}{
		{"ok", fakecli.Reply{Stdout: "ok"}, true},
		{"ok and a line feed", fakecli.Reply{Stdout: "ok\n"}, true},
		{"ok with spaces around", fakecli.Reply{Stdout: "  ok \r\n"}, true},
		{"ok and noise on stderr", fakecli.Reply{Stdout: "ok\n", Stderr: "Defaulted container warning\n"}, true},
		{"nothing", fakecli.Reply{}, false},
		{"another word", fakecli.Reply{Stdout: "okay\n"}, false},
		{"the verbose answer", fakecli.Reply{Stdout: "[+]ping ok\n[+]log ok\nreadyz check passed\n"}, false},
		{"ok twice", fakecli.Reply{Stdout: "ok\nok\n"}, false},
		{"exit 1, the answer says Forbidden", fakecli.Reply{Stderr: forbidden, Exit: 1}, false},
		{"exit 1, the server answers 500", fakecli.Reply{Stderr: notReady, Exit: 1}, false},
		{"exit 1, and ok on stdout", fakecli.Reply{Stdout: "ok\n", Exit: 1}, false},
		{"exit 126, the binary cannot run", fakecli.Reply{Stderr: "OCI runtime exec failed: exec failed: unable to start container process: exec: \"kubectl\": executable file not found in $PATH: unknown\n", Exit: 126}, false},
		{"exit 137", fakecli.Reply{Exit: 137}, false},
		// What kubectl itself says while the API server is not there yet: the command ran, the engine is fine.
		{"exit 1, the connection was refused", fakecli.Reply{Stderr: "The connection to the server localhost:8080 was refused - did you specify the right host or port?\n", Exit: 1}, false},
		{"exit 1, the server cannot be dialed", fakecli.Reply{Stderr: "Unable to connect to the server: dial tcp 10.89.0.2:6443: connect: connection refused\n", Exit: 1}, false},
		{"exit 1, the server cannot be reached", fakecli.Reply{Stderr: "Unable to connect to the server: dial tcp 127.0.0.1:6443: i/o timeout\n", Exit: 1}, false},
		// An exit code of the command (126: cannot run, 127: not found) is never the engine's, whatever it printed:
		// a node may well print the words of an engine.
		{"exit 126, with the words of an unreachable docker", fakecli.Reply{Stderr: "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\n", Exit: 126}, false},
		{"exit 127, with the words of an unreachable podman", fakecli.Reply{Stderr: "Error: unable to connect to Podman socket: failed to connect: dial unix /run/podman/podman.sock: connect: no such file or directory\n", Exit: 127}, false},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fakecli.Install(t, fakecli.Scenario{{Tool: shape.Binary, Args: apiProbeArgv(probeNodeID, probeKubeconfig), Reply: tt.reply}}, shape.Binary)
				useRealRunner(t)

				ready, err := ProbeAPIReady(context.Background(), probeNodeID, probeKubeconfig)

				if err != nil {
					t.Errorf("ProbeAPIReady = (%v, %v), want no error: a command that ran and failed is \"not yet\"", ready, err)
				}
				if ready != tt.wantOK {
					t.Errorf("ready = %v, want %v", ready, tt.wantOK)
				}
			})
		}
	})
}

func TestProbeAPIReadyRefusesAMalformedID(t *testing.T) {
	for _, id := range []string{"", "abc", "-f", "--help", "ABCDEF0123456789", probeNodeID + "0", "dev-control-plane", "0123456789ab; rm"} {
		t.Run(id, func(t *testing.T) {
			s := stubStrict(t) // no argv declared: any call fails the test

			ready, err := ProbeAPIReady(context.Background(), id, probeKubeconfig)

			if !errors.Is(err, ErrInvalidContainerID) || ready {
				t.Errorf("ProbeAPIReady(%q) = (%v, %v), want (false, ErrInvalidContainerID)", id, ready, err)
			}
			if len(s.calls) != 0 {
				t.Errorf("%d call(s) built for a malformed ID: %v", len(s.calls), s.calls)
			}
		})
	}
}

func TestProbeAPIReadyRefusesAKubeconfigThatReadsAsAnOption(t *testing.T) {
	for _, path := range []string{
		"", "-x", "--kubeconfig=/etc/x", "rel/path", "admin.conf", "./admin.conf", "/a b", "/a\n", "/a\tb", "/a;b", "/a$(b)", "/a`b`", "/é", "/a'b",
		"/" + strings.Repeat("a", 4096), // far longer than any path of a node
	} {
		t.Run(shown(path), func(t *testing.T) {
			s := stubStrict(t)

			ready, err := ProbeAPIReady(context.Background(), probeNodeID, path)

			if !errors.Is(err, ErrInvalidNodeKubeconfig) || ready {
				t.Errorf("ProbeAPIReady(%q) = (%v, %v), want (false, ErrInvalidNodeKubeconfig)", path, ready, err)
			}
			if len(s.calls) != 0 {
				t.Errorf("%d call(s) built for a path that is refused: %v", len(s.calls), s.calls)
			}
			if err != nil && strings.Contains(err.Error(), "\n") {
				t.Errorf("the error carries the line feed of the value: %q", err)
			}
		})
	}
	// And the paths that are fine: the control reading that makes the refusals above mean something.
	for _, path := range []string{probeKubeconfig, "/a", "/a/b_c-d.e/f2"} {
		s := stubStrict(t, reply{argv: apiProbeArgv(probeNodeID, path), out: "ok\n"})
		if ready, err := ProbeAPIReady(context.Background(), probeNodeID, path); err != nil || !ready {
			t.Errorf("ProbeAPIReady(%q) = (%v, %v), want (true, nil)", path, ready, err)
		}
		if len(s.calls) != 1 {
			t.Errorf("%q: %d call(s), want 1", path, len(s.calls))
		}
	}
}

// An engine that cannot be asked is not "not yet": the wait must stop and say why (OC-24), whatever the engine's
// words, and an absent binary too.
func TestProbeAPIReadyTypesAnUnavailableEngine(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, answer := range readAnswers[shape.Name] {
			t.Run(answer.name, func(t *testing.T) {
				fakecli.Install(t, fakecli.Scenario{{Tool: shape.Binary, Args: apiProbeArgv(probeNodeID, probeKubeconfig), Reply: fakecli.Reply{Stderr: answer.stderr, Exit: 1}}}, shape.Binary)
				useRealRunner(t)

				ready, err := ProbeAPIReady(context.Background(), probeNodeID, probeKubeconfig)

				var unavailable *UnavailableError
				if !errors.As(err, &unavailable) || unavailable.Reason != answer.want || ready {
					t.Errorf("ProbeAPIReady = (%v, %v), want (false, an *UnavailableError of reason %d)", ready, err, answer.want)
				}
			})
		}
		t.Run("the binary is absent", func(t *testing.T) {
			other := engine.Podman
			if shape.Name == engine.Podman {
				other = engine.Docker
			}
			fakecli.Install(t, fakecli.Scenario{}, other)
			useRealRunner(t)

			ready, err := ProbeAPIReady(context.Background(), probeNodeID, probeKubeconfig)

			var unavailable *UnavailableError
			if !errors.As(err, &unavailable) || unavailable.Reason != EngineNotFound || ready {
				t.Errorf("ProbeAPIReady = (%v, %v), want (false, EngineNotFound)", ready, err)
			}
		})
	})
}

// A context that ended answers with its own error, before anything is started: the wait of a start is cut
// by the caller, and a process must not be left behind.
func TestProbeAPIReadyHonoursAnEndedContext(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer stop()
		for name, tt := range map[string]struct {
			ctx  context.Context
			want error
		}{"cancelled": {cancelled, context.Canceled}, "expired": {expired, context.DeadlineExceeded}} {
			t.Run(name, func(t *testing.T) {
				s := stubStrict(t) // no argv declared: starting the engine fails the test

				ready, err := ProbeAPIReady(tt.ctx, probeNodeID, probeKubeconfig)

				if !errors.Is(err, tt.want) || ready {
					t.Errorf("ProbeAPIReady = (%v, %v), want (false, %v)", ready, err, tt.want)
				}
				if len(s.calls) != 0 {
					t.Errorf("%d call(s) started with a context that ended: %v", len(s.calls), s.calls)
				}
			})
		}
	})
}

// shown keeps the name of a subtest readable.
func shown(path string) string {
	if len(path) > 40 {
		return path[:20] + "...(" + strconv.Itoa(len(path)) + " bytes)"
	}
	return path
}
