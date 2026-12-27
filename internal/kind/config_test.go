package kind

import (
	"bytes"
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b3a (DEVDESK-970), step A5: the native configuration the tool reads on its standard input
// (`--config -`, probe section 7: read and applied on both engines, no temporary file) (plan E30 to
// E33). What the code is expected to offer (config.go):
//
//	func nativeConfig(req cluster.Request) ([]byte, error)
//
// built from typed Go structures serialised by yaml.v3, never by concatenation or by a text
// template: a value of the request is a scalar and cannot become a key or a node. Shape:
//
//	kind: Cluster
//	apiVersion: kind.x-k8s.io/v1alpha4
//	networking:
//	  apiServerAddress: <Profile.APIAddress, else 127.0.0.1>
//	nodes:
//	  - role: control-plane | worker
//	    image: <omitted when empty>
//	    extraPortMappings: [{containerPort, hostPort, listenAddress, protocol}]   # first control plane only
//	    extraMounts: [{hostPath, containerPath, readOnly}]                         # first control plane only
//
// listenAddress is ALWAYS written (127.0.0.1 when the profile gives none: without it rootless Podman
// publishes on 0.0.0.0, measurement section 4, and the tool documents 0.0.0.0 as the default),
// protocol in capitals, readOnly only when true, apiServerPort never (the port is random,
// measurement section 4). The tests read the output with a generic decoder, not with the types of
// the code, so the key names are pinned by this file and not by a struct tag of the code.

type doc = map[string]any

func decodeConfig(t testing.TB, b []byte) doc {
	t.Helper()
	var d doc
	if err := yaml.Unmarshal(b, &d); err != nil {
		t.Fatalf("the configuration is not YAML: %v\n%s", err, b)
	}
	return d
}

func configOf(t testing.TB, p cluster.Profile) (doc, string) {
	t.Helper()
	req := cluster.Request{Name: mustNewName(t, "dev"), Profile: p, Kubeconfig: "/home/u/.kube/devdesk-dev.yaml"}
	b, err := nativeConfig(req)
	if err != nil {
		t.Fatalf("nativeConfig = %v", err)
	}
	return decodeConfig(t, b), string(b)
}

func nodesOf(t testing.TB, d doc) []doc {
	t.Helper()
	raw, ok := d["nodes"].([]any)
	if !ok {
		t.Fatalf("nodes = %#v, want a list", d["nodes"])
	}
	out := make([]doc, len(raw))
	for i, n := range raw {
		m, ok := n.(doc)
		if !ok {
			t.Fatalf("nodes[%d] = %#v, want a mapping", i, n)
		}
		out[i] = m
	}
	return out
}

func keysOf(m doc) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func wantKeys(t testing.TB, what string, m doc, want ...string) {
	t.Helper()
	if len(m) != len(want) {
		t.Errorf("%s has the keys %v, want exactly %v", what, keysOf(m), want)
		return
	}
	for _, k := range want {
		if _, ok := m[k]; !ok {
			t.Errorf("%s has the keys %v, want exactly %v", what, keysOf(m), want)
		}
	}
}

func sub(t testing.TB, m doc, key string) doc {
	t.Helper()
	s, ok := m[key].(doc)
	if !ok {
		t.Fatalf("%s = %#v, want a mapping", key, m[key])
	}
	return s
}

func listAt(t testing.TB, m doc, key string) []doc {
	t.Helper()
	raw, ok := m[key].([]any)
	if !ok {
		t.Fatalf("%s = %#v, want a list", key, m[key])
	}
	out := make([]doc, len(raw))
	for i, e := range raw {
		out[i], ok = e.(doc)
		if !ok {
			t.Fatalf("%s[%d] = %#v, want a mapping", key, i, e)
		}
	}
	return out
}

func TestNativeConfigOfTheZeroProfile(t *testing.T) {
	d, text := configOf(t, cluster.Profile{})

	wantKeys(t, "the document", d, "kind", "apiVersion", "networking", "nodes")
	if d["kind"] != "Cluster" || d["apiVersion"] != "kind.x-k8s.io/v1alpha4" {
		t.Errorf("kind = %v, apiVersion = %v, want Cluster and kind.x-k8s.io/v1alpha4", d["kind"], d["apiVersion"])
	}
	networking := sub(t, d, "networking")
	wantKeys(t, "networking", networking, "apiServerAddress")
	if networking["apiServerAddress"] != "127.0.0.1" {
		t.Errorf("apiServerAddress = %v, want 127.0.0.1 (cluster.DefaultAPIAddress)", networking["apiServerAddress"])
	}
	nodes := nodesOf(t, d)
	if len(nodes) != 1 {
		t.Fatalf("%d nodes, want one control plane", len(nodes))
	}
	wantKeys(t, "the node", nodes[0], "role")
	if nodes[0]["role"] != "control-plane" {
		t.Errorf("role = %v, want control-plane", nodes[0]["role"])
	}
	// Nothing the request holds that is not the cluster's business, nothing the tool must choose.
	for _, forbidden := range []string{"apiServerPort", "ipFamily", "/home/u", "devdesk-dev", "kubeadmConfigPatches", "containerdConfigPatches"} {
		if strings.Contains(text, forbidden) {
			t.Errorf("the configuration holds %q:\n%s", forbidden, text)
		}
	}
}

func TestNativeConfigIsStable(t *testing.T) {
	p := cluster.Profile{
		Nodes:  []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: "kindest/node:v1.37.0"}, {Role: cluster.RoleWorker}},
		Ports:  []cluster.PortMapping{{HostPort: 8080, NodePort: 30080}, {HostPort: 8443, NodePort: 30443, Protocol: "tcp"}},
		Mounts: []cluster.Mount{{HostPath: "/data", NodePath: "/data"}},
	}
	_, a := configOf(t, p)
	_, b := configOf(t, p)
	if a != b {
		t.Errorf("two calls gave two documents:\n%s\n---\n%s", a, b)
	}
}

