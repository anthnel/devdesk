package cluster_test

import (
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// OC-60a (DEVDESK-875): a profile is checked before any backend sees it. These tests pin the
// neutral half: Profile.Validate / ValidateAt / ValidateContent (refusals), Request.Validate
// applying the content rules at the one choke point every backend calls, and Profile.Warnings
// (digest, registry, sensitive mounts). The security audit of OC-59a asks for the checks on
// Mounts[].HostPath, Ports[].ListenAddress, NodeSpec.Image, Protocol and Profile.Name.
//
// Expected production API (internal/cluster/profile.go):
//
//	var ErrInvalidProfile error
//	type ProfileError struct{ Field, Reason string; Err error } // Is(ErrInvalidProfile), Unwrap() = Err
//	func (Profile) Validate() error                   // name, then ValidateContent; first fault in document order
//	func (Profile) ValidateAt(prefix string) error    // the same, Field prefixed: "<prefix>.<field>"
//	func (Profile) ValidateContent() error            // everything but the name (Request.Validate calls it)
//	type Checks struct{ DefaultImage string; DefaultImagePinned bool; SensitiveMount func(string) (string, bool) }
//	type Warning struct{ Field, Text string }
//	func (Profile) Warnings(Checks) []Warning

const pinnedDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// theToolWord is guard G10's word: no sentence DevDesk writes holds it.
var theToolWord = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)

func loopback(t *testing.T) netip.Addr {
	t.Helper()
	return netip.MustParseAddr("127.0.0.1")
}

func validProfile(t *testing.T) cluster.Profile {
	t.Helper()
	return cluster.Profile{
		Name: "dev",
		Nodes: []cluster.NodeSpec{
			{Role: cluster.RoleControlPlane, Image: "registry.example.com:5000/team/node:1.2@" + pinnedDigest},
			{Role: cluster.RoleWorker},
		},
		Ports:      []cluster.PortMapping{{HostPort: 8080, NodePort: 30080, ListenAddress: loopback(t), Protocol: "TCP"}},
		Mounts:     []cluster.Mount{{HostPath: absPath("srv", "data"), NodePath: "/data", ReadOnly: true}},
		APIAddress: loopback(t),
	}
}

func skipOnWindows(t *testing.T) {
	t.Helper()
	skip.OnWindows(t, "these cases name POSIX host paths")
}

func TestProfileValidateAccepts(t *testing.T) {
	skipOnWindows(t)
	tests := []struct {
		name   string
		modify func(*cluster.Profile)
	}{
		{"a full profile", func(*cluster.Profile) {}},
		{"a name of 49 characters", func(p *cluster.Profile) { p.Name = "a" + strings.Repeat("b", 48) }},
		{"a name with a digit and dashes", func(p *cluster.Profile) { p.Name = "dev-2-x" }},
		{"no address anywhere (the backend's loopback default)", func(p *cluster.Profile) {
			p.Ports[0].ListenAddress = netip.Addr{}
			p.APIAddress = netip.Addr{}
		}},
		// A listen address that is not loopback is a Warn, never a refusal (criterion 5, decided).
		{"a listen address open to the network (0.0.0.0)", func(p *cluster.Profile) { p.Ports[0].ListenAddress = netip.MustParseAddr("0.0.0.0") }},
		{"an IPv6 unspecified listen address", func(p *cluster.Profile) { p.Ports[0].ListenAddress = netip.MustParseAddr("::") }},
		{"a LAN listen address", func(p *cluster.Profile) { p.Ports[0].ListenAddress = netip.MustParseAddr("192.168.1.2") }},
		{"a public listen address", func(p *cluster.Profile) { p.Ports[0].ListenAddress = netip.MustParseAddr("8.8.8.8") }},
		{"an IPv6 loopback listen address", func(p *cluster.Profile) { p.Ports[0].ListenAddress = netip.MustParseAddr("::1") }},
		{"an IPv6 loopback API address", func(p *cluster.Profile) { p.APIAddress = netip.MustParseAddr("::1") }},
		{"a node without an image", func(p *cluster.Profile) { p.Nodes[0].Image = "" }},
		{"an image with a tag only", func(p *cluster.Profile) { p.Nodes[0].Image = "team/node:v1.2.3" }},
		{"an image with a digest only", func(p *cluster.Profile) { p.Nodes[0].Image = "team/node@" + pinnedDigest }},
		{"a bare image name", func(p *cluster.Profile) { p.Nodes[0].Image = "node" }},
		{"a protocol in lower case", func(p *cluster.Profile) { p.Ports[0].Protocol = "tcp" }},
		{"no protocol (TCP)", func(p *cluster.Profile) { p.Ports[0].Protocol = "" }},
		{"UDP", func(p *cluster.Profile) { p.Ports[0].Protocol = "UDP" }},
		{"SCTP", func(p *cluster.Profile) { p.Ports[0].Protocol = "SCTP" }},
		{"the highest port", func(p *cluster.Profile) { p.Ports[0].HostPort = 65535 }},
		{"a mount with a space in its path", func(p *cluster.Profile) { p.Mounts[0].HostPath = "/srv/my data" }},
		{"no port, no mount", func(p *cluster.Profile) { p.Ports, p.Mounts = nil, nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := validProfile(t)
			tt.modify(&p)
			if err := p.Validate(); err != nil {
				t.Errorf("Validate = %v, want it accepted", err)
			}
		})
	}
}

