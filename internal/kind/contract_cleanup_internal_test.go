package kind

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// The cleanup of a cluster contract. Whatever the contract did, passed, failed or panicked, the clusters it
// made are deleted by name, and nothing else is: the machine of the lab holds other clusters (the node
// sentinel, a leftover of somebody else), and a deletion that reaches one of them is the failure the whole
// design is against.
//
//	type clusterOps interface {
//		List(ctx context.Context) ([]cluster.Cluster, error)
//		Delete(ctx context.Context, name cluster.Name, kubeconfig string) error
//	}
//	func cleanupClusters(ctx context.Context, b clusterOps, runID, home string) (foreign []string, err error)
//
// In order: List; Delete, by the exact name and the dedicated kubeconfig of that name under home
// (cluster.KubeconfigPath), of each cluster whose name is ddc-<runID>-<role>, the role being 1 to 16 lower
// case letters or digits (what enginecontract.ResourceName makes: a name that merely starts with the
// prefix, "ddc-<run>-a-b", is somebody else's); List again, and only when something was deleted; a name of
// the run that is still there is an error that names it. Every other name is returned in foreign, sorted,
// and never touched. A deletion that fails does not stop the others, and the error names the cluster and
// says why. No engine call is made: only the backend is asked, so no container, volume or network can be
// removed by it.

// fakeOps is a backend that holds a list of clusters.
type fakeOps struct {
	clusters  []cluster.Cluster
	listErr   error
	deleteErr map[string]error
	stuck     map[string]bool // a name that Delete reports done and that stays listed
	deleted   []string
	paths     map[string]string
	lists     int
}

func (f *fakeOps) List(context.Context) ([]cluster.Cluster, error) {
	f.lists++
	return slices.Clone(f.clusters), f.listErr
}

func (f *fakeOps) Delete(_ context.Context, name cluster.Name, kubeconfig string) error {
	f.deleted = append(f.deleted, name.String())
	if f.paths == nil {
		f.paths = map[string]string{}
	}
	f.paths[name.String()] = kubeconfig
	if err := f.deleteErr[name.String()]; err != nil {
		return err
	}
	if f.stuck[name.String()] {
		return nil
	}
	f.clusters = slices.DeleteFunc(f.clusters, func(c cluster.Cluster) bool { return c.Name == name.String() })
	return nil
}

func listed(t testing.TB, names ...string) []cluster.Cluster {
	t.Helper()
	var out []cluster.Cluster
	for _, n := range names {
		c := cluster.Cluster{Name: n}
		if parsed, err := cluster.ParseName(n); err == nil {
			c.Ref = parsed
		}
		out = append(out, c)
	}
	return out
}

func sorted(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func TestCleanupDeletesOnlyTheNamesOfTheRun(t *testing.T) {
	skip.OnWindows(t, "the cluster contract runs in the Linux test VMs; its paths are POSIX paths and its home rule reads them with filepath.IsAbs")
	sentinel := "ddc-sentinel-" + ruleRun
	ops := &fakeOps{clusters: listed(t,
		"dev",
		ruleName(otherRun, "a"),
		ruleName(ruleRun, "a"),
		sentinel,
		ruleName(ruleRun, "a")+"-b",
		ruleName(ruleRun, "port"),
		"ddc-"+ruleRun,
		"ddc-"+ruleRun+"-",
		"DDC-"+strings.ToUpper(ruleRun)+"-a",
	)}

	foreign, err := cleanupClusters(context.Background(), ops, ruleRun, ruleHome)

	if err != nil {
		t.Fatalf("cleanupClusters() = %v, want nil: everything of the run was deleted", err)
	}
	if want := []string{ruleName(ruleRun, "a"), ruleName(ruleRun, "port")}; !slices.Equal(sorted(ops.deleted), want) {
		t.Errorf("deleted %q, want exactly %q", sorted(ops.deleted), want)
	}
	for name, path := range ops.paths {
		if want, _ := cluster.KubeconfigPath(ruleHome, mustName(t, name)); path != want {
			t.Errorf("Delete(%s) got the kubeconfig %q, want the dedicated one %q", name, path, want)
		}
	}
	wantForeign := sorted([]string{"dev", ruleName(otherRun, "a"), sentinel, ruleName(ruleRun, "a") + "-b", "ddc-" + ruleRun, "ddc-" + ruleRun + "-", "DDC-" + strings.ToUpper(ruleRun) + "-a"})
	if !slices.Equal(foreign, wantForeign) {
		t.Errorf("foreign = %q, want %q: reported and never touched, sorted", foreign, wantForeign)
	}
	if ops.lists != 2 {
		t.Errorf("List ran %d times, want 2: once to find, once to check", ops.lists)
	}
}

func TestCleanupHasNothingToDoWhenTheRunMadeNothing(t *testing.T) {
	skip.OnWindows(t, "the cluster contract runs in the Linux test VMs; its paths are POSIX paths and its home rule reads them with filepath.IsAbs")
	ops := &fakeOps{clusters: listed(t, "dev", "ddc-sentinel-"+ruleRun)}

	foreign, err := cleanupClusters(context.Background(), ops, ruleRun, ruleHome)

	if err != nil || len(ops.deleted) != 0 {
		t.Errorf("cleanupClusters() = %v, deleted %q, want nothing done", err, ops.deleted)
	}
	if want := []string{"dev", "ddc-sentinel-" + ruleRun}; !slices.Equal(foreign, sorted(want)) {
		t.Errorf("foreign = %q, want %q", foreign, sorted(want))
	}
	if ops.lists != 1 {
		t.Errorf("List ran %d times, want 1: nothing was deleted, nothing to read again", ops.lists)
	}
}

func TestCleanupFailsNamingTheClusterOfTheRunThatIsStillThere(t *testing.T) {
	skip.OnWindows(t, "the cluster contract runs in the Linux test VMs; its paths are POSIX paths and its home rule reads them with filepath.IsAbs")
	ops := &fakeOps{clusters: listed(t, ruleName(ruleRun, "a"), ruleName(ruleRun, "port")), stuck: map[string]bool{ruleName(ruleRun, "port"): true}}

	_, err := cleanupClusters(context.Background(), ops, ruleRun, ruleHome)

	if err == nil || !strings.Contains(err.Error(), ruleName(ruleRun, "port")) {
		t.Fatalf("cleanupClusters() = %v, want an error that names %s", err, ruleName(ruleRun, "port"))
	}
	if strings.Contains(err.Error(), ruleName(ruleRun, "a")) {
		t.Errorf("the error names %s, which was deleted: %v", ruleName(ruleRun, "a"), err)
	}
}

func TestCleanupGoesOnAfterAFailedDeletionAndSaysWhich(t *testing.T) {
	skip.OnWindows(t, "the cluster contract runs in the Linux test VMs; its paths are POSIX paths and its home rule reads them with filepath.IsAbs")
	bad := ruleName(ruleRun, "a")
	ops := &fakeOps{
		clusters:  listed(t, bad, ruleName(ruleRun, "port")),
		deleteErr: map[string]error{bad: cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, mustName(t, bad), "the tool exited 1", nil)},
	}

	_, err := cleanupClusters(context.Background(), ops, ruleRun, ruleHome)

	if err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("cleanupClusters() = %v, want an error that names %s", err, bad)
	}
	if !slices.Contains(ops.deleted, ruleName(ruleRun, "port")) {
		t.Errorf("deleted %q: the failure of %s stopped the deletion of the other cluster of the run", ops.deleted, bad)
	}
}