func TestNativeConfigAPIAddress(t *testing.T) {
	for _, tt := range []struct {
		name string
		addr netip.Addr
		want string
	}{
		{"none: the default", netip.Addr{}, "127.0.0.1"},
		{"another loopback address", netip.MustParseAddr("127.0.0.2"), "127.0.0.2"},
		{"the IPv6 loopback, written as it is (hypothesis: not measured, plan E33)", netip.MustParseAddr("::1"), "::1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, _ := configOf(t, cluster.Profile{APIAddress: tt.addr})
			if got := sub(t, d, "networking")["apiServerAddress"]; got != tt.want {
				t.Errorf("apiServerAddress = %#v, want the string %q", got, tt.want)
			}
		})
	}
}

// OC-59b3a review (M4): an address is written in its canonical form. An IPv4 address held in an
// IPv6 one (::ffff:127.0.0.1) is the IPv4 address: the tool reads the scalar as text and must find
// the form every other tool and every engine message uses. An IPv6 address that is not a mapped one
// stays as it is.
func TestNativeConfigWritesAddressesInTheirCanonicalForm(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"a mapped loopback", "::ffff:127.0.0.1", "127.0.0.1"},
		{"a mapped private address", "::ffff:10.0.0.5", "10.0.0.5"},
		{"a mapped any address", "::ffff:0.0.0.0", "0.0.0.0"},
		{"the IPv6 loopback", "::1", "::1"},
		{"a plain IPv4 address", "127.0.0.2", "127.0.0.2"},
		{"the IPv6 any address", "::", "::"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			addr := netip.MustParseAddr(tt.in)
			d, text := configOf(t, cluster.Profile{
				APIAddress: addr,
				Ports:      []cluster.PortMapping{{HostPort: 8080, NodePort: 30080, ListenAddress: addr}},
			})
			if got := sub(t, d, "networking")["apiServerAddress"]; got != tt.want {
				t.Errorf("apiServerAddress = %#v, want the string %q\n%s", got, tt.want, text)
			}
			ports := listAt(t, nodesOf(t, d)[0], "extraPortMappings")
			if len(ports) != 1 || ports[0]["listenAddress"] != tt.want {
				t.Errorf("listenAddress = %#v, want the string %q\n%s", ports[0]["listenAddress"], tt.want, text)
			}
			if tt.in != tt.want && strings.Contains(text, "ffff") {
				t.Errorf("the document still holds the mapped form:\n%s", text)
			}
		})
	}
}

