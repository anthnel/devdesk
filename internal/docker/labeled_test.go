package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-59b1 (DEVDESK-970), step 1.3: docker.ListLabeledContainers, the one engine read the cluster
// backend does (plan D15, D44-D46): the nodes of the clusters, found by a label and read from the
// inspect, never by a second runner started from internal/kind.
//
// What the code is expected to offer (internal/docker/labeled.go, today absent, so this file does
// not compile until it exists):
//
//	type LabelQuery struct {
//		Filter string   // label key the engine filters on; validated (ErrInvalidLabelKey)
//		Keep   []string // label keys copied into LabeledContainer.Labels; nothing else is kept
//	}
//	// PublishedPort is named so because docker.PortBinding already exists (container_ports.go,
//	// the merged `ps` column): the plan's section 4.3 used that name by mistake.
//	type PublishedPort struct {
//		HostIP        string
//		HostPort      uint16
//		ContainerPort uint16
//		Protocol      string // "tcp", "udp", "sctp"
//	}
//	type LabeledContainer struct {
//		ID           string            // 64 hex
//		Name         string            // without the leading "/"
//		State        string            // State.Status
//		Labels       map[string]string // only the Keep keys
//		PortBindings []PublishedPort     // HostConfig.PortBindings
//	}
//	var ErrInvalidLabelKey = errors.New("invalid label key")
//	func ListLabeledContainers(ctx context.Context, q LabelQuery) ([]LabeledContainer, error)
//
// ONE `ps -a -q --no-trunc --filter label=<Filter>` and, when it lists something, ONE
// `inspect --format {{json .}} <ids...>`. The filter is an optimization (D45): an inspected
// container whose Config.Labels has no value for Filter is dropped, whatever the engine did
// with the filter.
//
// The inspect shape is the one of OC-25 (container_usage_test.go, measurement 2026-11-28) plus
// Config.Labels and HostConfig.PortBindings as OC-58 measured them (docs/measurements/
// 2026-11-30-cluster-kind.md section 4: label io.x-k8s.kind.cluster, HostIp 127.0.0.1, the API
// port 6443/tcp published on a random high port; probed 2026-11-30 on docker 29.10.1 and 28.5.2,
// podman 6.2.1 and 5.8.11). They are probed shapes, NOT versioned
// fixtures (OC-09 scenario to add, plan R5).

const (
	nodeClusterLabel = "io.x-k8s.kind.cluster"
	nodeRoleLabel    = "io.x-k8s.kind.role"
)

// lblCtr is one container as `inspect --format {{json .}}` prints it, reduced to what the read
// looks at, plus decoys no read may keep.
type lblCtr struct {
	id, name, state string
	labels          map[string]string
	bindings        map[string][]map[string]string // HostConfig.PortBindings; nil prints null
	omitBindings    bool
}

func (c lblCtr) json(shape engine.Shape) string {
	name := c.name
	if shape.Name == engine.Docker {
		name = "/" + name // docker's Name starts with "/", podman's does not (measured 2026-11-28)
	}
	host := map[string]any{"NetworkMode": "bridge"}
	if !c.omitBindings {
		host["PortBindings"] = c.bindings
	}
	doc := map[string]any{
		"Id": c.id, "Name": name, "Image": "sha256:" + strings.Repeat("ab", 32),
		"State":      map[string]any{"Status": c.state, "Running": c.state == "running"},
		"Config":     map[string]any{"Labels": c.labels, "Image": "decoy/typed:1"},
		"HostConfig": host,
		"Mounts":     []any{},
	}
	line, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	return string(line)
}

func lblPsOut(ctrs []lblCtr) string {
	var b strings.Builder
	for _, c := range ctrs {
		b.WriteString(c.id + "\n")
	}
	return b.String()
}

