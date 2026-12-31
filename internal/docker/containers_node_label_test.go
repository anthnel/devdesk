package docker

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-86 (DEVDESK-973), PR A, step 2: the container list can carry a ninth field, the value of ONE
// label whose key the caller names (the cluster backend's, through the router and the view), so the
// Containers view can tell the nodes of a local cluster. Same technique as the Compose project of
// OC-51: one more tab-separated field at the END of the `ps` DevDesk already runs, written through
// the engines' `json` function, never an `inspect` or a `--filter label=` per refresh.
//
// Contracts these tests fix (what the code must provide in internal/docker):
//
//	type Container struct { ...; NodeLabel string } // the value of the asked label, "" for none; bounded like Project
//	type ListOptions struct { All bool; NodeLabel string } // NodeLabel "" asks for today's eight fields
//	type ContainerList struct {
//		Containers []Container
//		LabelsRead bool // true when the list was read with the field asked, false after the fallback
//	}
//	func ListContainersWith(ctx context.Context, o ListOptions) (ContainerList, error)
//
//   - ListContainersContext(ctx, all) is ListContainersWith(ctx, ListOptions{All: all}).Containers:
//     the argv of a list asked with no label is the one of today, byte for byte;
//   - a key engine.ValidLabelKey refuses is ErrInvalidLabelKey and NOTHING is started;
//   - the argv with a key is `ps [--all] --format <engine.Templates.PSWithNodeLabel(key)>`, ONE call;
//   - an engine that refuses the ninth field (the text of a refusal is not recorded: the tests use a
//     hand-written one) is asked once more with the seven-field base template: the rows
//     come back with no project and no node label, no error, LabelsRead == false; an engine that
//     cannot be asked at all, and a context that is done, are not asked twice (as OC-51);
//   - the ninth field is parsed like the project: a JSON string, a raw field over 4 KiB is none, a
//     value is cut to 256 bytes without splitting a rune, anything else is "" and the row stays.
//
// With no label asked, the fallback that drops the project says LabelsRead == false too
// (DEVDESK-1097). No test here calls t.Parallel (the runner and the engine are global).

const nodeLabelTestKey = "devdesk.test/cluster"

// nodeFieldOf is the ninth field, the same on both engines, written out in full: the test does
// not call PSWithNodeLabel to know what the argv must be.
func nodeFieldOf(_ engine.Shape, key string) string {
	return "\t{{json (.Label \"" + key + "\")}}"
}

// ninePS is the template of the nine fields: today's PS, then the node label.
func ninePS(shape engine.Shape, key string) string {
	return shape.Templates.PS + nodeFieldOf(shape, key)
}

// todaysPS is the template of a list asked with no label, byte for byte (OC-51).
var todaysPS = map[string]string{
	engine.Docker: legacyPSTemplate + "\t{{json (.Label \"com.docker.compose.project\")}}",
	engine.Podman: legacyPSTemplate + "\t{{json (.Label \"com.docker.compose.project\")}}",
}

// refusedNodeFieldText is a refusal by a template that names a field the report has not, with the
// exit code of each engine. HAND-WRITTEN, NOT RECORDED: a Go template's own words, like OC-51's.
const refusedNodeFieldText = "Error: template: :1:140: executing \"\" at <.Label>: can't evaluate field Label in type containers.ListContainer\n"

// psLine9 is a line of the nine fields, the project and the node label as the engine prints them.
func psLine9(id, name, state, ports, project, node string) string {
	return strings.Join([]string{id, name, "img:1", state, "Up 2 hours", "2026-08-01 10:00:00 +0200 CEST", ports, project, node}, "\t") + "\n"
}

func jsonOf(t *testing.T, value string) string {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("json.Marshal(%q): %v", value, err)
	}
	return string(b)
}

func nodeLabels(cs []Container) map[string]string {
	out := map[string]string{}
	for _, c := range cs {
		out[c.Name] = c.NodeLabel
	}
	return out
}

