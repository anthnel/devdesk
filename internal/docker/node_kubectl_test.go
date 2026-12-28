package docker

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// DEVDESK-1076 step 3: the in-node client, one argv site.

const (
	manifestMark = "kind: Namespace\nmetadata: {name: SENTINEL-MANIFEST}\n"
	reasonsPath  = "jsonpath={.items[*].status.containerStatuses[*].state.waiting.reason}"
)

func inNodeArgv(stdin bool, words ...string) []string {
	argv := []string{"exec"}
	if stdin {
		argv = append(argv, "-i")
	}
	argv = append(argv, probeNodeID, "kubectl", "--kubeconfig", probeKubeconfig)
	return append(argv, words...)
}

type inNodeCall struct {
	name string
	argv []string
	// run returns the two errors; for the pod reasons, failed is nil.
	run func(ctx context.Context, id, kubeconfig string) (failed, err error)
}

func inNodeCalls() []inNodeCall {
	return []inNodeCall{
		{"apply", inNodeArgv(true, "apply", "--server-side", "-f", "-"), func(ctx context.Context, id, kc string) (error, error) {
			return ApplyInNode(ctx, id, kc, []byte(manifestMark), time.Minute)
		}},
		{"wait", inNodeArgv(false, "wait", "--for=condition=Accepted", "--timeout=60s", "gatewayclass/traefik"), func(ctx context.Context, id, kc string) (error, error) {
			return WaitInNode(ctx, id, kc, NodeWait{Condition: "Accepted", Objects: []string{"gatewayclass/traefik"}, Timeout: time.Minute})
		}},
		{"rollout", inNodeArgv(false, "-n", "devdesk-traefik", "rollout", "status", "deployment/traefik", "--timeout=300s"), func(ctx context.Context, id, kc string) (error, error) {
			return RolloutInNode(ctx, id, kc, "devdesk-traefik", "traefik", 300*time.Second)
		}},
		{"pods", inNodeArgv(false, "-n", "devdesk-traefik", "get", "pods", "-o", reasonsPath), func(ctx context.Context, id, kc string) (error, error) {
			_, err := PodWaitingReasonsInNode(ctx, id, kc, "devdesk-traefik")
			return nil, err
		}},
	}
}

func TestNodeCommandsRunOneExactArgv(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, c := range inNodeCalls() {
			t.Run(c.name, func(t *testing.T) {
				s := stubStrict(t, reply{argv: c.argv})

				failed, err := c.run(context.Background(), probeNodeID, probeKubeconfig)

				if failed != nil || err != nil {
					t.Fatalf("= (%v, %v), want no error", failed, err)
				}
				if len(s.calls) != 1 {
					t.Fatalf("calls = %d, want 1", len(s.calls))
				}
				call := s.calls[0]
				wantStdin := ""
				if c.name == "apply" {
					wantStdin = manifestMark
				}
				if call.Stdin != wantStdin {
					t.Errorf("stdin = %q, want %q", call.Stdin, wantStdin)
				}
				if call.Env != nil || call.Helper != "" {
					t.Errorf("the call carries an environment or a helper: %+v", call)
				}
				if strings.Contains(strings.Join(call.Args, " "), "SENTINEL") {
					t.Error("the manifest is in the argv")
				}
				if c.name == "pods" && call.Combined {
					t.Error("the reasons are parsed from the combined output")
				}
			})
		}
	})
}