// lblInspectOut prints docker's lines newest first and podman's in the order asked, so a read
// that joined by position would fail on one of them.
func lblInspectOut(shape engine.Shape, ctrs []lblCtr) string {
	var b strings.Builder
	if shape.Name == engine.Docker {
		for i := len(ctrs) - 1; i >= 0; i-- {
			b.WriteString(ctrs[i].json(shape) + "\n")
		}
		return b.String()
	}
	for _, c := range ctrs {
		b.WriteString(c.json(shape) + "\n")
	}
	return b.String()
}

func lblPsArgv(key string) []string {
	return []string{"ps", "-a", "-q", "--no-trunc", "--filter", "label=" + key}
}

func lblInspectArgv(ids ...string) []string {
	return append([]string{"inspect", "--format", "{{json .}}"}, ids...)
}

func kindLabels(cluster, role string) map[string]string {
	return map[string]string{nodeClusterLabel: cluster, nodeRoleLabel: role, "com.example/secret": "canary"}
}

func apiBinding(hostPort string) map[string][]map[string]string {
	return map[string][]map[string]string{"6443/tcp": {{"HostIp": "127.0.0.1", "HostPort": hostPort}}}
}

var kindQuery = LabelQuery{Filter: nodeClusterLabel, Keep: []string{nodeClusterLabel, nodeRoleLabel}}

func lblByID(t *testing.T, got []LabeledContainer) map[string]LabeledContainer {
	t.Helper()
	byID := map[string]LabeledContainer{}
	for _, c := range got {
		if _, dup := byID[c.ID]; dup {
			t.Errorf("container %s is returned twice", c.ID)
		}
		byID[c.ID] = c
	}
	return byID
}

// sortedBindings makes a comparison independent of the order a map was read in.
func sortedBindings(b []PublishedPort) []PublishedPort {
	out := slices.Clone(b)
	slices.SortFunc(out, func(x, y PublishedPort) int {
		return strings.Compare(fmt.Sprint(x), fmt.Sprint(y))
	})
	return out
}

func TestListLabeledContainersRefusesAMalformedKeyBeforeAnyCall(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, key := range []string{"", "-x", "a=b", "a b", "a\nb", "x/", "/x", ".x", strings.Repeat("a", 254)} {
			t.Run(fmt.Sprintf("%.20q", key), func(t *testing.T) {
				s := stubStrict(t) // no argv declared: nothing may run
				got, err := ListLabeledContainers(context.Background(), LabelQuery{Filter: key})
				if !errors.Is(err, ErrInvalidLabelKey) {
					t.Fatalf("ListLabeledContainers(%.20q) error = %v, want ErrInvalidLabelKey", key, err)
				}
				if got != nil {
					t.Errorf("a refused key returned %v", got)
				}
				if len(s.calls) != 0 {
					t.Errorf("a refused key ran %q", callsOf(s))
				}
			})
		}
	})
}

func TestListLabeledContainersAcceptsAWellFormedKey(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, key := range []string{
			nodeClusterLabel, "a", "com.docker.compose.project", "example.com/key_1.x-y", "9a", strings.Repeat("a", 253),
		} {
			t.Run(fmt.Sprintf("%.20q", key), func(t *testing.T) {
				stubStrict(t, reply{argv: lblPsArgv(key), out: ""})
				got, err := ListLabeledContainers(context.Background(), LabelQuery{Filter: key})
				if err != nil || len(got) != 0 {
					t.Errorf("ListLabeledContainers(%.20q) = (%v, %v), want nothing and no error", key, got, err)
				}
			})
		}
	})
}

// Criterion 8 (the cost of a List): ONE ps, no inspect when there is no container.
func TestListLabeledContainersWithNoContainerRunsOnlyThePs(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		s := stubStrict(t, reply{argv: lblPsArgv(nodeClusterLabel), out: "\n"})
		got, err := ListLabeledContainers(context.Background(), kindQuery)
		if err != nil || len(got) != 0 {
			t.Fatalf("ListLabeledContainers = (%v, %v), want nothing and no error", got, err)
		}
		if want := [][]string{lblPsArgv(nodeClusterLabel)}; !slices.EqualFunc(callsOf(s), want, slices.Equal[[]string]) {
			t.Errorf("calls = %q, want only the ps", callsOf(s))
		}
	})
}

