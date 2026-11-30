package config

import (
	"errors"
	"net/netip"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-60a (DEVDESK-875): the `kubernetes:` section (`backend:` and `profiles:`), neutral profile
// fields, the name rule of cluster.ParseNewName, no refusal at load (the view greys N with the
// reason, OC-61a criterion 7). Expected production API (internal/config/kubernetes.go):
//
//	Config.Kubernetes KubernetesConfig `yaml:"kubernetes,omitempty"`
//	KubernetesConfig{Backend; Profiles []ClusterProfile}
//	ClusterProfile{Name; Nodes []ProfileNode{Role, Image}; Ports []ProfilePort{HostPort, NodePort int; ListenAddress, Protocol string};
//	               Mounts []ProfileMount{HostPath, NodePath; ReadOnly}; APIAddress string}
//	(KubernetesConfig) EffectiveBackend() string
//	(KubernetesConfig) Validate() error                      // errors.Join of every problem, each naming its field
//	(KubernetesConfig) Neutral() ([]cluster.Profile, error)  // the valid profiles, file order, plus the error for the others

const (
	k8sDigest = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	fullYAML  = `kubernetes:
  backend: kind
  profiles:
    - name: dev
      api_address: 127.0.0.1
      nodes:
        - role: control-plane
          image: registry.example.com:5000/team/node:1.2@` + k8sDigest + `
        - role: worker
      ports:
        - host_port: 8080
          node_port: 30080
          listen_address: 127.0.0.1
          protocol: TCP
      mounts:
        - host_path: /srv/data
          node_path: /data
          read_only: true
    - name: bare
`
)

// The section is a top-level key; other keys of the file contain the word (scan.tools.*.kubernetes_version,
// app.secret_backend), so the checks read the start of a line.
var (
	kubernetesSection    = regexp.MustCompile(`(?m)^kubernetes:`)
	kubernetesBackendKey = regexp.MustCompile(`(?m)^kubernetes:\s*\n(?:[ \t]+.*\n)*?[ \t]+backend:`)
)

var toolWord = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)

func skipWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("these cases name POSIX host paths")
	}
}

func kubernetesContext(t *testing.T, name, section string) string {
	t.Helper()
	return seedContextFile(t, name, append(plainContext(t), []byte("\n"+section)...))
}

func wantFullProfile() cluster.Profile {
	return cluster.Profile{
		Name: "dev",
		Nodes: []cluster.NodeSpec{
			{Role: cluster.RoleControlPlane, Image: "registry.example.com:5000/team/node:1.2@" + k8sDigest},
			{Role: cluster.RoleWorker},
		},
		Ports: []cluster.PortMapping{{
			HostPort: 8080, NodePort: 30080, ListenAddress: netip.MustParseAddr("127.0.0.1"), Protocol: "TCP",
		}},
		Mounts:     []cluster.Mount{{HostPath: "/srv/data", NodePath: "/data", ReadOnly: true}},
		APIAddress: netip.MustParseAddr("127.0.0.1"),
	}
}

// Criterion 1: no section, nothing: no profile, no migration, and the serialization is unchanged.
func TestKubernetes_AbsentSectionChangesNothing(t *testing.T) {
	setupTmpHome(t)
	path := seedContextFile(t, "default", plainContext(t))

	cfg, err := LoadContext("default")
	if err != nil {
		t.Fatalf("LoadContext: %v", err)
	}
	if cfg.Kubernetes.Backend != "" || len(cfg.Kubernetes.Profiles) != 0 {
		t.Errorf("Kubernetes = %+v, want the zero value (the default is not written into the struct)", cfg.Kubernetes)
	}
	if got := cfg.Kubernetes.EffectiveBackend(); got != cluster.DefaultBackend {
		t.Errorf("EffectiveBackend = %q, want the default %q", got, cluster.DefaultBackend)
	}
	if err := cfg.Kubernetes.Validate(); err != nil {
		t.Errorf("Validate of an absent section = %v", err)
	}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); kubernetesSection.MatchString(got) {
		t.Errorf("an absent section was written:\n%s", got)
	}
	if data, err := marshalContext(Default(), false); err != nil || kubernetesSection.Match(data) {
		t.Errorf("Default() serializes a kubernetes section (err %v):\n%s", err, data)
	}
}

