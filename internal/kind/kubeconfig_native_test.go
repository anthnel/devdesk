//go:build unix

package kind

import (
	"context"
	"os"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-87c (DEVDESK-983): the two places a sentence of the file layer is decided by when it happens.
// Both run on every platform through the seams (nativeFiles, createGOOS): the Windows layer itself
// is not run here.
//
//   - A kubeconfig held open by another program says what the operation did. A deletion that meets it
//     BEFORE the tool ran has deleted nothing, so it must not say "The cluster is deleted"; the
//     sentence of a deletion comes only from the removal after the tool.
//   - Where the kubeconfig a creation writes cannot be made private (Windows, for now), Create
//     refuses before the tool starts: the tool would make a real cluster and the creation would then
//     fail to secure its file.

// useNativeFiles installs a file layer for the duration of the test.
func useNativeFiles(t testing.TB, layer *nativeLayer) {
	t.Helper()
	previous := nativeFiles
	nativeFiles = layer
	t.Cleanup(func() { nativeFiles = previous })
}

func noRelease(string) {}

func TestADeletionThatMeetsAnOpenKubeconfigBeforeTheToolSaysNothingWasChanged(t *testing.T) {
	inUse := func() error { return classifyWinFileError(errorSharingViolation) }
	for _, tc := range []struct {
		name  string
		layer *nativeLayer
	}{
		{"the directory", &nativeLayer{
			prepareKubeDir:   func(string) error { return inUse() },
			inspectDedicated: func(string) (fileState, error) { return fileResidue, nil },
			removeDedicated:  func(string) error { return nil },
			release:          noRelease,
		}},
		{"the judgement of the file", &nativeLayer{
			prepareKubeDir:   func(string) error { return nil },
			inspectDedicated: func(string) (fileState, error) { return fileUnsafe, inUse() },
			removeDedicated:  func(string) error { return nil },
			release:          noRelease,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shape := useEngine(t, engine.Docker)
			w := newWorld(t)
			useNativeFiles(t, tc.layer)
			stub := &stubRunner{}
			useRunner(t, stub)

			err := open(t, shape).Delete(context.Background(), w.name, w.path)

			classified := wantClass(t, err, cluster.ClassKubeconfigInUse, "")
			if got := classified.UserMessage(); got != cluster.MsgKubeconfigInUse {
				t.Errorf("UserMessage = %q, want the neutral %q: the cluster is NOT deleted yet", got, cluster.MsgKubeconfigInUse)
			}
			if classified.Name != w.name {
				t.Errorf("Name = %q, want %q", classified.Name, w.name)
			}
			assertNeutral(t, err)
			if len(stub.calls) != 0 {
				t.Errorf("the tool ran %d times, want none: the file layer refused first", len(stub.calls))
			}
		})
	}
}

func TestADeletionThatMeetsAnOpenKubeconfigAfterTheToolSaysTheClusterIsDeleted(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	useNativeFiles(t, &nativeLayer{
		prepareKubeDir:   func(string) error { return nil },
		inspectDedicated: func(string) (fileState, error) { return fileResidue, nil },
		removeDedicated:  func(string) error { return classifyWinFileError(errorSharingViolation) },
		release:          noRelease,
	})
	stub := &stubRunner{fn: func(context.Context, []string, invocation) (outcome, error) {
		return outcome{Stderr: []byte(measuredDeleteOneNode)}, nil
	}}
	useRunner(t, stub)

	err := open(t, shape).Delete(context.Background(), w.name, w.path)

	classified := wantClass(t, err, cluster.ClassKubeconfigInUse, cluster.OpDelete)
	if got := classified.UserMessage(); got != cluster.MsgKubeconfigInUseDelete {
		t.Errorf("UserMessage = %q, want %q: the tool has deleted the cluster", got, cluster.MsgKubeconfigInUseDelete)
	}
	assertNeutral(t, err)
	if len(stub.calls) != 1 {
		t.Errorf("the tool ran %d times, want once", len(stub.calls))
	}
}

// A creation refuses a held residue before the tool starts, and says nothing was created.
func TestACreationThatMeetsAnOpenKubeconfigSaysNothingWasCreated(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	useNativeFiles(t, &nativeLayer{
		prepareKubeDir:   func(string) error { return classifyWinFileError(errorSharingViolation) },
		inspectDedicated: func(string) (fileState, error) { return fileAbsent, nil },
		removeDedicated:  func(string) error { return nil },
		release:          noRelease,
	})
	engineOnly(t, shape)
	stub := useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
		t.Error("the tool created something")
		return outcome{}, nil
	})

	err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

	classified := wantClass(t, err, cluster.ClassKubeconfigInUse, cluster.OpCreate)
	if got := classified.UserMessage(); got != cluster.MsgKubeconfigInUseCreate {
		t.Errorf("UserMessage = %q, want %q", got, cluster.MsgKubeconfigInUseCreate)
	}
	if len(stub.creates()) != 0 {
		t.Errorf("the tool ran a creation: %v", stub.creates())
	}
}

func TestCreateIsRefusedBeforeTheToolWhereThePrivateCreationIsNotDelivered(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	previous := createGOOS
	createGOOS = "windows"
	t.Cleanup(func() { createGOOS = previous })
	stub := useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
		t.Error("the tool ran")
		return outcome{}, nil
	})

	err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

	classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpCreate)
	if classified.Name != w.name || classified.UserMessage() != cluster.MsgFailed {
		t.Errorf("error = %q (user %q), want a ClassUnknown failure for %q", classified.Error(), classified.UserMessage(), w.name)
	}
	assertNeutral(t, err)
	if len(stub.calls) != 0 {
		t.Errorf("the tool or a read ran %d times, want none: the refusal comes first", len(stub.calls))
	}
	if _, statErr := os.Lstat(w.dir); !os.IsNotExist(statErr) {
		t.Errorf("~/.kube was created (%v): the refusal comes before anything is written", statErr)
	}
}
