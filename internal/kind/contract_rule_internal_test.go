package kind

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// What a contract of the cluster tool may ask the tool. The tool acts on whatever cluster it is told to
// and, told nothing, on the one named in its environment: a contract that creates and deletes clusters
// on a machine of the lab may only ever name its own. The rule is the allow list the recorder asks before
// it starts anything (contract_recorder_internal_test.go), and it is pure:
//
//	func clusterArgvRule(runID, home string, stdinOf func(role string) ([]byte, error)) ruleFunc
//	type ruleFunc func(argv []string, stdin []byte) error // nil: the run may start
//
// It accepts EXACTLY these runs (the words after the binary), and nothing else, each refusal naming what
// it refused:
//
//	version
//	get clusters
//	create cluster --name N --kubeconfig K --config - --wait 5m0s      stdin = stdinOf(role)
//	delete cluster --name N --kubeconfig K                              no stdin
//
// with N = ddc-<runID>-<role>, the role one of {a, port, w, m, g, i, k0..k3} for a creation and those plus ghost for a deletion,
// and K the dedicated kubeconfig of N under the home of the contract (cluster.KubeconfigPath(home, N)),
// never ~/.kube/config and never the file of another name. The words come in that order, each one word
// (--name=N is refused), once; the wait is the one DevDesk passes (the default wait, "5m0s"); the
// configuration on stdin is the very one the contract built for the role (byte for byte), so a contract
// cannot ask the tool for a mount, a port or an image nobody wrote down. Everything else is refused:
// --image, --retain, --all, `delete clusters`, `get kubeconfig`, `export`, `load`, `build`, a verbosity
// flag, a name outside the run, a name of the run with another shape.

const (
	ruleRun   = "20261204-a1b2c3d4"
	otherRun  = "20261204-ffffffff"
	ruleHome  = "/tmp/ddc-home-1234"
	ruleWait  = "5m0s"
	nodeImage = "kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5"
)

// roleProfile is the profile the contract builds for a role: the default profile, and for "port" the
// same with one published port; for "w" the default profile with one worker; for "m" the same with one registry; "g" and "i" the one with a worker (roleStdin adds their routing).
func roleProfile(role string) cluster.Profile {
	p := cluster.Profile{
		Name:       "dev",
		Nodes:      []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: nodeImage}},
		APIAddress: cluster.DefaultAPIAddress,
	}
	if role == "w" || role == "m" || role == "g" || role == "i" {
		p = p.WithWorkers(contractWorkers)
	}
	if role == "m" {
		p.Registries = []cluster.Registry{{Host: mirrorHost, ConfigDir: ruleHome + "/" + mirrorDirName}}
	}
	if role == "port" {
		p.Ports = []cluster.PortMapping{{HostPort: 18081, NodePort: 30081, ListenAddress: netip.MustParseAddr("127.0.0.1"), Protocol: "tcp"}}
	}
	if image, ok := ruleImages[role]; ok {
		p = p.WithNodeImage(image)
	}
	return p
}

// ruleImages gives the version roles (OC-97) a configuration of their own, so a mixed up stdin shows.
var ruleImages = map[string]string{
	"k0": "kindest/node:v1.0.0@sha256:" + strings.Repeat("0", 64),
	"k1": "kindest/node:v1.1.0@sha256:" + strings.Repeat("1", 64),
	"k2": "kindest/node:v1.2.0@sha256:" + strings.Repeat("2", 64),
	"k3": "kindest/node:v1.3.0@sha256:" + strings.Repeat("3", 64),
}

func roleStdin(role string) ([]byte, error) {
	req := cluster.Request{Profile: roleProfile(role)}
	if role == "g" {
		req.Routing = labRouting()
	}
	if role == "i" {
		req.Routing = ingressLabRouting()
	}
	return nativeConfig(req)
}

func ruleName(run, role string) string { return "ddc-" + run + "-" + role }

func ruleKubeconfig(home, name string) string { return home + "/.kube/devdesk-" + name + ".yaml" }

func ruleCreate(run, role string) []string {
	name := ruleName(run, role)
	return []string{"create", "cluster", "--name", name, "--kubeconfig", ruleKubeconfig(ruleHome, name), "--config", "-", "--wait", ruleWait}
}

func ruleDelete(run, role string) []string {
	name := ruleName(run, role)
	return []string{"delete", "cluster", "--name", name, "--kubeconfig", ruleKubeconfig(ruleHome, name)}
}

func replaced(argv []string, from, to string) []string {
	out := slices.Clone(argv)
	i := slices.Index(out, from)
	if i < 0 {
		panic("the test replaces a word that is not there: " + from)
	}
	out[i] = to
	return out
}

