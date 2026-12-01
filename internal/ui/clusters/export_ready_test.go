package clusters

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/components"
)

// OC-66 (DEVDESK-884): the success line of a creation names the key that copies the export.

// ── The line of a creation that worked names a key that acts ─────────────────

// OC-63a2's sentence promised nothing while Y was greyed; with Y the success line says which key copies the
// export. It is true only if the key then acts: the list read after the creation finds the file the tool
// wrote, and Y copies it.
func TestTheReadyLineNamesAKeyThatActs(t *testing.T) {
	rec := useClipboard(t, nil)
	home := isolateHome(t)
	fake := fakeBackend(clusterOf("dev", 1, 0))
	m, _ := step(t, modelAtHome(t), answerOf(fake, prereqOK()))
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq})

	m, cmd := step(t, m, ClusterCreatedMsg{Name: mustParse("dev")})
	if got, want := m.footer.Text(), "Cluster 'dev' is ready — Y copies the KUBECONFIG export"; got != want {
		t.Fatalf("footer = %q, want %q", got, want)
	}
	if m.footer.Level() != components.LevelInfo {
		t.Errorf("level = %v, want Info", m.footer.Level())
	}
	writeKubeconfigs(t, home, "dev") // what the tool wrote before the creation ended
	m, _ = run(t, m, cmd)

	if _, ok := m.table.Selected(); !ok {
		t.Fatal("the list read after the creation holds no row")
	}
	pressY(t, m)
	if got, want := rec.Items(), []string{exportOf(home, "dev")}; !reflect.DeepEqual(got, want) {
		t.Errorf("Y after the creation copied %q, want %q", got, want)
	}
}

// The suffix belongs to a success: a failure keeps its own sentence.
func TestAFailedCreationDoesNotPromiseTheKey(t *testing.T) {
	m := loadedOn(t, fakeBackend())
	m, _ = step(t, m, ClusterCreatedMsg{Name: mustParse("dev"), Err: errors.New("it broke")})
	if strings.Contains(m.footer.Text(), "Y copies") {
		t.Errorf("a failed creation says %q", m.footer.Text())
	}
}
