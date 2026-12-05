//go:build unix

package kind

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b3b (DEVDESK-970), step B4: Backend.Create (plan E1 to E14, contract of OC-59a). What the
// code is expected to offer: Create(ctx, req, progress) in create.go, taken out of backend.go (where it
// validates and refuses until now), with Capabilities.Operations = [detect list create delete].
//
// The ORDER, which these tests pin one link at a time (plan E1):
//
//	(1) a context that ended                       bare context.Canceled, or ClassTimeout wrapping DeadlineExceeded
//	(2) req.Validate()                             the reason of the input, not a classified failure
//	(3) cluster.CheckNameLimit(b, name, profile)   *cluster.NameError, UserMessage = ReasonNameTooLongForProfile
//	(4) checkDedicatedPath                         ErrKubeconfigPath (the path of THIS user's home)
//	(5) preflight                                  the engine of the backend is the one in use
//	(6) findTool                                   ClassToolNotFound
//	(7) readClusters(ctx, OpCreate)                the engine (ps, inspect), then `get clusters`
//	(8) the name is listed                         ClassNameTaken: the tool is NOT started, the file is NOT touched,
//	                                               ~/.kube is not created
//	(9) prepareKubeDir                             ~/.kube created 0700, its ancestors judged
//	(10) inspectDedicated                          absent: nothing; residue (<= 64 bytes): removed;
//	                                               credentials (> 64 bytes): ClassNameTaken; unsafe: ClassKubeconfigUnsafe
//	(11) nativeConfig(req)                         on STDIN of the tool
//	(12) the tool: `create cluster --name <n> --kubeconfig <path> --config - --wait <d>`
//	(13) classifyCreate                            the failure table of classify_test.go
//	(14) after an exit 0 (with or without the warning of an expired wait): secureCreated, 0600 by descriptor
//
// What fakecli cannot do (look at stdin, write the kubeconfig the tool would write, look at the
// machine at the moment of the call) goes through the stubRunner of stub_runner_test.go, with the
// engine reads still answered by fakecli; the cancellation goes through the helper process. Nothing
// here calls t.Parallel (runner, commandContext, engine.Current and the owner seams are global).

// ── Helpers ──────────────────────────────────────────────────────────────────

func (w dedicatedWorld) request(p cluster.Profile, wait time.Duration) cluster.Request {
	return cluster.Request{Name: w.name, Profile: p, Kubeconfig: w.path, Wait: wait}
}

func (w dedicatedWorld) createArgv(wait time.Duration) []string {
	return createArgv(w.name, w.path, waitArg(wait))
}

// newWorldNamed is a home with the dedicated path of the cluster called name under it.
func newWorldNamed(t testing.TB, name string) dedicatedWorld {
	t.Helper()
	home, dir, _ := kubeFixture(t)
	n := mustNewName(t, name)
	path, err := cluster.KubeconfigPath(home, n)
	if err != nil {
		t.Fatal(err)
	}
	return dedicatedWorld{home: home, dir: dir, path: path, name: n}
}

func (w dedicatedWorld) kubeDirExists() bool {
	_, err := os.Lstat(w.dir)
	return err == nil
}

// kindPrinted is what the tool prints for a table entry under shape: the entry as it is when it
// already starts with its provider lines (Podman's do), else the Docker provider line before it.
func kindPrinted(shape engine.Shape, m measuredText) string {
	if strings.HasPrefix(m.Stderr, measuredPodmanPreamble) || strings.HasPrefix(m.Stderr, measuredDockerProviderLine) {
		return m.Stderr
	}
	return providerPreamble(shape) + m.Stderr
}

// successText is the stderr of a creation that worked, under shape.
func successText(shape engine.Shape) string {
	return providerPreamble(shape) + measuredCreating + measuredSteps033 + measuredFooter
}

// createStub replaces the runner: `get clusters` answers listed, every other call goes to onCreate.
type createStub struct {
	*stubRunner
}

func useCreateStub(t testing.TB, listed string, onCreate func(ctx context.Context, env []string, inv invocation) (outcome, error)) *createStub {
	t.Helper()
	s := &createStub{}
	s.stubRunner = &stubRunner{fn: func(ctx context.Context, env []string, inv invocation) (outcome, error) {
		if slices.Equal(inv.Args, getClustersArgv()) {
			return outcome{Stdout: []byte(listed)}, nil
		}
		return onCreate(ctx, env, inv)
	}}
	useRunner(t, s.stubRunner)
	return s
}

// creates are the calls of the tool that are a creation (the reads are `get clusters`).
func (s *createStub) creates() []invocation {
	var out []invocation
	for _, c := range s.calls {
		if len(c.Args) > 0 && c.Args[0] == "create" {
			out = append(out, c)
		}
	}
	return out
}

func (s *createStub) createEnv() []string {
	for i := len(s.calls) - 1; i >= 0; i-- {
		if len(s.calls[i].Args) > 0 && s.calls[i].Args[0] == "create" {
			return s.envs[i]
		}
	}
	return nil
}

// toolWrites is the creation of a tool that writes its kubeconfig with mode and prints stderr, exit 0.
func toolWrites(path string, mode fs.FileMode, stderr string) func(context.Context, []string, invocation) (outcome, error) {
	return func(context.Context, []string, invocation) (outcome, error) {
		if err := os.WriteFile(path, []byte(kubeconfigContent), 0o600); err != nil {
			return outcome{}, err
		}
		if err := os.Chmod(path, mode); err != nil {
			return outcome{}, err
		}
		return outcome{Stderr: []byte(stderr)}, nil
	}
}

// kubeconfigContent is a file the tool might write: not measured, a few lines (it is never read).
const kubeconfigContent = "apiVersion: v1\nkind: Config\nclusters: []\n"

// engineOnly installs the engine of shape alone (the tool is the stub) and answers its reads, with
// the nodes given.
func engineOnly(t *testing.T, shape engine.Shape, nodes ...nodeCtr) *fakecli.Fake {
	t.Helper()
	return install(t, shape, engineReads(shape, nodes), shape.Name)
}

func wantFileIs(t testing.TB, path, content string, mode fs.FileMode) {
	t.Helper()
	if got := readFile(t, path); got != content {
		t.Errorf("%s holds %q, want %q", filepath.Base(path), got, content)
	}
	if got := modeOf(t, path); got != mode {
		t.Errorf("%s has the mode %o, want %o", filepath.Base(path), got, mode)
	}
}

func wantNoFile(t testing.TB, w dedicatedWorld) {
	t.Helper()
	if w.exists() {
		t.Errorf("the dedicated file exists: %s", readFile(t, w.path))
	}
}

// ── The order, the argv, the environment (fakecli, both engines) ─────────────

