//go:build unix

package kind

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b2 (DEVDESK-970), step 2.2: Backend.Delete (plan D25, D26; the decisions of the
// orchestrator for this PR). What the code is expected to offer:
//
//	func deleteArgv(n cluster.Name, kubeconfig string) []string
//		// {"delete", "cluster", "--name", n, "--kubeconfig", k}: the one function that spells the verb
//
// Delete, in this order: a context that ended is answered first (nothing is touched), then the
// input is validated (a zero name, a kubeconfig that is not the dedicated one: errors that are not
// classified, nothing touched, ~/.kube not created), then the engine is checked (preflight), then
// the dedicated directory is prepared (created 0700 when missing, an existing one left as it is
// when it resolves to a directory of the user) and the dedicated file judged BEFORE the tool is
// started (a link, a directory, another mode or another owner: ClassKubeconfigUnsafe, the tool
// not started, the target untouched), then the tool runs `delete cluster --name <n> --kubeconfig
// <path>` and nothing else (no engine call, no get clusters), and after an exit 0 the dedicated
// file is removed when it is a regular file (the tool keeps a 28-byte one, measurement OC-58
// section 5); an absent one is a success, and so is a cluster the tool does not know (exit 0).
// After a failure, a cancel or a deadline the file is not touched.
//
// The tests that need a file written or replaced while the tool "runs", or a look at the machine
// at the moment of the call, replace the runner (stubRunner); the others use fakecli, strict.

// dedicatedWorld is a home with the dedicated path of cluster dev under it.
type dedicatedWorld struct {
	home, dir, path string
	name            cluster.Name
}

func newWorld(t testing.TB) dedicatedWorld {
	t.Helper()
	home, dir, path := kubeFixture(t)
	return dedicatedWorld{home: home, dir: dir, path: path, name: mustNewName(t, "dev")}
}

// residue writes the file the tool keeps after a delete: 28 bytes, 0600, in a ~/.kube of 0700.
func (w dedicatedWorld) residue(t testing.TB) {
	t.Helper()
	if _, err := os.Lstat(w.dir); os.IsNotExist(err) {
		mkdirMode(t, w.dir, 0o700)
	}
	writeMode(t, w.path, measuredEmptiedKubeconfig, 0o600)
}

func (w dedicatedWorld) argv(name string) []string {
	return []string{"delete", "cluster", "--name", name, "--kubeconfig", w.path}
}

func (w dedicatedWorld) exists() bool {
	_, err := os.Lstat(w.path)
	return err == nil
}

// stdout and stderr of a delete under the engine of shape: the measured text, with the preamble
// of Podman first.
func deleteStderr(shape engine.Shape, text string) string { return podmanPreamble(shape) + text }

func TestDeleteRunsExactlyTheDedicatedArgv(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		w.residue(t)
		// The shell of the user is not the tool's: its KUBECONFIG and its KIND_ variables are dropped.
		t.Setenv("KUBECONFIG", filepath.Join(w.home, "other-config"))
		t.Setenv("KIND_CLUSTER_NAME", "somebody-else")
		t.Setenv("KIND_EXPERIMENTAL_PROVIDER", "nerdctl")
		fake := install(t, shape, []fakecli.Exchange{kindExchange(w.argv("dev"), "", deleteStderr(shape, measuredDeleteOneNode), 0)})

		err := open(t, shape).Delete(context.Background(), w.name, w.path)
		if err != nil {
			t.Fatalf("Delete = %v, want nil", err)
		}

		if got := toolsRun(fake); !slices.Equal(got, []string{toolBinary}) {
			t.Fatalf("processes started = %v, want the tool once and nothing else (no engine call, no get clusters)", got)
		}
		inv := fake.Invocations()[0]
		if !inv.Matched || !slices.Equal(inv.Args, w.argv("dev")) {
			t.Errorf("argv = %q, want %q", inv.Args, w.argv("dev"))
		}
		if v, _ := envValue(inv.Env, providerVariable); v != shape.Name || envCount(inv.Env, providerVariable) != 1 {
			t.Errorf("%s = %q (x%d), want exactly %q", providerVariable, v, envCount(inv.Env, providerVariable), shape.Name)
		}
		for _, dropped := range []string{"KUBECONFIG", "KIND_CLUSTER_NAME"} {
			if envCount(inv.Env, dropped) != 0 {
				t.Errorf("%s is in the environment of the tool", dropped)
			}
		}
		if w.exists() {
			t.Error("the kept file of 28 bytes is still there after a successful delete")
		}
	})
}

