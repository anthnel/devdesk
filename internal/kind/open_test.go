package kind

import (
	"errors"
	"os"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b1 (DEVDESK-970), step 1.4: Open, the Opener the binary links (plan D7, D8, D51).
//
//	func Open(env cluster.Env) (cluster.Backend, error) // no I/O
//
// Open is called from Update (it is cheap and may be called on every context switch), so it
// starts nothing, reads no file and resolves nothing on PATH (Rule 110): it judges the two
// strings of cluster.Env and nothing else. Whatever needs the machine is checked in the Cmd,
// before every run (checkSameEngine).

func TestOpen(t *testing.T) {
	for _, tt := range engineConfigurations {
		t.Run(tt.name, func(t *testing.T) {
			b, err := Open(cluster.Env{Engine: tt.engine, Configured: tt.configured})
			if tt.ok {
				if err != nil || b == nil {
					t.Fatalf("Open = (%v, %v), want a backend", b, err)
				}
				return
			}
			if b != nil {
				t.Errorf("Open returned a backend with an engine it cannot use: %v", b)
			}
			refused(t, err)
		})
	}
}

func TestOpenRefusesAnEngineThatIsNotDockerOrPodman(t *testing.T) {
	for _, env := range []cluster.Env{{}, {Engine: "", Configured: ""}, {Engine: "lxc"}, {Engine: "Docker"}, {Engine: "docker "}} {
		b, err := Open(env)
		if !errors.Is(err, cluster.ErrInvalidEngine) || b != nil {
			t.Errorf("Open(%+v) = (%v, %v), want ErrInvalidEngine and no backend", env, b, err)
		}
	}
}

// Open does no I/O: with a PATH that holds nothing, no HOME and a working directory that does
// not exist for it, it still answers, and no tool is started.
func TestOpenDoesNoIO(t *testing.T) {
	shape := useEngine(t, engine.Podman)
	fake := fakecli.Install(t, nil, toolBinary, shape.Name) // strict, no exchange: a run would fail the test
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("PATH", "")

	for _, configured := range []string{"", "podman", "/usr/bin/podman", "/does/not/exist/podman"} {
		if _, err := Open(cluster.Env{Engine: engine.Podman, Configured: configured}); err != nil {
			t.Errorf("Open(podman, %q) = %v", configured, err)
		}
	}
	if n := len(fake.Invocations()); n != 0 {
		t.Errorf("Open started %d process(es), want none", n)
	}
	if os.Getenv("PATH") != "" {
		t.Error("PATH was changed by Open")
	}
}

func TestOpenHandsBackABackendOfThePackage(t *testing.T) {
	b, err := Open(cluster.Env{Engine: engine.Docker, Configured: ""})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := b.(*Backend); !ok {
		t.Errorf("Open returned %T, want *Backend", b)
	}
	var _ cluster.Opener = Open // the signature the registry takes
}
