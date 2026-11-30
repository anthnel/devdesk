package clusters

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-63a2 (DEVDESK-880), step 12 of the amended plan (X3): the read of the list also says which dedicated
// kubeconfigs stand in ~/.kube, so the creation form can refuse a name before Create does and without any
// I/O in Update (Rule 110). What the production code must provide:
//
//	messages.go  ClustersListedMsg gains `Dedicated map[string]cluster.DedicatedFile`
//	read.go      var readDedicated = cluster.ReadDedicatedFiles (a seam), called by listClustersCmd after a List that
//	             succeeded, with the home directory the read already found; a failure leaves Dedicated nil and is logged
//	             (`ERROR [ui/clusters] ...`, never in the footer)
//	update.go    Model.dedicated map[string]cluster.DedicatedFile, taken from an answer that succeeded

func useReadDedicated(t *testing.T, f func(home string) (map[string]cluster.DedicatedFile, error)) (calls *int) {
	t.Helper()
	previous := readDedicated
	calls = new(int)
	readDedicated = func(home string) (map[string]cluster.DedicatedFile, error) { *calls++; return f(home) }
	t.Cleanup(func() { readDedicated = previous })
	return calls
}

func writeKube(t *testing.T, home, name string, size int) {
	t.Helper()
	dir := filepath.Join(home, ".kube")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "devdesk-"+name+".yaml"), []byte(strings.Repeat("x", size)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTheListCarriesTheDedicatedFiles(t *testing.T) {
	home := isolateHome(t)
	writeKube(t, home, "held", 300)
	writeKube(t, home, "emptied", 28)
	fake := fakeBackend(clusterOf("dev", 1, 0))
	m := modelAtHome(t)

	m, cmd := step(t, m, answerOf(fake, prereqOK()))
	m, msgs := run(t, m, cmd)

	listed, ok := firstOf[ClustersListedMsg](msgs)
	if !ok {
		t.Fatal("the read answered no list")
	}
	want := map[string]cluster.DedicatedFile{"held": cluster.DedicatedHeld, "emptied": cluster.DedicatedResidue}
	if len(listed.Dedicated) != 2 || listed.Dedicated["held"] != want["held"] || listed.Dedicated["emptied"] != want["emptied"] {
		t.Errorf("Dedicated = %v, want %v", listed.Dedicated, want)
	}
	if len(m.dedicated) != 2 || m.dedicated["held"] != cluster.DedicatedHeld {
		t.Errorf("the model keeps %v, want the files of the answer", m.dedicated)
	}
}

// A list that fails says nothing of the files: not knowing is not knowing there are none.
func TestAListThatFailsCarriesNoDedicatedFiles(t *testing.T) {
	home := isolateHome(t)
	writeKube(t, home, "held", 300)
	calls := useReadDedicated(t, cluster.ReadDedicatedFiles)
	fake := fakeBackend()
	fake.ListErr = cluster.NewError(cluster.ClassUnknown, cluster.OpList, cluster.Name{}, "boom", nil)
	m := modelAtHome(t)

	m, cmd := step(t, m, answerOf(fake, prereqOK()))
	m, msgs := run(t, m, cmd)

	listed, ok := firstOf[ClustersListedMsg](msgs)
	if !ok || listed.Err == nil {
		t.Fatalf("the read did not fail: %+v", listed)
	}
	if listed.Dedicated != nil || m.dedicated != nil {
		t.Errorf("Dedicated = %v and the model keeps %v after a failed list, want nil", listed.Dedicated, m.dedicated)
	}
	if *calls != 0 {
		t.Errorf("the directory was read %d time(s) after a List that failed, want 0", *calls)
	}
}

// A later list that fails keeps what the earlier one said (the rows are kept too).
func TestAFailedListKeepsTheFilesOfTheLastGoodOne(t *testing.T) {
	home := isolateHome(t)
	writeKube(t, home, "held", 300)
	fake := fakeBackend(clusterOf("dev", 1, 0))
	m := listedBy(t, modelAtHome(t), fake, prereqOK())
	if m.dedicated["held"] != cluster.DedicatedHeld {
		t.Fatalf("setup: dedicated = %v", m.dedicated)
	}
	fake.ListErr = cluster.NewError(cluster.ClassUnknown, cluster.OpList, cluster.Name{}, "boom", nil)

	m = listedBy(t, m, fake, prereqOK())

	if m.dedicated["held"] != cluster.DedicatedHeld {
		t.Errorf("dedicated = %v after a failed list, want the last good answer kept", m.dedicated)
	}
}

func TestADirectoryThatCannotBeReadIsLoggedAndNeverShown(t *testing.T) {
	isolateHome(t)
	useReadDedicated(t, func(string) (map[string]cluster.DedicatedFile, error) {
		return nil, errors.New("permission denied")
	})
	log := capturedLog(t)
	fake := fakeBackend(clusterOf("dev", 1, 0))

	m := listedBy(t, modelAtHome(t), fake, prereqOK())

	if m.dedicated != nil {
		t.Errorf("dedicated = %v, want nil", m.dedicated)
	}
	if !strings.Contains(log.String(), "ERROR [ui/clusters]") {
		t.Errorf("log = %q, want the failure logged", log.String())
	}
	if got := m.footer.Text(); got != "" {
		t.Errorf("footer = %q: a directory that cannot be read is no message (the engine decides at Create)", got)
	}
	if got := len(m.table.Items()); got != 1 {
		t.Errorf("%d rows, want the list kept", got)
	}
}

// Rule 110: nothing reads the directory in Update; the Cmd does.
func TestTheDedicatedFilesAreReadInTheCmd(t *testing.T) {
	isolateHome(t)
	calls := useReadDedicated(t, func(string) (map[string]cluster.DedicatedFile, error) { return nil, nil })

	_, cmd := step(t, modelAtHome(t), answerOf(fakeBackend(clusterOf("dev", 1, 0)), prereqOK()))
	if *calls != 0 {
		t.Fatalf("the directory was read %d time(s) in Update, want 0 (Rule 110)", *calls)
	}
	testutil.Msgs(cmd)
	if *calls != 1 {
		t.Errorf("the directory was read %d time(s) after the Cmd ran, want exactly 1", *calls)
	}
}
