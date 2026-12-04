package docker

import (
	"context"
	"os/exec"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// switchingRunner answers an info call and changes the engine in use while it runs, as a saved engine change
// can between the moment a read picks its template and the moment it reads the answer.
type switchingRunner struct {
	switchTo string
	out      string
	asked    []string
}

func (switchingRunner) LookPath() error { return nil }

func (r *switchingRunner) Run(cmd dockerCmd) ([]byte, error) {
	r.asked = cmd.Args
	engine.SetCurrent(engine.ShapeFor(r.switchTo))
	return []byte(r.out), nil
}

func (switchingRunner) Build(...string) *exec.Cmd { return nil }

// The engine is read ONCE: the template that was asked and the parser that reads the answer are the same
// engine's. A Docker read whose engine changes to Podman meanwhile must not read the answer as Podman's.
func TestTheClusterHostReadUsesOneEngineForTheTemplateAndTheParser(t *testing.T) {
	previous, previousRunner := engine.Current(), runner
	t.Cleanup(func() { engine.SetCurrent(previous); runner = previousRunner })
	engine.SetCurrent(engine.ShapeFor(engine.Docker))
	r := &switchingRunner{switchTo: engine.Podman, out: measuredRootless}
	runner = r

	got, err := ReadClusterHost(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	if len(r.asked) != 3 || r.asked[2] != clusterHostTemplate(engine.Docker) {
		t.Fatalf("asked %q, want the Docker template", r.asked)
	}
	if got.Rootless != RootlessUnknown || got.Cgroup != 0 || got.Controllers != nil {
		t.Errorf("(Rootless, Cgroup, Controllers) = (%v, %d, %v): a Docker read took its answer for Podman's", got.Rootless, got.Cgroup, got.Controllers)
	}
}