// Criterion 4: the profile is read as neutral fields, and converted to the neutral type.
func TestKubernetes_LoadsNeutralFields(t *testing.T) {
	setupTmpHome(t)
	kubernetesContext(t, "default", fullYAML)

	cfg, err := LoadContext("default")
	if err != nil {
		t.Fatalf("LoadContext: %v", err)
	}
	k := cfg.Kubernetes
	if k.Backend != "kind" || len(k.Profiles) != 2 {
		t.Fatalf("Kubernetes = %+v", k)
	}
	want := ClusterProfile{
		Name:       "dev",
		APIAddress: "127.0.0.1",
		Nodes: []ProfileNode{
			{Role: "control-plane", Image: "registry.example.com:5000/team/node:1.2@" + k8sDigest},
			{Role: "worker"},
		},
		Ports:  []ProfilePort{{HostPort: 8080, NodePort: 30080, ListenAddress: "127.0.0.1", Protocol: "TCP"}},
		Mounts: []ProfileMount{{HostPath: "/srv/data", NodePath: "/data", ReadOnly: true}},
	}
	if !reflect.DeepEqual(k.Profiles[0], want) {
		t.Errorf("profile 0 = %+v\nwant     %+v", k.Profiles[0], want)
	}
	if k.Profiles[1].Name != "bare" {
		t.Errorf("profile 1 = %+v", k.Profiles[1])
	}
	if got := k.EffectiveBackend(); got != "kind" {
		t.Errorf("EffectiveBackend = %q", got)
	}

	skipWindows(t)
	if err := k.Validate(); err != nil {
		t.Fatalf("Validate = %v", err)
	}
	profiles, err := k.Neutral()
	if err != nil {
		t.Fatalf("Neutral: %v", err)
	}
	if len(profiles) != 2 || !reflect.DeepEqual(profiles[0], wantFullProfile()) || profiles[1].Name != "bare" {
		t.Errorf("Neutral = %+v\nwant first %+v", profiles, wantFullProfile())
	}
}

