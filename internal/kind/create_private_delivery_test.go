//go:build unix

package kind

import (
	"context"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-87d (DEVDESK-984): the refusal of Create on Windows, which stood because the file a creation
// writes could not be made private there, is lifted ONLY when that delivery exists. The Windows
// layer declares it (windowsPrivateCreation, set by kubeconfig_private_windows.go); on every other
// platform the declaration is not read. The two seams (createGOOS, windowsPrivateCreation) let the
// Linux CI walk the four cases; the Windows layer itself is run by the native job.

func useWindowsDelivery(t testing.TB, goos string, delivered bool) {
	t.Helper()
	previousGOOS, previousDelivered := createGOOS, windowsPrivateCreation
	createGOOS, windowsPrivateCreation = goos, delivered
	t.Cleanup(func() { createGOOS, windowsPrivateCreation = previousGOOS, previousDelivered })
}

func TestThePrivateCreationIsDeliveredWhereTheLayerSaysSo(t *testing.T) {
	for _, tc := range []struct {
		goos      string
		delivered bool
		want      bool
	}{
		{"linux", false, true},
		{"darwin", false, true},
		{"linux", true, true},
		{"windows", false, false},
		{"windows", true, true},
	} {
		useWindowsDelivery(t, tc.goos, tc.delivered)
		if got := privateCreationDelivered(); got != tc.want {
			t.Errorf("privateCreationDelivered() with GOOS %q and delivered %v = %v, want %v", tc.goos, tc.delivered, got, tc.want)
		}
	}
}

// Once delivered, a creation on Windows goes on to the tool, and what the tool wrote is made private
// by the file layer: the refusal before the tool is gone.
func TestCreateOnWindowsIsNotRefusedBeforeTheToolOnceTheDeliveryIsDeclared(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	useWindowsDelivery(t, "windows", true)
	stub := useCreateStub(t, "", toolWrites(w.path, 0o600, successText(shape)))
	engineOnly(t, shape)

	err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

	if err != nil {
		t.Fatalf("Create = %v, want nil: the delivery is declared, so nothing refuses before the tool", err)
	}
	if got := len(stub.creates()); got != 1 {
		t.Errorf("the tool ran %d creation(s), want 1", got)
	}
}

// Not declared, the refusal stands, before anything is started or written (the case
// TestCreateIsRefusedBeforeTheToolWhereThePrivateCreationIsNotDelivered holds under the default).
func TestCreateOnWindowsIsRefusedWhileTheDeliveryIsNotDeclared(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	useWindowsDelivery(t, "windows", false)
	stub := useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
		t.Error("the tool ran")
		return outcome{}, nil
	})

	err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

	_ = wantClass(t, err, cluster.ClassUnknown, cluster.OpCreate)
	if len(stub.calls) != 0 {
		t.Errorf("%d call(s) of the tool, want none", len(stub.calls))
	}
	if w.kubeDirExists() {
		t.Error("~/.kube was created before the refusal")
	}
}

// The claim is made by the Windows layer alone: in a build that has none (this one), it is false,
// so a platform with only the stub (kubeconfig_unsupported.go, ClassUnknown) never claims it.
func TestTheDeliveryIsNotDeclaredByDefault(t *testing.T) {
	if windowsPrivateCreation {
		t.Error("windowsPrivateCreation is true in a build with no Windows layer: only kubeconfig_private_windows.go may set it")
	}
}
