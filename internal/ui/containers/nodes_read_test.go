package containers

import (
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-86 (DEVDESK-973), PR A: :containers reads which containers are nodes of a local cluster.
//
// The cluster backend names a label key; the router builds a cluster.NodeRecognizer from it, with no
// I/O, and hands it to the view; the view asks the engine for that label as the ninth field of the
// `ps` it already runs (never a second call), and says `Node of cluster '<name>'` in the footer line
// of a selected node. This change reads and says; refusing or protecting is left to a later change.
//
// Contracts these tests fix (what the code must provide in internal/ui/containers):
//
//	func (m Model) WithClusterNodes(r cluster.NodeRecognizer) Model // New(cfg) has the zero recognizer
//	func fetchContainers(nodeKey string) tea.Cmd                    // "" asks today's eight fields
//	type ContainersListMsg struct { ...; LabelsRead bool }          // from docker.ContainerList.LabelsRead
//
//   - the list the view asks for is `docker.ListContainersWith(ctx, {All: true, NodeLabel: key})`: the
//     key is the one of the recognizer, copied in Update (Rule 110), so ONE `ps` per tick and per
//     ctrl+r, no `inspect`, no `--filter label=`;
//   - the footer line of a selected container the recognizer says is a node is `Node of cluster
//     '<name>'`, derived on every frame (no message, no timer), after the line of a scope and before the
//     line of a Compose project, and it yields to everything that comes before them in status();
//   - a container is a node only when the recognizer says so of its label value: never by its name, its
//     image or its network (D5); a view with no recognizer (the zero value, which is what a build with no
//     backend gives) recognizes nothing and asks the engine for nothing more;
//   - the name of the cluster is the container's own text: it goes through components.Printable and is
//     cut to 20 cells.
//
// The G10 guard also covers this package from now on (see internal/engineguard): no sentence of the
// view names the cluster tool. No test here calls t.Parallel (the engine, the seams and the registry are
// global).

// nodeKey is the label key the fake backend reads; the recognizer of the fake gives it back.
const nodeKey = clustertest.NodeLabel

func fakeRecognizer() cluster.NodeRecognizer { return cluster.RecognizerOf(clustertest.New()) }

// nodeCtr is a listed container with the value of the node label the engine printed for it.
func nodeCtr(id, name, state, label string) docker.Container {
	c := ctr(id, name, state, docker.StatusFacts{})
	c.NodeLabel = label
	return c
}

// nodeModel is the view with the recognizer of the fake backend, loaded with cs, every state filter on.
func nodeModel(t *testing.T, cs ...docker.Container) Model {
	t.Helper()
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	m := New(config.Default()).WithClusterNodes(fakeRecognizer())
	m = feed(t, m, tea.WindowSizeMsg{Width: 200, Height: 40})
	return allStates(t, feed(t, m, ContainersListMsg{Containers: cs, LabelsRead: true}))
}

// nodeFixtures: two nodes of dev, one of test, and a container that is not a node whose name and image
// look like one.
func nodeFixtures() []docker.Container {
	lookalike := nodeCtr("d4", "dev-control-plane2", "running", "")
	lookalike.Image = "kindest/node:v1.31.0"
	return []docker.Container{
		nodeCtr("a1", "dev-control-plane", "running", "dev"),
		nodeCtr("b2", "dev-worker", "exited", "dev"),
		nodeCtr("c3", "test-control-plane", "running", "test"),
		lookalike,
		nodeCtr("e5", "web", "running", ""),
	}
}

// ── The footer line (criterion 1) ───────────────────────────────────────────

func TestTheFooterSaysTheClusterOfASelectedNode(t *testing.T) {
	m := nodeModel(t, nodeFixtures()...)
	for name, want := range map[string]string{
		"dev-control-plane":  "Node of cluster 'dev'",
		"dev-worker":         "Node of cluster 'dev'", // stopped: still a node
		"test-control-plane": "Node of cluster 'test'",
	} {
		m := selectNamed(t, m, name)
		if got := footerLine(m, 200); !strings.Contains(got, want) {
			t.Errorf("cursor on %s: footer = %q, want it to say %q", name, got, want)
		}
		if got := m.status().Text; got != want {
			t.Errorf("cursor on %s: status().Text = %q, want exactly %q", name, got, want)
		}
	}
}

// It is a state, not a message: nothing is set on the footer, and the expiry of a message does not
// take it (Rule 128).
func TestTheNodeLineIsDerivedNotAMessage(t *testing.T) {
	// Straight from the list, with no key pressed since: the opening state shows the running containers
	// and the cursor is on the first row, dev-control-plane.
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	m := feed(t, New(config.Default()).WithClusterNodes(fakeRecognizer()), tea.WindowSizeMsg{Width: 200, Height: 40})
	m = feed(t, m, ContainersListMsg{Containers: nodeFixtures(), LabelsRead: true})

	if got := m.footer.Text(); got != "" {
		t.Errorf("a footer message %q was set: the line must be derived from the list, not posted", got)
	}
	if got := footerLine(m, 200); !strings.Contains(got, "Node of cluster 'dev'") {
		t.Fatalf("footer = %q, want the node line", got)
	}
	m = feed(t, m, sharedcomponents.ClearFooterMsg{ID: m.footer.ID()})
	if got := footerLine(m, 200); !strings.Contains(got, "Node of cluster 'dev'") {
		t.Errorf("after a footer message expired the footer = %q, the line went with it", got)
	}
}

// The line follows the cursor, from a node to a container that is not one.
func TestTheNodeLineFollowsTheCursor(t *testing.T) {
	m := selectNamed(t, nodeModel(t, nodeFixtures()...), "dev-control-plane")
	if !strings.Contains(footerLine(m, 200), "Node of cluster") {
		t.Fatal("setup: the node line is missing on a node")
	}
	m = selectNamed(t, m, "web")
	if got := footerLine(m, 200); strings.Contains(got, "Node of cluster") {
		t.Errorf("cursor on web: footer = %q, a container that is not a node says it is one", got)
	}
}

// A container is a node because the recognizer says so of its label: never by its name, its image or
// its position. The lookalike has a name and an image of a node and no label.
func TestAContainerWithoutTheLabelIsNeverANode(t *testing.T) {
	m := nodeModel(t, nodeFixtures()...)
	for _, name := range []string{"dev-control-plane2", "web"} {
		m := selectNamed(t, m, name)
		if got := m.status().Text; strings.Contains(got, "Node of cluster") {
			t.Errorf("cursor on %s: status().Text = %q, want no node line (no label, no node)", name, got)
		}
		if got := footerLine(m, 200); strings.Contains(got, "Node of cluster") {
			t.Errorf("cursor on %s: footer = %q, want no node line", name, got)
		}
	}
}

// A view with no recognizer (no backend linked, or a refused key) recognizes nothing, whatever the
// containers carry.
func TestAViewWithNoRecognizerRecognizesNothing(t *testing.T) {
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	for name, m := range map[string]Model{
		"New":                      New(config.Default()),
		"the zero recognizer":      New(config.Default()).WithClusterNodes(cluster.NodeRecognizer{}),
		"the recognizer of no one": New(config.Default()).WithClusterNodes(cluster.RecognizerOf(nil)),
	} {
		m = feed(t, m, tea.WindowSizeMsg{Width: 200, Height: 40})
		m = allStates(t, feed(t, m, ContainersListMsg{Containers: nodeFixtures(), LabelsRead: true}))
		m = selectNamed(t, m, "dev-control-plane")
		if got := footerLine(m, 200); strings.Contains(got, "Node of cluster") {
			t.Errorf("%s: footer = %q, a view with no recognizer says a container is a node", name, got)
		}
	}
}

// WithClusterNodes returns a model: the one it was called on is not changed (a Bubble Tea model is a
// value).
func TestWithClusterNodesDoesNotChangeTheModelItIsCalledOn(t *testing.T) {
	before := New(config.Default())
	_ = before.WithClusterNodes(fakeRecognizer())
	m := feed(t, before, tea.WindowSizeMsg{Width: 200, Height: 40})
	m = allStates(t, feed(t, m, ContainersListMsg{Containers: nodeFixtures()}))
	m = selectNamed(t, m, "dev-control-plane")
	if got := footerLine(m, 200); strings.Contains(got, "Node of cluster") {
		t.Errorf("footer = %q: WithClusterNodes changed the model it was called on", got)
	}
}

// The name is the container's own text: an escape sequence, a bidi mark and a control character are
// made drawable, and the name is cut to 20 cells whatever its length.
func TestAHostileClusterNameIsDrawnPrintable(t *testing.T) {
	for name, label := range map[string]string{
		"an escape sequence": "ev\x1b[31mil\x1b[0m",
		"a bidi mark":        "dev\u202eprod",
		"a line feed":        "dev\nprod",
		"300 bytes":          strings.Repeat("x", 300),
		"wide runes":         strings.Repeat("集", 40),
		"all of it":          "\x1b[31m\u202e" + strings.Repeat("y\n", 150),
	} {
		t.Run(name, func(t *testing.T) {
			m := selectNamed(t, nodeModel(t, nodeCtr("a1", "n1", "running", label)), "n1")

			text := m.status().Text

			const prefix = "Node of cluster '"
			if !strings.HasPrefix(text, prefix) || !strings.HasSuffix(text, "'") {
				t.Fatalf("status().Text = %q, want %sNAME'", text, prefix)
			}
			shown := strings.TrimSuffix(strings.TrimPrefix(text, prefix), "'")
			if strings.ContainsAny(text, "\x1b\u202e\n") || ansi.Strip(text) != text {
				t.Errorf("status().Text = %q still holds an escape sequence, a bidi mark or a line feed", text)
			}
			if w := ansi.StringWidth(shown); w > 20 || w == 0 {
				t.Errorf("the name is drawn %d cells wide (%q), want 1 to 20", w, shown)
			}
			if rendered := m.RenderFooter(200); strings.Contains(rendered, "\u202e") {
				t.Errorf("the rendered footer holds a bidi mark: %q", rendered)
			}
		})
	}
}

// An ordinary short name is drawn whole, with no ellipsis.
func TestAShortClusterNameIsDrawnWhole(t *testing.T) {
	m := selectNamed(t, nodeModel(t, nodeCtr("a1", "n1", "running", "dev-cluster-1")), "n1")
	if got := m.status().Text; got != "Node of cluster 'dev-cluster-1'" {
		t.Errorf("status().Text = %q, want the name whole", got)
	}
}

// ── The order of status() ───────────────────────────────────────────────────

// The line of a node comes after what is happening now (an action, a scope) and before the line of a
// Compose project; it never hides the load or the state of an engine that cannot be asked.
func TestTheNodeLineYieldsToAnActionInProgress(t *testing.T) {
	m := selectNamed(t, nodeModel(t, nodeFixtures()...), "dev-control-plane")
	if got := m.status().Text; got != "Node of cluster 'dev'" {
		t.Fatalf("setup: status().Text = %q, want the node line", got)
	}

	pruning := m
	pruning.pruning = true
	if got := pruning.status().Text; got != "Pruning containers…" {
		t.Errorf("while a prune runs status().Text = %q, want the prune line first", got)
	}

	scoped := m
	scoped.scope = &resourceScope{kind: scopeImage, label: "kindest/node"}
	if got := scoped.status().Text; !strings.HasPrefix(got, "Containers of kindest/node") {
		t.Errorf("inside a scope status().Text = %q, want the scope line first", got)
	}

	shell := m
	shell.shellDetecting = true
	if got := shell.status().Text; got != "Opening shell…" {
		t.Errorf("while a shell opens status().Text = %q, want that first", got)
	}
}

// A node that carries a Compose project too (an image can carry any label): the line of the node is
// the one said, the project line comes after it (order chosen here: the story fixes none).
func TestTheNodeLineComesBeforeTheProjectLine(t *testing.T) {
	both := nodeCtr("a1", "dev-control-plane", "running", "dev")
	both.Project = "shop"
	m := grouped(t, activityModel(t, 200, both, nodeCtr("b2", "web", "running", "")))
	m = m.WithClusterNodes(fakeRecognizer())
	m = selectNamed(t, m, "dev-control-plane")

	if got := m.status().Text; got != "Node of cluster 'dev'" {
		t.Errorf("status().Text = %q, want the node line before the project line", got)
	}
}

// ── The list the view asks for (the engine is the test binary answering as docker or podman) ──

// ninthField is the node label field in the form of each engine, written out in full.
func ninthField(shape engine.Shape, key string) string {
	if shape.Name == engine.Podman {
		return "\t{{json (index .Labels \"" + key + "\")}}"
	}
	return "\t{{json (.Label \"" + key + "\")}}"
}

func psAll(template string) []string { return []string{"ps", "--all", "--format", template} }

func nodeJSON(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// nodePSLine is a `ps` line of the nine fields as the engine prints it.
func nodePSLine(t *testing.T, id, name, state, project, label string) string {
	t.Helper()
	return strings.Join([]string{id, name, "kindest/node", state, "Up 2 hours", "2026-08-01 10:00:00 +0200 CEST", "", nodeJSON(t, project), nodeJSON(t, label)}, "\t") + "\n"
}

// psOnly installs the engine with ONE `ps` argv declared (and the `stats` the refresh also asks): any
// other argv, an `inspect` or a `--filter`, fails the test.
func psOnly(t *testing.T, shape engine.Shape, argv []string, reply fakecli.Reply) *fakecli.Fake {
	t.Helper()
	return fakecli.Install(t, fakecli.Scenario{
		{Tool: shape.Binary, Args: argv, Reply: reply},
		{Tool: shape.Binary, Args: []string{"stats"}, Prefix: true},
	}, shape.Binary)
}

// engineCalls are the argv the engine was started with, but the `stats` of the metrics.
func engineCalls(fake *fakecli.Fake) [][]string {
	var out [][]string
	for _, inv := range fake.Invocations() {
		if len(inv.Args) > 0 && inv.Args[0] == "stats" {
			continue
		}
		out = append(out, inv.Args)
	}
	return out
}

// refreshes are the two things that read the list again: a tick of the refresh chain and ctrl+r.
var refreshes = map[string]func(t *testing.T, m Model) tea.Cmd{
	"a tick": func(t *testing.T, m Model) tea.Cmd {
		_, cmd := step(t, m, RefreshTickMsg{})
		return cmd
	},
	"ctrl+r": func(t *testing.T, m Model) tea.Cmd {
		_, cmd := step(t, m, testutil.Key("ctrl+r"))
		return cmd
	},
}

func TestTheListAsksTheNodeLabelOfTheRecognizer(t *testing.T) {
	for trigger, refresh := range refreshes {
		forEachEngine(t, func(t *testing.T, shape engine.Shape) {
			t.Run(trigger, func(t *testing.T) {
				testutil.FastTimers(t, &refreshInterval)
				argv := psAll(shape.Templates.PS + ninthField(shape, nodeKey))
				fake := psOnly(t, shape, argv, fakecli.Reply{
					Stdout: nodePSLine(t, "a100000000000000", "dev-control-plane", "running", "", "dev") +
						nodePSLine(t, "e500000000000000", "web", "running", "shop", ""),
				})
				m := New(config.Default()).WithClusterNodes(fakeRecognizer())
				m = feed(t, m, tea.WindowSizeMsg{Width: 200, Height: 40})

				msgs := testutil.Msgs(refresh(t, m))

				if journal, want := engineCalls(fake), [][]string{argv}; len(journal) != 1 || strings.Join(journal[0], "\x00") != strings.Join(want[0], "\x00") {
					t.Errorf("engine calls = %q, want exactly the one ps %q", journal, argv)
				}
				var list ContainersListMsg
				found := false
				for _, msg := range msgs {
					if l, ok := msg.(ContainersListMsg); ok {
						list, found = l, true
					}
				}
				if !found {
					t.Fatalf("no ContainersListMsg among %v", msgTypes(msgs))
				}
				if list.Err != nil || !list.LabelsRead || len(list.Containers) != 2 {
					t.Fatalf("list = %+v, want two containers and LabelsRead", list)
				}
				// End to end: what the list says reaches the footer.
				m = allStates(t, feed(t, m, list))
				if got := footerLine(selectNamed(t, m, "dev-control-plane"), 200); !strings.Contains(got, "Node of cluster 'dev'") {
					t.Errorf("after the list the footer = %q, want the node line", got)
				}
				if got := footerLine(selectNamed(t, m, "web"), 200); strings.Contains(got, "Node of cluster") {
					t.Errorf("web: footer = %q, want no node line", got)
				}
			})
		})
	}
}

// Recognizing nodes adds NO engine call: one ps per refresh, no inspect, no filter on a label.
func TestRecognizingNodesAddsNoEngineCall(t *testing.T) {
	for trigger, refresh := range refreshes {
		forEachEngine(t, func(t *testing.T, shape engine.Shape) {
			t.Run(trigger, func(t *testing.T) {
				testutil.FastTimers(t, &refreshInterval)
				argv := psAll(shape.Templates.PS + ninthField(shape, nodeKey))
				fake := psOnly(t, shape, argv, fakecli.Reply{Stdout: nodePSLine(t, "a100000000000000", "dev-control-plane", "running", "", "dev")})
				m := feed(t, New(config.Default()).WithClusterNodes(fakeRecognizer()), tea.WindowSizeMsg{Width: 200, Height: 40})

				testutil.Msgs(refresh(t, m))
				testutil.Msgs(refresh(t, m)) // and the next one

				calls := engineCalls(fake)
				if len(calls) != 2 {
					t.Fatalf("two refreshes ran %d engine calls %q, want one ps each", len(calls), calls)
				}
				for _, call := range calls {
					if call[0] != "ps" {
						t.Errorf("an engine call other than ps: %q", call)
					}
					for _, word := range call {
						if word == "inspect" || strings.HasPrefix(word, "--filter") || strings.HasPrefix(word, "label=") {
							t.Errorf("the list was read with %q in %q: the node label is a field of the ps", word, call)
						}
					}
				}
			})
		})
	}
}

// No recognizer, no field: the argv is today's, whatever the engine.
func TestAViewWithNoRecognizerAsksTodaysArgv(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for name, m := range map[string]Model{
			"New":                 New(config.Default()),
			"the zero recognizer": New(config.Default()).WithClusterNodes(cluster.NodeRecognizer{}),
		} {
			t.Run(name, func(t *testing.T) {
				testutil.FastTimers(t, &refreshInterval)
				argv := psAll(shape.Templates.PS)
				fake := psOnly(t, shape, argv, fakecli.Reply{})
				m = feed(t, m, tea.WindowSizeMsg{Width: 200, Height: 40})

				testutil.Msgs(refreshes["ctrl+r"](t, m))

				if calls := engineCalls(fake); len(calls) != 1 || strings.Join(calls[0], "\x00") != strings.Join(argv, "\x00") {
					t.Errorf("engine calls = %q, want exactly today's %q", calls, argv)
				}
			})
		}
	})
}