func TestCreateRunsTheReadsThenTheTool(t *testing.T) {
	for _, wait := range []time.Duration{0, 2 * time.Minute} {
		t.Run(waitArg(wait), func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				w := newWorld(t)
				// The shell of the user is not the tool's: KUBECONFIG and KIND_* are dropped, the provider is
				// the engine of the backend.
				t.Setenv("KUBECONFIG", filepath.Join(w.home, "other-config"))
				t.Setenv("KIND_CLUSTER_NAME", "somebody-else")
				t.Setenv("KIND_EXPERIMENTAL_PROVIDER", "nerdctl")
				// fakecli writes no file: the tool "says done" and wrote nothing, which is the failure of
				// plan E7. What this test reads is the journal.
				fake := install(t, shape, append(engineReads(shape, nil), getClusters(shape, ""),
					kindExchange(w.createArgv(wait), "", successText(shape), 0)))

				err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, wait), nil)

				if want := []string{shape.Name, toolBinary, toolBinary}; !slices.Equal(toolsRun(fake), want) {
					t.Fatalf("processes started = %v, want %v: the engine read, `get clusters`, then the creation (no inspect: no node)", toolsRun(fake), want)
				}
				inv := fake.Invocations()
				if !slices.Equal(inv[0].Args, []string{"ps", "-a", "-q", "--no-trunc", "--filter", "label=" + labelCluster}) {
					t.Errorf("first call = %q, want the read of the labelled containers", inv[0].Args)
				}
				if !slices.Equal(inv[1].Args, getClustersArgv()) || !slices.Equal(inv[2].Args, w.createArgv(wait)) || !inv[2].Matched {
					t.Errorf("tool calls = %q then %q, want `get clusters` then %q", inv[1].Args, inv[2].Args, w.createArgv(wait))
				}
				for _, call := range inv[1:] {
					if v, _ := envValue(call.Env, providerVariable); v != shape.Name || envCount(call.Env, providerVariable) != 1 {
						t.Errorf("%s = %q (x%d) for %q, want exactly %q", providerVariable, v, envCount(call.Env, providerVariable), call.Args, shape.Name)
					}
					for _, dropped := range []string{"KUBECONFIG", "KIND_CLUSTER_NAME"} {
						if envCount(call.Env, dropped) != 0 {
							t.Errorf("%s is in the environment of the tool for %q", dropped, call.Args)
						}
					}
				}
				// The tool said done and wrote no kubeconfig: nothing private to judge, ClassUnknown, and not
				// the class of an unsafe file (the sentence `not private to you` would be false).
				classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpCreate)
				if classified.Name != w.name || classified.UserMessage() != cluster.MsgFailed ||
					!strings.Contains(classified.LogText(), "no kubeconfig after a creation the tool reported as done") {
					t.Errorf("error = %q (user %q, log %q), want ClassUnknown for a creation that wrote no file", classified.Error(), classified.UserMessage(), classified.LogText())
				}
				assertNeutral(t, err)
			})
		})
	}
}

// The name of the cluster, the path and the duration are the only values of DevDesk in the argv; the
// whole profile goes on stdin.
func TestCreateHandsTheConfigurationOnStdin(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		profile := cluster.Profile{
			Nodes:      []cluster.NodeSpec{controlPlane("kindest/node:v1.37.0"), worker("")},
			Ports:      []cluster.PortMapping{{HostPort: 18081, NodePort: 30080, Protocol: "TCP"}},
			Mounts:     []cluster.Mount{{HostPath: "/srv/data", NodePath: "/data", ReadOnly: true}},
			APIAddress: cluster.DefaultAPIAddress,
		}
		req := w.request(profile, 90*time.Second)
		stub := useCreateStub(t, "", toolWrites(w.path, 0o600, successText(shape)))
		engineOnly(t, shape)

		if err := open(t, shape).Create(context.Background(), req, nil); err != nil {
			t.Fatalf("Create = %v, want nil", err)
		}

		creates := stub.creates()
		if len(creates) != 1 {
			t.Fatalf("%d creation(s) started, want one", len(creates))
		}
		want, err := nativeConfig(req)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(creates[0].Stdin, want) || len(want) == 0 {
			t.Errorf("stdin = %q, want the native configuration of the request:\n%s", creates[0].Stdin, want)
		}
		if !slices.Equal(creates[0].Args, w.createArgv(90*time.Second)) || creates[0].Op != cluster.OpCreate {
			t.Errorf("call = (%s, %q), want the argv %q", creates[0].Op, creates[0].Args, w.createArgv(90*time.Second))
		}
		for _, word := range creates[0].Args {
			for _, value := range []string{"18081", "/srv/data", "kindest/node"} {
				if strings.Contains(word, value) {
					t.Errorf("argv word %q holds a value of the profile: it belongs on stdin", word)
				}
			}
		}
		for _, call := range stub.calls {
			if slices.Equal(call.Args, getClustersArgv()) && call.Stdin != nil {
				t.Errorf("`get clusters` was given a stdin: %q", call.Stdin)
			}
		}
	})
}

// ── What a creation leaves: the kubeconfig ───────────────────────────────────

// Plan E7: after an exit 0 the file the tool wrote is 0600, whatever the umask it ran under.
func TestCreateSecuresTheKubeconfig(t *testing.T) {
	for _, mode := range []fs.FileMode{0o600, 0o644, 0o640, 0o666, 0o400} {
		t.Run(mode.String(), func(t *testing.T) {
			shape := useEngine(t, engine.Docker)
			w := newWorld(t)
			engineOnly(t, shape)
			var dirMode fs.FileMode
			var existed bool
			stub := useCreateStub(t, "", func(ctx context.Context, env []string, inv invocation) (outcome, error) {
				if info, err := os.Lstat(w.dir); err == nil && info.IsDir() {
					dirMode = info.Mode().Perm()
				}
				_, err := os.Lstat(w.path)
				existed = err == nil
				return toolWrites(w.path, mode, successText(shape))(ctx, env, inv)
			})

			err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

			if err != nil {
				t.Fatalf("Create = %v, want nil", err)
			}
			if dirMode != 0o700 || existed {
				t.Errorf("when the tool ran, ~/.kube had the mode %o and the file existed = %v, want 700 and no file: DevDesk prepares the directory, never the file", dirMode, existed)
			}
			info, err := os.Lstat(w.path)
			if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
				t.Errorf("the dedicated file after a creation = %v (%v), want a regular file of 0600", info, err)
			}
			if got := readFile(t, w.path); got != kubeconfigContent {
				t.Errorf("the content was changed: %q", got)
			}
			if n := len(stub.creates()); n != 1 {
				t.Errorf("%d creation(s), want one", n)
			}
		})
	}
}

// Plan E6, probe section 5: a wait that expired is an exit 0 with a warning; the cluster is there, its
// kubeconfig is secured FIRST, then the failure is the timeout, and the backend does nothing else.
func TestCreateWhenTheWaitExpires(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		id := "wait expired, 0.33, " + shape.Name
		w := newWorld(t)
		fake := engineOnly(t, shape)
		stub := useCreateStub(t, "", toolWrites(w.path, 0o644, kindPrinted(shape, tableEntry(t, id))))

		err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 5*time.Second), nil)

		classified := wantClass(t, err, cluster.ClassTimeout, cluster.OpCreate)
		// OC-63a2 (R18): the cluster is left in place, and the sentence says so.
		if classified.Name != w.name || classified.UserMessage() != cluster.MsgTimeoutLeft || classified.Error() != "cluster create failed: timeout" {
			t.Errorf("error = %q (user %q), want the fixed timeout that says the cluster was left", classified.Error(), classified.UserMessage())
		}
		if !classified.ClusterLeft || !cluster.ClusterLeft(err) {
			t.Error("ClusterLeft is not set: the wait expired with exit 0, the cluster is in place")
		}
		if !errors.Is(err, cluster.ErrTimeout) {
			t.Error("the error does not match ErrTimeout")
		}
		if classified.NodesMayRemain {
			t.Error("NodesMayRemain is set: the cluster exists, it is only not ready")
		}
		// The cluster is LEFT, with its kubeconfig private: the user deletes it from the list.
		wantFileIs(t, w.path, kubeconfigContent, 0o600)
		if len(stub.creates()) != 1 || len(stub.calls) != 2 {
			t.Errorf("calls = %d (%d creations), want `get clusters` and one creation, nothing after", len(stub.calls), len(stub.creates()))
		}
		if n := len(fake.Invocations()); n != 1 { // the `ps` of the name check
			t.Errorf("%d engine call(s), want only the read of the names: no deletion, no second read", n)
		}
		assertNeutral(t, err)
	})
}