func TestListLabeledContainersReadsTheNodesWithOneGroupedInspect(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		a, b := strings.Repeat("a1", 32), strings.Repeat("b2", 32)
		ctrs := []lblCtr{
			{id: a, name: "p-control-plane", state: "running", labels: kindLabels("p", "control-plane"), bindings: apiBinding("36331")},
			{id: b, name: "q-worker", state: "exited", labels: kindLabels("q", "worker"), bindings: map[string][]map[string]string{
				"30080/udp": {{"HostIp": "0.0.0.0", "HostPort": "18081"}, {"HostIp": "127.0.0.1", "HostPort": "18082"}},
			}},
		}
		s := stubStrict(t,
			reply{argv: lblPsArgv(nodeClusterLabel), out: lblPsOut(ctrs)},
			reply{argv: lblInspectArgv(a, b), out: lblInspectOut(shape, ctrs)},
		)

		got, err := ListLabeledContainers(context.Background(), kindQuery)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.calls) != 2 {
			t.Errorf("%d engine calls, want a ps and ONE inspect: %q", len(s.calls), callsOf(s))
		}
		byID := lblByID(t, got)
		if len(byID) != 2 {
			t.Fatalf("got %d containers, want 2: %+v", len(byID), got)
		}

		p := byID[a]
		if p.Name != "p-control-plane" || p.State != "running" {
			t.Errorf("first node = (%q, %q), want (p-control-plane, running): the leading / of docker is dropped", p.Name, p.State)
		}
		wantLabels := map[string]string{nodeClusterLabel: "p", nodeRoleLabel: "control-plane"}
		if fmt.Sprint(p.Labels) != fmt.Sprint(wantLabels) {
			t.Errorf("Labels = %v, want only the Keep keys %v (the decoy label is never kept)", p.Labels, wantLabels)
		}
		if want := []PublishedPort{{HostIP: "127.0.0.1", HostPort: 36331, ContainerPort: 6443, Protocol: "tcp"}}; !slices.Equal(p.PortBindings, want) {
			t.Errorf("PortBindings = %+v, want %+v", p.PortBindings, want)
		}

		q := byID[b]
		if q.Name != "q-worker" || q.State != "exited" {
			t.Errorf("second node = (%q, %q), want (q-worker, exited): the state is State.Status, a stopped node keeps its bindings", q.Name, q.State)
		}
		want := sortedBindings([]PublishedPort{
			{HostIP: "0.0.0.0", HostPort: 18081, ContainerPort: 30080, Protocol: "udp"},
			{HostIP: "127.0.0.1", HostPort: 18082, ContainerPort: 30080, Protocol: "udp"},
		})
		if got := sortedBindings(q.PortBindings); !slices.Equal(got, want) {
			t.Errorf("PortBindings = %+v, want %+v", got, want)
		}
	})
}

// The join is by Id, never by position: the stub prints docker's lines newest first.
func TestListLabeledContainersJoinsByIdNotByPosition(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		ids := []string{strings.Repeat("01", 32), strings.Repeat("02", 32), strings.Repeat("03", 32)}
		var ctrs []lblCtr
		for i, id := range ids {
			ctrs = append(ctrs, lblCtr{id: id, name: fmt.Sprintf("c%d-control-plane", i), state: "running",
				labels: kindLabels(fmt.Sprintf("c%d", i), "control-plane"), bindings: apiBinding(fmt.Sprint(40000 + i))})
		}
		stubStrict(t,
			reply{argv: lblPsArgv(nodeClusterLabel), out: lblPsOut(ctrs)},
			reply{argv: lblInspectArgv(ids...), out: lblInspectOut(shape, ctrs)},
		)
		got, err := ListLabeledContainers(context.Background(), kindQuery)
		if err != nil {
			t.Fatal(err)
		}
		for i, c := range lblByID(t, got) {
			n := slices.Index(ids, i)
			if c.Name != fmt.Sprintf("c%d-control-plane", n) || c.Labels[nodeClusterLabel] != fmt.Sprintf("c%d", n) ||
				len(c.PortBindings) != 1 || c.PortBindings[0].HostPort != uint16(40000+n) {
				t.Errorf("container %s = %+v, want the data of c%d", i, c, n)
			}
		}
	})
}

