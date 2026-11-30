package kind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b1 (DEVDESK-970), step 1.5: List (plan D38, D44-D47, criterion 8). What the code is
// expected to offer (list.go):
//
//	func (b *Backend) List(ctx context.Context) ([]cluster.Cluster, error)
//	func parseClusterNames(stdout []byte) []string                          // trimmed, no empty line, no duplicate
//	func groupNodes(names []string, nodes []docker.LabeledContainer) []cluster.Cluster
//
// List is `kind get clusters` (stdout, one name per line, measured by OC-58 section 6) AND the
// engine read docker.ListLabeledContainers (ONE `ps -a -q --no-trunc --filter label=<key>` and
// ONE grouped `inspect`): the clusters are the UNION of the names the tool lists and the values
// of the label, the nodes grouped by the exact value of the label. The engine is read FIRST: an
// engine that cannot be asked (OC-24) is ClassEngineUnavailable with the sentence of the engine
// layer, and the tool is not started. The cost is one tool process and two engine calls, whatever
// the number of clusters (no N+1).
//
// The nodes are the shapes measured by OC-58 section 4: the labels io.x-k8s.kind.cluster and
// io.x-k8s.kind.role, HostConfig.PortBindings with the API port 6443/tcp on 127.0.0.1 and a
// random high port (36331, 36421), published also by a stopped node.

func nodeID(n int) string { return fmt.Sprintf("%064x", n) }

// nodeCtr is one node as `inspect --format {{json .}}` prints it.
type nodeCtr struct {
	id, name, state, cluster, role string
	bindings                       map[string][]map[string]string
}

func (n nodeCtr) json(shape engine.Shape) string {
	name := n.name
	if shape.Name == engine.Docker {
		name = "/" + name
	}
	labels := map[string]string{labelCluster: n.cluster, "com.example/secret": "canary"}
	if n.role != "" {
		labels[labelRole] = n.role
	}
	doc := map[string]any{
		"Id": n.id, "Name": name, "Image": "sha256:" + strings.Repeat("ab", 32),
		"State":      map[string]any{"Status": n.state, "Running": n.state == "running"},
		"Config":     map[string]any{"Labels": labels, "Image": "decoy/typed:1"},
		"HostConfig": map[string]any{"NetworkMode": "bridge", "PortBindings": n.bindings},
		"Mounts":     []any{},
	}
	line, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	return string(line)
}

func api(addr, port string) map[string][]map[string]string {
	return map[string][]map[string]string{"6443/tcp": {{"HostIp": addr, "HostPort": port}}}
}

// engineReads are the two exchanges of the engine read for the nodes, as the engine prints them
// (docker's inspect lines newest first, podman's in the order asked: a join by position fails).
func engineReads(shape engine.Shape, nodes []nodeCtr) []fakecli.Exchange {
	psArgv := []string{"ps", "-a", "-q", "--no-trunc", "--filter", "label=" + labelCluster}
	var ps, inspect strings.Builder
	var ids []string
	for _, n := range nodes {
		ps.WriteString(n.id + "\n")
		ids = append(ids, n.id)
	}
	order := nodes
	if shape.Name == engine.Docker {
		order = slices.Clone(nodes)
		slices.Reverse(order)
	}
	for _, n := range order {
		inspect.WriteString(n.json(shape) + "\n")
	}
	out := []fakecli.Exchange{engineExchange(shape, psArgv, ps.String(), "", 0)}
	if len(nodes) > 0 {
		out = append(out, engineExchange(shape, append([]string{"inspect", "--format", "{{json .}}"}, ids...), inspect.String(), "", 0))
	}
	return out
}

func getClusters(shape engine.Shape, stdout string) fakecli.Exchange {
	return kindExchange([]string{"get", "clusters"}, stdout, podmanPreamble(shape), 0)
}

func hostPort(addr string, port uint16) cluster.HostPort {
	return cluster.HostPort{Address: netip.MustParseAddr(addr), Port: port, Protocol: "tcp"}
}