// The failure of securing the file wins over the timeout (plan E7: the log says both), and the link is
// neither followed nor removed.
func TestCreateSecureCreatedFailureWinsOverTheTimeout(t *testing.T) {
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
	// Review finding I2: the log says BOTH, in fixed words and with the cause of the file failure.
	log := classified.LogText()
	if !strings.Contains(log, "the wait for the cluster timed out") {
		t.Errorf("LogText = %q, want the exact words `the wait for the cluster timed out`", log)
	}
	if !strings.Contains(log, "link") {
		t.Errorf("LogText = %q, want the cause of the file failure (a link) as well", log)
	}
	if classified.UserMessage() != msgKubeconfigUnsafe("dev") {
		t.Errorf("UserMessage = %q: the file failure is the one the user must act on", classified.UserMessage())
	}
	if !isLink(t, w.path) {
		t.Error("the link was replaced or removed")
	}
	wantFileIs(t, target, "apiVersion: v1\nkind: Config\nusers: [me]\n", 0o644)
	assertNeutral(t, err)
}

// Review finding I2, second half: a failure to secure the file that carries NO cause must not leave a
// separator hanging in the log (`...timed out;`). withTimeout (create.go) is what Create calls when the
// wait expired AND securing the file failed; no real file failure has an empty cause, so it is called
// with one built by hand. The symbol is the one of the first delivery of 59b3b: a rename is an edit of
// this test.
func TestTheTimeoutNoteLeavesNoDanglingSeparator(t *testing.T) {
	name := mustNewName(t, "dev")
	for _, cause := range []string{"", "   ", "the dedicated kubeconfig is a link"} {
		t.Run(fmt.Sprintf("cause %q", cause), func(t *testing.T) {
			secured := cluster.NewError(cluster.ClassKubeconfigUnsafe, "", cluster.Name{}, cause, nil)

			err := withTimeout(secured, cluster.OpCreate, name)

			classified := wantClass(t, err, cluster.ClassKubeconfigUnsafe, cluster.OpCreate)
			log := classified.LogText()
			if classified.Name != name {
				t.Errorf("Name = %q, want %q", classified.Name, name)
			}
			if !strings.Contains(log, "the wait for the cluster timed out") {
				t.Errorf("LogText = %q, want the note that the wait expired", log)
			}
			trimmed := strings.TrimSpace(log)
			for _, dangling := range []string{";", ":", ","} {
				if strings.HasSuffix(trimmed, dangling) {
					t.Errorf("LogText = %q ends with a hanging %q", log, dangling)
				}
			}
			if strings.Contains(log, "; ;") || strings.Contains(log, ";;") || strings.Contains(log, ": ;") {
				t.Errorf("LogText = %q holds an empty part between separators", log)
			}
			if cause != "" && cause != "   " && !strings.Contains(log, "link") {
				t.Errorf("LogText = %q lost the cause %q", log, cause)
			}
			assertNeutral(t, err)
		})
	}
}

// Review finding I1 (probe section 5): the warning line is not the only trace of a wait that ran out. A
// creation whose stderr says `✗ Waiting ≤ <d> for control-plane = Ready` while the exit code is 0 is NOT
// a success: ClassTimeout, the cluster left, its kubeconfig secured first. A wait that ends well (the
// same step, ended with the success mark and no `✗`) is a success.
func TestCreateWhenTheWaitFailedWithoutItsWarning(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		failedWait := withoutWarning(kindPrinted(shape, tableEntry(t, "wait expired, 0.33, "+shape.Name)))
		w := newWorld(t)
		fake := engineOnly(t, shape)
		stub := useCreateStub(t, "", toolWrites(w.path, 0o644, failedWait))

		err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 5*time.Second), nil)

		classified := wantClass(t, err, cluster.ClassTimeout, cluster.OpCreate)
		if classified.Name != w.name || classified.UserMessage() != cluster.MsgTimeoutLeft || !classified.ClusterLeft {
			t.Errorf("error = (name %q, user %q, left %v), want the timeout of dev that says the cluster was left",
				classified.Name, classified.UserMessage(), classified.ClusterLeft)
		}
		wantFileIs(t, w.path, kubeconfigContent, 0o600) // left, and secured before the failure is returned
		if len(stub.creates()) != 1 || len(stub.calls) != 2 || len(fake.Invocations()) != 1 {
			t.Errorf("calls = %d (%d creations), engine calls = %d, want `get clusters`, one creation, one engine read", len(stub.calls), len(stub.creates()), len(fake.Invocations()))
		}
		assertNeutral(t, err)
	})
}

func TestCreateWhenTheWaitEndedWell(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		engineOnly(t, shape)
		useCreateStub(t, "", toolWrites(w.path, 0o644, providerPreamble(shape)+measuredCreating+measuredSteps033+waitEndedWell+measuredFooter))

		if err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 5*time.Second), nil); err != nil {
			t.Fatalf("Create = %v, want nil: the wait ended with its success mark", err)
		}
		wantFileIs(t, w.path, kubeconfigContent, 0o600)
	})
}

// An exit 0 with no file written: ClassUnknown, with its own log line, and never the class of an
// unsafe file.
func TestCreateWhenNoKubeconfigWasWritten(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	engineOnly(t, shape)
	useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
		return outcome{Stderr: []byte(successText(shape))}, nil
	})

	err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

	classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpCreate)
	if classified.UserMessage() != cluster.MsgFailed || !strings.Contains(classified.LogText(), "no kubeconfig after a creation the tool reported as done") {
		t.Errorf("error = (user %q, log %q)", classified.UserMessage(), classified.LogText())
	}
	assertNeutral(t, err)
}

// The tool replaces the file by a link while it runs (the window the plan accepts): the link is not
// followed, what it points at keeps its mode, and the failure is the one of the class, with the name.
func TestCreateWhenALinkAppearsWhileTheToolRuns(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	engineOnly(t, shape)
	target := filepath.Join(w.home, "precious.yaml")
	writeMode(t, target, "apiVersion: v1\nkind: Config\nusers: [me]\n", 0o644)
	stub := useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
		if err := os.Symlink(target, w.path); err != nil {
			return outcome{}, err
		}
		return outcome{Stderr: []byte(successText(shape))}, nil
	})

	err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

	classified := wantClass(t, err, cluster.ClassKubeconfigUnsafe, cluster.OpCreate)
	if classified.Name != w.name || classified.UserMessage() != msgKubeconfigUnsafe("dev") || classified.Error() != "cluster create failed: kubeconfig unsafe" {
		t.Errorf("error = %q (user %q)", classified.Error(), classified.UserMessage())
	}
	if strings.Contains(classified.UserMessage(), w.home) || strings.Contains(classified.Error(), w.home) {
		t.Error("the sentence holds the path")
	}
	if !isLink(t, w.path) {
		t.Error("the link was removed or replaced")
	}
	wantFileIs(t, target, "apiVersion: v1\nkind: Config\nusers: [me]\n", 0o644)
	if len(stub.creates()) != 1 {
		t.Errorf("%d creations, want one: the failure comes after the tool, it never starts another", len(stub.creates()))
	}
	assertNeutral(t, err)
}