func TestWaitInNodeArgvShapes(t *testing.T) {
	sixteen := make([]string, 16)
	for i := range sixteen {
		sixteen[i] = "crd/a" + strings.Repeat("b", i) + ".example.org"
	}
	tests := []struct {
		name  string
		w     NodeWait
		words []string
	}{
		{"established, several names",
			NodeWait{Condition: "Established", Objects: []string{"crd/gateways.gateway.networking.k8s.io", "crd/httproutes.gateway.networking.k8s.io"}, Timeout: time.Minute},
			[]string{"wait", "--for=condition=Established", "--timeout=60s", "crd/gateways.gateway.networking.k8s.io", "crd/httproutes.gateway.networking.k8s.io"}},
		{"programmed in a namespace",
			NodeWait{Condition: "Programmed", Namespace: "default", Objects: []string{"gateway/traefik"}, Timeout: 90 * time.Second},
			[]string{"-n", "default", "wait", "--for=condition=Programmed", "--timeout=90s", "gateway/traefik"}},
		{"1 s", NodeWait{Condition: "Accepted", Objects: []string{"gatewayclass/traefik"}, Timeout: time.Second},
			[]string{"wait", "--for=condition=Accepted", "--timeout=1s", "gatewayclass/traefik"}},
		{"10 min", NodeWait{Condition: "Accepted", Objects: []string{"gatewayclass/traefik"}, Timeout: 10 * time.Minute},
			[]string{"wait", "--for=condition=Accepted", "--timeout=600s", "gatewayclass/traefik"}},
		{"16 objects", NodeWait{Condition: "Established", Objects: sixteen, Timeout: time.Second},
			append([]string{"wait", "--for=condition=Established", "--timeout=1s"}, sixteen...)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := stubStrict(t, reply{argv: inNodeArgv(false, tt.words...)})
			if failed, err := WaitInNode(context.Background(), probeNodeID, probeKubeconfig, tt.w); failed != nil || err != nil {
				t.Fatalf("= (%v, %v)", failed, err)
			}
			if len(s.calls) != 1 {
				t.Errorf("calls = %d, want 1", len(s.calls))
			}
		})
	}
}

func TestNodeCommandsBoundTheExec(t *testing.T) {
	check := func(t *testing.T, s *stubRunner, above, atMost time.Duration) {
		t.Helper()
		if len(s.calls) != 1 || s.calls[0].Ctx == nil {
			t.Fatalf("calls = %v, want one carrying a context", s.calls)
		}
		d, ok := s.calls[0].Ctx.Deadline()
		if left := time.Until(d); !ok || left <= above || left > atMost {
			t.Errorf("exec deadline in %v (set: %v), want in ]%v, %v]", left, ok, above, atMost)
		}
	}
	// The exec outlives the client's own timeout by 15 s, so the client answers first.
	bounds := map[string][2]time.Duration{
		"apply":   {50 * time.Second, time.Minute},
		"wait":    {70 * time.Second, 75 * time.Second},
		"rollout": {310 * time.Second, 315 * time.Second},
		"pods":    {0, time.Minute},
	}
	for _, c := range inNodeCalls() {
		t.Run(c.name, func(t *testing.T) {
			s := stubStrict(t, reply{argv: c.argv})
			_, _ = c.run(context.Background(), probeNodeID, probeKubeconfig)
			check(t, s, bounds[c.name][0], bounds[c.name][1])
		})
		t.Run(c.name+", a shorter deadline of the caller wins", func(t *testing.T) {
			s := stubStrict(t, reply{argv: c.argv})
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = c.run(ctx, probeNodeID, probeKubeconfig)
			check(t, s, 0, 2*time.Second)
		})
	}
}

// hangingNodeRunner answers when the context of the call ends.
type hangingNodeRunner struct{ stubRunner }

func (h *hangingNodeRunner) Run(dc dockerCmd) ([]byte, error) {
	if dc.Ctx == nil {
		return nil, errUnexpectedArgv
	}
	<-dc.Ctx.Done()
	return nil, dc.Ctx.Err()
}

func TestApplyInNodeCutByADeadline(t *testing.T) {
	hang := func(t *testing.T) {
		stub(t, &stubRunner{})
		runner = &hangingNodeRunner{}
	}
	t.Run("its own is a failed command", func(t *testing.T) {
		hang(t)
		failed, err := ApplyInNode(context.Background(), probeNodeID, probeKubeconfig, []byte("a: b\n"), 20*time.Millisecond)
		if failed == nil || err != nil {
			t.Errorf("= (%v, %v), want (failed, nil)", failed, err)
		}
	})
	t.Run("the caller's is the caller's", func(t *testing.T) {
		hang(t)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		failed, err := ApplyInNode(ctx, probeNodeID, probeKubeconfig, []byte("a: b\n"), time.Minute)
		if failed != nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("= (%v, %v), want (nil, DeadlineExceeded)", failed, err)
		}
	})
}