// A name the tool accepts and ParseNewName would not (a dot): `--name my.cluster` and the
// dedicated file named after it.
func TestDeleteOfAReportedNameWithADot(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		home := privateHome(t)
		name, err := cluster.ParseName("my.cluster")
		if err != nil {
			t.Fatal(err)
		}
		path, err := cluster.KubeconfigPath(home, name)
		if err != nil {
			t.Fatal(err)
		}
		args := []string{"delete", "cluster", "--name", "my.cluster", "--kubeconfig", path}
		fake := install(t, shape, []fakecli.Exchange{kindExchange(args, "", deleteStderr(shape, strings.ReplaceAll(measuredDeleteOneNode, "dev", "my.cluster")), 0)})

		if err := open(t, shape).Delete(context.Background(), name, path); err != nil {
			t.Fatalf("Delete = %v", err)
		}
		if got := invocationsOf(fake, toolBinary); len(got) != 1 || !slices.Equal(got[0].Args, args) {
			t.Errorf("journal = %+v, want one `delete cluster --name my.cluster --kubeconfig %s`", got, path)
		}
	})
}

// The tool is idempotent (measurement section 3 and 5) and so is Delete: a cluster it does not
// know exits 0 with one line; no file is created; twice in a row is nil twice.
func TestDeleteOfAnUnknownClusterIsNilAndCreatesNoFile(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		fake := install(t, shape, []fakecli.Exchange{kindExchange(w.argv("dev"), "", deleteStderr(shape, measuredDeleteUnknown), 0)})
		b := open(t, shape)

		for i := range 2 {
			if err := b.Delete(context.Background(), w.name, w.path); err != nil {
				t.Fatalf("Delete #%d = %v, want nil (an unknown cluster is already deleted)", i+1, err)
			}
		}
		if w.exists() {
			t.Error("the dedicated file exists after deleting a cluster that had none")
		}
		if got := len(invocationsOf(fake, toolBinary)); got != 2 {
			t.Errorf("%d runs of the tool, want 2: Delete asks the tool every time", got)
		}
		if got := modeOf(t, w.dir); got != 0o700 {
			t.Errorf("~/.kube has the mode %o, want 700 (DevDesk created it)", got)
		}
	})
}

// D25: a missing ~/.kube is created 0700 BEFORE the tool runs (the tool would create it 0755), at
// any umask, and the tool is the only thing started, once, for the delete.
func TestDeleteCreatesAMissingKubeDirectoryPrivateBeforeTheCall(t *testing.T) {
	for name, umask := range map[string]int{"umask 022": 0o022, "umask 0": 0, "a umask that removes owner bits": 0o277} {
		t.Run(name, func(t *testing.T) {
			shape := useEngine(t, engine.Docker)
			w := newWorld(t)
			previous := syscall.Umask(umask)
			defer syscall.Umask(previous)

			var seenDir fs.FileMode
			var dirExisted, fileExisted bool
			stub := &stubRunner{fn: func(context.Context, []string, invocation) (outcome, error) {
				if info, err := os.Lstat(w.dir); err == nil && info.IsDir() {
					dirExisted, seenDir = true, info.Mode().Perm()
				}
				_, err := os.Lstat(w.path)
				fileExisted = err == nil
				return outcome{Stderr: []byte(measuredDeleteUnknown)}, nil
			}}
			useRunner(t, stub)

			if err := open(t, shape).Delete(context.Background(), w.name, w.path); err != nil {
				t.Fatal(err)
			}
			if len(stub.calls) != 1 || stub.calls[0].Op != cluster.OpDelete || !slices.Equal(stub.calls[0].Args, w.argv("dev")) {
				t.Fatalf("calls = %+v, want one delete of cluster dev", stub.calls)
			}
			if stub.calls[0].Stdin != nil {
				t.Errorf("Stdin = %q, want none: a delete reads nothing", stub.calls[0].Stdin)
			}
			if !dirExisted || seenDir != 0o700 {
				t.Errorf("when the tool ran, ~/.kube existed = %v with the mode %o, want it created, 700, before the call", dirExisted, seenDir)
			}
			if fileExisted {
				t.Error("the dedicated file existed when the tool ran: DevDesk never pre-creates it")
			}
		})
	}
}

