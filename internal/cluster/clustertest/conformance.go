package clustertest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// CheckBackend is the conformance suite every backend runs in its own tests (the
// fake here, internal/kind on recorded fixtures). open builds a fresh backend for
// each check. It takes a testing.TB so that a test can prove the suite fails on a
// backend that breaks the contract, with a recording TB. The suite checks that:
//   - a backend is a cluster.Stopper exactly when it supports OpStop and OpStart;
//   - OwnsContainer answers false for nil and empty labels;
//   - Create with a cancelled context returns an error that Is context.Canceled and
//     is not a *cluster.Error;
//   - Create refuses an invalid Request;
//   - Delete refuses the zero Name;
//   - every error that is a *cluster.Error has a fixed Error() that holds no byte
//     of its cause.
func CheckBackend(t testing.TB, open func(t testing.TB) cluster.Backend) {
	t.Helper()
	checkStopper(t, open(t))
	checkOwnsNothingWithoutLabels(t, open(t))
	checkCancelledCreate(t, open(t))
	checkInvalidRequest(t, open(t))
	checkZeroNameDelete(t, open(t))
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

func checkCancelledCreate(t testing.TB, b cluster.Backend) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := b.Create(ctx, validRequest(t), nil)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Create with a cancelled context = %v, want an error that Is context.Canceled", err)
	}
	var classified *cluster.Error
	if errors.As(err, &classified) {
		t.Errorf("Create with a cancelled context = %v, want an error that is not a *cluster.Error", err)
	}
	checkErrorIsFixed(t, err)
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