func listWith(t *testing.T, all bool, key string) (ContainerList, error) {
	t.Helper()
	return ListContainersWith(context.Background(), ListOptions{All: all, NodeLabel: key})
}

// ── The key, the argv and the one call ──────────────────────────────────────

// ONE `ps`, with the nine-field template of the engine, and the label of every row read from it.
func TestListContainersWithAsksTheNinthFieldOnce(t *testing.T) {
	for _, all := range []bool{true, false} {
		forEachEngine(t, func(t *testing.T, shape engine.Shape) {
			argv := psArgv(shape, ninePS(shape, nodeLabelTestKey), all)
			fake := fakecli.Install(t, fakecli.Scenario{
				{Tool: shape.Binary, Args: argv, Reply: fakecli.Reply{Stdout: psLine9("aaa111", "dev-control-plane", "running", "127.0.0.1:41234->6443/tcp", jsonOf(t, ""), jsonOf(t, "dev")) +
					psLine9("bbb222", "web", "running", "0.0.0.0:80->80/tcp", jsonOf(t, "shop"), jsonOf(t, ""))}},
			}, shape.Binary)
			useRealRunner(t)

			got, err := listWith(t, all, nodeLabelTestKey)

			if err != nil {
				t.Fatalf("ListContainersWith(all=%v) error = %v", all, err)
			}
			if !got.LabelsRead {
				t.Errorf("LabelsRead = false after a list read with the field asked")
			}
			if want := map[string]string{"dev-control-plane": "dev", "web": ""}; !mapsEqual(nodeLabels(got.Containers), want) {
				t.Errorf("NodeLabel of each row = %q, want %q", nodeLabels(got.Containers), want)
			}
			if p := projects(got.Containers); !mapsEqual(p, map[string]string{"dev-control-plane": "", "web": "shop"}) {
				t.Errorf("Project of each row = %q: the ninth field must not disturb the eighth", p)
			}
			if journal := invocations(fake); !slices.EqualFunc(journal, [][]string{argv}, slices.Equal) {
				t.Errorf("journal = %q, want exactly %q: one ps, no inspect, no --filter", journal, [][]string{argv})
			}
		})
	}
}

// The fields before the ninth are what they were: the new field is split off, never glued onto the
// ports or the project.
func TestTheNinthFieldDoesNotDisturbTheFieldsBeforeIt(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{
			argv: psArgv(shape, ninePS(shape, nodeLabelTestKey), true),
			out:  psLine9("aaa111", "web", "running", "0.0.0.0:80->80/tcp, :::80->80/tcp", jsonOf(t, "shop"), jsonOf(t, "dev")),
		})

		got, err := listWith(t, true, nodeLabelTestKey)

		if err != nil || len(got.Containers) != 1 {
			t.Fatalf("ListContainersWith() = %+v, %v, want one container", got, err)
		}
		c := got.Containers[0]
		if c.NodeLabel != "dev" || c.Project != "shop" {
			t.Errorf("NodeLabel = %q, Project = %q, want dev and shop", c.NodeLabel, c.Project)
		}
		if want := ParseContainerPorts("0.0.0.0:80->80/tcp, :::80->80/tcp"); !slices.Equal(c.Ports, want) {
			t.Errorf("Ports = %+v, want %+v (neither label may leak into them)", c.Ports, want)
		}
		if c.CreatedAt != "2026-08-01 10:00:00 +0200 CEST" || c.Status != "Up 2 hours" {
			t.Errorf("the fields before the ports moved: CreatedAt = %q, Status = %q", c.CreatedAt, c.Status)
		}
	})
}