// After an exit 0 the regular file at the dedicated path is removed, whatever it holds, whether it
// was there before the call or the tool wrote it during; its neighbours are not touched.
func TestDeleteRemovesTheResidueOfAnExitZero(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, w dedicatedWorld)
		run   func(w dedicatedWorld) // what the tool does while it "runs"
	}{
		{"the 28-byte file the tool keeps", func(t *testing.T, w dedicatedWorld) { w.residue(t) }, nil},
		{"a larger regular file of 0600", func(t *testing.T, w dedicatedWorld) {
			mkdirMode(t, w.dir, 0o700)
			writeMode(t, w.path, "apiVersion: v1\nkind: Config\nclusters: []\ncontexts: []\nusers: []\n", 0o600)
		}, nil},
		{"no file at all", func(t *testing.T, w dedicatedWorld) { mkdirMode(t, w.dir, 0o700) }, nil},
		{"a file the tool writes during the run", func(t *testing.T, w dedicatedWorld) { mkdirMode(t, w.dir, 0o700) },
			func(w dedicatedWorld) { _ = os.WriteFile(w.path, []byte(measuredEmptiedKubeconfig), 0o600) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shape := useEngine(t, engine.Docker)
			w := newWorld(t)
			tt.setup(t, w)
			writeMode(t, filepath.Join(w.dir, "config"), "user: me\n", 0o600)
			useRunner(t, &stubRunner{fn: func(context.Context, []string, invocation) (outcome, error) {
				if tt.run != nil {
					tt.run(w)
				}
				return outcome{Stderr: []byte(measuredDeleteOneNode)}, nil
			}})

			if err := open(t, shape).Delete(context.Background(), w.name, w.path); err != nil {
				t.Fatalf("Delete = %v, want nil", err)
			}
			if w.exists() {
				t.Error("the dedicated file is still there after a successful delete")
			}
			if got := readFile(t, filepath.Join(w.dir, "config")); got != "user: me\n" {
				t.Errorf("the config of the user was touched: %q", got)
			}
		})
	}
}

// A failure of the tool leaves the file alone (the tool may not have run to its end), and it is a
// classified failure whose Error() is fixed.
func TestDeleteKeepsTheFileWhenTheToolFails(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		w.residue(t)
		fake := install(t, shape, []fakecli.Exchange{kindExchange(w.argv("dev"), "", deleteStderr(shape, "ERROR: failed to delete cluster \"dev\": something broke\n"), 1)})

		err := open(t, shape).Delete(context.Background(), w.name, w.path)

		classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpDelete)
		if classified.Name != w.name {
			t.Errorf("Name = %q, want %q", classified.Name, w.name)
		}
		if got, want := classified.Error(), "cluster delete failed: unknown"; got != want {
			t.Errorf("Error() = %q, want the fixed %q", got, want)
		}
		if classified.UserMessage() != cluster.MsgFailed {
			t.Errorf("UserMessage = %q, want %q", classified.UserMessage(), cluster.MsgFailed)
		}
		if !strings.Contains(classified.LogText(), "something broke") || strings.Contains(classified.LogText(), "using podman") {
			t.Errorf("LogText = %q, want the ERROR line of the tool and not the preamble", classified.LogText())
		}
		assertNeutral(t, err)
		if got := readFile(t, w.path); got != measuredEmptiedKubeconfig {
			t.Errorf("the file after a failure is %q, want it untouched", got)
		}
		if got := len(fake.Invocations()); got != 1 {
			t.Errorf("%d processes started, want 1", got)
		}
	})
}

