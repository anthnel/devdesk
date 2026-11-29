package clustertest

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// CheckBackend is the conformance suite every backend runs in its own tests (the
// fake here, internal/kind on recorded fixtures). open builds a fresh backend for
// each check. It takes a testing.TB so that a test can prove the suite fails on a
// backend that breaks the contract, with a recording TB. The suite checks that:
//   - a backend is a cluster.Stopper exactly when it supports OpStop and OpStart;
//   - OwnsContainer answers false for nil and empty labels;
//   - Detect, List, Create and Delete called with a context that already ended
//     answer a cancellation with an error that Is context.Canceled and is not a
//     *cluster.Error, and an expired deadline with a *cluster.Error of ClassTimeout
//     that matches ErrTimeout and wraps context.DeadlineExceeded;
//   - Create refuses an invalid Request;
//   - Delete refuses the zero Name and a kubeconfig that is not the dedicated one
//     (an error that matches ErrKubeconfigPath);
//   - every error that is a *cluster.Error has a fixed Error() that holds no byte
//     of its cause.
func CheckBackend(t testing.TB, open func(t testing.TB) cluster.Backend) {
	t.Helper()
	checkStopper(t, open(t))
	checkOwnsNothingWithoutLabels(t, open(t))
	checkEndedContexts(t, open(t))
	checkInvalidRequest(t, open(t))
	checkZeroNameDelete(t, open(t))
	checkNotDedicatedKubeconfig(t, open(t))
}

func checkStopper(t testing.TB, b cluster.Backend) {
	t.Helper()
	caps := b.Capabilities()
	stop, start := caps.Supports(cluster.OpStop), caps.Supports(cluster.OpStart)
	if stop != start {
		t.Errorf("Capabilities support OpStop = %v and OpStart = %v: they go together", stop, start)
	}
	if _, isStopper := b.(cluster.Stopper); isStopper != (stop && start) {
		t.Errorf("backend is a Stopper = %v, but Capabilities support OpStop and OpStart = %v", isStopper, stop && start)
	}
}

func checkOwnsNothingWithoutLabels(t testing.TB, b cluster.Backend) {
	t.Helper()
	for name, labels := range map[string]map[string]string{"nil": nil, "empty": {}} {
		if got, ok := b.OwnsContainer(labels); ok || got != "" {
			t.Errorf("OwnsContainer(%s labels) = (%q, %v), want (\"\", false)", name, got, ok)
		}
	}
}

// validRequest builds a request that passes Request.Validate.
func validRequest(t testing.TB) cluster.Request {
	t.Helper()
	name, err := cluster.ParseNewName(cluster.DefaultNameBase)
	if err != nil {
		t.Fatal(err)
	}
	kubeconfig, err := cluster.KubeconfigPath(t.TempDir(), name)
	if err != nil {
		t.Fatal(err)
	}
	return cluster.Request{Name: name, Kubeconfig: kubeconfig}
}

// checkEndedContexts calls every method with a context that was cancelled, then
// with one whose deadline has passed.
func checkEndedContexts(t testing.TB, b cluster.Backend) {
	t.Helper()
	req := validRequest(t)
	dedicated := req.Kubeconfig
	calls := map[string]func(ctx context.Context) error{
		"Detect": func(ctx context.Context) error { _, err := b.Detect(ctx); return err },
		"List":   func(ctx context.Context) error { _, err := b.List(ctx); return err },
		"Create": func(ctx context.Context) error { return b.Create(ctx, req, nil) },
		"Delete": func(ctx context.Context) error { return b.Delete(ctx, req.Name, dedicated) },
	}
	for _, method := range []string{"Detect", "List", "Create", "Delete"} {
		call := calls[method]

		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		err := call(cancelled)
		var classified *cluster.Error
		if !errors.Is(err, context.Canceled) || errors.As(err, &classified) {
			t.Errorf("%s with a cancelled context = %v, want an error that Is context.Canceled and is not a *cluster.Error", method, err)
		}
		checkErrorIsFixed(t, err)

		expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		err = call(expired)
		stop()
		if !errors.As(err, &classified) || classified.Class != cluster.ClassTimeout ||
			!errors.Is(err, cluster.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s with an expired deadline = %v, want a *cluster.Error of ClassTimeout that matches ErrTimeout and wraps context.DeadlineExceeded", method, err)
		}
		checkErrorIsFixed(t, err)
	}
}

func checkInvalidRequest(t testing.TB, b cluster.Backend) {
	t.Helper()
	err := b.Create(context.Background(), cluster.Request{}, nil)
	if err == nil {
		t.Error("Create accepted an invalid Request")
	}
	checkErrorIsFixed(t, err)
}

func checkZeroNameDelete(t testing.TB, b cluster.Backend) {
	t.Helper()
	err := b.Delete(context.Background(), cluster.Name{}, "")
	if err == nil {
		t.Error("Delete accepted the zero Name")
	}
	checkErrorIsFixed(t, err)
}

// checkErrorIsFixed checks that a *cluster.Error in err says nothing of its cause in
// Error(): the sentence is the operation and the class words, and LogText is the
// only place the cause may go.
func checkErrorIsFixed(t testing.TB, err error) {
	t.Helper()
	var classified *cluster.Error
	if !errors.As(err, &classified) {
		return
	}
	if want := "cluster " + string(classified.Op) + " failed: " + classified.Class.String(); classified.Error() != want {
		t.Errorf("Error() = %q, want the fixed %q", classified.Error(), want)
	}
	if !strings.HasPrefix(classified.LogText(), classified.Error()) {
		t.Errorf("LogText() = %q, want it to start with Error()", classified.LogText())
	}
}

// checkNotDedicatedKubeconfig gives Delete a file of the home that is not the
// dedicated kubeconfig of the cluster: a backend never deletes it.
func checkNotDedicatedKubeconfig(t testing.TB, b cluster.Backend) {
	t.Helper()
	req := validRequest(t)
	home := filepath.Dir(filepath.Dir(req.Kubeconfig))
	notDedicated := filepath.Join(home, ".ssh", "config")
	err := b.Delete(context.Background(), req.Name, notDedicated)
	if !errors.Is(err, cluster.ErrKubeconfigPath) {
		t.Errorf("Delete with a kubeconfig that is not the dedicated one = %v, want an error that matches ErrKubeconfigPath", err)
	}
}