// Plan E9: after a failure of the tool nothing is touched, whatever is at the path.
func TestCreateAFailureOfTheToolTouchesNoFileAfterwards(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	engineOnly(t, shape)
	useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
		if err := os.WriteFile(w.path, []byte(kubeconfigContent), 0o600); err != nil {
			return outcome{}, err
		}
		if err := os.Chmod(w.path, 0o644); err != nil {
			return outcome{}, err
		}
		return outcome{Stderr: []byte(kindPrinted(shape, tableEntry(t, "pull, docker"))), ExitCode: 1}, nil
	})

	err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{Nodes: []cluster.NodeSpec{controlPlane("kindest/node:v0.0.0-probe")}}, 0), nil)

	_ = wantClass(t, err, cluster.ClassImagePull, cluster.OpCreate)
	wantFileIs(t, w.path, kubeconfigContent, 0o644) // not secured, not removed
}

// ── The dedicated file before the tool ───────────────────────────────────────

// Plan E1 (10): the residue the tool keeps after a delete (28 bytes, up to 64) is removed so the tool
// writes a new file, and the file is gone when the tool runs.
func TestCreateRemovesAResidueFirst(t *testing.T) {
	for _, size := range []int{len(measuredEmptiedKubeconfig), residueMaxBytes} {
		t.Run(fmt.Sprintf("%d bytes", size), func(t *testing.T) {
			shape := useEngine(t, engine.Docker)
			w := newWorld(t)
			mkdirMode(t, w.dir, 0o700)
			content := measuredEmptiedKubeconfig + strings.Repeat("#", size-len(measuredEmptiedKubeconfig))
			writeMode(t, w.path, content, 0o600)
			writeMode(t, filepath.Join(w.dir, "config"), "user: me\n", 0o600)
			engineOnly(t, shape)
			var existedWhenTheToolRan bool
			useCreateStub(t, "", func(ctx context.Context, env []string, inv invocation) (outcome, error) {
				_, err := os.Lstat(w.path)
				existedWhenTheToolRan = err == nil
				return toolWrites(w.path, 0o600, successText(shape))(ctx, env, inv)
			})

			err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

			if err != nil {
				t.Fatalf("Create = %v, want nil", err)
			}
			if existedWhenTheToolRan {
				t.Error("the residue was still there when the tool ran")
			}
			wantFileIs(t, w.path, kubeconfigContent, 0o600)
			if got := readFile(t, filepath.Join(w.dir, "config")); got != "user: me\n" {
				t.Errorf("the config of the user was touched: %q", got)
			}
		})
	}
}

// Plan E2: a dedicated file larger than the residue may hold the credentials of a cluster that is alive
// (on the other engine) or was deleted outside DevDesk: a creation NEVER removes it, it says the name is
// taken. The file is not read, only measured.
func TestCreateRefusesAKubeconfigWithCredentials(t *testing.T) {
	for _, size := range []int{residueMaxBytes + 1, 4096} {
		t.Run(fmt.Sprintf("%d bytes", size), func(t *testing.T) {
			shape := useEngine(t, engine.Docker)
			w := newWorld(t)
			mkdirMode(t, w.dir, 0o700)
			content := "apiVersion: v1\nkind: Config\n" + strings.Repeat("x", size-len("apiVersion: v1\nkind: Config\n"))
			writeMode(t, w.path, content, 0o600)
			engineOnly(t, shape)
			stub := useCreateStub(t, "", toolWrites(w.path, 0o600, successText(shape)))

			err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

			// OC-63a2 (X1): no cluster is listed, so the sentence does not say one exists; it is still a
			// name taken for a caller that tests errors.Is(err, cluster.ErrNameTaken).
			classified := wantClass(t, err, cluster.ClassKubeconfigLeft, cluster.OpCreate)
			if classified.Name != w.name || classified.UserMessage() != cluster.KubeconfigLeftMessage(w.name) {
				t.Errorf("error = (name %q, user %q), want the kubeconfig-left sentence of dev", classified.Name, classified.UserMessage())
			}
			if !errors.Is(err, cluster.ErrKubeconfigLeft) || !errors.Is(err, cluster.ErrNameTaken) {
				t.Error("the error must match ErrKubeconfigLeft and, for the old callers, ErrNameTaken")
			}
			if !strings.Contains(classified.LogText(), "a dedicated kubeconfig with credentials exists while no cluster of this name is listed") {
				t.Errorf("LogText = %q, want the reason", classified.LogText())
			}
			if n := len(stub.creates()); n != 0 {
				t.Errorf("the tool was started %d time(s) for a name that is taken", n)
			}
			wantFileIs(t, w.path, content, 0o600)
			assertNeutral(t, err)
		})
	}
}