// The credential of a URL in the tool's text reaches the log redacted and nothing else; the
// credential of the user's proxy travels in the environment of the tool and never in its argv
// (S9) nor in an error.
func TestDeleteNeverLeaksACredential(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		w.residue(t)
		proxy := "http://user:" + canary.Value + "@proxy.example.com:3128"
		t.Setenv("HTTPS_PROXY", proxy)
		stderr := deleteStderr(shape, "ERROR: failed to delete cluster \"dev\": Get \"https://user:"+canary.Value+"@nexus.example.com:443/v2/\" via "+proxy+": EOF\n")
		fake := install(t, shape, []fakecli.Exchange{kindExchange(w.argv("dev"), "", stderr, 1)})

		err := open(t, shape).Delete(context.Background(), w.name, w.path)

		classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpDelete)
		if len(fake.Invocations()) != 1 {
			t.Fatalf("%d processes started, want the tool once", len(fake.Invocations()))
		}
		inv := fake.Invocations()[0]
		canary.AssertPresent(t, canary.Lines("environment of the tool", func() []string { return inv.Env }))
		canary.AssertAbsent(t,
			canary.Lines("argv of the tool", func() []string { return append([]string{inv.Tool}, inv.Args...) }),
			canary.Text("Error()", classified.Error),
			canary.Text("UserMessage()", classified.UserMessage),
			canary.Text("LogText()", classified.LogText),
		)
		if !strings.Contains(classified.LogText(), "nexus.example.com:443") {
			t.Errorf("LogText = %q, want the host of the URL kept", classified.LogText())
		}
		assertNeutral(t, err)
	})
}

// The tool is never started for a dedicated file that is not a private regular file of the user
// (a link would be rewritten through, D26), and a ~/.kube that is not a directory of the user is
// refused the same way. The sentence is the fixed one of the class, with the name and no path.
func TestDeleteRefusesAnUnsafeStateBeforeStartingAnything(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, w dedicatedWorld)
		check func(t *testing.T, w dedicatedWorld) // what must be intact afterwards
	}{
		{"the dedicated file is a link to a file", func(t *testing.T, w dedicatedWorld) {
			mkdirMode(t, w.dir, 0o700)
			target := filepath.Join(w.home, "precious.yaml")
			writeMode(t, target, "apiVersion: v1\nkind: Config\nusers: [me]\n", 0o600)
			if err := os.Symlink(target, w.path); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, w dedicatedWorld) {
			if !isLink(t, w.path) || readFile(t, filepath.Join(w.home, "precious.yaml")) != "apiVersion: v1\nkind: Config\nusers: [me]\n" {
				t.Error("the link or its target was touched")
			}
		}},
		{"the dedicated file is a link to nothing", func(t *testing.T, w dedicatedWorld) {
			mkdirMode(t, w.dir, 0o700)
			if err := os.Symlink(filepath.Join(w.home, "missing"), w.path); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, w dedicatedWorld) {
			if _, err := os.Lstat(filepath.Join(w.home, "missing")); !os.IsNotExist(err) {
				t.Errorf("something now exists behind the dangling link (%v)", err)
			}
		}},
		{"the dedicated path is a directory", func(t *testing.T, w dedicatedWorld) {
			mkdirMode(t, w.dir, 0o700)
			mkdirMode(t, w.path, 0o700)
			writeMode(t, filepath.Join(w.path, "inside"), "x\n", 0o600)
		}, func(t *testing.T, w dedicatedWorld) {
			if readFile(t, filepath.Join(w.path, "inside")) != "x\n" {
				t.Error("the content of the directory was touched")
			}
		}},
		{"the dedicated file is readable by the group", func(t *testing.T, w dedicatedWorld) {
			mkdirMode(t, w.dir, 0o700)
			writeMode(t, w.path, "apiVersion: v1\nkind: Config\n", 0o640)
		}, func(t *testing.T, w dedicatedWorld) {
			if modeOf(t, w.path) != 0o640 || readFile(t, w.path) != "apiVersion: v1\nkind: Config\n" {
				t.Error("the file was touched")
			}
		}},
		{"the dedicated file is world-readable", func(t *testing.T, w dedicatedWorld) {
			mkdirMode(t, w.dir, 0o700)
			writeMode(t, w.path, "apiVersion: v1\nkind: Config\n", 0o644)
		}, func(t *testing.T, w dedicatedWorld) {
			if modeOf(t, w.path) != 0o644 {
				t.Error("the file was touched")
			}
		}},
		{"~/.kube is a regular file", func(t *testing.T, w dedicatedWorld) {
			writeMode(t, w.dir, "not a directory\n", 0o600)
		}, func(t *testing.T, w dedicatedWorld) {
			if readFile(t, w.dir) != "not a directory\n" {
				t.Error("the file that stands where ~/.kube should be was touched")
			}
		}},
		{"~/.kube is a link to a file", func(t *testing.T, w dedicatedWorld) {
			target := filepath.Join(w.home, "a-file")
			writeMode(t, target, "x\n", 0o600)
			if err := os.Symlink(target, w.dir); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, w dedicatedWorld) {
			if !isLink(t, w.dir) {
				t.Error("the link was replaced")
			}
		}},
		{"the dedicated file belongs to another user", func(t *testing.T, w dedicatedWorld) {
			w.residue(t)
			useOwner(t, uint32(os.Getuid())+1, true) //nolint:gosec // a uid is never negative
		}, func(t *testing.T, w dedicatedWorld) {
			if readFile(t, w.path) != measuredEmptiedKubeconfig {
				t.Error("the file was touched")
			}
		}},
	}
	for _, tt := range tests {
		forEachEngine(t, func(t *testing.T, shape engine.Shape) {
			t.Run(tt.name, func(t *testing.T) {
				w := newWorld(t)
				tt.setup(t, w)
				fake := install(t, shape, nil) // strict, and no exchange: the tool must not start

				err := open(t, shape).Delete(context.Background(), w.name, w.path)

				classified := wantClass(t, err, cluster.ClassKubeconfigUnsafe, cluster.OpDelete)
				if classified.Name != w.name {
					t.Errorf("Name = %q, want %q", classified.Name, w.name)
				}
				if got, want := classified.UserMessage(), msgKubeconfigUnsafe("dev"); got != want {
					t.Errorf("UserMessage = %q, want %q", got, want)
				}
				if got, want := classified.Error(), "cluster delete failed: kubeconfig unsafe"; got != want {
					t.Errorf("Error() = %q, want %q", got, want)
				}
				for _, shown := range []string{classified.Error(), classified.UserMessage()} {
					if strings.Contains(shown, w.home) {
						t.Errorf("%q holds the path of the file", shown)
					}
				}
				assertNeutral(t, err)
				if n := len(fake.Invocations()); n != 0 {
					t.Errorf("%d process(es) started for a file that is not safe to hand to the tool: %v", n, toolsRun(fake))
				}
				tt.check(t, w)
			})
		})
	}
}