// No label asked: the argv is the one of today, written out in full, for both calls of a listing.
func TestListContainersWithoutANodeLabelKeepsTodaysArgv(t *testing.T) {
	for _, all := range []bool{true, false} {
		forEachEngine(t, func(t *testing.T, shape engine.Shape) {
			argv := psArgv(shape, todaysPS[shape.Name], all)
			fake := fakecli.Install(t, fakecli.Scenario{
				{Tool: shape.Binary, Args: argv, Reply: fakecli.Reply{Stdout: psLine("aaa111", "web", "running", "", jsonOf(t, "shop"))}},
			}, shape.Binary)
			useRealRunner(t)

			got, err := listWith(t, all, "")

			if err != nil || len(got.Containers) != 1 || got.Containers[0].Project != "shop" || got.Containers[0].NodeLabel != "" {
				t.Fatalf("ListContainersWith(all=%v, no label) = %+v, %v, want the one container of project shop with no node label", all, got, err)
			}
			if journal := invocations(fake); !slices.EqualFunc(journal, [][]string{argv}, slices.Equal) {
				t.Errorf("journal = %q, want exactly today's argv %q", journal, [][]string{argv})
			}
		})
	}
}

// ListContainersContext is the list with no label: the same rows from the same call.
func TestListContainersContextIsTheListWithNoLabel(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		out := psLine("aaa111", "web", "running", "0.0.0.0:80->80/tcp", jsonOf(t, "shop")) + psLine("bbb222", "db", "exited", "", jsonOf(t, ""))
		argv := psArgv(shape, todaysPS[shape.Name], true)
		stubStrict(t, reply{argv: argv, out: out}) // the same argv answers both calls

		with, err1 := ListContainersWith(context.Background(), ListOptions{All: true})
		plain, err2 := ListContainersContext(context.Background(), true)

		if err1 != nil || err2 != nil {
			t.Fatalf("errors = %v, %v", err1, err2)
		}
		if !slices.EqualFunc(with.Containers, plain, func(a, b Container) bool { return a.ID == b.ID && a.Name == b.Name && a.Project == b.Project }) || len(plain) != 2 {
			t.Errorf("ListContainersWith(no label) = %+v, ListContainersContext = %+v, want the same rows", with.Containers, plain)
		}
	})
}

// A key the engine rule refuses runs NOTHING: not even the listing without the label.
func TestAnInvalidNodeLabelKeyRunsNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, key := range []string{"-x", "-a", "a=b", "a b", "a\nb", `a"b`, `a}}{{`, `a\b`, "x/", "/x", ".x", strings.Repeat("a", 254), "é"} {
			t.Run(strings.ReplaceAll(key[:min(len(key), 12)], "\n", "~"), func(t *testing.T) {
				s := stubStrict(t) // no argv declared: nothing may run
				for _, all := range []bool{true, false} {
					got, err := listWith(t, all, key)
					if !errors.Is(err, ErrInvalidLabelKey) {
						t.Fatalf("ListContainersWith(all=%v, key %.20q) error = %v, want ErrInvalidLabelKey", all, key, err)
					}
					if len(got.Containers) != 0 || got.LabelsRead {
						t.Errorf("a refused key returned %+v", got)
					}
				}
				if len(s.calls) != 0 {
					t.Errorf("a refused key ran %q", callsOf(s))
				}
			})
		}
	})
}

// docker.validLabelKey and engine.ValidLabelKey are one rule: the table of the labeled read gives
// the same verdict through both.
func TestTheLabeledReadAndTheTemplateShareOneKeyRule(t *testing.T) {
	for _, key := range []string{
		nodeLabelTestKey, "a", "com.docker.compose.project", "example.com/key_1.x-y", "9a", strings.Repeat("a", 253),
		"", "-x", "a=b", "a b", "a\nb", "x/", "/x", ".x", strings.Repeat("a", 254), `a"b`, `a}}{{`, `a\b`, "é",
	} {
		if got, want := validLabelKey(key), engine.ValidLabelKey(key); got != want {
			t.Errorf("validLabelKey(%.30q) = %v but engine.ValidLabelKey = %v: two rules", key, got, want)
		}
	}
}

// ── The fallback ────────────────────────────────────────────────────────────