func sameHostPorts(got, want []cluster.HostPort) bool {
	return slices.EqualFunc(got, want, func(a, b cluster.HostPort) bool {
		return a.Address == b.Address && a.Port == b.Port && strings.EqualFold(a.Protocol, b.Protocol)
	})
}

// unmeasuredNoClusters is what the tool says when it has no cluster to list: NOT MEASURED (the
// measurement of OC-58 has no run with zero cluster), taken from the tool's own source, where it
// goes to stderr; the tests below feed it on stdout too, the worst case. The word of the tool is
// DATA here, a fixture, never a sentence DevDesk shows.
const unmeasuredNoClusters = "No kind clusters found."

func TestParseClusterNames(t *testing.T) {
	for _, tt := range []struct {
		name, in string
		want     []string
	}{
		{"two names", "p\nq\n", []string{"p", "q"}},
		{"the measured output", measuredGetClusters, []string{"p", "q"}},
		{"no final line feed", "p\nq", []string{"p", "q"}},
		{"empty lines", "\np\n\n\nq\n\n", []string{"p", "q"}},
		{"spaces around", "  p  \n\tq\t\n", []string{"p", "q"}},
		{"carriage returns", "p\r\nq\r\n", []string{"p", "q"}},
		{"a duplicate", "p\nq\np\n", []string{"p", "q"}},
		{"nothing", "", nil},
		{"only blank lines", "\n \n\t\n", nil},
		// OC-59b1 review: the measurement does not say which stream the Podman preamble
		// reaches for `get clusters`; if it is stdout, its two lines are not names. A name has
		// no space in it (the tool refuses a name outside [a-z0-9.-]), so a line with one is
		// a sentence of the tool, never a cluster.
		{"the Podman preamble on stdout", measuredPodmanPreamble + "p\nq\n", []string{"p", "q"}},
		{"the Podman preamble alone", measuredPodmanPreamble, nil},
		{"a sentence alone", unmeasuredNoClusters + "\n", nil},
		{"a sentence between names", "p\n" + unmeasuredNoClusters + "\nq\n", []string{"p", "q"}},
		{"a tab inside a line", "a\tb\n", nil},
		{"names the tool accepts", "a.b\n1abc\nmy-cluster\nx\n", []string{"a.b", "1abc", "my-cluster", "x"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseClusterNames([]byte(tt.in)); !slices.Equal(got, tt.want) {
				t.Errorf("parseClusterNames(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func labeled(id, name, state, clusterName, role string, ports ...docker.PublishedPort) docker.LabeledContainer {
	labels := map[string]string{}
	if clusterName != "" {
		labels[labelCluster] = clusterName
	}
	if role != "" {
		labels[labelRole] = role
	}
	return docker.LabeledContainer{ID: id, Name: name, State: state, Labels: labels, PortBindings: ports}
}

func TestGroupNodes(t *testing.T) {
	nodes := []docker.LabeledContainer{
		labeled(nodeID(1), "q-worker", "running", "q", "worker", docker.PublishedPort{HostIP: "0.0.0.0", HostPort: 18081, ContainerPort: 30080, Protocol: "tcp"}),
		labeled(nodeID(2), "p-2-control-plane", "running", "p-2", "control-plane"),
		labeled(nodeID(3), "q-control-plane", "exited", "q", "control-plane", docker.PublishedPort{HostIP: "127.0.0.1", HostPort: 36421, ContainerPort: 6443, Protocol: "tcp"}),
		labeled(nodeID(4), "p-control-plane", "running", "p", "control-plane", docker.PublishedPort{HostIP: "127.0.0.1", HostPort: 36331, ContainerPort: 6443, Protocol: "tcp"}),
		labeled(nodeID(5), "r-control-plane", "running", "r", "control-plane"),
		labeled(nodeID(6), "x-lb", "running", "-x", "external-load-balancer"),
		labeled(nodeID(7), "stray", "running", "", "worker"), // no cluster label: not a node of any cluster
		// Running is State.Status == "running" and nothing else: a paused node reads Running true
		// under Podman (measured by OC-25), and a node that was only created is not up.
		labeled(nodeID(8), "t-control-plane", "paused", "t", "control-plane"),
		labeled(nodeID(9), "t-worker", "created", "t", "worker"),
	}
	got := groupNodes([]string{"s", "p", "q"}, nodes)

	var names []string
	for _, c := range got {
		names = append(names, c.Name)
	}
	if want := []string{"-x", "p", "p-2", "q", "r", "s", "t"}; !slices.Equal(names, want) {
		t.Fatalf("clusters = %q, want the union of the names and the labels, sorted: %q", names, want)
	}
	byName := map[string]cluster.Cluster{}
	for _, c := range got {
		byName[c.Name] = c
	}

	p := byName["p"]
	if len(p.Nodes) != 1 || p.Nodes[0].Name != "p-control-plane" || p.Nodes[0].ContainerID != nodeID(4) {
		t.Errorf("nodes of p = %+v, want only p-control-plane: p-2 is another cluster, not a node of p", p.Nodes)
	}
	if ref, err := cluster.ParseName("p"); err != nil || p.Ref != ref {
		t.Errorf("Ref of p = %q, want %q", p.Ref, ref)
	}
	if !sameHostPorts(p.Nodes[0].HostPorts, []cluster.HostPort{hostPort("127.0.0.1", 36331)}) || !p.Nodes[0].Running || p.Nodes[0].Role != cluster.RoleControlPlane {
		t.Errorf("node of p = %+v, want running, control-plane, 127.0.0.1:36331", p.Nodes[0])
	}

	q := byName["q"]
	if len(q.Nodes) != 2 || q.Nodes[0].Name != "q-control-plane" || q.Nodes[1].Name != "q-worker" {
		t.Fatalf("nodes of q = %+v, want [q-control-plane q-worker] sorted by name", q.Nodes)
	}
	if q.Nodes[0].Running || !q.Nodes[1].Running || q.State() != cluster.StatePartial {
		t.Errorf("q = %+v (state %s), want the control plane stopped, the worker running, partial", q.Nodes, q.State())
	}
	if q.Nodes[1].Role != cluster.RoleWorker {
		t.Errorf("role of q-worker = %q, want worker", q.Nodes[1].Role)
	}
	// A stopped node keeps its published ports (OC-58 section 2 and 4): OC-61b shows them.
	if !sameHostPorts(q.Nodes[0].HostPorts, []cluster.HostPort{hostPort("127.0.0.1", 36421)}) {
		t.Errorf("host ports of the stopped node = %+v, want 127.0.0.1:36421", q.Nodes[0].HostPorts)
	}
	if !sameHostPorts(q.Nodes[1].HostPorts, []cluster.HostPort{hostPort("0.0.0.0", 18081)}) {
		t.Errorf("host ports of q-worker = %+v, want 0.0.0.0:18081", q.Nodes[1].HostPorts)
	}

	if r := byName["r"]; len(r.Nodes) != 1 {
		t.Errorf("r, known by its label only, has nodes %+v, want one", r.Nodes)
	}
	if s := byName["s"]; s.Nodes != nil || s.State() != cluster.StatePartial {
		t.Errorf("s, known by the tool only, has nodes %+v (state %s), want none and partial", s.Nodes, s.State())
	}
	if tt := byName["t"]; len(tt.Nodes) != 2 || tt.Nodes[0].Running || tt.Nodes[1].Running || tt.State() != cluster.StateStopped {
		t.Errorf("t = %+v (state %s), want a paused and a created node, none running: stopped", tt.Nodes, tt.State())
	}
	x := byName["-x"]
	if !x.Ref.IsZero() {
		t.Errorf("Ref of %q = %q, want the zero Name: a name ParseName refuses cannot be passed to the tool", x.Name, x.Ref)
	}
	if len(x.Nodes) != 1 || x.Nodes[0].Role != cluster.RoleLoadBalancer {
		t.Errorf("nodes of -x = %+v, want one load balancer", x.Nodes)
	}
	for _, c := range got {
		for _, n := range c.Nodes {
			if n.ContainerID == nodeID(7) {
				t.Errorf("the container with no cluster label is a node of %q", c.Name)
			}
		}
	}
}

func TestList(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := []nodeCtr{
			{nodeID(1), "p-control-plane", "running", "p", "control-plane", api("127.0.0.1", "36331")},
			{nodeID(2), "q-control-plane", "exited", "q", "control-plane", api("127.0.0.1", "36421")},
			{nodeID(3), "q-worker", "running", "q", "worker", map[string][]map[string]string{"30080/tcp": {{"HostIp": "0.0.0.0", "HostPort": "18081"}}}},
			{nodeID(4), "r-control-plane", "running", "r", "control-plane", nil}, // r is not in `get clusters`
			{nodeID(5), "p-2-control-plane", "running", "p-2", "control-plane", api("127.0.0.1", "36500")},
		}
		fake := install(t, shape, append(engineReads(shape, nodes), getClusters(shape, "p\nq\ns\n"))) // s has no node
		got, err := open(t, shape).List(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		var names []string
		for _, c := range got {
			names = append(names, c.Name)
		}
		if want := []string{"p", "p-2", "q", "r", "s"}; !slices.Equal(names, want) {
			t.Fatalf("clusters = %q, want %q (the union, sorted)", names, want)
		}
		byName := map[string]cluster.Cluster{}
		for _, c := range got {
			byName[c.Name] = c
		}
		if p := byName["p"]; len(p.Nodes) != 1 || p.Nodes[0].Name != "p-control-plane" || p.State() != cluster.StateRunning ||
			!sameHostPorts(p.Nodes[0].HostPorts, []cluster.HostPort{hostPort("127.0.0.1", 36331)}) {
			t.Errorf("p = %+v, want one running control plane on 127.0.0.1:36331", p)
		}
		if q := byName["q"]; len(q.Nodes) != 2 || q.State() != cluster.StatePartial || q.Nodes[1].Role != cluster.RoleWorker ||
			q.Nodes[0].Name != "q-control-plane" || q.Nodes[0].Running {
			t.Errorf("q = %+v, want [q-control-plane (stopped) q-worker (worker, running)], partial", q)
		}
		if r := byName["r"]; len(r.Nodes) != 1 {
			t.Errorf("r = %+v, want the cluster the tool did not list but the engine holds", r)
		}
		if s := byName["s"]; s.Nodes != nil || s.State() != cluster.StatePartial {
			t.Errorf("s = %+v, want a listed cluster with no node: partial", s)
		}

		// The cost (criterion 8): one tool process and two engine calls, whatever the number of
		// clusters, the engine first. The tool is told which engine to use, always.
		if want := []string{shape.Name, shape.Name, toolBinary}; !slices.Equal(toolsRun(fake), want) {
			t.Errorf("processes started = %q, want %q: the engine is read first, then `get clusters`", toolsRun(fake), want)
		}
		kindRuns := invocationsOf(fake, toolBinary)
		if len(kindRuns) == 1 {
			if v, _ := envValue(kindRuns[0].Env, providerVariable); v != shape.Name {
				t.Errorf("%s = %q, want %q", providerVariable, v, shape.Name)
			}
		}
	})
}

// A node the engine holds and the tool does not list is still listed (the union), and so is a
// name the tool lists that has no node. Nothing at all is an empty list and no error. The output
// of `get clusters` with no cluster is NOT MEASURED: it is taken here as an empty stdout (the
// tool says "No kind clusters found." on stderr in its source; nothing here reads stderr for it).
func TestListWithNoClusterAtAll(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := install(t, shape, append(engineReads(shape, nil), getClusters(shape, "")))
		got, err := open(t, shape).List(context.Background())
		if err != nil || len(got) != 0 {
			t.Fatalf("List = (%v, %v), want an empty list and no error", got, err)
		}
		if want := []string{shape.Name, toolBinary}; !slices.Equal(toolsRun(fake), want) {
			t.Errorf("processes started = %q, want %q: no node, so no inspect", toolsRun(fake), want)
		}
	})
}

func TestListAClusterTheToolListsTwiceIsListedOnce(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := []nodeCtr{{nodeID(1), "p-control-plane", "running", "p", "control-plane", api("127.0.0.1", "36331")}}
		install(t, shape, append(engineReads(shape, nodes), getClusters(shape, "p\np\n")))
		got, err := open(t, shape).List(context.Background())
		if err != nil || len(got) != 1 {
			t.Fatalf("List = (%v, %v), want one cluster", got, err)
		}
	})
}