// A ~/.kube that is a link to a directory of the user is common (dotfiles) and fine: the delete
// goes through it.
func TestDeleteGoesThroughAKubeDirectoryThatIsALink(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		real := filepath.Join(w.home, "dotfiles", "kube")
		if err := os.MkdirAll(real, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, w.dir); err != nil {
			t.Fatal(err)
		}
		writeMode(t, filepath.Join(real, filepath.Base(w.path)), measuredEmptiedKubeconfig, 0o600)
		install(t, shape, []fakecli.Exchange{kindExchange(w.argv("dev"), "", deleteStderr(shape, measuredDeleteOneNode), 0)})

		if err := open(t, shape).Delete(context.Background(), w.name, w.path); err != nil {
			t.Fatalf("Delete = %v, want nil", err)
		}
		if _, err := os.Lstat(filepath.Join(real, filepath.Base(w.path))); !os.IsNotExist(err) {
			t.Errorf("the file behind ~/.kube is still there (%v)", err)
		}
		if !isLink(t, w.dir) {
			t.Error("~/.kube is not a link any more")
		}
	})
}

// Whatever is not the dedicated kubeconfig of the cluster is refused before ANYTHING happens: the
// error is the one of the input (ErrKubeconfigPath, or the zero name), not a classified failure,
// nothing is started, and ~/.kube is not even created.
func TestDeleteRefusesAForeignInputWithoutTouchingTheMachine(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		fake := install(t, shape, nil)
		b := open(t, shape)

		userConfig := filepath.Join(w.home, ".kube", "config")
		mkdirMode(t, w.dir, 0o700)
		writeMode(t, userConfig, "users: [me]\n", 0o600)
		other := mustNewName(t, "staging")
		otherPath, err := cluster.KubeconfigPath(w.home, other)
		if err != nil {
			t.Fatal(err)
		}
		for name, path := range map[string]string{
			"~/.kube/config":               userConfig,
			"~/.ssh/config":                filepath.Join(w.home, ".ssh", "config"),
			"the file of another cluster":  otherPath,
			"a path with ..":               w.dir + "/../.kube/devdesk-dev.yaml", // not cleaned on purpose: Join would clean it
			"a relative path":              ".kube/devdesk-dev.yaml",
			"the empty path":               "",
			"the directory of the cluster": w.dir,
		} {
			err := b.Delete(context.Background(), w.name, path)
			if !errors.Is(err, cluster.ErrKubeconfigPath) {
				t.Errorf("%s: Delete = %v, want an error that matches ErrKubeconfigPath", name, err)
			}
			var classified *cluster.Error
			if errors.As(err, &classified) {
				t.Errorf("%s: %v is a classified failure, want the reason of the input", name, err)
			}
			assertNeutral(t, err)
		}
		if err := b.Delete(context.Background(), cluster.Name{}, w.path); err == nil {
			t.Error("Delete accepted the zero name")
		}
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d process(es) started, want none", n)
		}
		if got := readFile(t, userConfig); got != "users: [me]\n" {
			t.Errorf("the config of the user was touched: %q", got)
		}
	})
}