// The dedicated file or ~/.kube that is not safe to hand to the tool: ClassKubeconfigUnsafe, the tool is
// not started, the target is intact.
func TestCreateRefusesAnUnsafeDedicatedFile(t *testing.T) {
	const precious = "apiVersion: v1\nkind: Config\nusers: [me]\n"
	tests := []struct {
		name  string
		setup func(t *testing.T, w dedicatedWorld)
		check func(t *testing.T, w dedicatedWorld)
	}{
		{"a link to a file", func(t *testing.T, w dedicatedWorld) {
			mkdirMode(t, w.dir, 0o700)
			writeMode(t, filepath.Join(w.home, "precious.yaml"), precious, 0o600)
			if err := os.Symlink(filepath.Join(w.home, "precious.yaml"), w.path); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, w dedicatedWorld) {
			if !isLink(t, w.path) {
				t.Error("the link was replaced")
			}
			wantFileIs(t, filepath.Join(w.home, "precious.yaml"), precious, 0o600)
		}},
		{"a file the group can read", func(t *testing.T, w dedicatedWorld) {
			mkdirMode(t, w.dir, 0o700)
			writeMode(t, w.path, precious, 0o640)
		}, func(t *testing.T, w dedicatedWorld) { wantFileIs(t, w.path, precious, 0o640) }},
		{"a world-readable file", func(t *testing.T, w dedicatedWorld) {
			mkdirMode(t, w.dir, 0o700)
			writeMode(t, w.path, precious, 0o644)
		}, func(t *testing.T, w dedicatedWorld) { wantFileIs(t, w.path, precious, 0o644) }},
		{"a directory", func(t *testing.T, w dedicatedWorld) {
			mkdirMode(t, w.dir, 0o700)
			mkdirMode(t, w.path, 0o700)
			writeMode(t, filepath.Join(w.path, "inside"), "x\n", 0o600)
		}, func(t *testing.T, w dedicatedWorld) {
			if readFile(t, filepath.Join(w.path, "inside")) != "x\n" {
				t.Error("the directory was touched")
			}
		}},
		{"~/.kube is a file", func(t *testing.T, w dedicatedWorld) {
			writeMode(t, w.dir, "not a directory\n", 0o600)
		}, func(t *testing.T, w dedicatedWorld) {
			if readFile(t, w.dir) != "not a directory\n" {
				t.Error("the file that stands where ~/.kube should be was touched")
			}
		}},
		{"a home that others can write in", func(t *testing.T, w dedicatedWorld) {
			if err := os.Chmod(w.home, 0o777); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, w dedicatedWorld) {
			if w.kubeDirExists() {
				t.Error("~/.kube was created under a home that others can write in")
			}
		}},
		{"a file of another owner", func(t *testing.T, w dedicatedWorld) {
			w.residue(t)
			useOwner(t, uint32(os.Getuid())+1, true) //nolint:gosec // a uid is never negative
		}, func(t *testing.T, w dedicatedWorld) { wantFileIs(t, w.path, measuredEmptiedKubeconfig, 0o600) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shape := useEngine(t, engine.Docker)
			w := newWorld(t)
			tt.setup(t, w)
			engineOnly(t, shape)
			stub := useCreateStub(t, "", toolWrites(w.path, 0o600, successText(shape)))

			err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

			classified := wantClass(t, err, cluster.ClassKubeconfigUnsafe, cluster.OpCreate)
			if classified.Name != w.name || classified.UserMessage() != msgKubeconfigUnsafe("dev") {
				t.Errorf("error = (name %q, user %q)", classified.Name, classified.UserMessage())
			}
			if strings.Contains(classified.UserMessage(), w.home) || strings.Contains(classified.Error(), w.home) {
				t.Error("a sentence holds the path of the home")
			}
			if n := len(stub.creates()); n != 0 {
				t.Errorf("the tool was started %d time(s) for a file that is not safe to hand to it", n)
			}
			tt.check(t, w)
			assertNeutral(t, err)
		})
	}
}

// ── The name, before the file (plan E1 (7) and (8)) ──────────────────────────

// A cluster of this name that is alive has a dedicated file of mode 0600 whose size can be that of a
// residue: the name is read BEFORE the file is judged, and a name that is listed (by the tool, by the
// engine's labels, or by both) starts nothing and touches nothing, ~/.kube included.
func TestCreateOfATakenNameStartsNothingAndTouchesNoFile(t *testing.T) {
	files := []struct {
		name  string
		write func(t *testing.T, w dedicatedWorld) string // returns the content kept
	}{
		{"no file at all", func(*testing.T, dedicatedWorld) string { return "" }},
		{"a file of the size of a residue", func(t *testing.T, w dedicatedWorld) string {
			w.residue(t)
			return measuredEmptiedKubeconfig
		}},
		{"a file with credentials", func(t *testing.T, w dedicatedWorld) string {
			mkdirMode(t, w.dir, 0o700)
			content := "apiVersion: v1\nkind: Config\n" + strings.Repeat("c", 4096)
			writeMode(t, w.path, content, 0o600)
			return content
		}},
	}
	listings := []struct {
		name   string
		listed string
		nodes  []nodeCtr
	}{
		{"listed by the tool", "dev\n", nil},
		{"a node with the label, unknown to the tool", "", []nodeCtr{{nodeID(1), "dev-control-plane", "exited", "dev", "control-plane", nil}}},
		{"both", "dev\n", []nodeCtr{{nodeID(1), "dev-control-plane", "running", "dev", "control-plane", api("127.0.0.1", "36331")}}},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, f := range files {
			for _, l := range listings {
				t.Run(f.name+", "+l.name, func(t *testing.T) {
					w := newWorld(t)
					content := f.write(t, w)
					fake := install(t, shape, append(engineReads(shape, l.nodes), getClusters(shape, l.listed),
						kindExchange(w.createArgv(0), "", successText(shape), 0))) // declared, never to be run

					err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

					classified := wantClass(t, err, cluster.ClassNameTaken, cluster.OpCreate)
					if classified.Name != w.name || classified.UserMessage() != cluster.NameTakenMessage(w.name) {
						t.Errorf("error = (name %q, user %q)", classified.Name, classified.UserMessage())
					}
					for _, call := range invocationsOf(fake, toolBinary) {
						if len(call.Args) > 0 && call.Args[0] == "create" {
							t.Errorf("the tool was started to create a cluster whose name is taken: %q", call.Args)
						}
					}
					if content == "" {
						if w.kubeDirExists() {
							t.Error("~/.kube was created for a creation that was refused")
						}
						wantNoFile(t, w)
					} else {
						wantFileIs(t, w.path, content, 0o600)
					}
					assertNeutral(t, err)
				})
			}
		}
	})
}

// A name is taken when it is the name, not when it starts or contains it.
func TestCreateOnlyAnExactNameIsTaken(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	engineOnly(t, shape, nodeCtr{nodeID(1), "dev-2-control-plane", "running", "dev-2", "control-plane", nil},
		nodeCtr{nodeID(2), "mydev-control-plane", "running", "mydev", "control-plane", nil})
	stub := useCreateStub(t, "dev-2\nmydev\ndevelopment\n", toolWrites(w.path, 0o600, successText(shape)))

	if err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil); err != nil {
		t.Fatalf("Create = %v, want nil: no cluster is called dev", err)
	}
	if len(stub.creates()) != 1 {
		t.Errorf("%d creations, want one", len(stub.creates()))
	}
}

// Plan E1 (7): an engine DevDesk cannot read is not a name that is free; the sentence of the engine layer
// comes through and nothing is started or written.
func TestCreateWithAnEngineThatCannotBeAsked(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, probe := range engineDown {
			if probe.Engine != shape.Name {
				continue
			}
			t.Run(probe.ID, func(t *testing.T) {
				w := newWorld(t)
				psArgv := []string{"ps", "-a", "-q", "--no-trunc", "--filter", "label=" + labelCluster}
				fake := install(t, shape, []fakecli.Exchange{
					engineExchange(shape, psArgv, "", probe.Stderr, 1),
					getClusters(shape, ""), kindExchange(w.createArgv(0), "", successText(shape), 0),
				})

				err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

				classified := wantClass(t, err, cluster.ClassEngineUnavailable, cluster.OpCreate)
				var down *docker.UnavailableError
				if !errors.As(err, &down) || classified.UserMessage() != down.UserMessage() || classified.UserMessage() == "" {
					t.Errorf("error = %v (user %q), want the sentence of the engine layer (OC-24) relayed", err, classified.UserMessage())
				}
				if n := len(invocationsOf(fake, toolBinary)); n != 0 {
					t.Errorf("the tool was started %d time(s) though the engine could not be asked", n)
				}
				if w.kubeDirExists() {
					t.Error("~/.kube was created")
				}
				assertNeutral(t, err)
			})
		}
	})
}