// The project is a label too: losing it with no node label asked is not "no project".
func TestTheFallbackWithNoNodeLabelSaysTheLabelsWereNotRead(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fakecli.Install(t, fakecli.Scenario{
			{Tool: shape.Binary, Args: psArgv(shape, shape.Templates.PS, false), Reply: fakecli.Reply{Stderr: refusedNodeFieldText, Exit: refusedExit(shape)}},
			{Tool: shape.Binary, Args: psArgv(shape, legacyPSTemplate, false), Reply: fakecli.Reply{
				Stdout: "bbb222\tdb\tpostgres\trunning\tUp 2 hours\t2026-07-31 09:00:00 +0200 CEST\t\n"}},
		}, shape.Binary)
		useRealRunner(t)

		got, err := listWith(t, false, "")

		if err != nil || len(got.Containers) != 1 {
			t.Fatalf("ListContainersWith = %+v, %v, want the one container of the second call", got, err)
		}
		if got.LabelsRead {
			t.Error("LabelsRead = true after the fallback dropped the project")
		}
	})
}

// NOT MEASURED: an engine that refuses the ninth field fails the whole `ps`, which would empty the
// view. Ask once more with the seven fields: the containers are listed, with neither label, and the
// list says the labels were not read. The nine fields are NOT retried as eight.
func TestARefusedNodeFieldFallsBackToTheBaseTemplateOnce(t *testing.T) {
	for _, all := range []bool{true, false} {
		forEachEngine(t, func(t *testing.T, shape engine.Shape) {
			first := psArgv(shape, ninePS(shape, nodeLabelTestKey), all)
			second := psArgv(shape, legacyPSTemplate, all)
			fake := fakecli.Install(t, fakecli.Scenario{
				{Tool: shape.Binary, Args: first, Reply: fakecli.Reply{Stderr: refusedNodeFieldText, Exit: refusedExit(shape)}},
				{Tool: shape.Binary, Args: second, Reply: fakecli.Reply{
					Stdout: "aaa111\tdev-control-plane\tkindest\trunning\tUp 2 hours\t2026-08-01 10:00:00 +0200 CEST\t127.0.0.1:41234->6443/tcp\n" +
						"bbb222\tdb\tpostgres\texited\tExited (0) 5 minutes ago\t2026-07-31 09:00:00 +0200 CEST\t\n"}},
			}, shape.Binary)
			useRealRunner(t)

			got, err := listWith(t, all, nodeLabelTestKey)

			if err != nil {
				t.Fatalf("ListContainersWith(all=%v) error = %v, want the list from the second call", all, err)
			}
			if got.LabelsRead {
				t.Error("LabelsRead = true after the fallback: the view would believe it can tell the nodes")
			}
			if len(got.Containers) != 2 {
				t.Fatalf("%d containers, want the 2 of the second call", len(got.Containers))
			}
			for _, c := range got.Containers {
				if c.NodeLabel != "" || c.Project != "" {
					t.Errorf("%s: NodeLabel = %q, Project = %q, want neither after the fallback", c.Name, c.NodeLabel, c.Project)
				}
			}
			if journal, want := invocations(fake), [][]string{first, second}; !slices.EqualFunc(journal, want, slices.Equal) {
				t.Errorf("journal = %q, want %q (the refused nine fields, then the seven: never eight)", journal, want)
			}
		})
	}
}

// An engine that cannot be asked is not asked twice.
func TestAnUnavailableEngineIsNotAskedTwiceForTheNodeLabel(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, answer := range readAnswers[shape.Name] {
			t.Run(answer.name, func(t *testing.T) {
				argv := psArgv(shape, ninePS(shape, nodeLabelTestKey), true)
				fake := fakecli.Install(t, fakecli.Scenario{
					{Tool: shape.Binary, Args: argv, Reply: fakecli.Reply{Stderr: answer.stderr, Exit: refusedExit(shape)}},
				}, shape.Binary)
				useRealRunner(t)

				got, err := listWith(t, true, nodeLabelTestKey)

				var unavailable *UnavailableError
				if !errors.As(err, &unavailable) || unavailable.Reason != answer.want {
					t.Errorf("ListContainersWith() = %v, want an *UnavailableError of reason %d", err, answer.want)
				}
				if len(got.Containers) != 0 {
					t.Errorf("a failed list returned %d containers", len(got.Containers))
				}
				if n := len(fake.Invocations()); n != 1 {
					t.Errorf("the engine was started %d times, want 1: %q", n, invocations(fake))
				}
			})
		}
	})
}