// Criterion 3 (name), 4 (neutral fields), 8 (API address) and the security audit of OC-59a.
// leak is a fragment of the written value that the error must NEVER repeat: a refusal is a
// fixed sentence, because the value may be an injection into a generated file or an option.
func TestProfileValidateRefuses(t *testing.T) {
	skipOnWindows(t)
	addr := netip.MustParseAddr
	tests := []struct {
		name      string
		modify    func(*cluster.Profile)
		wantField string
		leak      string
	}{
		// Name: the rule of ParseNewName.
		{"an empty name", func(p *cluster.Profile) { p.Name = "" }, "name", ""},
		{"an upper-case name", func(p *cluster.Profile) { p.Name = "Dev" }, "name", ""},
		{"a name that starts with a digit", func(p *cluster.Profile) { p.Name = "1dev" }, "name", ""},
		{"a name with an underscore", func(p *cluster.Profile) { p.Name = "dev_x" }, "name", ""},
		{"a name that starts with a dash", func(p *cluster.Profile) { p.Name = "-dev" }, "name", ""},
		{"a name that ends with a dash", func(p *cluster.Profile) { p.Name = "dev-" }, "name", ""},
		{"a name of 50 characters", func(p *cluster.Profile) { p.Name = "a" + strings.Repeat("b", 49) }, "name", ""},
		{"a name with a newline and a key", func(p *cluster.Profile) { p.Name = "dev\nextraMounts: x" }, "name", "extraMounts"},
		{"a name that is a YAML flow", func(p *cluster.Profile) { p.Name = "dev: {x: y}" }, "name", ""},
		{"a name that climbs", func(p *cluster.Profile) { p.Name = "../x" }, "name", ""},

		// Node role.
		{"an empty role", func(p *cluster.Profile) { p.Nodes[1].Role = "" }, "nodes[1].role", ""},
		{"an unknown role", func(p *cluster.Profile) { p.Nodes[1].Role = "master" }, "nodes[1].role", ""},
		{"a role only a backend reports", func(p *cluster.Profile) { p.Nodes[1].Role = cluster.RoleLoadBalancer }, "nodes[1].role", ""},
		{"a role with a newline", func(p *cluster.Profile) { p.Nodes[1].Role = "worker\nimage: x" }, "nodes[1].role", "image: x"},

		// Node image: never an option, never a character that can leave a quoted scalar.
		{"an image that is an option", func(p *cluster.Profile) { p.Nodes[0].Image = "-v" }, "nodes[0].image", ""},
		{"an image that is a long option", func(p *cluster.Profile) { p.Nodes[0].Image = "--privileged" }, "nodes[0].image", "privileged"},
		{"an image with a space", func(p *cluster.Profile) { p.Nodes[0].Image = "team/node --privileged" }, "nodes[0].image", "privileged"},
		{"an image with a newline and a key", func(p *cluster.Profile) { p.Nodes[0].Image = "node\nextraMounts: x" }, "nodes[0].image", "extraMounts"},
		{"an image with a double quote", func(p *cluster.Profile) { p.Nodes[0].Image = `node"` }, "nodes[0].image", ""},
		{"an image with a single quote", func(p *cluster.Profile) { p.Nodes[0].Image = "node'" }, "nodes[0].image", ""},
		{"an image with a semicolon", func(p *cluster.Profile) { p.Nodes[0].Image = "node;rm" }, "nodes[0].image", "rm"},
		{"an image with a command substitution", func(p *cluster.Profile) { p.Nodes[0].Image = "node$(id)" }, "nodes[0].image", "id"},
		{"an image with a backtick", func(p *cluster.Profile) { p.Nodes[0].Image = "node`id`" }, "nodes[0].image", ""},
		{"an image with a YAML brace", func(p *cluster.Profile) { p.Nodes[0].Image = "node{a:b}" }, "nodes[0].image", ""},
		{"an image with a NUL", func(p *cluster.Profile) { p.Nodes[0].Image = "node\x00x" }, "nodes[0].image", ""},
		{"an image with a bidi override", func(p *cluster.Profile) { p.Nodes[0].Image = "node\u202ex" }, "nodes[0].image", ""},
		{"an image of 513 bytes", func(p *cluster.Profile) { p.Nodes[0].Image = strings.Repeat("a", 513) }, "nodes[0].image", ""},

		// Ports.
		{"a zero host port", func(p *cluster.Profile) { p.Ports[0].HostPort = 0 }, "ports[0].host_port", ""},
		{"a zero node port", func(p *cluster.Profile) { p.Ports[0].NodePort = 0 }, "ports[0].node_port", ""},
		{"a protocol that is not one", func(p *cluster.Profile) { p.Ports[0].Protocol = "icmp" }, "ports[0].protocol", ""},
		{"a protocol that is an option", func(p *cluster.Profile) { p.Ports[0].Protocol = "-x" }, "ports[0].protocol", ""},
		{"a protocol with a newline", func(p *cluster.Profile) { p.Ports[0].Protocol = "TCP\nx: y" }, "ports[0].protocol", "x: y"},

		// Mounts: the host side is absolute and holds nothing that can end a scalar.
		{"an empty host path", func(p *cluster.Profile) { p.Mounts[0].HostPath = "" }, "mounts[0].host_path", ""},
		{"a relative host path", func(p *cluster.Profile) { p.Mounts[0].HostPath = "data/dir" }, "mounts[0].host_path", ""},
		{"a dot-relative host path", func(p *cluster.Profile) { p.Mounts[0].HostPath = "./data" }, "mounts[0].host_path", ""},
		{"an unexpanded home", func(p *cluster.Profile) { p.Mounts[0].HostPath = "~/data" }, "mounts[0].host_path", ""},
		{"a host path with a newline and a key", func(p *cluster.Profile) { p.Mounts[0].HostPath = "/srv\nextraMounts: x" }, "mounts[0].host_path", "extraMounts"},
		{"a host path with a NUL", func(p *cluster.Profile) { p.Mounts[0].HostPath = "/srv/\x00x" }, "mounts[0].host_path", ""},
		{"a host path with a bidi override", func(p *cluster.Profile) { p.Mounts[0].HostPath = "/srv/\u202ex" }, "mounts[0].host_path", ""},
		{"an empty node path", func(p *cluster.Profile) { p.Mounts[0].NodePath = "" }, "mounts[0].node_path", ""},
		{"a relative node path", func(p *cluster.Profile) { p.Mounts[0].NodePath = "data" }, "mounts[0].node_path", ""},
		{"a node path with a newline and a key", func(p *cluster.Profile) { p.Mounts[0].NodePath = "/data\n- hostPath: /" }, "mounts[0].node_path", "hostPath"},

		// Criterion 8: the API server.
		{"an API address open to the network (0.0.0.0)", func(p *cluster.Profile) { p.APIAddress = addr("0.0.0.0") }, "api_address", ""},
		{"a LAN API address", func(p *cluster.Profile) { p.APIAddress = addr("192.168.1.2") }, "api_address", ""},
		{"an IPv6 unspecified API address", func(p *cluster.Profile) { p.APIAddress = addr("::") }, "api_address", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := validProfile(t)
			tt.modify(&p)
			err := p.Validate()
			if err == nil {
				t.Fatalf("Validate accepted %+v, want an error naming %s", p, tt.wantField)
			}
			var perr *cluster.ProfileError
			if !errors.As(err, &perr) {
				t.Fatalf("error %T %v is not a *cluster.ProfileError", err, err)
			}
			if !errors.Is(err, cluster.ErrInvalidProfile) {
				t.Errorf("error %v does not match ErrInvalidProfile", err)
			}
			if perr.Field != tt.wantField {
				t.Errorf("Field = %q, want %q", perr.Field, tt.wantField)
			}
			if perr.Reason == "" || !strings.Contains(err.Error(), tt.wantField) {
				t.Errorf("error %q must carry a reason and name the field %q", err, tt.wantField)
			}
			if theToolWord.MatchString(err.Error()) {
				t.Errorf("error %q names the cluster tool", err)
			}
			if tt.leak != "" && strings.Contains(err.Error(), tt.leak) {
				t.Errorf("error %q repeats the written value (%q): a refusal is a fixed sentence", err, tt.leak)
			}
		})
	}
}

