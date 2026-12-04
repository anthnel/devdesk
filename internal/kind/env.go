package kind

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/netproxy"
)

// providerVariable names the container engine the tool drives. It is always set, to the
// engine DevDesk resolved, Docker included: what the tool chooses by itself when both
// engines are installed is not measured (OC-58, section 4).
const providerVariable = "KIND_EXPERIMENTAL_PROVIDER"

// kubeconfigVariable is dropped from the environment of the tool, so that no file but the
// one named by --kubeconfig can be read or written.
const kubeconfigVariable = "KUBECONFIG"

// variablePrefix starts the name of every variable the tool reads for itself: KIND_CLUSTER_NAME
// names the cluster a command without --name acts on, KIND_EXPERIMENTAL_*_NETWORK picks the
// network a node joins. Case matters (variables do on Linux): `KIND`, `KINDLE` and `kind_x`
// are other names and stay.
const variablePrefix = "KIND_"

// envGOOS is the platform whose rules for environment variable names apply: names are case
// insensitive on windows and exact elsewhere. A seam, so a test can run both rules on any
// machine.
var envGOOS = runtime.GOOS

// childEnviron is the whole environment of the tool, built from base in this order:
//   - KUBECONFIG and every variable whose name starts with variablePrefix are dropped, so a
//     variable of the user's shell cannot change what the argv of DevDesk means (an entry with
//     no "=" is a name too), without regard to case on windows;
//   - the provider is set to engineName, the one KIND_ variable written, always, from the
//     engine in use;
//   - the proxy of the user is added through netproxy, the one entry point: values travel in the
//     environment, never in argv (S9). NO_PROXY is passed as it is, the tool completes it for
//     the node itself (OC-58, section 4);
//   - on windows, where names are case insensitive, the entries of one name are then merged,
//     the last one winning (lastOfEachName), so the tool never receives two spellings of one
//     variable.
//
// base is not modified.
func childEnviron(base []string, engineName string, fwd netproxy.Forward) []string {
	windows := envGOOS == "windows"
	env := make([]string, 0, len(base)+1)
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if windows {
			name = strings.ToUpper(name)
		}
		if name != kubeconfigVariable && !strings.HasPrefix(name, variablePrefix) {
			env = append(env, kv)
		}
	}
	env = append(env, providerVariable+"="+engineName)
	env = fwd.Environ(env)
	if windows {
		// After the proxy: HTTPS_PROXY and https_proxy are one name there, and the last wins.
		env = lastOfEachName(env)
	}
	return env
}

// lastOfEachName keeps, for every variable name read without regard to case, the last entry
// only, in the order those entries had. os/exec already removes duplicates without regard to
// case on windows, so this merge is deliberately redundant: it makes the environment
// deterministic and testable on any platform. An entry whose name is
// empty (`=C:=C:\x`, the per-drive directories) is not a variable of the user: it stays as it
// is and is not merged with another.
func lastOfEachName(env []string) []string {
	last := make(map[string]int, len(env))
	for i, kv := range env {
		if name, _, _ := strings.Cut(kv, "="); name != "" {
			last[strings.ToUpper(name)] = i
		}
	}
	out := make([]string, 0, len(env))
	for i, kv := range env {
		if name, _, _ := strings.Cut(kv, "="); name == "" || last[strings.ToUpper(name)] == i {
			out = append(out, kv)
		}
	}
	return out
}

// environ is childEnviron of this process for the engine this backend was opened for.
func (b *Backend) environ() []string {
	return childEnviron(os.Environ(), b.env.Engine, netproxy.ContainerForward())
}

// checkConfigured judges app.container_engine as written, with no I/O (Open calls it): the
// empty value, "auto" and the name of the engine in use are fine, and so is a path whose file
// name is exactly that engine, with or without ".exe", in any case. Anything else (another
// engine, a wrapper, nerdctl) is refused: the tool starts docker or podman found by name.
func checkConfigured(env cluster.Env) error {
	switch env.Configured {
	case "", engine.Auto, env.Engine:
		return nil
	}
	if isPath(env.Configured) && baseName(env.Configured) == env.Engine {
		return nil
	}
	return cluster.NewError(cluster.ClassEngineNotSupported, "", cluster.Name{},
		"the configured container engine is not "+env.Engine, nil)
}

// isPath reports a value that names a file rather than an engine.
func isPath(configured string) bool { return strings.ContainsAny(configured, `/\`) }

// baseName is the file name of a path, lower case, without ".exe". Both separators count on
// every platform: the value is what the user wrote.
func baseName(path string) string {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		path = path[i+1:]
	}
	return strings.TrimSuffix(strings.ToLower(path), ".exe")
}

// checkSameEngine runs before every call, in the Cmd. An engine configured by a path must be
// the very file the tool finds on PATH under the engine's name, because the tool starts the
// engine by name: otherwise DevDesk and the tool would talk to two engines. A configuration
// that is a name asks for nothing. The tool not finding the engine at all is the same refusal
// (neither "tool not found" nor "engine unreachable"). The operation of the returned error is
// left to the caller (callers set Op and Name).
func checkSameEngine(env cluster.Env, lookPath func(string) (string, error), sameFile func(a, b string) (bool, error)) error {
	if !isPath(env.Configured) {
		return nil
	}
	refuse := func(reason string) error {
		return cluster.NewError(cluster.ClassEngineNotSupported, "", cluster.Name{}, reason, nil)
	}
	onPath, err := lookPath(env.Engine)
	if err != nil {
		return refuse("the tool would not find " + env.Engine + " on PATH")
	}
	same, err := sameFile(env.Configured, onPath)
	if err != nil || !same {
		return refuse("the configured " + env.Engine + " is not the one on PATH, which the tool would use")
	}
	return nil
}

// sameFile reports whether two paths name the same file, links followed.
func sameFile(a, b string) (bool, error) {
	infoA, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	infoB, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(infoA, infoB), nil
}

// engineChanged is the reason of D11: one engine per call.
const engineChanged = "engine changed since the backend was opened"

// preflight is what every call checks before it starts anything: that the engine in use is
// still the one the backend was opened for (the router reopens the backend on every change of
// context, so this should not happen: the engine read goes through internal/docker, which
// follows engine.Current, and the tool is told another), and that an engine configured by a
// path is the one the tool would use.
func (b *Backend) preflight(op cluster.Operation, name cluster.Name) error {
	if engine.Current().Name != b.env.Engine {
		return cluster.NewError(cluster.ClassUnknown, op, name, engineChanged, nil)
	}
	err := checkSameEngine(b.env, exec.LookPath, sameFile)
	var classified *cluster.Error
	if errors.As(err, &classified) {
		classified.Op, classified.Name = op, name
	}
	return err
}