// Rejected input does not even create ~/.kube (validation comes before the preparation), and the
// same for a context that ended: it is answered before anything is validated or written.
func TestDeleteTouchesNothingForInputOrAContextItRefuses(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		fake := install(t, shape, nil)
		b := open(t, shape)

		_ = b.Delete(context.Background(), w.name, filepath.Join(w.home, ".ssh", "config"))
		_ = b.Delete(context.Background(), cluster.Name{}, w.path)
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		if err := b.Delete(cancelled, w.name, w.path); !errors.Is(err, context.Canceled) {
			t.Errorf("Delete with a cancelled context = %v, want context.Canceled", err)
		} else if errors.As(err, new(*cluster.Error)) {
			t.Errorf("a cancel is classified: %v", err)
		}
		expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer stop()
		err := b.Delete(expired, w.name, w.path)
		_ = wantClass(t, err, cluster.ClassTimeout, cluster.OpDelete)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Delete with an expired deadline = %v, want it to wrap context.DeadlineExceeded", err)
		}

		if _, err := os.Lstat(w.dir); !os.IsNotExist(err) {
			t.Errorf("~/.kube exists or cannot be read (%v): nothing may be created for input or a context that is refused", err)
		}
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d process(es) started, want none", n)
		}
	})
}

// D9 and D11 hold for Delete as for List: an engine configured by a path that is not the file the
// tool would find, or an engine that changed since the backend was opened, is refused with
// nothing started.
func TestDeleteChecksTheEngineBeforeStarting(t *testing.T) {
	t.Run("an engine configured by another path", func(t *testing.T) {
		shape := useEngine(t, engine.Podman)
		w := newWorld(t)
		w.residue(t)
		fake := install(t, shape, nil)
		b, err := Open(cluster.Env{Engine: engine.Podman, Configured: filepath.Join(t.TempDir(), "podman")})
		if err != nil {
			t.Fatal(err)
		}

		err = b.Delete(context.Background(), w.name, w.path)

		_ = wantClass(t, err, cluster.ClassEngineNotSupported, cluster.OpDelete)
		if !errors.Is(err, cluster.ErrEngineNotSupported) || cluster.UserMessage(err) != cluster.MsgEngineNotSupported {
			t.Errorf("Delete = %v (%q), want ErrEngineNotSupported and its sentence", err, cluster.UserMessage(err))
		}
		assertNeutral(t, err)
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d process(es) started, want none", n)
		}
		if got := readFile(t, w.path); got != measuredEmptiedKubeconfig {
			t.Errorf("the file was touched before the engine was checked: %q", got)
		}
	})
	for _, opened := range engine.Names() {
		current := engine.Podman
		if opened == engine.Podman {
			current = engine.Docker
		}
		t.Run("engine changed, opened for "+opened, func(t *testing.T) {
			shape := useEngine(t, opened)
			w := newWorld(t)
			w.residue(t)
			fake := install(t, shape, nil, toolBinary, engine.Docker, engine.Podman)
			b := open(t, shape)
			engine.SetCurrent(engine.ShapeFor(current))

			err := b.Delete(context.Background(), w.name, w.path)

			classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpDelete)
			if !strings.Contains(classified.LogText(), "engine changed since the backend was opened") {
				t.Errorf("LogText = %q, want the reason", classified.LogText())
			}
			assertNeutral(t, err)
			if n := len(fake.Invocations()); n != 0 {
				t.Errorf("%d process(es) started, want none", n)
			}
			if got := readFile(t, w.path); got != measuredEmptiedKubeconfig {
				t.Errorf("the file was touched: %q", got)
			}
		})
	}
}