// A refused name is typed (Rule 140 underlines it with the NameError's reason).
func TestProfileValidateNameErrorIsTheNameRule(t *testing.T) {
	p := validProfile(t)
	p.Name = "Dev"
	err := p.Validate()
	if !errors.Is(err, cluster.ErrInvalidName) {
		t.Fatalf("error %v does not match ErrInvalidName", err)
	}
	var nerr *cluster.NameError
	var perr *cluster.ProfileError
	if !errors.As(err, &nerr) || !errors.As(err, &perr) {
		t.Fatalf("error %v must carry both a *NameError and a *ProfileError", err)
	}
	if perr.Reason != nerr.Reason {
		t.Errorf("Reason = %q, want the name rule's %q", perr.Reason, nerr.Reason)
	}
}

func TestProfileValidateReportsTheFirstFaultInDocumentOrder(t *testing.T) {
	skipOnWindows(t)
	p := validProfile(t)
	p.Name = "Dev"
	p.Nodes[0].Role = "master"
	p.APIAddress = netip.MustParseAddr("0.0.0.0")
	var perr *cluster.ProfileError
	if err := p.Validate(); !errors.As(err, &perr) || perr.Field != "name" {
		t.Fatalf("Validate = %v, want the name first", err)
	}
	p.Name = "dev"
	if err := p.Validate(); !errors.As(err, &perr) || perr.Field != "nodes[0].role" {
		t.Fatalf("Validate = %v, want nodes[0].role next", err)
	}
	p.Nodes[0].Role = cluster.RoleControlPlane
	if err := p.Validate(); !errors.As(err, &perr) || perr.Field != "api_address" {
		t.Fatalf("Validate = %v, want api_address last", err)
	}
}