func TestCreateWithNoToolOnPath(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		fake := install(t, shape, engineReads(shape, nil), shape.Name) // the engine only

		err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

		classified := wantClass(t, err, cluster.ClassToolNotFound, cluster.OpCreate)
		if classified.UserMessage() != cluster.MsgToolNotFound {
			t.Errorf("UserMessage = %q, want %q", classified.UserMessage(), cluster.MsgToolNotFound)
		}
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d process(es) started: the tool is looked for BEFORE the engine is read (plan E1 (6))", n)
		}
		if w.kubeDirExists() {
			t.Error("~/.kube was created")
		}
		assertNeutral(t, err)
	})
}

// ── The failures the tool reports (plan table 5.1) ───────────────────────────

func TestCreateClassifiesWhatTheToolSays(t *testing.T) {
	probeImage := "kindest/node:v0.0.0-probe"
	cases := []struct {
		name    string
		ids     map[string]string // engine -> entry of the dated table
		cluster string            // the name asked for
		profile cluster.Profile
		class   cluster.Class
		message string // the sentence, "" when only the class is pinned
	}{
		{"a name taken between the read and the tool", map[string]string{engine.Docker: "name taken, docker", engine.Podman: "name taken, podman"}, "pr",
			cluster.Profile{}, cluster.ClassNameTaken, cluster.NameTakenMessage(mustNewName(t, "pr"))},
		{"an image that cannot be pulled", map[string]string{engine.Docker: "pull, docker", engine.Podman: "pull, podman"}, "dev",
			cluster.Profile{Nodes: []cluster.NodeSpec{controlPlane(probeImage)}}, cluster.ClassImagePull, cluster.MsgImagePull},
		{"an engine the tool cannot reach", map[string]string{engine.Docker: "engine down, create, docker", engine.Podman: "engine down, create, podman"}, "dev",
			cluster.Profile{}, cluster.ClassEngineUnavailable, cluster.MsgEngineUnavailable},
		{"a port that is taken", map[string]string{engine.Docker: "port taken, docker", engine.Podman: "port taken, podman, tcp"}, "dev",
			cluster.Profile{Ports: []cluster.PortMapping{{HostPort: 18081, NodePort: 30080, Protocol: "TCP"}}}, cluster.ClassPortTaken, cluster.MsgPortTaken},
		{"a port that is taken, tcp4", map[string]string{engine.Podman: "port taken, podman, tcp4"}, "dev",
			cluster.Profile{Ports: []cluster.PortMapping{{HostPort: 18081, NodePort: 30080, Protocol: "TCP"}}}, cluster.ClassPortTaken, cluster.MsgPortTaken},
		{"kubeadm that did not come up, deadline", map[string]string{engine.Docker: "kubeadm, deadline, docker", engine.Podman: "kubeadm, deadline, podman"}, "dev",
			cluster.Profile{}, cluster.ClassTimeout, cluster.MsgTimeout},
		{"kubeadm that did not come up, rate limiter", map[string]string{engine.Docker: "kubeadm, rate limiter, docker", engine.Podman: "kubeadm, rate limiter, podman"}, "dev",
			cluster.Profile{}, cluster.ClassTimeout, cluster.MsgTimeout},
		{"kubeadm that did not come up, connection refused", map[string]string{engine.Docker: "kubeadm, connection refused, docker", engine.Podman: "kubeadm, connection refused, podman"}, "dev",
			cluster.Profile{}, cluster.ClassTimeout, cluster.MsgTimeout},
		{"the race for the network of Podman, 6.2.1", map[string]string{engine.Podman: "network race, 6.2.1"}, "dev",
			cluster.Profile{}, cluster.ClassUnknown, cluster.MsgFailed},
		{"the race for the network of Podman, 5.8.11", map[string]string{engine.Podman: "network race, 5.8.11"}, "dev",
			cluster.Profile{}, cluster.ClassUnknown, cluster.MsgFailed},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, c := range cases {
			id, ok := c.ids[shape.Name]
			if !ok {
				continue
			}
			t.Run(c.name, func(t *testing.T) {
				m := tableEntry(t, id)
				w := newWorldNamed(t, c.cluster)
				req := cluster.Request{Name: w.name, Profile: c.profile, Kubeconfig: w.path}
				fake := install(t, shape, append(engineReads(shape, nil), getClusters(shape, ""),
					kindExchange(createArgv(w.name, w.path, waitArg(0)), "", kindPrinted(shape, m), m.Exit)))

				err := open(t, shape).Create(context.Background(), req, nil)

				classified := wantClass(t, err, c.class, cluster.OpCreate)
				if classified.Name != w.name || classified.UserMessage() != c.message {
					t.Errorf("error = (name %q, user %q), want (%q, %q)", classified.Name, classified.UserMessage(), w.name, c.message)
				}
				if want := "cluster create failed: " + c.class.String(); classified.Error() != want {
					t.Errorf("Error() = %q, want the fixed %q", classified.Error(), want)
				}
				if classified.NodesMayRemain {
					t.Error("NodesMayRemain is set: the tool says `Deleted nodes:` or never created one")
				}
				log := classified.LogText()
				if strings.Contains(log, `"ID":""`) || len(log) > 800 {
					t.Errorf("LogText is %d bytes and holds the very long JSON line of the engine information", len(log))
				}
				switch c.class {
				case cluster.ClassEngineUnavailable:
					if !strings.Contains(log, "Cannot connect to") {
						t.Errorf("LogText = %q, want the line of the engine", log)
					}
				case cluster.ClassUnknown:
					if !strings.Contains(log, "shared network race: ") {
						t.Errorf("LogText = %q, want the prefix `shared network race: `", log)
					}
				}
				if n := len(invocationsOf(fake, toolBinary)); n != 2 {
					t.Errorf("%d tool call(s), want `get clusters` and one creation: no retry", n)
				}
				wantNoFile(t, w)
				assertNeutral(t, err)
			})
		}
	})
}

// The nodes a failure may leave (plan E10): said by the error, never compensated by the backend, which
// neither waits, nor reads again, nor deletes.
func TestCreateFlagsNodesThatMayRemain(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want bool
	}{
		{"the balancer that the engine refused: `✗ Preparing nodes` and no `Deleted nodes:`", "balancer refused, docker", true},
		{"a port that is taken: the tool deleted its nodes", "port taken, docker", false},
		{"kubeadm: the tool deleted its nodes", "kubeadm, deadline, docker", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shape := useEngine(t, engine.Docker)
			w := newWorld(t)
			fake := engineOnly(t, shape)
			stub := useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
				m := tableEntry(t, tt.id)
				return outcome{Stderr: []byte(kindPrinted(shape, m)), ExitCode: m.Exit}, nil
			})
			req := w.request(cluster.Profile{Ports: []cluster.PortMapping{{HostPort: 18081, NodePort: 30080, Protocol: "TCP"}}}, 0)

			err := open(t, shape).Create(context.Background(), req, nil)

			classified := wantClass(t, err, classOf(tt.id), cluster.OpCreate)
			if classified.NodesMayRemain != tt.want || cluster.NodesMayRemain(err) != tt.want {
				t.Errorf("NodesMayRemain = %v (function %v), want %v", classified.NodesMayRemain, cluster.NodesMayRemain(err), tt.want)
			}
			if got, want := classified.Error(), "cluster create failed: "+classified.Class.String(); got != want {
				t.Errorf("Error() = %q, want the fixed %q", got, want)
			}
			// No wait, no second read, no deletion: the `ps` of the name check, `get clusters`, the creation.
			if len(stub.calls) != 2 || len(fake.Invocations()) != 1 {
				t.Errorf("%d tool call(s) and %d engine call(s), want 2 and 1: the backend does not compensate", len(stub.calls), len(fake.Invocations()))
			}
			assertNeutral(t, err)
		})
	}
}