// Criterion 4 (Save): config.Save keeps every field, in order, and the file reads back equal.
func TestKubernetes_SaveLosesNothing(t *testing.T) {
	setupTmpHome(t)
	path := kubernetesContext(t, "default", fullYAML)
	cfg, err := LoadContext("default")
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	text := readFile(t, path)
	for _, want := range []string{"kubernetes:", "backend: kind", "name: dev", "api_address: 127.0.0.1", "role: control-plane",
		"host_port: 8080", "node_port: 30080", "listen_address: 127.0.0.1", "protocol: TCP", "host_path: /srv/data",
		"node_path: /data", "read_only: true", "name: bare"} {
		if !strings.Contains(text, want) {
			t.Errorf("the saved file lacks %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "name: dev") > strings.Index(text, "name: bare") {
		t.Error("profiles were reordered")
	}
	again, err := LoadContext("default")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.Kubernetes, cfg.Kubernetes) {
		t.Errorf("after reload Kubernetes = %+v, want %+v", again.Kubernetes, cfg.Kubernetes)
	}
}

// An empty value is not written: no backend key when none was set, no profiles key when none is left.
func TestKubernetes_EmptyPartsAreNotWritten(t *testing.T) {
	setupTmpHome(t)
	path := kubernetesContext(t, "default", "kubernetes:\n  profiles:\n    - name: dev\n")
	cfg, err := LoadContext("default")
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	if text := readFile(t, path); kubernetesBackendKey.MatchString(text) {
		t.Errorf("a backend nobody wrote was added:\n%s", text)
	}
	cfg.Kubernetes.Profiles = nil
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	if text := readFile(t, path); kubernetesSection.MatchString(text) {
		t.Errorf("an emptied section is still written:\n%s", text)
	}
}

// Criterion 2: absent or the default value is valid; any other value is a validation error that
// names the field, quotes the written value and lists the accepted ones. It is not a load error.
func TestKubernetes_Backend(t *testing.T) {
	tests := []struct {
		backend string
		valid   bool
	}{
		{"", true},
		{"kind", true},
		{"k3d", false},
		{"KIND", false},
		{" kind", false},
	}
	for _, tt := range tests {
		t.Run(tt.backend, func(t *testing.T) {
			k := KubernetesConfig{Backend: tt.backend}
			err := k.Validate()
			if tt.valid {
				if err != nil {
					t.Fatalf("Validate = %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("Validate accepted the value")
			}
			if !errors.Is(err, cluster.ErrUnknownBackend) {
				t.Errorf("error %v does not match cluster.ErrUnknownBackend", err)
			}
			for _, want := range []string{"kubernetes.backend", `"` + tt.backend + `"`, cluster.DefaultBackend} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q (field, written value, accepted values)", err, want)
				}
			}
		})
	}
}

func TestKubernetes_AnUnknownBackendDoesNotFailTheLoadNorGetRewritten(t *testing.T) {
	setupTmpHome(t)
	path := kubernetesContext(t, "default", "kubernetes:\n  backend: k3d\n")
	cfg, err := LoadContext("default")
	if err != nil {
		t.Fatalf("LoadContext failed on an unknown backend: %v (the view greys N with the reason instead)", err)
	}
	if cfg.Kubernetes.Backend != "k3d" || cfg.Kubernetes.Validate() == nil {
		t.Errorf("Kubernetes = %+v, Validate = %v", cfg.Kubernetes, cfg.Kubernetes.Validate())
	}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	if text := readFile(t, path); !strings.Contains(text, "backend: k3d") {
		t.Errorf("Save silently corrected the written backend:\n%s", text)
	}
}

func profileNamed(name string) ClusterProfile { return ClusterProfile{Name: name} }

// Criterion 3: the name rule of cluster.ParseNewName; the error names the field of the profile.
func TestKubernetes_ProfileName(t *testing.T) {
	invalid := []string{"", "Dev", "1dev", "dev_x", "-dev", "dev-", "a" + strings.Repeat("b", 49), "dev\nextraMounts: x", "../x", "dev x"}
	for _, name := range invalid {
		t.Run("invalid/"+strings.ReplaceAll(name, "\n", `\n`), func(t *testing.T) {
			k := KubernetesConfig{Profiles: []ClusterProfile{profileNamed("ok"), profileNamed(name)}}
			err := k.Validate()
			if err == nil {
				t.Fatalf("Validate accepted the name %q", name)
			}
			if !errors.Is(err, cluster.ErrInvalidName) || !errors.Is(err, cluster.ErrInvalidProfile) {
				t.Errorf("error %v must match ErrInvalidName and ErrInvalidProfile", err)
			}
			if !strings.Contains(err.Error(), "kubernetes.profiles[1].name") {
				t.Errorf("error %q does not name kubernetes.profiles[1].name", err)
			}
			if strings.Contains(err.Error(), "extraMounts") {
				t.Errorf("error %q repeats an injected fragment", err)
			}
		})
	}
	for _, name := range []string{"dev", "dev-2", "a" + strings.Repeat("b", 48)} {
		if err := (KubernetesConfig{Profiles: []ClusterProfile{profileNamed(name)}}).Validate(); err != nil {
			t.Errorf("Validate refused the name %q: %v", name, err)
		}
	}
}

func TestKubernetes_TwoProfilesWithTheSameNameAreRefused(t *testing.T) {
	k := KubernetesConfig{Profiles: []ClusterProfile{profileNamed("dev"), profileNamed("qa"), profileNamed("dev")}}
	err := k.Validate()
	if err == nil {
		t.Fatal("Validate accepted a name used twice")
	}
	if !errors.Is(err, cluster.ErrInvalidProfile) || !strings.Contains(err.Error(), "kubernetes.profiles[2].name") {
		t.Errorf("error %q must name the second use, kubernetes.profiles[2].name", err)
	}
	if toolWord.MatchString(err.Error()) {
		t.Errorf("error %q names the cluster tool", err)
	}
}

// Criteria 4, 5, 8 and the security audit of OC-59a: every neutral field is validated, with its
// path, without ever repeating what was written.
func TestKubernetes_FieldsAreValidated(t *testing.T) {
	skipWindows(t)
	base := func() ClusterProfile {
		return ClusterProfile{
			Name:       "dev",
			Nodes:      []ProfileNode{{Role: "control-plane"}, {Role: "worker", Image: "team/node:1"}},
			Ports:      []ProfilePort{{HostPort: 8080, NodePort: 30080, ListenAddress: "127.0.0.1", Protocol: "TCP"}},
			Mounts:     []ProfileMount{{HostPath: "/srv/data", NodePath: "/data"}},
			APIAddress: "127.0.0.1",
		}
	}
	tests := []struct {
		name      string
		modify    func(*ClusterProfile)
		wantField string
		leak      string
	}{
		{"a host port of 0", func(p *ClusterProfile) { p.Ports[0].HostPort = 0 }, "ports[0].host_port", ""},
		{"a negative host port", func(p *ClusterProfile) { p.Ports[0].HostPort = -1 }, "ports[0].host_port", ""},
		{"a host port above 65535", func(p *ClusterProfile) { p.Ports[0].HostPort = 65536 }, "ports[0].host_port", ""},
		{"a huge node port", func(p *ClusterProfile) { p.Ports[0].NodePort = 1 << 20 }, "ports[0].node_port", ""},
		{"a protocol that is not one", func(p *ClusterProfile) { p.Ports[0].Protocol = "icmp" }, "ports[0].protocol", ""},
		{"a listen address that is a host name", func(p *ClusterProfile) { p.Ports[0].ListenAddress = "localhost" }, "ports[0].listen_address", ""},
		{"a listen address that is not an address", func(p *ClusterProfile) { p.Ports[0].ListenAddress = "999.1.1.1" }, "ports[0].listen_address", ""},
		{"an API address that is a host name", func(p *ClusterProfile) { p.APIAddress = "localhost" }, "api_address", ""},
		{"an API address open to the network", func(p *ClusterProfile) { p.APIAddress = "0.0.0.0" }, "api_address", ""},
		{"a LAN API address", func(p *ClusterProfile) { p.APIAddress = "192.168.1.2" }, "api_address", ""},
		{"a role that is not one", func(p *ClusterProfile) { p.Nodes[1].Role = "master" }, "nodes[1].role", ""},
		{"an image that is an option", func(p *ClusterProfile) { p.Nodes[1].Image = "--privileged" }, "nodes[1].image", "privileged"},
		{"an image with a newline", func(p *ClusterProfile) { p.Nodes[0].Image = "node\nextraMounts: x" }, "nodes[0].image", "extraMounts"},
		{"a relative host path", func(p *ClusterProfile) { p.Mounts[0].HostPath = "data" }, "mounts[0].host_path", ""},
		{"a host path with a newline", func(p *ClusterProfile) { p.Mounts[0].HostPath = "/srv\nextraMounts: x" }, "mounts[0].host_path", "extraMounts"},
		{"a relative node path", func(p *ClusterProfile) { p.Mounts[0].NodePath = "data" }, "mounts[0].node_path", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := base()
			tt.modify(&p)
			k := KubernetesConfig{Profiles: []ClusterProfile{profileNamed("first"), p}}
			err := k.Validate()
			if err == nil {
				t.Fatalf("Validate accepted %+v", p)
			}
			want := "kubernetes.profiles[1]." + tt.wantField
			var perr *cluster.ProfileError
			if !errors.As(err, &perr) || perr.Field != want || !errors.Is(err, cluster.ErrInvalidProfile) {
				t.Errorf("error %v: want a *cluster.ProfileError with Field %q (got %+v)", err, want, perr)
			}
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not name %q", err, want)
			}
			if tt.leak != "" && strings.Contains(err.Error(), tt.leak) {
				t.Errorf("error %q repeats the written value", err)
			}
			if toolWord.MatchString(err.Error()) {
				t.Errorf("error %q names the cluster tool", err)
			}
		})
	}

	t.Run("the base profile is valid", func(t *testing.T) {
		if err := (KubernetesConfig{Profiles: []ClusterProfile{base()}}).Validate(); err != nil {
			t.Fatalf("Validate = %v", err)
		}
	})
}