func TestNativeConfigNodes(t *testing.T) {
	const digest = "kindest/node:v1.37.0@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	d, _ := configOf(t, cluster.Profile{Nodes: []cluster.NodeSpec{
		{Role: cluster.RoleControlPlane, Image: digest},
		{Role: cluster.RoleWorker},
		{Role: cluster.RoleWorker, Image: "ghcr.io/x/node:1"},
	}})
	nodes := nodesOf(t, d)
	if len(nodes) != 3 {
		t.Fatalf("%d nodes, want 3 in the order of the profile", len(nodes))
	}
	wantKeys(t, "nodes[0]", nodes[0], "role", "image")
	wantKeys(t, "nodes[1]", nodes[1], "role")
	wantKeys(t, "nodes[2]", nodes[2], "role", "image")
	if nodes[0]["role"] != "control-plane" || nodes[1]["role"] != "worker" || nodes[2]["role"] != "worker" {
		t.Errorf("roles = %v %v %v, want control-plane worker worker", nodes[0]["role"], nodes[1]["role"], nodes[2]["role"])
	}
	if nodes[0]["image"] != digest {
		t.Errorf("image = %v, want the reference with its digest as written (the digest is what makes the cluster reproducible)", nodes[0]["image"])
	}
	if nodes[2]["image"] != "ghcr.io/x/node:1" {
		t.Errorf("nodes[2].image = %v", nodes[2]["image"])
	}
}

func TestNativeConfigPorts(t *testing.T) {
	for _, tt := range []struct {
		name         string
		port         cluster.PortMapping
		listen, prot string
	}{
		{"no listen address: loopback, never the tool's 0.0.0.0", cluster.PortMapping{HostPort: 8080, NodePort: 30080}, "127.0.0.1", "TCP"},
		{"an explicit 0.0.0.0 is kept", cluster.PortMapping{HostPort: 8080, NodePort: 30080, ListenAddress: netip.MustParseAddr("0.0.0.0"), Protocol: "TCP"}, "0.0.0.0", "TCP"},
		{"an IPv6 address", cluster.PortMapping{HostPort: 53, NodePort: 53, ListenAddress: netip.MustParseAddr("::1"), Protocol: "udp"}, "::1", "UDP"},
		{"sctp in capitals", cluster.PortMapping{HostPort: 7, NodePort: 8, ListenAddress: netip.MustParseAddr("10.0.0.5"), Protocol: "sctp"}, "10.0.0.5", "SCTP"},
		{"tcp in lower case", cluster.PortMapping{HostPort: 1, NodePort: 65535, Protocol: "tcp"}, "127.0.0.1", "TCP"},
		{"a mixed-case protocol", cluster.PortMapping{HostPort: 1, NodePort: 2, Protocol: "Udp"}, "127.0.0.1", "UDP"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, _ := configOf(t, cluster.Profile{Ports: []cluster.PortMapping{tt.port}})
			ports := listAt(t, nodesOf(t, d)[0], "extraPortMappings")
			if len(ports) != 1 {
				t.Fatalf("%d port mappings, want 1", len(ports))
			}
			wantKeys(t, "the port mapping", ports[0], "containerPort", "hostPort", "listenAddress", "protocol")
			if ports[0]["containerPort"] != int(tt.port.NodePort) || ports[0]["hostPort"] != int(tt.port.HostPort) {
				t.Errorf("containerPort = %v, hostPort = %v, want %d and %d (the node port and the port of the host)",
					ports[0]["containerPort"], ports[0]["hostPort"], tt.port.NodePort, tt.port.HostPort)
			}
			if ports[0]["listenAddress"] != tt.listen || ports[0]["protocol"] != tt.prot {
				t.Errorf("listenAddress = %#v, protocol = %#v, want the strings %q and %q", ports[0]["listenAddress"], ports[0]["protocol"], tt.listen, tt.prot)
			}
		})
	}
}