// A container with an inspect line but no value for the Filter label is dropped (D45): an engine
// that ignored the filter must not leak a foreign container into the answer.
func TestListLabeledContainersDropsAnEntryWithoutTheFilterLabel(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		a, b, c := strings.Repeat("a1", 32), strings.Repeat("b2", 32), strings.Repeat("c3", 32)
		ctrs := []lblCtr{
			{id: a, name: "p-control-plane", state: "running", labels: kindLabels("p", "control-plane"), bindings: apiBinding("36331")},
			{id: b, name: "web", state: "running", labels: map[string]string{"app": "web"}},
			{id: c, name: "empty", state: "running", labels: map[string]string{nodeClusterLabel: ""}},
		}
		stubStrict(t,
			reply{argv: lblPsArgv(nodeClusterLabel), out: lblPsOut(ctrs)},
			reply{argv: lblInspectArgv(a, b, c), out: lblInspectOut(shape, ctrs)},
		)
		got, err := ListLabeledContainers(context.Background(), kindQuery)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].ID != a {
			t.Errorf("got %+v, want only the node that carries the label with a value", got)
		}
	})
}

// A node with no binding, or a null one, is a node with no host port, never an error.
func TestListLabeledContainersReadsAnEmptyOrAbsentPortBindings(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		a, b, c := strings.Repeat("a1", 32), strings.Repeat("b2", 32), strings.Repeat("c3", 32)
		ctrs := []lblCtr{
			{id: a, name: "a-control-plane", state: "created", labels: kindLabels("a", "control-plane"), bindings: nil},
			{id: b, name: "b-control-plane", state: "running", labels: kindLabels("b", "control-plane"), bindings: map[string][]map[string]string{}},
			{id: c, name: "c-control-plane", state: "running", labels: kindLabels("c", "control-plane"), omitBindings: true},
		}
		stubStrict(t,
			reply{argv: lblPsArgv(nodeClusterLabel), out: lblPsOut(ctrs)},
			reply{argv: lblInspectArgv(a, b, c), out: lblInspectOut(shape, ctrs)},
		)
		got, err := ListLabeledContainers(context.Background(), kindQuery)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 3 {
			t.Fatalf("got %d nodes, want 3", len(got))
		}
		for _, n := range got {
			if len(n.PortBindings) != 0 {
				t.Errorf("%s has bindings %+v, want none", n.Name, n.PortBindings)
			}
		}
	})
}

func TestListLabeledContainersKeepsNothingWhenKeepIsEmpty(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		a := strings.Repeat("a1", 32)
		ctrs := []lblCtr{{id: a, name: "p-control-plane", state: "running", labels: kindLabels("p", "control-plane"), bindings: apiBinding("36331")}}
		stubStrict(t,
			reply{argv: lblPsArgv(nodeClusterLabel), out: lblPsOut(ctrs)},
			reply{argv: lblInspectArgv(a), out: lblInspectOut(shape, ctrs)},
		)
		got, err := ListLabeledContainers(context.Background(), LabelQuery{Filter: nodeClusterLabel})
		if err != nil || len(got) != 1 {
			t.Fatalf("ListLabeledContainers = (%v, %v)", got, err)
		}
		if len(got[0].Labels) != 0 {
			t.Errorf("Labels = %v, want none: only the Keep keys are copied", got[0].Labels)
		}
	})
}