// refused checks that nothing was started and that the error is the expected one without the value.
func refused(t *testing.T, s *stubRunner, failed, err, want error, value string) {
	t.Helper()
	if failed != nil || !errors.Is(err, want) {
		t.Errorf("= (%v, %v), want (nil, %v)", failed, err, want)
	}
	if len(s.calls) != 0 {
		t.Errorf("%d call(s) built for a refused input: %v", len(s.calls), s.calls)
	}
	if err != nil && len(value) > 3 && strings.Contains(err.Error(), value) {
		t.Errorf("the error holds the value: %q", err)
	}
}

func TestNodeCommandsRefuseTheNodeAndItsKubeconfig(t *testing.T) {
	for _, c := range inNodeCalls() {
		for _, id := range []string{"", "-f", "--help", "dev-control-plane", "0123456789ab; rm"} {
			t.Run(c.name+" id "+id, func(t *testing.T) {
				s := stubStrict(t)
				failed, err := c.run(context.Background(), id, probeKubeconfig)
				if failed != nil || !errors.Is(err, ErrInvalidContainerID) || len(s.calls) != 0 {
					t.Errorf("= (%v, %v), %d call(s), want ErrInvalidContainerID and none", failed, err, len(s.calls))
				}
			})
		}
		for _, kc := range []string{"", "-x", "rel/path", "/a b", "/a;b", "/" + strings.Repeat("a", 4096)} {
			t.Run(c.name+" kubeconfig "+shown(kc), func(t *testing.T) {
				s := stubStrict(t)
				failed, err := c.run(context.Background(), probeNodeID, kc)
				refused(t, s, failed, err, ErrInvalidNodeKubeconfig, kc)
			})
		}
	}
}

func TestWaitInNodeRefuses(t *testing.T) {
	ok := func() NodeWait {
		return NodeWait{Condition: "Accepted", Namespace: "default", Objects: []string{"gateway/traefik"}, Timeout: time.Minute}
	}
	object := func(o string) func(*NodeWait) {
		return func(w *NodeWait) { w.Objects = []string{"gateway/traefik", o} }
	}
	tests := []struct {
		name  string
		set   func(*NodeWait)
		value string
	}{
		{"condition empty", func(w *NodeWait) { w.Condition = "" }, ""},
		{"condition outside the set", func(w *NodeWait) { w.Condition = "Available" }, "Available"},
		{"condition with a flag", func(w *NodeWait) { w.Condition = "Accepted --all" }, "--all"},
		{"namespace is a flag", func(w *NodeWait) { w.Namespace = "-n" }, ""},
		{"namespace upper case", func(w *NodeWait) { w.Namespace = "Default" }, "Default"},
		{"namespace with a space", func(w *NodeWait) { w.Namespace = "a b" }, "a b"},
		{"namespace too long", func(w *NodeWait) { w.Namespace = strings.Repeat("a", 64) }, strings.Repeat("a", 64)},
		{"no object", func(w *NodeWait) { w.Objects = nil }, ""},
		{"17 objects", func(w *NodeWait) { w.Objects = slices.Repeat([]string{"gateway/traefik"}, 17) }, ""},
		{"object with a space", object("gateway/a b"), "a b"},
		{"object with a semicolon", object("gateway/a;rm"), "a;rm"},
		{"object upper case", object("gateway/Traefik"), "Traefik"},
		{"object is a flag", object("--all"), "--all"},
		{"object with a flag name", object("gateway/--x"), "--x"},
		{"object without a kind", object("traefik"), ""},
		{"object with two slashes", object("gateway/a/b"), "a/b"},
		{"object ending with a dash", object("gateway/abc-"), "abc-"},
		{"object with a line feed", object("gateway/abc\n"), "abc\n"},
		{"object too long", object("gateway/" + strings.Repeat("a", 254)), strings.Repeat("a", 254)},
		{"timeout 0", func(w *NodeWait) { w.Timeout = 0 }, ""},
		{"timeout below 1 s", func(w *NodeWait) { w.Timeout = 500 * time.Millisecond }, ""},
		{"timeout negative", func(w *NodeWait) { w.Timeout = -time.Second }, ""},
		{"timeout 11 min", func(w *NodeWait) { w.Timeout = 11 * time.Minute }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := stubStrict(t)
			w := ok()
			tt.set(&w)
			failed, err := WaitInNode(context.Background(), probeNodeID, probeKubeconfig, w)
			refused(t, s, failed, err, ErrInvalidNodeCommand, tt.value)
		})
	}
}