func TestNativeConfigMounts(t *testing.T) {
	d, _ := configOf(t, cluster.Profile{Mounts: []cluster.Mount{
		{HostPath: "/srv/data", NodePath: "/data", ReadOnly: true},
		{HostPath: "/srv/cache", NodePath: "/cache"},
	}})
	mounts := listAt(t, nodesOf(t, d)[0], "extraMounts")
	if len(mounts) != 2 {
		t.Fatalf("%d mounts, want 2", len(mounts))
	}
	wantKeys(t, "the read-only mount", mounts[0], "hostPath", "containerPath", "readOnly")
	wantKeys(t, "the writable mount: readOnly is written only when true", mounts[1], "hostPath", "containerPath")
	if mounts[0]["hostPath"] != "/srv/data" || mounts[0]["containerPath"] != "/data" || mounts[0]["readOnly"] != true {
		t.Errorf("mounts[0] = %v", mounts[0])
	}
	if mounts[1]["hostPath"] != "/srv/cache" || mounts[1]["containerPath"] != "/cache" {
		t.Errorf("mounts[1] = %v", mounts[1])
	}
}

// A host port is published once: ports and mounts go on the first control plane, and the others
// carry neither (a second node publishing the same host port would fail the creation).
func TestNativeConfigPortsAndMountsAreOnTheFirstControlPlane(t *testing.T) {
	ports := []cluster.PortMapping{{HostPort: 8080, NodePort: 30080}}
	mounts := []cluster.Mount{{HostPath: "/srv/data", NodePath: "/data"}}
	for _, tt := range []struct {
		name   string
		roles  []cluster.Role
		target int // index of the node that carries them
	}{
		{"two control planes and a worker", []cluster.Role{cluster.RoleControlPlane, cluster.RoleControlPlane, cluster.RoleWorker}, 0},
		{"a worker first", []cluster.Role{cluster.RoleWorker, cluster.RoleControlPlane, cluster.RoleControlPlane}, 1},
		{"workers around the control plane", []cluster.Role{cluster.RoleWorker, cluster.RoleWorker, cluster.RoleControlPlane, cluster.RoleWorker}, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := cluster.Profile{Ports: ports, Mounts: mounts}
			for _, r := range tt.roles {
				p.Nodes = append(p.Nodes, cluster.NodeSpec{Role: r})
			}
			d, _ := configOf(t, p)
			nodes := nodesOf(t, d)
			if len(nodes) != len(tt.roles) {
				t.Fatalf("%d nodes, want %d", len(nodes), len(tt.roles))
			}
			for i, n := range nodes {
				if n["role"] != string(tt.roles[i]) {
					t.Errorf("nodes[%d].role = %v, want %v: the order of the profile is kept", i, n["role"], tt.roles[i])
				}
				_, hasPorts := n["extraPortMappings"]
				_, hasMounts := n["extraMounts"]
				if want := i == tt.target; hasPorts != want || hasMounts != want {
					t.Errorf("nodes[%d]: ports=%v mounts=%v, want both %v (the first control plane is nodes[%d])", i, hasPorts, hasMounts, want, tt.target)
				}
			}
		})
	}
	t.Run("a profile with no node: the default control plane carries them", func(t *testing.T) {
		d, _ := configOf(t, cluster.Profile{Ports: ports, Mounts: mounts})
		nodes := nodesOf(t, d)
		if len(nodes) != 1 || nodes[0]["role"] != "control-plane" {
			t.Fatalf("nodes = %v, want the one control plane", nodes)
		}
		listAt(t, nodes[0], "extraPortMappings")
		listAt(t, nodes[0], "extraMounts")
	})
	t.Run("several ports and mounts keep their order", func(t *testing.T) {
		p := cluster.Profile{
			Ports:  []cluster.PortMapping{{HostPort: 1, NodePort: 11}, {HostPort: 2, NodePort: 22}, {HostPort: 3, NodePort: 33}},
			Mounts: []cluster.Mount{{HostPath: "/b", NodePath: "/1"}, {HostPath: "/a", NodePath: "/2"}},
		}
		d, _ := configOf(t, p)
		got := listAt(t, nodesOf(t, d)[0], "extraPortMappings")
		if len(got) != 3 || got[0]["hostPort"] != 1 || got[1]["hostPort"] != 2 || got[2]["hostPort"] != 3 {
			t.Errorf("ports = %v, want the three in order", got)
		}
		gotMounts := listAt(t, nodesOf(t, d)[0], "extraMounts")
		if len(gotMounts) != 2 || gotMounts[0]["hostPath"] != "/b" || gotMounts[1]["hostPath"] != "/a" {
			t.Errorf("mounts = %v, want the two in order", gotMounts)
		}
	})
}