func TestDeleteWithNoToolOnPath(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		w.residue(t)
		install(t, shape, nil, shape.Name) // the engine only

		err := open(t, shape).Delete(context.Background(), w.name, w.path)

		classified := wantClass(t, err, cluster.ClassToolNotFound, cluster.OpDelete)
		if classified.UserMessage() != cluster.MsgToolNotFound {
			t.Errorf("UserMessage = %q, want %q", classified.UserMessage(), cluster.MsgToolNotFound)
		}
		assertNeutral(t, err)
		if got := readFile(t, w.path); got != measuredEmptiedKubeconfig {
			t.Errorf("the file was touched although the tool never ran: %q", got)
		}
	})
}

// The tool replaces the file by a link while it runs (the window D29 accepts): the link is not
// followed and not removed, what it points at is intact, the tool ran once, and the failure is
// the one of the class (review I2 of 59b2 froze the decision): the cluster is gone, the file is
// not DevDesk's to remove, and the user is told so with the name.
func TestDeleteDoesNotFollowALinkThatAppearsWhileTheToolRuns(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	w.residue(t)
	target := filepath.Join(w.home, "precious.yaml")
	writeMode(t, target, "apiVersion: v1\nkind: Config\nusers: [me]\n", 0o600)
	stub := &stubRunner{fn: func(context.Context, []string, invocation) (outcome, error) {
		if err := os.Remove(w.path); err != nil {
			t.Error(err)
		}
		if err := os.Symlink(target, w.path); err != nil {
			t.Error(err)
		}
		return outcome{Stderr: []byte(measuredDeleteOneNode)}, nil
	}}
	useRunner(t, stub)

	err := open(t, shape).Delete(context.Background(), w.name, w.path)

	classified := wantClass(t, err, cluster.ClassKubeconfigUnsafe, cluster.OpDelete)
	if classified.Name != w.name {
		t.Errorf("Name = %q, want %q", classified.Name, w.name)
	}
	if got, want := classified.UserMessage(), msgKubeconfigUnsafe("dev"); got != want {
		t.Errorf("UserMessage = %q, want %q", got, want)
	}
	if got, want := classified.Error(), "cluster delete failed: kubeconfig unsafe"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	assertNeutral(t, err)
	if !isLink(t, w.path) {
		t.Error("the link that appeared was removed or replaced: only a regular file is removed, and a link is never followed")
	}
	if got := readFile(t, target); got != "apiVersion: v1\nkind: Config\nusers: [me]\n" {
		t.Errorf("the target of the link was modified: %q", got)
	}
	if len(stub.calls) != 1 {
		t.Errorf("the tool ran %d times, want once: the failure comes after the delete, it never triggers another", len(stub.calls))
	}
}

// ── Cancellation: a helper process stands in for the tool (criterion 4, guard G6) ──