// Fail closed: nothing is returned along with an error.
func TestListLabeledContainersFailsClosed(t *testing.T) {
	a := strings.Repeat("a1", 32)
	tests := []struct {
		name    string
		ps      string
		psErr   error
		inspect string
		inErr   error
		wantIn  bool // the inspect is expected to run
	}{
		{name: "an ID that is not a container ID", ps: "abc\n"},
		{name: "a ps that fails", psErr: errExit},
		{name: "an inspect that fails", ps: a + "\n", inErr: errExit, wantIn: true},
		{name: "an inspect that is not JSON", ps: a + "\n", inspect: "this is not json\n", wantIn: true},
		{name: "an inspect with a truncated object", ps: a + "\n", inspect: `{"Id":"` + a + `","Name":`, wantIn: true},
		{name: "an inspect whose labels are not an object", ps: a + "\n",
			inspect: `{"Id":"` + a + `","Name":"/x","State":{"Status":"running"},"Config":{"Labels":"nope"}}` + "\n", wantIn: true},
		{name: "a port binding that is not a number", ps: a + "\n",
			inspect: `{"Id":"` + a + `","Name":"/x","State":{"Status":"running"},"Config":{"Labels":{"` + nodeClusterLabel + `":"p"}},"HostConfig":{"PortBindings":{"6443/tcp":[{"HostIp":"127.0.0.1","HostPort":"http"}]}}}` + "\n", wantIn: true},
	}
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				replies := []reply{{argv: lblPsArgv(nodeClusterLabel), out: tt.ps, err: tt.psErr}}
				if tt.wantIn {
					replies = append(replies, reply{argv: lblInspectArgv(a), out: tt.inspect, err: tt.inErr})
				}
				stubStrict(t, replies...)
				got, err := ListLabeledContainers(context.Background(), kindQuery)
				if err == nil {
					t.Fatalf("ListLabeledContainers = %+v with no error, want an error", got)
				}
				if got != nil {
					t.Errorf("an error came with %+v, want nothing", got)
				}
			})
		}
	})
}

// OC-59b1 review finding: the ID the read returns is the ID it ASKED for, validated (a container
// ID), never the text the inspect printed. An inspect that answers with the asked ID followed by
// anything, or with something longer than 64 characters that starts with it, is not an answer
// for that container: the read fails closed (an error and no container), it does not cut the ID
// back to the one asked. The ID goes on to be a join key and to argv words of later stories.
func TestListLabeledContainersFailsClosedOnAnIdThatExtendsTheOneAsked(t *testing.T) {
	a := strings.Repeat("a1", 32)
	extras := map[string]string{
		"two more hex digits":     "00",
		"a space":                 " ",
		"a NUL":                   `\u0000`,
		"a line feed":             `\n`,
		"a path":                  "/../x",
		"another full ID":         strings.Repeat("b2", 32),
		"a suffix":                "-extra",
		"an uppercase look-alike": "FF",
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for name, extra := range extras {
			t.Run(name, func(t *testing.T) {
				ctrs := []lblCtr{{id: a, name: "p-control-plane", state: "running", labels: kindLabels("p", "control-plane"), bindings: apiBinding("36331")}}
				exact := lblInspectOut(shape, ctrs)
				line := strings.Replace(exact, `"Id":"`+a+`"`, `"Id":"`+a+extra+`"`, 1)
				if line == exact {
					t.Fatal("the test did not change the Id of the inspect")
				}
				stubStrict(t,
					reply{argv: lblPsArgv(nodeClusterLabel), out: lblPsOut(ctrs)},
					reply{argv: lblInspectArgv(a), out: line},
				)
				got, err := ListLabeledContainers(context.Background(), kindQuery)
				if err == nil {
					t.Fatalf("an inspect that answers the asked ID plus %q was accepted: %+v", extra, got)
				}
				if got != nil {
					t.Errorf("an error came with %+v, want no container", got)
				}
			})
		}
	})
}