func TestClusterArgvRuleAcceptsTheRunsOfTheContract(t *testing.T) {
	skip.OnWindows(t, "the cluster contract runs in the Linux test VMs; its paths are POSIX paths and its home rule reads them with filepath.IsAbs")
	rule := clusterArgvRule(ruleRun, ruleHome, roleStdin)
	aStdin, _ := roleStdin("a")
	portStdin, _ := roleStdin("port")
	workersStdin, _ := roleStdin("w")
	imageStdin, _ := roleStdin("k1")
	mirrorStdin, _ := roleStdin("m")
	gatewayStdin, _ := roleStdin("g")
	ingressStdin, _ := roleStdin("i")
	tests := []struct {
		name  string
		argv  []string
		stdin []byte
	}{
		{"version", []string{"version"}, nil},
		{"get clusters", []string{"get", "clusters"}, nil},
		{"create the cluster of the run", ruleCreate(ruleRun, "a"), aStdin},
		{"create the cluster with a published port", ruleCreate(ruleRun, "port"), portStdin},
		{"the same, as the backend builds it", createArgv(mustName(t, ruleName(ruleRun, "a")), ruleKubeconfig(ruleHome, ruleName(ruleRun, "a")), waitArg(0)), aStdin},
		{"create the cluster with workers", ruleCreate(ruleRun, "w"), workersStdin},
		{"create the cluster with a registry directory", ruleCreate(ruleRun, "m"), mirrorStdin},
		{"create the cluster of Gateway API", ruleCreate(ruleRun, "g"), gatewayStdin},
		{"delete the cluster of Gateway API", ruleDelete(ruleRun, "g"), nil},
		{"create the cluster of Ingress", ruleCreate(ruleRun, "i"), ingressStdin},
		{"delete the cluster of Ingress", ruleDelete(ruleRun, "i"), nil},
		{"delete the cluster with a registry directory", ruleDelete(ruleRun, "m"), nil},
		{"create the cluster of a Kubernetes version", ruleCreate(ruleRun, "k1"), imageStdin},
		{"delete the cluster of the last Kubernetes version", ruleDelete(ruleRun, "k3"), nil},
		{"delete the cluster of the run", ruleDelete(ruleRun, "a"), nil},
		{"delete the cluster with workers", ruleDelete(ruleRun, "w"), nil},
		{"delete the cluster that does not exist", ruleDelete(ruleRun, "ghost"), nil},
		{"delete the cluster with a port", ruleDelete(ruleRun, "port"), nil},
		{"the same, as the backend builds it", deleteArgv(mustName(t, ruleName(ruleRun, "a")), ruleKubeconfig(ruleHome, ruleName(ruleRun, "a"))), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := rule(tt.argv, tt.stdin); err != nil {
				t.Errorf("rule(%q) = %v, want it accepted", tt.argv, err)
			}
		})
	}
}

func mustName(t testing.TB, s string) cluster.Name {
	t.Helper()
	n, err := cluster.ParseName(s)
	if err != nil {
		t.Fatalf("ParseName(%q) = %v", s, err)
	}
	return n
}