func TestProfileValidateAtPrefixesTheField(t *testing.T) {
	skipOnWindows(t)
	p := validProfile(t)
	p.Ports[0].HostPort = 0
	err := p.ValidateAt("kubernetes.profiles[2]")
	var perr *cluster.ProfileError
	if !errors.As(err, &perr) {
		t.Fatalf("ValidateAt = %v, want a *ProfileError", err)
	}
	const want = "kubernetes.profiles[2].ports[0].host_port"
	if perr.Field != want || !strings.Contains(err.Error(), want) {
		t.Errorf("Field = %q, error %q, want %q", perr.Field, err, want)
	}

	p = validProfile(t)
	p.Name = "Dev"
	if err := p.ValidateAt("kubernetes.profiles[0]"); !errors.As(err, &perr) || perr.Field != "kubernetes.profiles[0].name" {
		t.Errorf("ValidateAt(name) = %v, want the field kubernetes.profiles[0].name", err)
	}
	if err := validProfile(t).ValidateAt("kubernetes.profiles[0]"); err != nil {
		t.Errorf("ValidateAt of a valid profile = %v", err)
	}
}

// ValidateContent is Validate without the name: a request names a cluster, not a profile.
func TestProfileValidateContentDoesNotReadTheName(t *testing.T) {
	p := validProfile(t)
	p.Name = ""
	if err := p.ValidateContent(); err != nil {
		t.Errorf("ValidateContent of a nameless profile = %v", err)
	}
	p.Nodes[0].Image = "--privileged"
	if err := p.ValidateContent(); !errors.Is(err, cluster.ErrInvalidProfile) {
		t.Errorf("ValidateContent = %v, want ErrInvalidProfile for the image", err)
	}
}