// OC-59b3a review (I1): a profile that lists nodes needs a control plane, reported on the list.
func TestKubernetes_AProfileWithWorkersOnlyIsRefused(t *testing.T) {
	workers := ClusterProfile{Name: "workers", Nodes: []ProfileNode{{Role: "worker"}, {Role: "worker"}}}
	k := KubernetesConfig{Profiles: []ClusterProfile{profileNamed("first"), workers, {Name: "ok", Nodes: []ProfileNode{{Role: "worker"}, {Role: "control-plane"}}}}}

	err := k.Validate()

	var perr *cluster.ProfileError
	if !errors.As(err, &perr) || perr.Field != "kubernetes.profiles[1].nodes" || perr.Reason != "At least one node must be a control-plane" {
		t.Fatalf("Validate = %v, want kubernetes.profiles[1].nodes and the fixed reason", err)
	}
	if strings.Contains(err.Error(), "kubernetes.profiles[2]") || strings.Contains(err.Error(), "kubernetes.profiles[0]") {
		t.Errorf("error %q names a profile that is valid (no node, or a control plane after a worker)", err)
	}
	if toolWord.MatchString(err.Error()) {
		t.Errorf("error %q names the cluster tool", err)
	}
	profiles, nerr := k.Neutral()
	if nerr == nil || len(profiles) != 2 || profiles[0].Name != "first" || profiles[1].Name != "ok" {
		t.Errorf("Neutral = %+v, %v, want the two valid profiles and the error of the third", profiles, nerr)
	}
}

