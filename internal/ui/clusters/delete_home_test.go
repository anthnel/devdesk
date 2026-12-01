package clusters

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-65b (DEVDESK-883), review finding (minor): the path the confirmation shows is built from the home the
// seam userHomeDir gives (the one runDeletionCmd and `Y` use), but it was folded under ~ by theme.FoldHome,
// which reads the home of the environment on its own. When the two homes differ the path came out unfolded,
// or folded against another home. It is folded against the home it was built from: theme.FoldHomeAt(home,
// path).

// shownPath opens the confirmation of dev with the seam giving home, and returns the path it froze to show
// and the screen.
func shownPath(t *testing.T, home string) (string, string) {
	t.Helper()
	useLane(t)
	m, _ := deleteBase(t, rowWith("dev", 3, 0, cluster.OriginDevDesk))
	useHome(t, home, nil)
	m = openDelete(t, m, "dev")
	return m.deleteTarget.kubeconfig, joined(m.Render())
}

func TestTheShownPathIsFoldedAgainstTheHomeItWasBuiltFrom(t *testing.T) {
	home := filepath.Join(t.TempDir(), "elsewhere")
	path, screen := shownPath(t, home)
	if env := os.Getenv("HOME"); filepath.Clean(env) == filepath.Clean(home) {
		t.Fatal("setup: the home of the seam is the home of the environment")
	}

	if want := "~/.kube/devdesk-dev.yaml"; path != want {
		t.Errorf("the frozen path to show is %q, want %q", path, want)
	}
	if !strings.Contains(screen, "~/.kube/devdesk-dev.yaml is deleted too.") {
		t.Errorf("the confirmation does not show the folded path:\n%s", screen)
	}
	if strings.Contains(screen, home) {
		t.Errorf("the confirmation shows the home of the seam in full:\n%s", screen)
	}
}

// The home of the environment does not fold anything: with HOME above the home of the seam, folding against
// HOME would say ~/<rest of the seam>/.kube/devdesk-dev.yaml, a path that is not the one deleted.
func TestTheHomeOfTheEnvironmentDoesNotFoldTheShownPath(t *testing.T) {
	env := t.TempDir()
	home := filepath.Join(env, "seam")
	t.Setenv("HOME", env)
	t.Setenv("USERPROFILE", env)

	useLane(t)
	m := openOnHome(t, home)
	if want := "~/.kube/devdesk-dev.yaml"; m.deleteTarget.kubeconfig != want {
		t.Errorf("the path to show is %q, want %q: it was folded against the home of the environment", m.deleteTarget.kubeconfig, want)
	}
}

// openOnHome is shownPath for a test that has set HOME itself: deleteBase would isolate it again.
func openOnHome(t *testing.T, home string) Model {
	t.Helper()
	fake := fakeBackend()
	m, _ := step(t, modelAtHome(t), answerOf(fake, prereqOK()))
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: []ClusterRow{rowWith("dev", 3, 0, cluster.OriginDevDesk)}})
	useHome(t, home, nil)
	return openDelete(t, m, "dev")
}