func classOf(id string) cluster.Class {
	switch id {
	case "port taken, docker":
		return cluster.ClassPortTaken
	case "kubeadm, deadline, docker":
		return cluster.ClassTimeout
	}
	return cluster.ClassUnknown
}

// ── Input and context the backend refuses before it does anything ────────────

func TestCreateStartsNothingForInputItRefuses(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		fake := install(t, shape, nil, toolBinary, engine.Docker, engine.Podman) // strict, no exchange
		b := open(t, shape)
		other := mustNewName(t, "staging")
		otherPath, err := cluster.KubeconfigPath(w.home, other)
		if err != nil {
			t.Fatal(err)
		}
		foreignHome, err := cluster.KubeconfigPath(filepath.Join(t.TempDir(), "elsewhere"), w.name)
		if err != nil {
			t.Fatal(err)
		}
		twoPlanes := cluster.Profile{Nodes: []cluster.NodeSpec{controlPlane(""), controlPlane("")}}

		tests := []struct {
			name string
			req  cluster.Request
			want error // matched by errors.Is
		}{
			{"the zero request", cluster.Request{}, cluster.ErrInvalidName},
			{"the file of another cluster", cluster.Request{Name: w.name, Kubeconfig: otherPath}, cluster.ErrKubeconfigPath},
			{"~/.kube/config", cluster.Request{Name: w.name, Kubeconfig: filepath.Join(w.home, ".kube", "config")}, cluster.ErrKubeconfigPath},
			{"the dedicated path of ANOTHER home", cluster.Request{Name: w.name, Kubeconfig: foreignHome}, cluster.ErrKubeconfigPath},
			{"a profile that is invalid", w.request(cluster.Profile{Nodes: []cluster.NodeSpec{{Role: "janitor"}}}, 0), cluster.ErrInvalidProfile},
			{"a name over the limit of a profile with two control planes",
				cluster.Request{Name: mustNewName(t, strings.Repeat("a", 41)), Profile: twoPlanes, Kubeconfig: mustPath(t, w.home, strings.Repeat("a", 41))}, cluster.ErrInvalidName},
		}
		for _, tt := range tests {
			err := b.Create(context.Background(), tt.req, nil)
			if !errors.Is(err, tt.want) {
				t.Errorf("%s: Create = %v, want an error that matches %v", tt.name, err, tt.want)
			}
			if errors.As(err, new(*cluster.Error)) {
				t.Errorf("%s: %v is a classified failure, want the reason of the input", tt.name, err)
			}
			assertNeutral(t, err)
		}

		long := strings.Repeat("a", 41)
		err = b.Create(context.Background(), cluster.Request{Name: mustNewName(t, long), Profile: twoPlanes, Kubeconfig: mustPath(t, w.home, long)}, nil)
		if got, want := cluster.UserMessage(err), cluster.ReasonNameTooLongForProfile(40); got != want {
			t.Errorf("UserMessage = %q, want %q", got, want)
		}
		var nameErr *cluster.NameError
		if !errors.As(err, &nameErr) {
			t.Errorf("error = %T, want a *cluster.NameError", err)
		}

		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d process(es) started for input that is refused: %v", n, toolsRun(fake))
		}
		if w.kubeDirExists() {
			t.Error("~/.kube was created for input that is refused")
		}
	})
}

func mustPath(t testing.TB, home, name string) string {
	t.Helper()
	p, err := cluster.KubeconfigPath(home, mustNewName(t, name))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The budget is the backend's: a name of 40 passes with two control planes, a name of 49 passes with one;
// both are then judged like any other (here: listed, so taken).
func TestCreateAcceptsANameThatFitsItsProfile(t *testing.T) {
	tests := []struct {
		name  string
		len   int
		nodes []cluster.NodeSpec
	}{
		{"40 characters, two control planes", 40, []cluster.NodeSpec{controlPlane(""), controlPlane("")}},
		{"49 characters, one control plane", 49, []cluster.NodeSpec{controlPlane("")}},
		{"49 characters, one control plane and workers", 49, []cluster.NodeSpec{controlPlane(""), worker(""), worker("")}},
		{"49 characters, no node at all", 49, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shape := useEngine(t, engine.Docker)
			name := strings.Repeat("a", tt.len)
			w := newWorldNamed(t, name)
			install(t, shape, append(engineReads(shape, nil), getClusters(shape, name+"\n")))

			err := open(t, shape).Create(context.Background(), w.request(cluster.Profile{Nodes: tt.nodes}, 0), nil)

			_ = wantClass(t, err, cluster.ClassNameTaken, cluster.OpCreate) // it got past the budget, to the name
		})
	}
}

func TestCreateAnswersAContextThatEndedBeforeAnything(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		fake := install(t, shape, nil, toolBinary, engine.Docker, engine.Podman)
		b := open(t, shape)

		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		if err := b.Create(cancelled, w.request(cluster.Profile{}, 0), nil); !errors.Is(err, context.Canceled) || errors.As(err, new(*cluster.Error)) {
			t.Errorf("Create with a cancelled context = %v, want a bare context.Canceled", err)
		}
		// Ended first: even the zero request answers the context, not the input.
		if err := b.Create(cancelled, cluster.Request{}, nil); !errors.Is(err, context.Canceled) {
			t.Errorf("Create of the zero request with a cancelled context = %v, want context.Canceled", err)
		}
		expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer stop()
		err := b.Create(expired, w.request(cluster.Profile{}, 0), nil)
		_ = wantClass(t, err, cluster.ClassTimeout, cluster.OpCreate)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Create with an expired deadline = %v, want it to wrap context.DeadlineExceeded", err)
		}

		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d process(es) started, want none", n)
		}
		if w.kubeDirExists() {
			t.Error("~/.kube was created")
		}
	})
}

// D9 and D11 hold for Create as for the other calls: the engine configured by another path, or changed
// since the backend was opened, is refused with nothing started and nothing written.
func TestCreateChecksTheEngineBeforeStarting(t *testing.T) {
	t.Run("an engine configured by another path", func(t *testing.T) {
		shape := useEngine(t, engine.Podman)
		w := newWorld(t)
		fake := install(t, shape, nil)
		b, err := Open(cluster.Env{Engine: engine.Podman, Configured: filepath.Join(t.TempDir(), "podman")})
		if err != nil {
			t.Fatal(err)
		}

		err = b.Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

		_ = wantClass(t, err, cluster.ClassEngineNotSupported, cluster.OpCreate)
		if !errors.Is(err, cluster.ErrEngineNotSupported) || cluster.UserMessage(err) != cluster.MsgEngineNotSupported {
			t.Errorf("Create = %v (%q), want ErrEngineNotSupported and its sentence", err, cluster.UserMessage(err))
		}
		if n := len(fake.Invocations()); n != 0 || w.kubeDirExists() {
			t.Errorf("%d process(es) started, ~/.kube created = %v, want neither", n, w.kubeDirExists())
		}
		assertNeutral(t, err)
	})
	for _, opened := range engine.Names() {
		current := engine.Podman
		if opened == engine.Podman {
			current = engine.Docker
		}
		t.Run("engine changed, opened for "+opened, func(t *testing.T) {
			shape := useEngine(t, opened)
			w := newWorld(t)
			fake := install(t, shape, nil, toolBinary, engine.Docker, engine.Podman)
			b := open(t, shape)
			engine.SetCurrent(engine.ShapeFor(current))

			err := b.Create(context.Background(), w.request(cluster.Profile{}, 0), nil)

			classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpCreate)
			if !strings.Contains(classified.LogText(), "engine changed since the backend was opened") {
				t.Errorf("LogText = %q, want the reason", classified.LogText())
			}
			if n := len(fake.Invocations()); n != 0 || w.kubeDirExists() {
				t.Errorf("%d process(es) started, ~/.kube created = %v, want neither", n, w.kubeDirExists())
			}
			assertNeutral(t, err)
		})
	}
}