func TestRolloutPodsAndApplyRefuse(t *testing.T) {
	ctx := context.Background()
	for _, ns := range []string{"", "-n", "--all", "A", "a b", "a;b"} {
		t.Run("namespace "+ns, func(t *testing.T) {
			s := stubStrict(t)
			failed, err := RolloutInNode(ctx, probeNodeID, probeKubeconfig, ns, "traefik", time.Minute)
			refused(t, s, failed, err, ErrInvalidNodeCommand, ns)
			reasons, err := PodWaitingReasonsInNode(ctx, probeNodeID, probeKubeconfig, ns)
			if len(reasons) != 0 {
				t.Errorf("reasons = %v", reasons)
			}
			refused(t, s, nil, err, ErrInvalidNodeCommand, ns)
		})
	}
	for _, name := range []string{"", "-x", "--all", "Traefik", "a b", "a/b", "a;b"} {
		t.Run("deployment "+name, func(t *testing.T) {
			s := stubStrict(t)
			failed, err := RolloutInNode(ctx, probeNodeID, probeKubeconfig, "default", name, time.Minute)
			refused(t, s, failed, err, ErrInvalidNodeCommand, name)
		})
	}
	for _, d := range []time.Duration{0, 11 * time.Minute} {
		t.Run("timeout "+d.String(), func(t *testing.T) {
			s := stubStrict(t)
			failed, err := RolloutInNode(ctx, probeNodeID, probeKubeconfig, "default", "traefik", d)
			refused(t, s, failed, err, ErrInvalidNodeCommand, "")
		})
	}
	for name, m := range map[string][]byte{"nil": nil, "empty": {}} {
		t.Run("manifest "+name, func(t *testing.T) {
			s := stubStrict(t)
			failed, err := ApplyInNode(ctx, probeNodeID, probeKubeconfig, m, time.Minute)
			refused(t, s, failed, err, ErrInvalidNodeCommand, "")
		})
	}
}

func TestNodeCommandsHonourAnEndedContext(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, c := range inNodeCalls() {
		t.Run(c.name, func(t *testing.T) {
			s := stubStrict(t)
			failed, err := c.run(cancelled, probeNodeID, probeKubeconfig)
			refused(t, s, failed, err, context.Canceled, "")
		})
	}
}

// Exit codes are real (fakecli). A command that ran and failed is `failed` (for the pod reasons, the one
// error); 126 and 127 are the command's whatever it printed; an engine that cannot be asked is typed.
func TestNodeCommandsTellAFailedCommandFromAnEngine(t *testing.T) {
	const stderr = "error: timed out waiting for the condition SENTINEL-STDERR\n"
	const words = "Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\n"
	ran := []struct {
		name  string
		reply fakecli.Reply
	}{
		{"exit 1", fakecli.Reply{Stdout: "SENTINEL-STDOUT\n", Stderr: stderr, Exit: 1}},
		{"exit 126", fakecli.Reply{Stderr: words, Exit: 126}},
		{"exit 127", fakecli.Reply{Stderr: words, Exit: 127}},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, c := range inNodeCalls() {
			run := func(t *testing.T, r fakecli.Reply) (error, error) {
				fakecli.Install(t, fakecli.Scenario{{Tool: shape.Binary, Args: c.argv, Reply: r}}, shape.Binary)
				useRealRunner(t)
				return c.run(context.Background(), probeNodeID, probeKubeconfig)
			}
			for _, tt := range ran {
				t.Run(c.name+" "+tt.name, func(t *testing.T) {
					failed, err := run(t, tt.reply)
					got := failed
					if c.name == "pods" {
						got = err
					} else if err != nil {
						t.Errorf("err = %v, want nil: the command ran", err)
					}
					if got == nil {
						t.Fatal("no error for a command that failed")
					}
					var unavailable *UnavailableError
					if errors.As(got, &unavailable) {
						t.Errorf("a failed command reads as an engine: %v", got)
					}
					for _, secret := range []string{"SENTINEL-STDOUT", "SENTINEL-MANIFEST"} {
						if strings.Contains(got.Error(), secret) {
							t.Errorf("the error carries %s: %q", secret, got)
						}
					}
					if c.name != "pods" && tt.reply.Exit == 1 && !strings.Contains(got.Error(), "SENTINEL-STDERR") {
						t.Errorf("the error lacks what the command said: %q", got)
					}
				})
			}
			for _, answer := range readAnswers[shape.Name] {
				t.Run(c.name+" "+answer.name, func(t *testing.T) {
					failed, err := run(t, fakecli.Reply{Stderr: answer.stderr, Exit: 1})
					var unavailable *UnavailableError
					if failed != nil || !errors.As(err, &unavailable) || unavailable.Reason != answer.want {
						t.Errorf("= (%v, %v), want (nil, an *UnavailableError of reason %d)", failed, err, answer.want)
					}
				})
			}
		}
	})
}