// The engine cannot be asked (stopped daemon, absent socket): the sentence of the engine layer
// comes through (OC-24), the class is ClassEngineUnavailable, and the tool is not started.
func TestListWithAnEngineThatCannotBeAsked(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, probe := range engineDown {
			if probe.Engine != shape.Name {
				continue
			}
			t.Run(probe.ID, func(t *testing.T) {
				psArgv := []string{"ps", "-a", "-q", "--no-trunc", "--filter", "label=" + labelCluster}
				fake := install(t, shape, []fakecli.Exchange{
					engineExchange(shape, psArgv, "", probe.Stderr, 1),
					getClusters(shape, "p\n"), // declared, never to be asked
				})
				clusters, err := open(t, shape).List(context.Background())

				classified := wantClass(t, err, cluster.ClassEngineUnavailable, cluster.OpList)
				var down *docker.UnavailableError
				if !errors.As(err, &down) {
					t.Fatalf("the chain holds no *docker.UnavailableError: %v", err)
				}
				if down.Reason != docker.EngineUnreachable {
					t.Errorf("Reason = %d, want EngineUnreachable", down.Reason)
				}
				if got, want := classified.UserMessage(), down.UserMessage(); got != want || got == "" {
					t.Errorf("UserMessage = %q, want the sentence of the engine layer %q (OC-24)", got, want)
				}
				if clusters != nil {
					t.Errorf("clusters = %v with an error", clusters)
				}
				if kind := invocationsOf(fake, toolBinary); len(kind) != 0 {
					t.Errorf("the tool was started %d time(s) though the engine could not be asked: %+v", len(kind), kind)
				}
				assertNeutral(t, err)
			})
		}
	})
}