// ── progress: never called until OC-76a (plan E12) ───────────────────────────

func TestCreateNeverCallsProgress(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	progress := func(step cluster.Step) {
		t.Errorf("progress(%v) was called: stderr is read at the end, and the steps are for OC-76a", step)
	}
	tests := map[string]func(w dedicatedWorld) func(context.Context, []string, invocation) (outcome, error){
		"a success": func(w dedicatedWorld) func(context.Context, []string, invocation) (outcome, error) {
			return toolWrites(w.path, 0o600, successText(shape))
		},
		"a failure": func(dedicatedWorld) func(context.Context, []string, invocation) (outcome, error) {
			return func(context.Context, []string, invocation) (outcome, error) {
				m := tableEntry(t, "kubeadm, deadline, docker")
				return outcome{Stderr: []byte(m.Stderr), ExitCode: m.Exit}, nil
			}
		},
		"an expired wait": func(w dedicatedWorld) func(context.Context, []string, invocation) (outcome, error) {
			return toolWrites(w.path, 0o600, tableEntry(t, "wait expired, 0.33, docker").Stderr)
		},
	}
	for name, tool := range tests {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			engineOnly(t, shape)
			useCreateStub(t, "", tool(w))

			_ = open(t, shape).Create(context.Background(), w.request(cluster.Profile{}, 0), progress)
		})
	}
}

// ── The credential of the proxy of the user (S9) ─────────────────────────────

func TestCreateNeverLeaksACredential(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	engineOnly(t, shape)
	proxy := "http://user:" + canary.Value + "@proxy.example.com:3128"
	t.Setenv("HTTPS_PROXY", proxy)
	stderr := "ERROR: failed to create cluster: Get \"https://user:" + canary.Value + "@nexus.example.com:443/v2/\" via " + proxy + ": EOF\n"
	stub := useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
		return outcome{Stderr: []byte(stderr), ExitCode: 1}, nil
	})
	req := w.request(cluster.Profile{Nodes: []cluster.NodeSpec{controlPlane("")}}, 0)

	err := open(t, shape).Create(context.Background(), req, nil)

	classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpCreate)
	creates := stub.creates()
	if len(creates) != 1 {
		t.Fatalf("%d creations, want one", len(creates))
	}
	env := stub.createEnv()
	canary.AssertPresent(t, canary.Lines("environment of the tool", func() []string { return env }))
	canary.AssertAbsent(t,
		canary.Lines("argv of the tool", func() []string { return creates[0].Args }),
		canary.Text("stdin of the tool", func() string { return string(creates[0].Stdin) }),
		canary.Text("Error()", classified.Error),
		canary.Text("UserMessage()", classified.UserMessage),
		canary.Text("LogText()", classified.LogText),
	)
	if !strings.Contains(classified.LogText(), "nexus.example.com:443") {
		t.Errorf("LogText = %q, want the host of the URL kept", classified.LogText())
	}
	assertNeutral(t, err)
}

// ── Cancellation: a helper process stands in for the tool (criterion 4, guard G6) ──

// createAgainstTheHelper runs Create against a helper process that sleeps 30 s in place of the CREATION
// (the reads go to the fake tool, which answers them at once), with ctx. onTool is called with the helper that will
// stand in for it before Create starts, so a cancel can be tied to the moment the helper really runs
// (helperCommand.cancelWhenRunning). It returns how long Create took
// from the start of the call, the command exec.CommandContext built, the fake and the error.
func createAgainstTheHelper(t *testing.T, ctx context.Context, w dedicatedWorld, onTool func(h *helperCommand)) (time.Duration, *helperCommand, *fakecli.Fake, error) {
	t.Helper()
	shape := useEngine(t, engine.Docker)
	fake := install(t, shape, append(engineReads(shape, nil), getClusters(shape, "")))
	h := &helperCommand{}
	if onTool != nil {
		onTool(h)
	}
	previous := commandContext
	commandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if len(args) > 0 && args[0] == "create" {
			return h.command(ctx, name, args...)
		}
		return previous(ctx, name, args...)
	}
	t.Cleanup(func() { commandContext = previous })
	t.Setenv(helperEnv, "1") // the child gets the environment of DevDesk: this wakes the helper

	start := time.Now()
	err := open(t, shape).Create(ctx, w.request(cluster.Profile{}, 0), nil)
	return time.Since(start), h, fake, err
}

func wantNoDeleteAndNoFile(t *testing.T, fake *fakecli.Fake, w dedicatedWorld) {
	t.Helper()
	for _, call := range fake.Invocations() {
		if len(call.Args) > 0 && (call.Args[0] == "delete" || call.Args[0] == "rm" || call.Args[0] == "stop" || call.Args[0] == "kill") {
			t.Errorf("the backend ran %s %q after the end of the context: it never compensates", call.Tool, call.Args)
		}
	}
	wantNoFile(t, w)
}

func TestCreateIsKilledWhenCancelledAndDoesNotCompensate(t *testing.T) {
	w := newWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	elapsed, h, fake, err := createAgainstTheHelper(t, ctx, w, func(h *helperCommand) { h.cancelWhenRunning(t, cancel) })

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Create after a cancel = %v (%s), want an error that matches context.Canceled", err, cluster.LogText(err))
	}
	if errors.As(err, new(*cluster.Error)) {
		t.Errorf("a cancel is classified (%v): it is the caller's decision, not a failure", err)
	}
	if elapsed > 3*time.Second {
		t.Errorf("Create took %v to answer a cancel, want less than 3s", elapsed)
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
	wantNoDeleteAndNoFile(t, fake, w)
	assertNeutral(t, err)
}

func TestCreateWithADeadlineIsATimeoutAndDoesNotCompensate(t *testing.T) {
	w := newWorld(t)
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	elapsed, h, fake, err := createAgainstTheHelper(t, ctx, w, nil)

	_ = wantClass(t, err, cluster.ClassTimeout, cluster.OpCreate)
	if !errors.Is(err, cluster.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Create = %v, want ErrTimeout wrapping context.DeadlineExceeded", err)
	}
	if elapsed > 3*time.Second {
		t.Errorf("Create took %v to answer a deadline of 1.5s, want less than 3s", elapsed)
	}
	if h.cmd == nil {
		t.Error("the creation never reached the helper: the reads took longer than the deadline")
	}
	wantNoDeleteAndNoFile(t, fake, w)
	assertNeutral(t, err)
}