// A context that is done is not a refusal of the template: one call, no second ps.
func TestAContextThatIsDoneIsNotAskedTwiceForTheNodeLabel(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		base := stub(t, &stubRunner{})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r := &cancellingRunner{dockerRunner: base, cancel: cancel}
		runner = r

		if _, err := ListContainersWith(ctx, ListOptions{All: true, NodeLabel: nodeLabelTestKey}); err == nil {
			t.Error("ListContainersWith() with a context that ended returned no error")
		}
		if want := [][]string{psArgv(shape, ninePS(shape, nodeLabelTestKey), true)}; !slices.EqualFunc(r.calls, want, slices.Equal) {
			t.Errorf("calls = %q, want only %q", r.calls, want)
		}
	})
}

// Both calls failing is the failure of the list, with the label of `ps`, and two calls.
func TestAFailureOfBothCallsIsTheFailureOfTheList(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		first := psArgv(shape, ninePS(shape, nodeLabelTestKey), true)
		second := psArgv(shape, legacyPSTemplate, true)
		fake := fakecli.Install(t, fakecli.Scenario{
			{Tool: shape.Binary, Args: first, Reply: fakecli.Reply{Stderr: refusedNodeFieldText, Exit: refusedExit(shape)}},
			{Tool: shape.Binary, Args: second, Reply: fakecli.Reply{Stderr: "Error: the plumbing exploded\n", Exit: refusedExit(shape)}},
		}, shape.Binary)
		useRealRunner(t)

		got, err := listWith(t, true, nodeLabelTestKey)

		if err == nil || len(got.Containers) != 0 {
			t.Fatalf("ListContainersWith() = %+v, %v, want an error and no container", got, err)
		}
		if !strings.HasPrefix(err.Error(), shape.Name+" ps failed") {
			t.Errorf("Error() = %q, want it to name %s ps", err, shape.Name)
		}
		if n := len(fake.Invocations()); n != 2 {
			t.Errorf("the engine was started %d times, want 2", n)
		}
	})
}

// ── What the ninth field holds ──────────────────────────────────────────────

func TestTheNodeLabelIsReadFromTheNinthField(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{
			argv: psArgv(shape, ninePS(shape, nodeLabelTestKey), true),
			out: psLine9("aaa111", "labeled", "running", "", jsonOf(t, ""), jsonOf(t, "dev")) +
				psLine9("bbb222", "empty", "running", "", jsonOf(t, ""), jsonOf(t, "")) + // the label is there, empty
				psLine9("ccc333", "novalue", "running", "", jsonOf(t, ""), "<no value>") + // what an absent key can print: not JSON
				psLine9("ddd444", "null", "running", "", jsonOf(t, ""), "null") + // JSON, but not a string
				psLine9("eee555", "accent", "running", "", jsonOf(t, ""), jsonOf(t, "clúster-é")) +
				psLine9("fff666", "raw", "running", "", jsonOf(t, ""), "dev") + // not quoted: never trusted as text
				psLine9("111777", "number", "running", "", jsonOf(t, ""), "42") +
				psLine9("222888", "object", "running", "", jsonOf(t, ""), `{"a":1}`) +
				psLine9("333999", "cut", "running", "", jsonOf(t, ""), `"unterminated`),
		})

		got, err := listWith(t, true, nodeLabelTestKey)

		if err != nil || len(got.Containers) != 9 {
			t.Fatalf("ListContainersWith() = %d rows, %v, want the 9 rows kept", len(got.Containers), err)
		}
		want := map[string]string{
			"labeled": "dev", "empty": "", "novalue": "", "null": "", "accent": "clúster-é",
			"raw": "", "number": "", "object": "", "cut": "",
		}
		if m := nodeLabels(got.Containers); !mapsEqual(m, want) {
			t.Errorf("NodeLabel of each row = %q, want %q", m, want)
		}
	})
}