// Criterion 5 (decided): a listen address that parses and is not loopback is no refusal; the
// neutral profile carries it and the Warn of cluster.Profile.Warnings says the network can reach
// the port. A loopback or an empty address warns about nothing.
func TestKubernetes_ANonLoopbackListenAddressIsAWarnNotARefusal(t *testing.T) {
	for _, tt := range []struct {
		addr string
		warn bool
	}{{"0.0.0.0", true}, {"::", true}, {"192.168.1.2", true}, {"127.0.0.1", false}, {"::1", false}, {"", false}} {
		t.Run(tt.addr, func(t *testing.T) {
			k := KubernetesConfig{Profiles: []ClusterProfile{{
				Name:  "dev",
				Ports: []ProfilePort{{HostPort: 8080, NodePort: 30080, ListenAddress: tt.addr}},
			}}}
			if err := k.Validate(); err != nil {
				t.Fatalf("Validate refused %q: %v", tt.addr, err)
			}
			profiles, err := k.Neutral()
			if err != nil || len(profiles) != 1 {
				t.Fatalf("Neutral = %+v, %v", profiles, err)
			}
			var got []cluster.Warning
			for _, w := range profiles[0].Warnings(cluster.Checks{}) {
				if w.Field == "ports[0].listen_address" {
					got = append(got, w)
				}
			}
			if tt.warn != (len(got) > 0) {
				t.Errorf("listen address %q: warnings %+v, want warn = %v", tt.addr, got, tt.warn)
			}
		})
	}
}