func TestClusterArgvRuleAcceptsOnlyTheClustersOfTheRun(t *testing.T) {
	skip.OnWindows(t, "the cluster contract runs in the Linux test VMs; its paths are POSIX paths and its home rule reads them with filepath.IsAbs")
	aStdin, _ := roleStdin("a")
	portStdin, _ := roleStdin("port")
	workersStdin, _ := roleStdin("w")
	mirrorStdin, _ := roleStdin("m")
	a := ruleName(ruleRun, "a")
	kubeconfig := ruleKubeconfig(ruleHome, a)
	tests := []struct {
		name  string
		argv  []string
		stdin []byte
		want  string // what the refusal must name
	}{
		// a role of the versions check past the table
		{"delete a version role past the table", ruleDelete(ruleRun, "k4"), nil, ruleName(ruleRun, "k4")},
		// the registry directory of the mirror cluster
		{"the mirror cluster, asked without its registry", ruleCreate(ruleRun, "m"), workersStdin, "stdin"},
		{"a registry mount on a cluster that has none", ruleCreate(ruleRun, "w"), mirrorStdin, "stdin"},
		{"a mount nobody wrote on the mirror cluster", ruleCreate(ruleRun, "m"), append(slices.Clone(mirrorStdin), []byte("      - hostPath: /\n        containerPath: /host\n")...), "stdin"},
		// the name
		{"create a cluster that exists on the machine", replaced(ruleCreate(ruleRun, "a"), a, "dev"), aStdin, "dev"},
		{"create a cluster of another run", ruleCreate(otherRun, "a"), aStdin, ruleName(otherRun, "a")},
		{"delete a cluster of another run", ruleDelete(otherRun, "a"), nil, ruleName(otherRun, "a")},
		{"delete the node sentinel, which is a cluster to the tool", replaced(ruleDelete(ruleRun, "a"), a, "ddc-sentinel-"+ruleRun), nil, "ddc-sentinel-"},
		{"a role the contract does not use", ruleCreate(ruleRun, "b"), aStdin, ruleName(ruleRun, "b")},
		{"an unknown role", ruleCreate(ruleRun, "x"), aStdin, ruleName(ruleRun, "x")},
		{"the cluster with workers, asked with one node", ruleCreate(ruleRun, "w"), aStdin, "stdin"},
		{"the cluster of one node, asked with workers", ruleCreate(ruleRun, "a"), workersStdin, "stdin"},
		{"a Kubernetes version asked with the image of another", ruleCreate(ruleRun, "k1"), aStdin, "stdin"},
		{"a fifth Kubernetes version", ruleCreate(ruleRun, "k9"), aStdin, ruleName(ruleRun, "k9")},
		{"create the ghost: it must not exist", ruleCreate(ruleRun, "ghost"), aStdin, "ghost"},
		{"a role with a dash: the name of another run that starts with ours", replaced(ruleDelete(ruleRun, "a"), a, a+"-a"), nil, a + "-a"},
		{"the run in capitals", replaced(ruleDelete(ruleRun, "a"), a, strings.ToUpper(a)), nil, strings.ToUpper(a)},
		{"no run at all", replaced(ruleDelete(ruleRun, "a"), a, "ddc--a"), nil, "ddc--a"},
		{"a prefix of the name", replaced(ruleDelete(ruleRun, "a"), a, "ddc-"+ruleRun), nil, "ddc-" + ruleRun},
		// what the tool does with no name, or with all of them
		{"delete all", []string{"delete", "cluster", "--all"}, nil, "--all"},
		{"delete all after the name", append(ruleDelete(ruleRun, "a"), "--all"), nil, "--all"},
		{"delete the clusters", []string{"delete", "clusters", a}, nil, "clusters"},
		{"delete with no name", []string{"delete", "cluster", "--kubeconfig", kubeconfig}, nil, "--name"},
		{"delete with no kubeconfig: it would edit the one of the user", []string{"delete", "cluster", "--name", a}, nil, "--kubeconfig"},
		{"delete with the name twice", append(ruleDelete(ruleRun, "a"), "--name", "dev"), nil, "--name"},
		// the kubeconfig
		{"the kubeconfig of the user", replaced(ruleDelete(ruleRun, "a"), kubeconfig, ruleHome+"/.kube/config"), nil, ".kube/config"},
		{"the kubeconfig of another name", replaced(ruleDelete(ruleRun, "a"), kubeconfig, ruleKubeconfig(ruleHome, ruleName(ruleRun, "port"))), nil, "devdesk-"},
		{"a kubeconfig under another home", replaced(ruleDelete(ruleRun, "a"), kubeconfig, ruleKubeconfig("/home/dd", a)), nil, "/home/dd"},
		{"a relative kubeconfig", replaced(ruleDelete(ruleRun, "a"), kubeconfig, ".kube/devdesk-"+a+".yaml"), nil, ".kube"},
		{"a kubeconfig that climbs", replaced(ruleDelete(ruleRun, "a"), kubeconfig, ruleHome+"/.kube/../.kube/devdesk-"+a+".yaml"), nil, ".."},
		{"create with the kubeconfig of another name", replaced(ruleCreate(ruleRun, "a"), kubeconfig, ruleKubeconfig(ruleHome, ruleName(ruleRun, "port"))), aStdin, "devdesk-"},
		// the options of a creation
		{"--image", append(ruleCreate(ruleRun, "a"), "--image", "kindest/node:v1"), aStdin, "--image"},
		{"--retain", append(ruleCreate(ruleRun, "a"), "--retain"), aStdin, "--retain"},
		{"a verbosity flag", append(ruleCreate(ruleRun, "a"), "-v", "9"), aStdin, "-v"},
		{"a wait that is not the default", replaced(ruleCreate(ruleRun, "a"), ruleWait, "5s"), aStdin, "5s"},
		{"no wait", ruleCreate(ruleRun, "a")[:len(ruleCreate(ruleRun, "a"))-2], aStdin, "--wait"},
		{"a configuration file, not stdin", replaced(ruleCreate(ruleRun, "a"), "-", "/etc/passwd"), aStdin, "/etc/passwd"},
		{"glued --name", []string{"create", "cluster", "--name=" + a, "--kubeconfig", kubeconfig, "--config", "-", "--wait", ruleWait}, aStdin, "--name="},
		{"glued --kubeconfig", []string{"create", "cluster", "--name", a, "--kubeconfig=" + kubeconfig, "--config", "-", "--wait", ruleWait}, aStdin, "--kubeconfig="},
		{"the words in another order", []string{"create", "cluster", "--kubeconfig", kubeconfig, "--name", a, "--config", "-", "--wait", ruleWait}, aStdin, "--kubeconfig"},
		// the request on stdin
		{"no configuration", ruleCreate(ruleRun, "a"), nil, "stdin"},
		{"the configuration of another role", ruleCreate(ruleRun, "a"), portStdin, "stdin"},
		{"a configuration that mounts the host", ruleCreate(ruleRun, "a"), append(slices.Clone(aStdin), []byte("      extraMounts:\n        - hostPath: /\n          containerPath: /host\n")...), "stdin"},
		{"a standard input for a deletion", ruleDelete(ruleRun, "a"), aStdin, "stdin"},
		{"a standard input for a listing", []string{"get", "clusters"}, []byte("x"), "stdin"},
		// the verbs
		{"get the kubeconfig of a cluster", []string{"get", "kubeconfig", "--name", a}, nil, "kubeconfig"},
		{"export the kubeconfig", []string{"export", "kubeconfig", "--name", a}, nil, "export"},
		{"get the nodes", []string{"get", "nodes", "--name", a}, nil, "nodes"},
		{"get the clusters of every namespace", []string{"get", "clusters", "-A"}, nil, "-A"},
		{"load an image", []string{"load", "docker-image", "x", "--name", a}, nil, "load"},
		{"build a node image", []string{"build", "node-image"}, nil, "build"},
		{"a verbose version", []string{"version", "--verbosity", "9"}, nil, "--verbosity"},
		{"no argument", nil, nil, ""},
		{"an option first", []string{"--name", a}, nil, "--name"},
		{"an unknown verb", []string{"frobnicate"}, nil, "frobnicate"},
		{"create the cluster where the verb is the first word only", []string{"create"}, nil, "create"},
	}
	rule := clusterArgvRule(ruleRun, ruleHome, roleStdin)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := rule(tt.argv, tt.stdin)

			if err == nil {
				t.Fatalf("rule(%q) accepted a run a contract must never make", tt.argv)
			}
			if tt.want != "" && !strings.Contains(err.Error(), tt.want) {
				t.Errorf("rule(%q) = %q, want a refusal that names %q", tt.argv, err, tt.want)
			}
		})
	}
}

