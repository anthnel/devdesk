package kind

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-63a2 (DEVDESK-880), step 11 of the amended plan (R18, A.d): a creation whose wait expired with exit 0
// leaves the cluster in place, and only that case says so. What the production code must provide:
//
//	kubeconfig.go  const residueMaxBytes = cluster.ResidueMaxBytes   (X2: the form and the backend judge with one threshold)
//	create.go      the branch of Create for an exit 0 that failed (the wait) sets Error.ClusterLeft on the ClassTimeout
//	               it returns, and nowhere else; the error of secureCreated still wins over it (withTimeout)
//
// The sentence is cluster.MsgTimeoutLeft for the left case, cluster.MsgTimeout for the others: a kubeadm
// failure (exit 1) made the tool delete its nodes (it is never run with --retain), and DevDesk's own deadline
// kills the tool, so for those two "it was left in place" would be a lie.

func TestTheFormAndTheBackendJudgeAResidueWithOneThreshold(t *testing.T) {
	if residueMaxBytes != cluster.ResidueMaxBytes {
		t.Errorf("residueMaxBytes = %d, cluster.ResidueMaxBytes = %d: the creation form refuses a name by the same rule Create does", residueMaxBytes, cluster.ResidueMaxBytes)
	}
}

func TestAWaitThatExpiredLeavesTheClusterAndSaysSo(t *testing.T) {
	for _, tc := range []struct {
		name        string
		entry       map[string]string // engine -> entry of the dated table
		withWarning bool
	}{
		{"the warning line and the failed step", map[string]string{engine.Docker: "wait expired, 0.33, docker", engine.Podman: "wait expired, 0.33, podman"}, true},
		{"the failed step alone", map[string]string{engine.Docker: "wait expired, 0.33, docker", engine.Podman: "wait expired, 0.33, podman"}, false},
		{"another version of the tool", map[string]string{engine.Docker: "wait expired, 0.32, docker"}, true},
	} {
		forEachEngine(t, func(t *testing.T, shape engine.Shape) {
			id, ok := tc.entry[shape.Name]
			if !ok {
				return
			}
			t.Run(tc.name+", "+shape.Name, func(t *testing.T) {
				stderr := kindPrinted(shape, tableEntry(t, id))
				if !tc.withWarning {
					stderr = withoutWarning(stderr)
				}
				w := newWorld(t)
				engineOnly(t, shape)
				useCreateStub(t, "", toolWrites(w.path, 0o644, stderr))

				err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 5*time.Second), nil)

				classified := wantClass(t, err, cluster.ClassTimeout, cluster.OpCreate)
				if !classified.ClusterLeft || !cluster.ClusterLeft(err) {
					t.Error("ClusterLeft is not set: the tool exited 0, the cluster is in place and only not ready")
				}
				if got := cluster.UserMessage(err); got != cluster.MsgTimeoutLeft {
					t.Errorf("UserMessage = %q, want %q", got, cluster.MsgTimeoutLeft)
				}
				if classified.NodesMayRemain {
					t.Error("NodesMayRemain is set: the nodes exist, they are only not ready")
				}
				if !errors.Is(err, cluster.ErrTimeout) {
					t.Error("the error no longer matches ErrTimeout")
				}
				assertNeutral(t, err)
			})
		})
	}
}

// The other timeouts keep the plain sentence and the flag stays false: the tool deleted its nodes (kubeadm,
// exit 1) or was killed by the deadline.
func TestOtherTimeoutsDoNotSayLeft(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, kind := range []string{"deadline", "rate limiter", "connection refused"} {
			id := "kubeadm, " + kind + ", " + shape.Name
			t.Run(id, func(t *testing.T) {
				m := tableEntry(t, id)
				w := newWorldNamed(t, "dev")
				req := cluster.Request{Name: w.name, Kubeconfig: w.path}
				install(t, shape, append(engineReads(shape, nil), getClusters(shape, ""),
					kindExchange(createArgv(w.name, w.path, waitArg(0)), "", kindPrinted(shape, m), m.Exit)))

				err := open(t, shape).Create(context.Background(), req, nil)

				classified := wantClass(t, err, cluster.ClassTimeout, cluster.OpCreate)
				if classified.ClusterLeft || cluster.ClusterLeft(err) {
					t.Error("ClusterLeft is set for a kubeadm failure: the tool deleted its nodes, nothing is left in place")
				}
				if got := cluster.UserMessage(err); got != cluster.MsgTimeout {
					t.Errorf("UserMessage = %q, want %q", got, cluster.MsgTimeout)
				}
				wantNoFile(t, w)
			})
		}
	})
}

// DevDesk's own deadline kills the tool: nodes may remain, but "left in place" is not what is known.
func TestADeadlineOfDevDeskDoesNotSayLeft(t *testing.T) {
	w := newWorld(t)
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	_, _, _, err := createAgainstTheHelper(t, ctx, w, nil)

	classified := wantClass(t, err, cluster.ClassTimeout, cluster.OpCreate)
	if classified.ClusterLeft || cluster.ClusterLeft(err) {
		t.Error("ClusterLeft is set for the deadline of DevDesk: the tool was killed, it is not known what stands")
	}
	if got := cluster.UserMessage(err); got != cluster.MsgTimeout {
		t.Errorf("UserMessage = %q, want %q", got, cluster.MsgTimeout)
	}
}

// The failure to secure the file wins over the expired wait, in class AND in sentence AND in flag: the user
// must act on the file, and a flag that says "left in place" there would send them to the wrong problem.
func TestAnUnsafeFileKeepsItsClassWhenTheWaitExpired(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	engineOnly(t, shape)
	target := filepath.Join(w.home, "precious.yaml")
	writeMode(t, target, "apiVersion: v1\nkind: Config\nusers: [me]\n", 0o644)
	useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
		if err := os.Symlink(target, w.path); err != nil {
			return outcome{}, err
		}
		return outcome{Stderr: []byte(kindPrinted(shape, tableEntry(t, "wait expired, 0.33, docker")))}, nil
	})

	err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 5*time.Second), nil)

	classified := wantClass(t, err, cluster.ClassKubeconfigUnsafe, cluster.OpCreate)
	if classified.ClusterLeft || cluster.ClusterLeft(err) {
		t.Error("ClusterLeft is set on the unsafe-file error: only the timeout carries it")
	}
	if got := classified.UserMessage(); got != msgKubeconfigUnsafe("dev") {
		t.Errorf("UserMessage = %q, want the sentence of the unsafe file", got)
	}
}