// The choke point: every backend calls Request.Validate before it starts anything, so the
// profile content is refused there too (criterion 8, and the audit of OC-59a).
func TestRequestValidateAppliesTheProfileContentRules(t *testing.T) {
	skipOnWindows(t)
	tests := []struct {
		name   string
		modify func(*cluster.Profile)
	}{
		{"an image that is an option", func(p *cluster.Profile) { p.Nodes[0].Image = "--privileged" }},
		{"an image with a newline", func(p *cluster.Profile) { p.Nodes[0].Image = "node\nx: y" }},
		{"a protocol that is not one", func(p *cluster.Profile) { p.Ports[0].Protocol = "icmp" }},
		{"a relative host path", func(p *cluster.Profile) { p.Mounts[0].HostPath = "data" }},
		{"a role that is not one", func(p *cluster.Profile) { p.Nodes[0].Role = "master" }},
		{"a zero host port", func(p *cluster.Profile) { p.Ports[0].HostPort = 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := validRequest(t)
			r.Profile = validProfile(t)
			tt.modify(&r.Profile)
			err := r.Validate()
			if err == nil {
				t.Fatalf("Request.Validate accepted %+v", r.Profile)
			}
			if !errors.Is(err, cluster.ErrInvalidProfile) {
				t.Errorf("error %v does not match ErrInvalidProfile", err)
			}
		})
	}
	r := validRequest(t)
	r.Profile = validProfile(t)
	if err := r.Validate(); err != nil {
		t.Errorf("Request.Validate of a valid profile = %v", err)
	}
	// A listen address open to the network is a Warn of the confirmation, not a refusal.
	r.Profile.Ports[0].ListenAddress = netip.MustParseAddr("0.0.0.0")
	if err := r.Validate(); err != nil {
		t.Errorf("Request.Validate refused a listen address that is only a Warn: %v", err)
	}
}

// ── Warnings ─────────────────────────────────────────────────────────────────

const defaultRepository = "docker.io/acme/node"

func warningsAt(ws []cluster.Warning, field string) []cluster.Warning {
	var out []cluster.Warning
	for _, w := range ws {
		if w.Field == field {
			out = append(out, w)
		}
	}
	return out
}

func joinedText(ws []cluster.Warning) string {
	texts := make([]string, len(ws))
	for i, w := range ws {
		texts[i] = w.Text
	}
	return strings.Join(texts, "\n")
}

func profileWithImages(t *testing.T, images ...string) cluster.Profile {
	t.Helper()
	p := cluster.Profile{Name: "dev"}
	for i, img := range images {
		role := cluster.RoleWorker
		if i == 0 {
			role = cluster.RoleControlPlane
		}
		p.Nodes = append(p.Nodes, cluster.NodeSpec{Role: role, Image: img})
	}
	return p
}

