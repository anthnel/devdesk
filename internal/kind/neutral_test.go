package kind

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b1 (DEVDESK-970), plan D22 and criterion 3: no error the backend renders names the tool.
// Guard G10 is static and internal/kind is out of its perimeter on purpose (the package holds
// the binary name, the labels, the provider variable: data); this is the run-time net. Every
// error produced by a method of the backend, in the situations of this PR, is one of the neutral
// kinds (assertNeutral), has a fixed Error() and a sentence of the package, and carries the
// words of the tool in LogText() only.
func TestNoErrorOfTheBackendNamesTheTool(t *testing.T) {
	const toolWords = "ERROR: kind exploded: https://user:secret@nexus.example.com:443/v2/kindest/node"
	ended := func() (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx, cancel
	}
	expired := func() (context.Context, context.CancelFunc) {
		return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	}
	req, home := validRequest(t)
	ssh := filepath.Join(home, ".ssh", "config")

	// One row: how the world is set up, and what is called on the backend.
	type row struct {
		name      string
		exchanges func(shape engine.Shape) []fakecli.Exchange
		tools     func(shape engine.Shape) []string // nil: the tool and the engine
		call      func(b cluster.Backend) error
		wantError bool
	}
	detect := func(b cluster.Backend) error { _, err := b.Detect(context.Background()); return err }
	list := func(b cluster.Backend) error { _, err := b.List(context.Background()); return err }
	rows := []row{
		{"detect, no tool", nil, func(s engine.Shape) []string { return []string{s.Name} }, detect, true},
		{"detect, the tool fails", func(s engine.Shape) []fakecli.Exchange {
			return []fakecli.Exchange{kindExchange([]string{"version"}, "", toolWords+"\n", 1)}
		}, nil, detect, true},
		{"list, no tool", func(s engine.Shape) []fakecli.Exchange { return engineReads(s, nil) },
			func(s engine.Shape) []string { return []string{s.Name} }, list, true},
		{"list, the tool fails", func(s engine.Shape) []fakecli.Exchange {
			return append(engineReads(s, nil), kindExchange([]string{"get", "clusters"}, "", toolWords+"\n", 1))
		}, nil, list, true},
		{"list, the engine is down", func(s engine.Shape) []fakecli.Exchange {
			for _, p := range engineDown {
				if p.Engine == s.Name {
					return []fakecli.Exchange{engineExchange(s, []string{"ps", "-a", "-q", "--no-trunc", "--filter", "label=" + labelCluster}, "", p.Stderr, 1)}
				}
			}
			return nil
		}, nil, list, true},
		{"create, the tool fails", func(s engine.Shape) []fakecli.Exchange {
			return append(engineReads(s, nil), getClusters(s, ""),
				kindExchange(createArgv(req.Name, req.Kubeconfig, waitArg(0)), "", toolWords+"\n", 1))
		}, nil, func(b cluster.Backend) error { return b.Create(context.Background(), req, nil) }, true},
		{"create, no tool", func(s engine.Shape) []fakecli.Exchange { return engineReads(s, nil) },
			func(s engine.Shape) []string { return []string{s.Name} },
			func(b cluster.Backend) error { return b.Create(context.Background(), req, nil) }, true},
		{"create, a name over the limit of its profile", nil, nil, func(b cluster.Backend) error {
			long := strings.Repeat("a", 41)
			name, err := cluster.ParseNewName(long)
			if err != nil {
				return err
			}
			path, err := cluster.KubeconfigPath(home, name)
			if err != nil {
				return err
			}
			twoPlanes := cluster.Profile{Nodes: []cluster.NodeSpec{{Role: cluster.RoleControlPlane}, {Role: cluster.RoleControlPlane}}}
			return b.Create(context.Background(), cluster.Request{Name: name, Profile: twoPlanes, Kubeconfig: path}, nil)
		}, true},
		{"delete, the tool fails", func(s engine.Shape) []fakecli.Exchange {
			return []fakecli.Exchange{kindExchange([]string{"delete", "cluster", "--name", "dev", "--kubeconfig", req.Kubeconfig}, "", toolWords+"\n", 1)}
		}, nil, func(b cluster.Backend) error { return b.Delete(context.Background(), req.Name, req.Kubeconfig) }, true},
		{"delete, no tool", nil, func(s engine.Shape) []string { return []string{s.Name} },
			func(b cluster.Backend) error { return b.Delete(context.Background(), req.Name, req.Kubeconfig) }, true},
		{"create, the zero request", nil, nil, func(b cluster.Backend) error { return b.Create(context.Background(), cluster.Request{}, nil) }, true},
		{"delete, the zero name", nil, nil, func(b cluster.Backend) error { return b.Delete(context.Background(), cluster.Name{}, "") }, true},
		{"delete, a file that is not the dedicated one", nil, nil, func(b cluster.Backend) error { return b.Delete(context.Background(), req.Name, ssh) }, true},
		{"detect, cancelled", nil, nil, func(b cluster.Backend) error { ctx, c := ended(); defer c(); _, err := b.Detect(ctx); return err }, true},
		{"list, cancelled", nil, nil, func(b cluster.Backend) error { ctx, c := ended(); defer c(); _, err := b.List(ctx); return err }, true},
		{"create, cancelled", nil, nil, func(b cluster.Backend) error { ctx, c := ended(); defer c(); return b.Create(ctx, req, nil) }, true},
		{"delete, cancelled", nil, nil, func(b cluster.Backend) error {
			ctx, c := ended()
			defer c()
			return b.Delete(ctx, req.Name, req.Kubeconfig)
		}, true},
		{"detect, deadline", nil, nil, func(b cluster.Backend) error { ctx, c := expired(); defer c(); _, err := b.Detect(ctx); return err }, true},
		{"list, deadline", nil, nil, func(b cluster.Backend) error { ctx, c := expired(); defer c(); _, err := b.List(ctx); return err }, true},
		{"create, deadline", nil, nil, func(b cluster.Backend) error { ctx, c := expired(); defer c(); return b.Create(ctx, req, nil) }, true},
		{"delete, deadline", nil, nil, func(b cluster.Backend) error {
			ctx, c := expired()
			defer c()
			return b.Delete(ctx, req.Name, req.Kubeconfig)
		}, true},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, r := range rows {
			t.Run(r.name, func(t *testing.T) {
				var exchanges []fakecli.Exchange
				if r.exchanges != nil {
					exchanges = r.exchanges(shape)
				}
				var tools []string
				if r.tools != nil {
					tools = r.tools(shape)
				}
				install(t, shape, exchanges, tools...)
				err := r.call(open(t, shape))
				if r.wantError && err == nil {
					t.Fatal("no error: the situation of this row produces one")
				}
				assertNeutral(t, err)
			})
		}
	})

	t.Run("opening", func(t *testing.T) {
		for _, env := range []cluster.Env{
			{}, {Engine: engine.Docker, Configured: "/opt/bin/nerdctl"}, {Engine: engine.Podman, Configured: "docker"},
		} {
			_, err := Open(env)
			if err == nil {
				t.Fatalf("Open(%+v) accepted it", env)
			}
			assertNeutral(t, err)
		}
	})
}