// A value of the request is a scalar and stays one: the request is built WITHOUT Validate here, as
// the worst case (Create validates first, this is the second wall). Each hostile value comes back
// as the same string, in the same place, and adds no node, no key and no document.
func TestNativeConfigValuesCannotBecomeStructure(t *testing.T) {
	hostile := []string{
		"/a\nb: c",
		"x\n- role: worker",
		"a: b",
		"- x",
		"# comment",
		"&anchor *alias",
		"!!binary x",
		"---\nkind: Evil",
		"x\u2028y: z",
		`"double" and 'single'`,
		"tab\there",
		`back\slash and \n`,
		"é/ü/日本",
		": colon first",
		"{flow: map}",
		"[a, b]",
		"|\n literal",
		"> folded",
		"null", "true", "123", "1e3", "~", "0x1F", "yes",
		" leading and trailing ",
		"key: |\n  x\n- role: worker\nkind: Evil",
	}
	for _, v := range hostile {
		t.Run(strings.ReplaceAll(v, "\n", "\\n"), func(t *testing.T) {
			p := cluster.Profile{
				Nodes:  []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: v}},
				Mounts: []cluster.Mount{{HostPath: v, NodePath: v}},
			}
			d, text := configOf(t, p)

			wantKeys(t, "the document", d, "kind", "apiVersion", "networking", "nodes")
			if d["kind"] != "Cluster" {
				t.Errorf("kind = %v: a value reached the top level", d["kind"])
			}
			nodes := nodesOf(t, d)
			if len(nodes) != 1 {
				t.Fatalf("%d nodes, want 1: a value became a node\n%s", len(nodes), text)
			}
			wantKeys(t, "the node", nodes[0], "role", "image", "extraMounts")
			if nodes[0]["role"] != "control-plane" || nodes[0]["image"] != v {
				t.Errorf("role = %v, image = %#v, want control-plane and the value as it was written", nodes[0]["role"], nodes[0]["image"])
			}
			mounts := listAt(t, nodes[0], "extraMounts")
			if len(mounts) != 1 {
				t.Fatalf("%d mounts, want 1", len(mounts))
			}
			wantKeys(t, "the mount", mounts[0], "hostPath", "containerPath")
			if mounts[0]["hostPath"] != v || mounts[0]["containerPath"] != v {
				t.Errorf("hostPath = %#v, containerPath = %#v, want the value as it was written", mounts[0]["hostPath"], mounts[0]["containerPath"])
			}
		})
	}
}