// Criterion 6: per node, a Warn (never a refusal) with the whole reference when the image is not
// pinned by digest, a Warn naming the registry when the image is outside the default's registry
// and repository, and nothing when it is pinned and from the default.
func TestProfileWarningsAboutNodeImages(t *testing.T) {
	checks := cluster.Checks{DefaultImage: defaultRepository}
	tests := []struct {
		name         string
		image        string
		checks       cluster.Checks
		wantNone     bool
		wantContains []string // all of them, in the text of the warnings of nodes[0].image together
	}{
		{"pinned, the default repository in full", "docker.io/acme/node@" + pinnedDigest, checks, true, nil},
		{"pinned, the default repository in short form", "acme/node@" + pinnedDigest, checks, true, nil},
		{"pinned with a tag as well", "acme/node:v1.2.3@" + pinnedDigest, checks, true, nil},
		{"a tag only", "acme/node:v1.2.3", checks, false, []string{"acme/node:v1.2.3"}},
		{"no tag, no digest", "acme/node", checks, false, []string{"acme/node"}},
		{"a digest that is not a digest", "acme/node@sha256:abc", checks, false, []string{"acme/node@sha256:abc"}},
		{"another registry, not pinned", "registry.example.com:5000/team/node:1.2", checks, false,
			[]string{"registry.example.com:5000/team/node:1.2", "registry.example.com:5000"}},
		{"another registry, pinned", "registry.example.com:5000/team/node@" + pinnedDigest, checks, false,
			[]string{"registry.example.com:5000"}},
		{"a local registry, pinned", "localhost:5000/acme/node@" + pinnedDigest, checks, false, []string{"localhost:5000"}},
		{"the default registry, another repository, pinned", "docker.io/library/ubuntu@" + pinnedDigest, checks, false,
			[]string{"docker.io"}},
		{"a tag only, with nothing known of the default", "acme/node:v1.2.3", cluster.Checks{}, false, []string{"acme/node:v1.2.3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := profileWithImages(t, tt.image)
			ws := warningsAt(p.Warnings(tt.checks), "nodes[0].image")
			if tt.wantNone {
				if len(ws) != 0 {
					t.Fatalf("Warnings = %+v, want none", ws)
				}
				return
			}
			if len(ws) == 0 {
				t.Fatalf("no warning for %q", tt.image)
			}
			text := joinedText(ws)
			for _, want := range tt.wantContains {
				if !strings.Contains(text, want) {
					t.Errorf("warnings %q do not contain %q", text, want)
				}
			}
			if theToolWord.MatchString(strings.ReplaceAll(text, tt.image, "")) {
				t.Errorf("warnings %q name the cluster tool", text)
			}
		})
	}
}

// A pinned image from the default repository is silent: exactly one warning when only the
// digest is missing, so the confirmation of a creation is not noisy.
func TestProfileWarnsOnceWhenOnlyTheDigestIsMissing(t *testing.T) {
	p := profileWithImages(t, "acme/node:v1.2.3")
	if ws := p.Warnings(cluster.Checks{DefaultImage: defaultRepository}); len(ws) != 1 {
		t.Errorf("Warnings = %+v, want exactly one", ws)
	}
}

// "chaque nœud d'un profil": one entry per node, each on its own field.
func TestProfileWarnsPerNode(t *testing.T) {
	p := profileWithImages(t, "acme/node:v1", "acme/node:v2", "acme/node@"+pinnedDigest)
	ws := p.Warnings(cluster.Checks{DefaultImage: defaultRepository})
	if got := warningsAt(ws, "nodes[0].image"); len(got) == 0 || !strings.Contains(joinedText(got), "acme/node:v1") {
		t.Errorf("node 0: %+v", got)
	}
	if got := warningsAt(ws, "nodes[1].image"); len(got) == 0 || !strings.Contains(joinedText(got), "acme/node:v2") {
		t.Errorf("node 1: %+v", got)
	}
	if got := warningsAt(ws, "nodes[2].image"); len(got) != 0 {
		t.Errorf("node 2 is pinned and from the default, got %+v", got)
	}
}

// Criterion 7: a node with no image warns only when the tool does not pin its own default.
func TestProfileWarningsAboutANodeWithoutAnImage(t *testing.T) {
	p := profileWithImages(t, "")
	if ws := warningsAt(p.Warnings(cluster.Checks{DefaultImage: defaultRepository}), "nodes[0].image"); len(ws) == 0 {
		t.Error("no warning although the tool does not pin its default image")
	}
	if ws := p.Warnings(cluster.Checks{DefaultImage: defaultRepository, DefaultImagePinned: true}); len(ws) != 0 {
		t.Errorf("Warnings = %+v, want none: the tool pins its own default", ws)
	}
}