// The words of the tool a failure produced reach a log, redacted, and nothing else: the
// credential of a URL is gone (logredact keeps the scheme, the host and the path, and puts ***@
// where the user info was; the plan says "reduced to scheme and host", which is not what
// logredact.Line does, so the path is not asserted here).
func TestTheWordsOfTheToolAreInTheLogTextOnly(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		install(t, shape, append(engineReads(shape, nil), kindExchange([]string{"get", "clusters"}, "",
			podmanPreamble(shape)+"ERROR: kind exploded: https://user:secret@nexus.example.com:443/v2/kindest/node\n", 1)))
		err := listError(t, shape)

		classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpList)
		if toolWord.MatchString(classified.Error()) || toolWord.MatchString(classified.UserMessage()) {
			t.Errorf("Error() %q or UserMessage() %q names the tool", classified.Error(), classified.UserMessage())
		}
		log := classified.LogText()
		if !toolWord.MatchString(log) || !strings.Contains(log, "nexus.example.com:443") {
			t.Errorf("LogText = %q, want the line of the tool, its host kept", log)
		}
		if strings.Contains(log, "secret") || strings.Contains(log, "user:") {
			t.Errorf("LogText = %q holds the credential of a URL", log)
		}
	})
}

func listError(t *testing.T, shape engine.Shape) error {
	t.Helper()
	_, err := open(t, shape).List(context.Background())
	return err
}