// Every problem is reported at once, so the view can say them all.
func TestKubernetes_ValidateReportsEveryProblem(t *testing.T) {
	k := KubernetesConfig{Backend: "k3d", Profiles: []ClusterProfile{profileNamed("Bad"), profileNamed("dev"), profileNamed("dev")}}
	err := k.Validate()
	if err == nil {
		t.Fatal("Validate accepted the section")
	}
	for _, want := range []string{"kubernetes.backend", "kubernetes.profiles[0].name", "kubernetes.profiles[2].name"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

// Neutral keeps the valid profiles in file order and reports the others: N still proposes the
// good ones and says why one is missing.
func TestKubernetes_NeutralKeepsTheValidOnesAndReportsTheRest(t *testing.T) {
	k := KubernetesConfig{Profiles: []ClusterProfile{profileNamed("a"), profileNamed("B"), profileNamed("c")}}
	profiles, err := k.Neutral()
	if err == nil || !strings.Contains(err.Error(), "kubernetes.profiles[1].name") {
		t.Fatalf("Neutral error = %v, want one naming kubernetes.profiles[1].name", err)
	}
	var names []string
	for _, p := range profiles {
		names = append(names, p.Name)
	}
	if strings.Join(names, ",") != "a,c" {
		t.Errorf("Neutral = %v, want a,c", names)
	}
}

// Criterion 8: a profile that survives Neutral is one a backend can take: it passes the checks of
// the request, and the warnings of OC-60a apply to it.
func TestKubernetes_NeutralProfileFeedsTheWarnings(t *testing.T) {
	k := KubernetesConfig{Profiles: []ClusterProfile{{
		Name:  "dev",
		Nodes: []ProfileNode{{Role: "control-plane", Image: "acme/node:v1"}},
	}}}
	profiles, err := k.Neutral()
	if err != nil || len(profiles) != 1 {
		t.Fatalf("Neutral = %+v, %v", profiles, err)
	}
	ws := profiles[0].Warnings(cluster.Checks{DefaultImage: "docker.io/acme/node"})
	if len(ws) == 0 || !strings.Contains(ws[0].Text, "acme/node:v1") {
		t.Errorf("Warnings = %+v, want the unpinned image reference in the text", ws)
	}
}

// A path written with ~/ is expanded at load like every other path of the file, so the checks
// (an absolute host path, the sensitive-mount Warn for $HOME) read the real directory.
func TestKubernetes_TildeInAHostPathIsExpanded(t *testing.T) {
	skipWindows(t)
	home := setupTmpHome(t)
	kubernetesContext(t, "default", "kubernetes:\n  profiles:\n    - name: dev\n      mounts:\n        - host_path: ~/work\n          node_path: /work\n")
	cfg, err := LoadContext("default")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.Kubernetes.Profiles[0].Mounts[0].HostPath, filepath.Join(home, "work"); got != want {
		t.Errorf("HostPath = %q, want %q", got, want)
	}
	if err := cfg.Kubernetes.Validate(); err != nil {
		t.Errorf("Validate = %v", err)
	}
}

// Criterion 9: the profiles are the context's; switching context switches them.
func TestKubernetes_ProfilesFollowTheActiveContext(t *testing.T) {
	setupTmpHome(t)
	seedContextFile(t, "default", plainContext(t))
	kubernetesContext(t, "dev", "kubernetes:\n  profiles:\n    - name: only-dev\n")
	kubernetesContext(t, "prod", "kubernetes:\n  backend: kind\n  profiles:\n    - name: only-prod\n    - name: second\n")

	names := func() string {
		t.Helper()
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, p := range cfg.Kubernetes.Profiles {
			got = append(got, p.Name)
		}
		return strings.Join(got, ",")
	}
	for _, step := range []struct{ context, want string }{
		{"dev", "only-dev"}, {"prod", "only-prod,second"}, {"default", ""}, {"dev", "only-dev"},
	} {
		if err := SetCurrentContext(step.context); err != nil {
			t.Fatal(err)
		}
		if got := names(); got != step.want {
			t.Errorf("context %s: profiles %q, want %q", step.context, got, step.want)
		}
	}
}

// ── OC-60a review ────────────────────────────────────────────────────────────

// R1: a port that is not a number (or does not fit one) must not fail the load of the whole context:
// the section validates on demand, the view greys N with the reason, and the rest of the file is
// still usable. Validate names the field of the port and never repeats what was written; Neutral
// leaves that profile out and keeps the others.
func TestKubernetes_APortThatIsNotANumberDoesNotFailTheLoad(t *testing.T) {
	skipWindows(t)
	for _, tt := range []struct {
		name, ports, wantField, leak string
	}{
		{"a word as a host port", "        - host_port: eighty\n          node_port: 30080\n", "ports[0].host_port", "eighty"},
		{"a host port too large for any integer", "        - host_port: 99999999999999999999\n          node_port: 30080\n", "ports[0].host_port", "99999999999999999999"},
		{"a word as a node port", "        - host_port: 8080\n          node_port: thirty\n", "ports[0].node_port", "thirty"},
		{"a node port too large for any integer", "        - host_port: 8080\n          node_port: 99999999999999999999\n", "ports[0].node_port", "99999999999999999999"},
		{"a fraction", "        - host_port: 80.5\n          node_port: 30080\n", "ports[0].host_port", "80.5"},
		{"a second port that is bad", "        - host_port: 8080\n          node_port: 30080\n        - host_port: x1\n          node_port: 1\n", "ports[1].host_port", "x1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setupTmpHome(t)
			kubernetesContext(t, "default", "kubernetes:\n  profiles:\n    - name: good\n    - name: broken\n      ports:\n"+tt.ports)
			cfg, err := LoadContext("default")
			if err != nil {
				t.Fatalf("LoadContext failed on a bad port: %v (the section validates on demand instead)", err)
			}
			if len(cfg.Kubernetes.Profiles) != 2 {
				t.Fatalf("the profiles were not kept: %+v", cfg.Kubernetes.Profiles)
			}
			err = cfg.Kubernetes.Validate()
			if err == nil {
				t.Fatal("Validate accepted the bad port")
			}
			want := "kubernetes.profiles[1]." + tt.wantField
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not name %q", err, want)
			}
			if strings.Contains(err.Error(), tt.leak) {
				t.Errorf("error %q repeats the written value %q", err, tt.leak)
			}
			profiles, nerr := cfg.Kubernetes.Neutral()
			if nerr == nil || len(profiles) != 1 || profiles[0].Name != "good" {
				t.Errorf("Neutral = %+v, %v; want only the good profile and the error for the other", profiles, nerr)
			}
		})
	}
}