// Criterion 5 and the audit: a sensitive mount is a Warn on its host path (S4), the reason is the
// checker's fixed sentence, and a profile without a checker warns about no mount.
func TestProfileWarningsAboutSensitiveMounts(t *testing.T) {
	p := cluster.Profile{Name: "dev", Mounts: []cluster.Mount{
		{HostPath: "/srv/data", NodePath: "/data"},
		{HostPath: "/", NodePath: "/host"},
		{HostPath: "/home/someone", NodePath: "/h", ReadOnly: true},
	}}
	var asked []string
	checks := cluster.Checks{SensitiveMount: func(hostPath string) (string, bool) {
		asked = append(asked, hostPath)
		switch hostPath {
		case "/":
			return "The whole file system of this host is exposed.", true
		case "/home/someone":
			return "Your whole home directory is exposed.", true
		}
		return "", false
	}}
	ws := p.Warnings(checks)

	if got := warningsAt(ws, "mounts[0].host_path"); len(got) != 0 {
		t.Errorf("an ordinary mount warns: %+v", got)
	}
	if got := warningsAt(ws, "mounts[1].host_path"); len(got) == 0 || !strings.Contains(joinedText(got), "The whole file system of this host is exposed.") {
		t.Errorf("the root mount: %+v", got)
	}
	if got := warningsAt(ws, "mounts[2].host_path"); len(got) == 0 || !strings.Contains(joinedText(got), "Your whole home directory is exposed.") {
		t.Errorf("the home mount (read-only does not make it harmless): %+v", got)
	}
	if strings.Join(asked, ",") != "/srv/data,/,/home/someone" {
		t.Errorf("the checker was asked %q, want every host path once, as written, in order", asked)
	}
	if none := p.Warnings(cluster.Checks{}); len(warningsAt(none, "mounts[1].host_path")) != 0 {
		t.Errorf("no checker, yet a mount warns: %+v", none)
	}
}

// Criterion 5 (decided): a listen address that is valid and not loopback is a Warn that names the
// exposure to the network; a loopback address and an empty one (the backend's default) say nothing.
func TestProfileWarningsAboutListenAddresses(t *testing.T) {
	addr := netip.MustParseAddr
	tests := []struct {
		name string
		addr netip.Addr
		warn bool
	}{
		{"0.0.0.0", addr("0.0.0.0"), true},
		{"IPv6 unspecified", addr("::"), true},
		{"a LAN address", addr("192.168.1.2"), true},
		{"a public address", addr("8.8.8.8"), true},
		{"IPv4 loopback", addr("127.0.0.1"), false},
		{"another IPv4 loopback", addr("127.0.0.2"), false},
		{"IPv6 loopback", addr("::1"), false},
		{"no address (the backend's default)", netip.Addr{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := cluster.Profile{Name: "dev", Ports: []cluster.PortMapping{
				{HostPort: 80, NodePort: 80, ListenAddress: loopback(t)},
				{HostPort: 8080, NodePort: 30080, ListenAddress: tt.addr},
			}}
			ws := p.Warnings(cluster.Checks{})
			if got := warningsAt(ws, "ports[0].listen_address"); len(got) != 0 {
				t.Errorf("a loopback address warns: %+v", got)
			}
			got := warningsAt(ws, "ports[1].listen_address")
			if !tt.warn {
				if len(got) != 0 {
					t.Errorf("Warnings = %+v, want none", got)
				}
				return
			}
			if len(got) == 0 {
				t.Fatalf("no warning for %s", tt.addr)
			}
			text := strings.ToLower(joinedText(got))
			if !strings.Contains(text, "network") {
				t.Errorf("warning %q does not name the exposure to the network", text)
			}
			if theToolWord.MatchString(text) {
				t.Errorf("warning %q names the cluster tool", text)
			}
		})
	}
}

// The backend carries what the image Warn needs, in Capabilities (DefaultImage, DefaultImagePinned);
// the caller turns them into Checks with the sensitive-mount reader.
func TestCapabilitiesFeedTheProfileChecks(t *testing.T) {
	sensitive := func(string) (string, bool) { return "reason", true }
	caps := cluster.Capabilities{DefaultImage: defaultRepository, DefaultImagePinned: true}
	c := caps.ProfileChecks(sensitive)
	if c.DefaultImage != defaultRepository || !c.DefaultImagePinned {
		t.Errorf("ProfileChecks = %+v, want the default image and its pin copied from the capabilities", c)
	}
	if c.SensitiveMount == nil {
		t.Fatal("the sensitive-mount reader was dropped")
	}
	if reason, ok := c.SensitiveMount("/"); !ok || reason != "reason" {
		t.Errorf("SensitiveMount = (%q, %v)", reason, ok)
	}
	if got := (cluster.Capabilities{}).ProfileChecks(nil); got.DefaultImage != "" || got.DefaultImagePinned || got.SensitiveMount != nil {
		t.Errorf("zero Capabilities gave %+v", got)
	}
	// End to end: a node with no image warns exactly when the capabilities say the tool does not pin its own.
	p := profileWithImages(t, "")
	if len(p.Warnings(cluster.Capabilities{DefaultImage: defaultRepository}.ProfileChecks(nil))) == 0 {
		t.Error("an unpinned default image gave no warning")
	}
	if got := p.Warnings(caps.ProfileChecks(nil)); len(got) != 0 {
		t.Errorf("a pinned default image warned: %+v", got)
	}
}