// deleteAgainstTheHelper runs Delete against a helper process that sleeps 30 s, with ctx, and
// returns how long it took, the command exec.CommandContext built and the error.
func deleteAgainstTheHelper(t *testing.T, ctx context.Context, w dedicatedWorld, cancel context.CancelFunc) (time.Duration, *helperCommand, error) {
	t.Helper()
	shape := useEngine(t, engine.Docker)
	install(t, shape, nil, toolBinary) // G1: the tool the runner resolves is a fake one, though it is not started
	h := &helperCommand{}
	if cancel != nil {
		h.cancelWhenRunning(t, cancel) // the cancel comes once the helper really runs
	}
	previous := commandContext
	commandContext = h.command
	t.Cleanup(func() { commandContext = previous })
	t.Setenv(helperEnv, "1") // the child gets the environment of DevDesk: this wakes the helper

	start := time.Now()
	err := open(t, shape).Delete(ctx, w.name, w.path)
	return time.Since(start), h, err
}

func TestDeleteIsKilledWhenCancelledAndTouchesNothing(t *testing.T) {
	w := newWorld(t)
	w.residue(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	elapsed, h, err := deleteAgainstTheHelper(t, ctx, w, cancel)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Delete after a cancel = %v, want an error that matches context.Canceled", err)
	}
	if errors.As(err, new(*cluster.Error)) {
		t.Errorf("a cancel is classified (%v): it is the caller's decision, not a failure", err)
	}
	if elapsed > 3*time.Second {
		t.Errorf("Delete took %v to answer a cancel, want less than 3s", elapsed)
	}
	if h.cmd == nil || h.cmd.ProcessState == nil || !strings.Contains(h.cmd.ProcessState.String(), "killed") {
		t.Errorf("the process was not killed by the context: %+v", h.cmd)
	}
	if h.cmd != nil {
		if h.cmd.WaitDelay != waitDelay {
			t.Errorf("WaitDelay = %v, want %v", h.cmd.WaitDelay, waitDelay)
		}
		if got := reflect.ValueOf(h.cmd.Cancel).Pointer(); got != h.cancelCode {
			t.Error("Cmd.Cancel was replaced: the cancellation is the one of exec.CommandContext (G6)")
		}
	}
	if got := readFile(t, w.path); got != measuredEmptiedKubeconfig || modeOf(t, w.path) != 0o600 {
		t.Errorf("the dedicated file after a cancel is %q: it must be left alone, the caller deletes again with a fresh context", got)
	}
	assertNeutral(t, err)
}

func TestDeleteWithADeadlineIsATimeoutAndTouchesNothing(t *testing.T) {
	w := newWorld(t)
	w.residue(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	elapsed, _, err := deleteAgainstTheHelper(t, ctx, w, nil)

	_ = wantClass(t, err, cluster.ClassTimeout, cluster.OpDelete)
	if !errors.Is(err, cluster.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Delete = %v, want ErrTimeout wrapping context.DeadlineExceeded", err)
	}
	if elapsed > 3*time.Second {
		t.Errorf("Delete took %v to answer a deadline, want less than 3s", elapsed)
	}
	if got := readFile(t, w.path); got != measuredEmptiedKubeconfig {
		t.Errorf("the dedicated file after a deadline is %q, want it untouched", got)
	}
	assertNeutral(t, err)
}

// The words of the tool reach LogText only: the failure of a delete, whatever it says, is
// neutral.
func TestTheWordsOfTheToolAreInTheLogTextOnlyForDelete(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		install(t, shape, []fakecli.Exchange{kindExchange(w.argv("dev"), "",
			deleteStderr(shape, "ERROR: kind exploded: https://user:secret@nexus.example.com:443/v2/kindest/node\n"), 1)})

		err := open(t, shape).Delete(context.Background(), w.name, w.path)

		classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpDelete)
		if toolWord.MatchString(classified.Error()) || toolWord.MatchString(classified.UserMessage()) {
			t.Errorf("Error() %q or UserMessage() %q names the tool", classified.Error(), classified.UserMessage())
		}
		log := classified.LogText()
		if !toolWord.MatchString(log) || !strings.Contains(log, "nexus.example.com:443") {
			t.Errorf("LogText = %q, want the line of the tool, its host kept", log)
		}
		if strings.Contains(log, "secret") || strings.Contains(log, "user:") {
			t.Errorf("LogText = %q holds the credential of a URL", log)
		}
	})
}