// A line with more fields than the template has is not forgiven: the ninth field would hold the
// rest of the line, which is not a JSON string, so there is no label (fail closed), and the row stays.
func TestAnExtraFieldAfterTheNinthIsNoNodeLabel(t *testing.T) {
	line := psLine9("aaa111", "web", "running", "", jsonOf(t, "shop"), jsonOf(t, "dev"))
	line = strings.TrimSuffix(line, "\n") + "\textra\n"
	got := parseContainers([]byte(line))
	if len(got) != 1 {
		t.Fatalf("%d rows parsed, want the one", len(got))
	}
	if got[0].NodeLabel != "" {
		t.Errorf("NodeLabel = %q, want none for a line that has a tenth field", got[0].NodeLabel)
	}
	if got[0].Project != "shop" {
		t.Errorf("Project = %q, want shop (the eighth field is not touched)", got[0].Project)
	}
}

// The value is the container's, and a label can hold anything. Through `json` a tab or a newline in
// it is escaped, so it cannot add a field or a row: one container comes out, with the value intact
// (the view is what makes it printable); an escape sequence and a bidi mark are kept as data.
func TestAHostileNodeLabelNeitherShiftsNorForgesARow(t *testing.T) {
	hostile := "a\tb\nforged\tevil\timg\trunning\x1b[31m\u202e"
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{
			argv: psArgv(shape, ninePS(shape, nodeLabelTestKey), true),
			out:  psLine9("aaa111", "web", "running", "0.0.0.0:80->80/tcp", jsonOf(t, "shop"), jsonOf(t, hostile)),
		})

		got, err := listWith(t, true, nodeLabelTestKey)

		if err != nil || len(got.Containers) != 1 {
			t.Fatalf("ListContainersWith() = %d rows, %v, want exactly the one row", len(got.Containers), err)
		}
		c := got.Containers[0]
		if c.NodeLabel != hostile {
			t.Errorf("NodeLabel = %q, want the value as the container carries it, %q", c.NodeLabel, hostile)
		}
		if c.Name != "web" || c.Project != "shop" || len(c.Ports) != 1 {
			t.Errorf("the row is %+v, want web, project shop, with its one port", c)
		}
	})
}

// Bounds, like the project: a raw field over 4 KiB is no label, a decoded value is cut to 256 bytes
// without splitting a rune.
func nodeLabelOf(t *testing.T, value string) string {
	t.Helper()
	got := parseContainers([]byte(psLine9("aaa111", "web", "running", "", jsonOf(t, ""), jsonOf(t, value))))
	if len(got) != 1 {
		t.Fatalf("%d rows parsed, want the one", len(got))
	}
	return got[0].NodeLabel
}

func TestTheNodeLabelIsBoundedLikeTheProject(t *testing.T) {
	if got := nodeLabelOf(t, strings.Repeat("a", 1<<20)); got != "" {
		t.Errorf("a 1 MiB label gave a value of %d bytes, want none", len(got))
	}
	if got := nodeLabelOf(t, strings.Repeat("a", 4100)); got != "" {
		t.Errorf("a label whose field passes 4 KiB gave a value of %d bytes, want none", len(got))
	}
	if got := nodeLabelOf(t, strings.Repeat("a", 3000)); len(got) != 256 {
		t.Errorf("a 3000-byte label gave %d bytes, want it cut to 256", len(got))
	}
	exact := strings.Repeat("a", 256)
	if got := nodeLabelOf(t, exact); got != exact {
		t.Errorf("a label of exactly 256 bytes came back as %d bytes, want it whole", len(got))
	}
	if got := nodeLabelOf(t, exact+"b"); got != exact {
		t.Errorf("a label of 257 bytes came back as %d bytes, want it cut to 256", len(got))
	}
	// 300 bytes of 3-byte runes: the cut falls inside a rune (256 is not a multiple of 3).
	got := nodeLabelOf(t, strings.Repeat("€", 100))
	if !utf8.ValidString(got) || strings.ContainsRune(got, utf8.RuneError) {
		t.Errorf("the cut label is not valid UTF-8: %q", got)
	}
	if want := strings.Repeat("€", 85); got != want {
		t.Errorf("cut label = %d bytes, want 85 whole runes (255 bytes)", len(got))
	}
}