func TestProfileWarningsNameNoTool(t *testing.T) {
	p := profileWithImages(t, "", "acme/node:v1", "registry.example.com/x@"+pinnedDigest)
	p.Mounts = []cluster.Mount{{HostPath: "/", NodePath: "/h"}}
	ws := p.Warnings(cluster.Checks{DefaultImage: defaultRepository, SensitiveMount: func(string) (string, bool) {
		return "The whole file system of this host is exposed.", true
	}})
	if len(ws) < 4 {
		t.Fatalf("Warnings = %+v, want at least 4", ws)
	}
	for _, w := range ws {
		if w.Text == "" || w.Field == "" {
			t.Errorf("incomplete warning %+v", w)
		}
		// The references are data; what the sentence says around them is not.
		text := w.Text
		for _, n := range p.Nodes {
			if n.Image != "" {
				text = strings.ReplaceAll(text, n.Image, "")
			}
		}
		if theToolWord.MatchString(text) {
			t.Errorf("warning %q names the cluster tool", w.Text)
		}
	}
}

// ── OC-60a review (M1): the API address ──────────────────────────────────────

// Loopback is all of 127.0.0.0/8 and ::1.
func TestAPIAddressLoopbackIsTheWholeBlock(t *testing.T) {
	for _, a := range []string{"127.0.0.1", "127.0.0.2", "127.255.255.254", "::1"} {
		p := validProfile(t)
		p.APIAddress = netip.MustParseAddr(a)
		if err := p.ValidateContent(); err != nil {
			t.Errorf("ValidateContent refused the loopback API address %s: %v", a, err)
		}
		r := validRequest(t)
		r.Profile.APIAddress = p.APIAddress
		if err := r.Validate(); err != nil {
			t.Errorf("Request.Validate refused the loopback API address %s: %v", a, err)
		}
	}
}

// A zone is free text ("::1%eth0"): refused by the profile rules and by the request, as a listen
// address with a zone already is.
func TestAPIAddressWithAZoneIsRefused(t *testing.T) {
	zoned := netip.MustParseAddr("::1%eth0")
	p := validProfile(t)
	p.APIAddress = zoned
	var perr *cluster.ProfileError
	if err := p.ValidateContent(); !errors.As(err, &perr) || perr.Field != "api_address" {
		t.Errorf("ValidateContent = %v, want a *ProfileError on api_address", err)
	}
	r := validRequest(t)
	r.Profile.APIAddress = zoned
	err := r.Validate()
	if err == nil {
		t.Fatal("Request.Validate accepted an API address with a zone")
	}
	if strings.Contains(err.Error(), "eth0") {
		t.Errorf("error %q repeats the zone", err)
	}
}

// One sentence, one test: what Request.Validate says for an API address that is not loopback is
// exactly ReasonProfileAPIAddress, as a *ProfileError on api_address, not a second wording.
func TestRequestValidateSaysTheAPIAddressReasonOnce(t *testing.T) {
	for _, a := range []string{"0.0.0.0", "192.168.1.2", "::", "10.0.0.1"} {
		r := validRequest(t)
		r.Profile.APIAddress = netip.MustParseAddr(a)
		err := r.Validate()
		if err == nil {
			t.Fatalf("Request.Validate accepted the API address %s", a)
		}
		var perr *cluster.ProfileError
		if !errors.As(err, &perr) || perr.Field != "api_address" || perr.Reason != cluster.ReasonProfileAPIAddress {
			t.Errorf("%s: error %v, want a *ProfileError{api_address, %q}", a, err, cluster.ReasonProfileAPIAddress)
		}
		if !errors.Is(err, cluster.ErrInvalidProfile) || !strings.Contains(err.Error(), cluster.ReasonProfileAPIAddress) {
			t.Errorf("%s: error %q must match ErrInvalidProfile and carry %q", a, err, cluster.ReasonProfileAPIAddress)
		}
	}
}