// M1: the API address. Any 127.0.0.0/8 address is loopback; the IPv4-mapped loopback is normalized to
// plain IPv4 by Neutral; a zone is refused with the field api_address.
func TestKubernetes_APIAddress(t *testing.T) {
	skipWindows(t)
	profile := func(addr string) KubernetesConfig {
		return KubernetesConfig{Profiles: []ClusterProfile{{Name: "dev", APIAddress: addr}}}
	}
	for _, a := range []string{"127.0.0.1", "127.0.0.2", "::1"} {
		if err := profile(a).Validate(); err != nil {
			t.Errorf("Validate refused the loopback API address %s: %v", a, err)
		}
	}
	profiles, err := profile("::ffff:127.0.0.1").Neutral()
	if err != nil || len(profiles) != 1 {
		t.Fatalf("Neutral of the mapped loopback = %+v, %v", profiles, err)
	}
	if got, want := profiles[0].APIAddress, netip.MustParseAddr("127.0.0.1"); got != want {
		t.Errorf("APIAddress = %v (4in6 %v), want the plain %v", got, got.Is4In6(), want)
	}
	err = profile("::1%eth0").Validate()
	if err == nil || !strings.Contains(err.Error(), "kubernetes.profiles[0].api_address") {
		t.Errorf("Validate of a zoned API address = %v, want a refusal naming kubernetes.profiles[0].api_address", err)
	}
	if err != nil && strings.Contains(err.Error(), "eth0") {
		t.Errorf("error %q repeats the zone", err)
	}
}