func TestNodeCommandsWithNoEngine(t *testing.T) {
	for _, c := range inNodeCalls() {
		t.Run(c.name, func(t *testing.T) {
			s := stub(t, &stubRunner{missing: true})
			failed, err := c.run(context.Background(), probeNodeID, probeKubeconfig)
			var unavailable *UnavailableError
			if failed != nil || !errors.As(err, &unavailable) || unavailable.Reason != EngineNotFound {
				t.Errorf("= (%v, %v), want EngineNotFound", failed, err)
			}
			if len(s.calls) != 0 {
				t.Errorf("calls = %v", s.calls)
			}
		})
	}
}

// A leading warning of the client would hide the error: only the first line of the cause is kept.
func TestNodeFailureSkipsWarningLines(t *testing.T) {
	argv := inNodeArgv(true, "apply", "--server-side", "-f", "-")
	for name, tt := range map[string]struct{ stderr, want string }{
		"warnings then the error": {"Warning: a is deprecated\nWarning: b\nerror: REAL\n", "failed: error: REAL"},
		"warnings only":           {"Warning: a is deprecated\n", "failed: Warning: a is deprecated"},
	} {
		t.Run(name, func(t *testing.T) {
			previous := engine.Current()
			t.Cleanup(func() { engine.SetCurrent(previous) })
			useEngine(t, engine.Docker)
			shape := engine.ShapeFor(engine.Docker)
			fakecli.Install(t, fakecli.Scenario{{Tool: shape.Binary, Args: argv, Reply: fakecli.Reply{Stderr: tt.stderr, Exit: 1}}}, shape.Binary)
			useRealRunner(t)
			failed, err := ApplyInNode(context.Background(), probeNodeID, probeKubeconfig, []byte(manifestMark), time.Minute)
			if err != nil || failed == nil || !strings.HasSuffix(failed.Error(), tt.want) {
				t.Errorf("= (%v, %v), want failed ending in %q", failed, err, tt.want)
			}
		})
	}
}

// What a node answers is text of the node: only plain tokens come back.
func TestPodWaitingReasonsKeepsTokensOnly(t *testing.T) {
	long, longest := strings.Repeat("a", 65), strings.Repeat("b", 64)
	tests := []struct {
		name string
		out  string
		want []string
	}{
		{"empty", "", nil},
		{"one", "ImagePullBackOff", []string{"ImagePullBackOff"}},
		{"both pull words", "ErrImagePull ImagePullBackOff\n", []string{"ErrImagePull", "ImagePullBackOff"}},
		{"hostile words dropped", "\x1b[31m a-b a_b x1 é a;b " + long + " ImagePullBackOff " + longest, []string{"ImagePullBackOff", longest}},
		{"at most 16", strings.Repeat("ContainerCreating ", 40), slices.Repeat([]string{"ContainerCreating"}, 16)},
	}
	argv := inNodeArgv(false, "-n", "devdesk-traefik", "get", "pods", "-o", reasonsPath)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubStrict(t, reply{argv: argv, out: tt.out})
			got, err := PodWaitingReasonsInNode(context.Background(), probeNodeID, probeKubeconfig, "devdesk-traefik")
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("= (%q, %v), want %q", got, err, tt.want)
			}
		})
	}
}