func TestListWhenTheToolFails(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stderr := podmanPreamble(shape) + "ERROR: failed to list clusters: dial https://user:secret@registry.example.com:443/v2/x failed\n"
		fake := install(t, shape, append(engineReads(shape, nil), kindExchange([]string{"get", "clusters"}, "", stderr, 1)))

		got, err := open(t, shape).List(context.Background())

		classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpList)
		if classified.UserMessage() != cluster.MsgFailed {
			t.Errorf("UserMessage = %q, want %q", classified.UserMessage(), cluster.MsgFailed)
		}
		if got, want := classified.Error(), "cluster list failed: unknown"; got != want {
			t.Errorf("Error() = %q, want the fixed %q", got, want)
		}
		log := classified.LogText()
		if !strings.Contains(log, "ERROR: failed to list clusters") {
			t.Errorf("LogText = %q, want the line that decided (not the Podman preamble)", log)
		}
		if strings.Contains(log, "secret") || strings.Contains(log, "using podman") {
			t.Errorf("LogText = %q: a credential of a URL or a line of the preamble is in the log", log)
		}
		if got != nil {
			t.Errorf("clusters = %v with an error", got)
		}
		if want := []string{shape.Name, toolBinary}; !slices.Equal(toolsRun(fake), want) {
			t.Errorf("processes started = %q, want %q", toolsRun(fake), want)
		}
		assertNeutral(t, err)
	})
}