// The exact ID, and only it, is returned, as the ID that was asked.
func TestListLabeledContainersReturnsTheIdThatWasAsked(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		a, b := strings.Repeat("a1", 32), strings.Repeat("b2", 32)
		ctrs := []lblCtr{
			{id: a, name: "p-control-plane", state: "running", labels: kindLabels("p", "control-plane"), bindings: apiBinding("36331")},
			{id: b, name: "q-control-plane", state: "running", labels: kindLabels("q", "control-plane"), bindings: apiBinding("36421")},
		}
		stubStrict(t,
			reply{argv: lblPsArgv(nodeClusterLabel), out: lblPsOut(ctrs)},
			reply{argv: lblInspectArgv(a, b), out: lblInspectOut(shape, ctrs)},
		)
		got, err := ListLabeledContainers(context.Background(), kindQuery)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range got {
			if !IsContainerID(c.ID) || len(c.ID) != 64 || (c.ID != a && c.ID != b) {
				t.Errorf("ID = %q, want one of the 64-hex IDs that were asked", c.ID)
			}
		}
	})
}

// Criterion 3 and OC-24: an engine that cannot be asked comes back typed, with the probed
// class, the engine and the label; the exit error stays reachable.
func TestListLabeledContainersReturnsATypedUnavailability(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, p := range probedAnswers {
			if p.engine != shape.Name || p.want == UnavailabilityUnknown {
				continue
			}
			t.Run(p.String(), func(t *testing.T) {
				stubStrict(t, reply{argv: lblPsArgv(nodeClusterLabel), err: exitWith(p.stderr)})
				got, err := ListLabeledContainers(context.Background(), kindQuery)
				var unavailable *UnavailableError
				if !errors.As(err, &unavailable) {
					t.Fatalf("error = %v, want an *UnavailableError", err)
				}
				if unavailable.Reason != p.want || unavailable.Engine != shape.Name {
					t.Errorf("(Reason, Engine) = (%d, %q), want (%d, %q)", unavailable.Reason, unavailable.Engine, p.want, shape.Name)
				}
				if want := shape.Name + " ps"; unavailable.Label != want {
					t.Errorf("Label = %q, want %q", unavailable.Label, want)
				}
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					t.Error("errors.As(*exec.ExitError) is false: the cause chain is cut")
				}
				if got != nil {
					t.Errorf("an unavailable engine came with %v", got)
				}
			})
		}
	})
}

func TestListLabeledContainersWithoutTheEngineBinary(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		s := stubStrict(t) // nothing may run once the binary is absent
		s.missing = true
		_, err := ListLabeledContainers(context.Background(), kindQuery)
		var unavailable *UnavailableError
		if !errors.As(err, &unavailable) || unavailable.Reason != EngineNotFound || unavailable.Engine != shape.Name {
			t.Fatalf("error = %v, want an *UnavailableError of reason EngineNotFound for %s", err, shape.Name)
		}
		if len(s.calls) != 0 {
			t.Errorf("ran %q with no binary", callsOf(s))
		}
	})
}

func TestListLabeledContainersWithAnEndedContextCallsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for name, mk := range map[string]func() (context.Context, context.CancelFunc){
			"cancelled": func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx, cancel
			},
			"deadline passed": func() (context.Context, context.CancelFunc) {
				return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			},
		} {
			t.Run(name, func(t *testing.T) {
				ctx, cancel := mk()
				defer cancel()
				s := stubStrict(t)
				got, err := ListLabeledContainers(ctx, kindQuery)
				if err == nil || !errors.Is(err, ctx.Err()) {
					t.Fatalf("error = %v, want one that matches %v", err, ctx.Err())
				}
				if got != nil {
					t.Errorf("an ended context came with %v", got)
				}
				if len(s.calls) != 0 {
					t.Errorf("an ended context ran %q", callsOf(s))
				}
			})
		}
	})
}