// The message that carries the list says whether the labels were read: true when the engine answered
// the nine fields, false after the fallback to seven.
func TestTheListMessageCarriesWhetherTheLabelsWereRead(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		t.Run("read", func(t *testing.T) {
			argv := psAll(shape.Templates.PS + ninthField(shape, nodeKey))
			fakecli.Install(t, fakecli.Scenario{{Tool: shape.Binary, Args: argv, Reply: fakecli.Reply{Stdout: nodePSLine(t, "a100000000000000", "n1", "running", "", "dev")}}}, shape.Binary)

			list, ok := fetchContainers(nodeKey)().(ContainersListMsg)

			if !ok || list.Err != nil || !list.LabelsRead || len(list.Containers) != 1 || list.Containers[0].NodeLabel != "dev" {
				t.Errorf("fetchContainers(%q)() = %+v, want one container labeled dev and LabelsRead", nodeKey, list)
			}
		})
		t.Run("refused, then read without the field", func(t *testing.T) {
			refusal := 1
			if shape.Name == engine.Podman {
				refusal = 125
			}
			nine := psAll(shape.Templates.PS + ninthField(shape, nodeKey))
			seven := psAll("{{.ID}}\t{{.Names}}\t{{.Image}}\t{{.State}}\t{{.Status}}\t{{.CreatedAt}}\t{{.Ports}}")
			fakecli.Install(t, fakecli.Scenario{
				// HAND-WRITTEN, NOT RECORDED: a Go template's own words.
				{Tool: shape.Binary, Args: nine, Reply: fakecli.Reply{Stderr: "Error: template: :1:140: executing \"\" at <.Label>: can't evaluate field Label\n", Exit: refusal}},
				{Tool: shape.Binary, Args: seven, Reply: fakecli.Reply{Stdout: "a100000000000000\tn1\tkindest/node\trunning\tUp 2 hours\t2026-08-01 10:00:00 +0200 CEST\t\n"}},
			}, shape.Binary)

			list, ok := fetchContainers(nodeKey)().(ContainersListMsg)

			if !ok || list.Err != nil || list.LabelsRead || len(list.Containers) != 1 {
				t.Fatalf("fetchContainers(%q)() = %+v, want the one container and LabelsRead false", nodeKey, list)
			}
			if list.Containers[0].NodeLabel != "" {
				t.Errorf("NodeLabel = %q after the fallback, want none", list.Containers[0].NodeLabel)
			}
			// A list whose labels were not read recognizes nothing: the view does not guess.
			m := selectNamed(t, allStates(t, feed(t, New(config.Default()).WithClusterNodes(fakeRecognizer()), tea.WindowSizeMsg{Width: 200, Height: 40}, list)), "n1")
			if got := footerLine(m, 200); strings.Contains(got, "Node of cluster") {
				t.Errorf("footer = %q after a list read without the labels, want no node line", got)
			}
		})
	})
}