func TestListWithNoToolOnPath(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		install(t, shape, engineReads(shape, nil), shape.Name) // the engine only
		_, err := open(t, shape).List(context.Background())
		classified := wantClass(t, err, cluster.ClassToolNotFound, cluster.OpList)
		if classified.UserMessage() != cluster.MsgToolNotFound {
			t.Errorf("UserMessage = %q, want %q", classified.UserMessage(), cluster.MsgToolNotFound)
		}
		assertNeutral(t, err)
	})
}

// D11: one engine per call. The backend was opened for one engine; if engine.Current says another
// when it is called (the router reopens the backend at every change of context, so this should
// not happen), nothing is started: the engine read goes through internal/docker, which follows
// engine.Current, and the tool would be told the other one.
func TestEngineChangedSinceOpen(t *testing.T) {
	for _, opened := range engine.Names() {
		current := engine.Podman
		if opened == engine.Podman {
			current = engine.Docker
		}
		t.Run("opened for "+opened, func(t *testing.T) {
			shape := useEngine(t, opened)
			fake := install(t, shape, nil, toolBinary, engine.Docker, engine.Podman) // strict, nothing declared
			b := open(t, shape)
			engine.SetCurrent(engine.ShapeFor(current))

			got, err := b.List(context.Background())

			classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpList)
			if !strings.Contains(classified.LogText(), "engine changed since the backend was opened") {
				t.Errorf("LogText = %q, want the reason", classified.LogText())
			}
			if got != nil || len(fake.Invocations()) != 0 {
				t.Errorf("(clusters %v, %d processes), want nothing listed and nothing started", got, len(fake.Invocations()))
			}
			assertNeutral(t, err)
		})
	}
}