// ctx kills the reads: both calls carry it, so a cancel stops the process (cliRunner uses
// exec.CommandContext when Ctx is set).
func TestListLabeledContainersHandsTheContextToBothReads(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		a := strings.Repeat("a1", 32)
		ctrs := []lblCtr{{id: a, name: "p-control-plane", state: "running", labels: kindLabels("p", "control-plane"), bindings: apiBinding("36331")}}
		s := stubStrict(t,
			reply{argv: lblPsArgv(nodeClusterLabel), out: lblPsOut(ctrs)},
			reply{argv: lblInspectArgv(a), out: lblInspectOut(shape, ctrs)},
		)
		ctx, cancel := context.WithCancel(context.Background())
		if _, err := ListLabeledContainers(ctx, kindQuery); err != nil {
			t.Fatal(err)
		}
		cancel()
		if len(s.calls) != 2 {
			t.Fatalf("%d calls, want 2", len(s.calls))
		}
		for _, c := range s.calls {
			if c.Ctx == nil {
				t.Fatalf("the call %q has no context: a cancel cannot stop it", c.Args)
			}
			if c.Ctx.Err() == nil {
				t.Errorf("the call %q does not see the cancellation of the caller's context", c.Args)
			}
		}
	})
}

// A cancel that arrives while the ps runs is seen before the inspect starts.
func TestListLabeledContainersChecksTheContextBetweenTheTwoCalls(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		a := strings.Repeat("a1", 32)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r := &cancelAfterPs{t: t, cancel: cancel, ps: a + "\n"}
		stub(t, &stubRunner{}) // restores the runner and the engine when the test ends
		runner = r
		useEngine(t, shape.Name)

		got, err := ListLabeledContainers(ctx, kindQuery)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want one that matches context.Canceled", err)
		}
		if got != nil || r.runs != 1 {
			t.Errorf("(result %v, %d runs), want nothing and only the ps", got, r.runs)
		}
	})
}

type cancelAfterPs struct {
	t      testing.TB
	cancel context.CancelFunc
	ps     string
	runs   int
}

func (r *cancelAfterPs) LookPath() error { return nil }
func (r *cancelAfterPs) Build(args ...string) *exec.Cmd {
	r.t.Errorf("the read handed %q to a terminal", args)
	return exec.Command("docker", args...)
}
func (r *cancelAfterPs) Run(dc dockerCmd) ([]byte, error) {
	r.runs++
	if r.runs > 1 {
		r.t.Errorf("a second call %q ran after the context ended", dc.Args)
		return nil, errUnexpectedArgv
	}
	r.cancel()
	return []byte(r.ps), nil
}

// Budget: the cost does not depend on the number of containers.
func TestListLabeledContainersCostsTwoCallsWhateverTheCount(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		var ctrs []lblCtr
		var ids []string
		for i := range 30 {
			id := fmt.Sprintf("%064x", i+1)
			ids = append(ids, id)
			ctrs = append(ctrs, lblCtr{id: id, name: fmt.Sprintf("c%d-control-plane", i), state: "running",
				labels: kindLabels(fmt.Sprintf("c%d", i), "control-plane"), bindings: apiBinding(fmt.Sprint(30000 + i))})
		}
		s := stubStrict(t,
			reply{argv: lblPsArgv(nodeClusterLabel), out: lblPsOut(ctrs)},
			reply{argv: lblInspectArgv(ids...), out: lblInspectOut(shape, ctrs)},
		)
		got, err := ListLabeledContainers(context.Background(), kindQuery)
		if err != nil || len(got) != 30 || len(s.calls) != 2 {
			t.Errorf("(%d nodes, %v, %d calls), want 30 nodes and 2 calls", len(got), err, len(s.calls))
		}
	})
}