// One document only: a `---` in a value must not start a second one that the tool might read.
func TestNativeConfigIsOneDocument(t *testing.T) {
	req := cluster.Request{Name: mustNewName(t, "dev"), Profile: cluster.Profile{Nodes: []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: "x\n---\nkind: Evil"}}}}
	b, err := nativeConfig(req)
	if err != nil {
		t.Fatal(err)
	}
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	documents := 0
	for {
		var d doc
		if err := dec.Decode(&d); err != nil {
			break
		}
		documents++
	}
	if documents != 1 {
		t.Errorf("%d documents in the configuration, want 1:\n%s", documents, b)
	}
}

// The nodes the form asks for are written in order with the image of the control plane, and nothing is published
// on a worker.
func TestNativeConfigOfTheDefaultProfileWithWorkers(t *testing.T) {
	for _, workers := range []int{2, 3} {
		t.Run(fmt.Sprintf("%d workers", workers), func(t *testing.T) {
			p := cluster.DefaultProfile(capabilities, cluster.Tool{Version: "0.33.0"})
			p.Ports = []cluster.PortMapping{{HostPort: 18081, NodePort: 30081, Protocol: "tcp"}}

			d, text := configOf(t, p.WithWorkers(workers))

			nodes := nodesOf(t, d)
			if len(nodes) != 1+workers {
				t.Fatalf("%d nodes, want %d:\n%s", len(nodes), 1+workers, text)
			}
			for i, n := range nodes {
				role := "worker"
				if i == 0 {
					role = "control-plane"
				}
				if n["role"] != role || n["image"] != p.Nodes[0].Image {
					t.Errorf("nodes[%d] = %v, want a %s with the image %s", i, n, role, p.Nodes[0].Image)
				}
			}
			wantKeys(t, "the control plane", nodes[0], "role", "image", "extraPortMappings")
			for _, n := range nodes[1:] {
				wantKeys(t, "a worker", n, "role", "image")
			}
		})
	}
}

// No worker is the default profile as it is: the recorded configurations of one node cannot move.
func TestNativeConfigOfNoWorkerIsThatOfTheDefaultProfile(t *testing.T) {
	p := cluster.DefaultProfile(capabilities, cluster.Tool{Version: "0.33.0"})
	want, err := nativeConfig(cluster.Request{Profile: p})
	if err != nil {
		t.Fatal(err)
	}

	got, err := nativeConfig(cluster.Request{Profile: p.WithWorkers(0)})

	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("configuration with no worker:\n%s\nwant that of the default profile:\n%s", got, want)
	}
}

// OC-97: a chosen image is written on the node, and the newest one gives the bytes of the default profile,
// so the recorded fixtures do not move.
func TestNativeConfigWritesTheChosenNodeImage(t *testing.T) {
	caps := (&Backend{}).Capabilities()
	for _, version := range caps.TestedVersions {
		tool := cluster.Tool{Version: version}
		images := caps.KubernetesImagesFor(tool)
		if len(images) != 4 {
			t.Fatalf("KubernetesImagesFor(%s) = %d entries, want 4", version, len(images))
		}
		base := cluster.DefaultProfile(caps, tool)
		want, err := nativeConfig(cluster.Request{Profile: base})
		if err != nil {
			t.Fatal(err)
		}
		for i, entry := range images {
			got, err := nativeConfig(cluster.Request{Profile: base.WithNodeImage(entry.Image)})
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(string(got), entry.Image); n != 1 {
				t.Errorf("%s %s: the configuration names the image %d times, want 1:\n%s", version, entry.Version, n, got)
			}
			if same := bytes.Equal(got, want); same != (i == 0) {
				t.Errorf("%s %s: same bytes as the default profile = %v, want %v", version, entry.Version, same, i == 0)
			}
		}
	}
}