// ── Older outputs ───────────────────────────────────────────────────────────

// An output of four, seven or eight fields (an older engine, the recorded fixtures) still parses,
// with no node label, whatever was asked.
func TestASevenOrEightFieldOutputHasNoNodeLabel(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{
			argv: psArgv(shape, ninePS(shape, nodeLabelTestKey), true),
			out: "aaa111\tweb\tnginx\trunning\tUp 2 hours\t2026-08-01 10:00:00 +0200 CEST\t0.0.0.0:80->80/tcp\n" + // seven fields
				psLine("bbb222", "db", "running", "", jsonOf(t, "shop")) + // eight
				"ccc333\tapi\tgolang\trunning\n", // four
		})

		got, err := listWith(t, true, nodeLabelTestKey)

		if err != nil || len(got.Containers) != 3 {
			t.Fatalf("ListContainersWith() = %d rows, %v, want the 3 rows", len(got.Containers), err)
		}
		for _, c := range got.Containers {
			if c.NodeLabel != "" {
				t.Errorf("%s: NodeLabel = %q, want none from an output without the field", c.Name, c.NodeLabel)
			}
		}
		if got.Containers[1].Project != "shop" {
			t.Errorf("db: Project = %q, want shop (the eight-field line still has its project)", got.Containers[1].Project)
		}
	})
}

// The recorded `ps-health` fixtures hold eight-field `ps` outputs. They parse with no node label.
func TestTheRecordedPSOutputsHaveNoNodeLabel(t *testing.T) {
	all, err := enginefixture.Load("containers")
	if err != nil {
		t.Fatalf("loading the recorded fixtures: %v", err)
	}
	seen := 0
	for _, f := range all {
		if f.Scenario != "ps-health" {
			continue
		}
		seen++
		got := parseContainers(f.Exchange.Stdout)
		if len(got) != 2 {
			t.Errorf("%s: %d rows parsed, want the 2 recorded", f.Name, len(got))
		}
		for _, c := range got {
			if c.NodeLabel != "" {
				t.Errorf("%s: %s has NodeLabel %q, the fixture has no such field", f.Name, c.Name, c.NodeLabel)
			}
		}
	}
	if seen != 4 {
		t.Fatalf("%d ps-health fixtures, want the 4 recorded", seen)
	}
}

// A label value is data, never a command: nothing a list reads reaches an argv.
func TestANodeLabelValueIsNeverPartOfAnArgv(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		const value = "--privileged-canary"
		argv := psArgv(shape, ninePS(shape, nodeLabelTestKey), true)
		fake := fakecli.Install(t, fakecli.Scenario{
			{Tool: shape.Binary, Args: argv, Reply: fakecli.Reply{Stdout: psLine9("aaa111", "web", "running", "", jsonOf(t, ""), jsonOf(t, value))}},
		}, shape.Binary)
		useRealRunner(t)

		if _, err := listWith(t, true, nodeLabelTestKey); err != nil {
			t.Fatalf("ListContainersWith() error = %v", err)
		}
		for _, call := range fake.Invocations() {
			for _, word := range call.Args {
				if strings.Contains(word, value) {
					t.Errorf("the label value reached an argv: %q", call.Args)
				}
			}
		}
	})
}
