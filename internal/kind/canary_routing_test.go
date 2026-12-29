//go:build linux

package kind

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// DEVDESK-1076, step 6: the whole routed creation, with the canary in the dedicated kubeconfig the
// tool writes, in the user's ~/.kube/config and in the credentials of a proxy URL that a failed node
// command prints. The proxy variables are not set: netproxy.ContainerForward reads them once for the
// process (see classify_test.go), and this file runs before tests that assert the tool's environment. None of it reaches the
// log, an argv, the stdin of the tool, a manifest or a text of the error; ~/.kube/config is neither
// read nor written, and the dedicated file is not read.

func atime(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	st := info.Sys().(*syscall.Stat_t)
	return time.Unix(int64(st.Atim.Sec), int64(st.Atim.Nsec))
}

// old puts the access time before the modification time, so that a read moves it even under relatime.
func old(t *testing.T, path string) {
	t.Helper()
	now := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, now.Add(-time.Hour), now); err != nil {
		t.Fatal(err)
	}
}

// readsMoveAtime says whether this filesystem lets a test see a read at all.
func readsMoveAtime(t *testing.T, dir string) bool {
	t.Helper()
	probe := filepath.Join(dir, "probe")
	if err := os.WriteFile(probe, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old(t, probe)
	was := atime(t, probe)
	if _, err := os.ReadFile(probe); err != nil {
		t.Fatal(err)
	}
	return atime(t, probe).After(was)
}

func TestARoutedCreationNeverReadsAKubeconfigNorLeaks(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode cluster.RoutingMode
		fail bool
	}{
		{"Gateway API installed", cluster.RoutingGatewayAPI, false},
		{"Gateway API failed", cluster.RoutingGatewayAPI, true},
		{"Ingress installed", cluster.RoutingIngress, false},
		{"Ingress failed", cluster.RoutingIngress, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fail := tc.fail
			shape := useEngine(t, engine.Docker)
			w := newWorld(t)
			engineOnly(t, shape)
			secret := []byte("client-key-data: " + canary.Value + "\n")
			kube := filepath.Dir(w.path)
			if err := os.MkdirAll(kube, 0o700); err != nil {
				t.Fatal(err)
			}
			user := filepath.Join(kube, "config")
			if err := os.WriteFile(user, secret, 0o600); err != nil {
				t.Fatal(err)
			}
			old(t, user)
			userBefore, err := os.Lstat(user)
			if err != nil {
				t.Fatal(err)
			}
			userRead := atime(t, user)
			seen := readsMoveAtime(t, t.TempDir())
			if !seen {
				t.Log("this filesystem does not move the access time on a read: the reads are not checked")
			}

			writes := toolWrites(w.path, 0o644, successText(shape))
			stub := useCreateStub(t, "", func(ctx context.Context, argv []string, inv invocation) (outcome, error) {
				res, err := writes(ctx, argv, inv)
				if err == nil {
					err = os.WriteFile(w.path, secret, 0o644)
				}
				if err == nil {
					old(t, w.path)
				}
				return res, err
			})
			seams := installRoutingSeams(t)
			var dedicatedRead time.Time
			seams.on["nodes"] = func(context.Context) (error, error) {
				dedicatedRead = atime(t, w.path)
				return nil, nil
			}
			if fail {
				seams.on["rollout"] = commandFails // its error holds a proxy URL with the password
			}
			logged := captureLog(t)
			r := routingRun{w: w, stub: stub, seams: seams, mode: tc.mode}

			err = r.create(t, context.Background())

			if (err != nil) != fail {
				t.Fatalf("Create = %v (%s)", err, cluster.LogText(err))
			}
			if seen {
				if got := atime(t, w.path); !got.Equal(dedicatedRead) || got.After(time.Now().Add(-90*time.Minute)) {
					t.Errorf("the dedicated kubeconfig was read: atime %v", got)
				}
				if got := atime(t, user); !got.Equal(userRead) {
					t.Errorf("~/.kube/config was read: atime %v, was %v", got, userRead)
				}
			}
			userAfter, statErr := os.Lstat(user)
			if statErr != nil {
				t.Fatal(statErr)
			}
			if !os.SameFile(userBefore, userAfter) || userBefore.Mode() != userAfter.Mode() || !userBefore.ModTime().Equal(userAfter.ModTime()) {
				t.Error("~/.kube/config changed")
			}
			if got, readErr := os.ReadFile(user); readErr != nil || !bytes.Equal(got, secret) {
				t.Errorf("~/.kube/config holds %q (%v)", got, readErr)
			}

			creates := stub.creates()
			if len(creates) != 1 || len(seams.manifests) == 0 {
				t.Fatalf("%d creations, %d manifests", len(creates), len(seams.manifests))
			}
			surfaces := canary.Surfaces{
				canary.Text("log", logged.String),
				canary.Lines("argv of the tool", func() []string { return creates[0].Args }),
				canary.Text("stdin of the tool", func() string { return string(creates[0].Stdin) }),
				canary.Text("manifests", func() string { return string(bytes.Join(seams.manifests, nil)) }),
			}
			var classified *cluster.Error
			if errors.As(err, &classified) {
				surfaces.Add(
					canary.Text("Error()", classified.Error),
					canary.Text("UserMessage()", classified.UserMessage),
					canary.Text("LogText()", classified.LogText),
				)
			}
			surfaces.AssertAbsent(t)
		})
	}
}