func TestCleanupDeletesNothingWhenItCannotListTheClusters(t *testing.T) {
	ops := &fakeOps{clusters: listed(t, ruleName(ruleRun, "a")), listErr: errors.New("the engine does not answer")}

	_, err := cleanupClusters(context.Background(), ops, ruleRun, ruleHome)

	if err == nil || len(ops.deleted) != 0 {
		t.Errorf("cleanupClusters() = %v, deleted %q, want an error and no deletion: what is not listed is not known to be ours", err, ops.deleted)
	}
}

func TestCleanupRefusesARunIdItCannotTrust(t *testing.T) {
	for _, run := range []string{"", "x", "ABCDEF-123456", "a b c d e f g", "../../etc"} {
		ops := &fakeOps{clusters: listed(t, "ddc--a", "ddc-"+run+"-a")}

		_, err := cleanupClusters(context.Background(), ops, run, ruleHome)

		if err == nil || len(ops.deleted) != 0 {
			t.Errorf("run %q: cleanupClusters() = %v, deleted %q, want a refusal and no deletion: an empty or odd run id would match clusters of every run", run, err, ops.deleted)
		}
	}
}

func TestCleanupRefusesAHomeItCannotUse(t *testing.T) {
	ops := &fakeOps{clusters: listed(t, ruleName(ruleRun, "a"))}

	_, err := cleanupClusters(context.Background(), ops, ruleRun, "relative/home")

	if err == nil || len(ops.deleted) != 0 {
		t.Errorf("cleanupClusters() = %v, deleted %q, want a refusal: the dedicated kubeconfig of a cluster is under an absolute home", err, ops.deleted)
	}
}

// The sentinel is the one cluster the cleanup must never delete, and the contract proves it still lists it
// before it creates anything: the home of the run must not change the store the tool reads (see
// contract_home_internal_test.go), or the sentinel would be invisible and the guarantee empty.
func TestTheSentinelMustBeListedBeforeAnyCreation(t *testing.T) {
	sentinel := "ddc-sentinel-" + ruleRun
	tests := []struct {
		name     string
		clusters []cluster.Cluster
		wantErr  []string
	}{
		{"the sentinel and nothing else", listed(t, sentinel), nil},
		{"the sentinel and a cluster of somebody else", listed(t, "dev", sentinel), nil},
		{"an empty list: the tool does not see the store the sentinel is in", nil, []string{sentinel, "store"}},
		{"the sentinel of another run", listed(t, "ddc-sentinel-"+otherRun), []string{sentinel}},
		{"only other clusters", listed(t, "dev"), []string{sentinel}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := requireSentinelListed(tt.clusters, ruleRun)

			if tt.wantErr == nil {
				if err != nil {
					t.Errorf("requireSentinelListed() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("requireSentinelListed() = nil, want an error")
			}
			for _, w := range tt.wantErr {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("requireSentinelListed() = %q, want it to contain %q", err, w)
				}
			}
		})
	}
}