// The rule is a function of the run id, the home and what the contract wrote: the same arguments of another run,
// or of another home, are refused, and nothing else is read (no environment, no file).
func TestClusterArgvRuleBelongsToItsRunAndItsHome(t *testing.T) {
	skip.OnWindows(t, "the cluster contract runs in the Linux test VMs; its paths are POSIX paths and its home rule reads them with filepath.IsAbs")
	other := clusterArgvRule(otherRun, ruleHome, roleStdin)
	if err := other(ruleDelete(ruleRun, "a"), nil); err == nil {
		t.Errorf("the rule of run %s accepted the deletion of a cluster of run %s", otherRun, ruleRun)
	}
	elsewhere := clusterArgvRule(ruleRun, "/home/dd", roleStdin)
	if err := elsewhere(ruleDelete(ruleRun, "a"), nil); err == nil {
		t.Errorf("the rule of another home accepted the kubeconfig of %s", ruleHome)
	}
	t.Setenv("KUBECONFIG", ruleHome+"/.kube/config")
	t.Setenv("HOME", "/home/dd")
	rule := clusterArgvRule(ruleRun, ruleHome, roleStdin)
	if err := rule(ruleDelete(ruleRun, "a"), nil); err != nil {
		t.Errorf("rule = %v with the environment of the shell changed: the rule must not read it", err)
	}
}

// A relative home or a stdin the contract cannot build is no rule at all: it refuses everything rather than
// accept a path it cannot compare.
func TestClusterArgvRuleWithAHomeItCannotUseRefusesEverything(t *testing.T) {
	for _, home := range []string{"", "home/dd", "."} {
		rule := clusterArgvRule(ruleRun, home, roleStdin)
		if err := rule(ruleDelete(ruleRun, "a"), nil); err == nil {
			t.Errorf("home %q: the deletion of the cluster of the run was accepted", home)
		}
	}
	failing := clusterArgvRule(ruleRun, ruleHome, func(string) ([]byte, error) { return nil, cluster.ErrKubeconfigPath })
	if err := failing(ruleCreate(ruleRun, "a"), []byte("x")); err == nil {
		t.Error("a creation was accepted although the contract could not say what it must send")
	}
}