// The tool is asked for its clusters with exactly two words, and nothing else.
func TestListRunsExactlyGetClusters(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := install(t, shape, append(engineReads(shape, nil), getClusters(shape, "")))
		if _, err := open(t, shape).List(context.Background()); err != nil {
			t.Fatal(err)
		}
		inv := invocationsOf(fake, toolBinary)
		if len(inv) != 1 || !slices.Equal(inv[0].Args, []string{"get", "clusters"}) {
			t.Errorf("tool invocations = %+v, want exactly `get clusters`", inv)
		}
	})
}

// OC-59b1 review: List never shows a phantom cluster made of a line of the tool's own prose,
// whichever stream the Podman preamble comes out on, and whether the tool says "no cluster"
// on stdout or stderr.
func TestListShowsNoPhantomClusterFromTheToolsOwnWords(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		cases := []struct {
			name           string
			stdout, stderr string
			want           []string
		}{
			{"the preamble on stdout", measuredPodmanPreamble + "p\nq\n", "", []string{"p", "q"}},
			{"the preamble on both streams", measuredPodmanPreamble + "p\nq\n", measuredPodmanPreamble, []string{"p", "q"}},
			{"the preamble on stdout after a blank line", "\n" + measuredPodmanPreamble + "\np\n", "", []string{"p"}},
			{"no cluster, said on stdout", unmeasuredNoClusters + "\n", "", nil},
			{"no cluster, said on stderr", "", unmeasuredNoClusters + "\n", nil},
			{"no cluster, with the preamble on stdout", measuredPodmanPreamble + unmeasuredNoClusters + "\n", "", nil},
			{"a valid name stays", "my-cluster\n", "", []string{"my-cluster"}},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				install(t, shape, append(engineReads(shape, nil), kindExchange([]string{"get", "clusters"}, c.stdout, c.stderr, 0)))
				got, err := open(t, shape).List(context.Background())
				if err != nil {
					t.Fatalf("List = %v, want no error: a line that is not a name is not a failure", err)
				}
				var names []string
				for _, cl := range got {
					names = append(names, cl.Name)
				}
				if !slices.Equal(names, c.want) {
					t.Errorf("clusters = %q, want %q (no cluster named after a sentence of the tool)", names, c.want)
				}
			})
		}
	})
}
