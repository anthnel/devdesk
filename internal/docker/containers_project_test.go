package docker

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-51 (DEVDESK-866): the Project column of Containers. The Compose project of a container is the
// value of its label `com.docker.compose.project` (measured on both Compose providers under Podman,
// docs/measurements/2026-11-27-compose-providers.md), read out of the one `ps` DevDesk already runs:
// one more tab-separated field at the END of the template, never an `inspect` per container.
//
// Contracts these tests fix (what the code must provide):
//
//   - `Container.Project string`: the label's value, "" for no label or an empty one; case kept;
//     what the engine printed, decoded, NOT cleaned (the view passes it through components.Printable);
//   - the eighth field of the `ps` line is the label written through the engines' `json` function
//     (PROPOSED, not measured: a label value is free text, a newline in it would otherwise forge a row);
//     the parser decodes it, and a field that is not a JSON string is "no project", never raw text;
//   - an output of seven fields (an older engine, the versioned fixtures) or of four still parses,
//     with no project;
//   - when an engine refuses the new template (NOT MEASURED on Podman: its `ps` template has no
//     documented `.Label`), the list is asked once more with the seven-field template and the
//     containers are listed with no project, no error, like OC-44's volume list; an engine that
//     cannot be asked at all (absent, stopped, refusing access) is not asked twice.
//
// No test here calls t.Parallel (the runner and the engine are global).

// legacyPSTemplate is the template of the seven fields, as it was before OC-51 and as the versioned
// fixtures recorded it.
const legacyPSTemplate = "{{.ID}}\t{{.Names}}\t{{.Image}}\t{{.State}}\t{{.Status}}\t{{.CreatedAt}}\t{{.Ports}}"

// refusedLabelPlaceholder is a refusal by a template that names a field the report has not, with the
// exit code of each engine. HAND-WRITTEN, NOT RECORDED: a Go template's own words, like OC-44's.
const refusedLabelPlaceholder = "Error: template: :1:92: executing \"\" at <.Label>: can't evaluate field Label in type *entities.ListContainer\n"

func refusedExit(shape engine.Shape) int {
	if shape.Name == engine.Podman {
		return 125
	}
	return 1
}

// projectField is the eighth field the way the engine prints it: the label through `json`.
func projectField(t *testing.T, value string) string {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("json.Marshal(%q): %v", value, err)
	}
	return string(b)
}

func psLine(id, name, state, ports, project string) string {
	return strings.Join([]string{id, name, "img:1", state, "Up 2 hours", "2026-08-01 10:00:00 +0200 CEST", ports, project}, "\t") + "\n"
}

func projects(cs []Container) map[string]string {
	out := map[string]string{}
	for _, c := range cs {
		out[c.Name] = c.Project
	}
	return out
}

// ── Criteria 1 and 2: the label is read from the one ps ─────────────────────

func TestListContainersReadsTheComposeProjectOfEveryRow(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{
			argv: []string{"ps", "--all", "--format", shape.Templates.PS},
			out: psLine("aaa111", "web", "running", "0.0.0.0:80->80/tcp", projectField(t, "shop")) +
				psLine("bbb222", "db", "running", "", projectField(t, "shop")) +
				psLine("ccc333", "cache", "exited", "", projectField(t, "Blog_Prod")) + // case kept
				psLine("ddd444", "alone", "running", "", projectField(t, "")) + // no label, or an empty one
				psLine("eee555", "naive", "running", "", projectField(t, "projet-é")),
		})

		got, err := ListContainers(true)

		if err != nil {
			t.Fatalf("ListContainers() error = %v", err)
		}
		want := map[string]string{"web": "shop", "db": "shop", "cache": "Blog_Prod", "alone": "", "naive": "projet-é"}
		if p := projects(got); !mapsEqual(p, want) {
			t.Errorf("Project of each row = %q, want %q", p, want)
		}
	})
}

// The project field comes after Ports. Ports is the seventh field and the old parser took "the rest of
// the line" for it: with an eighth field, the project must not end up inside Ports, nor the ports vanish.
func TestTheProjectDoesNotDisturbThePortsBeforeIt(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{
			argv: []string{"ps", "--all", "--format", shape.Templates.PS},
			out:  psLine("aaa111", "web", "running", "0.0.0.0:80->80/tcp, :::80->80/tcp", projectField(t, "shop")),
		})

		got, err := ListContainers(true)

		if err != nil || len(got) != 1 {
			t.Fatalf("ListContainers() = %+v, %v, want one container", got, err)
		}
		c := got[0]
		if c.Project != "shop" {
			t.Errorf("Project = %q, want shop", c.Project)
		}
		if want := ParseContainerPorts("0.0.0.0:80->80/tcp, :::80->80/tcp"); !slices.Equal(c.Ports, want) {
			t.Errorf("Ports = %+v, want %+v (the project must not leak into them)", c.Ports, want)
		}
		if c.CreatedAt != "2026-08-01 10:00:00 +0200 CEST" || c.Status != "Up 2 hours" {
			t.Errorf("the fields before the ports moved: CreatedAt = %q, Status = %q", c.CreatedAt, c.Status)
		}
	})
}

// An output with fewer fields is an older engine or a recorded fixture: the same rows, no project,
// and nothing else changes (the existing short-row tolerance).
func TestAnOlderPSOutputHasNoProject(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{
			argv: []string{"ps", "--all", "--format", shape.Templates.PS},
			out: "aaa111\tweb\tnginx\trunning\tUp 2 hours\t2026-08-01 10:00:00 +0200 CEST\t0.0.0.0:80->80/tcp\n" + // seven fields
				"bbb222\tdb\tpostgres\texited\tExited (0) 5 minutes ago\t2026-07-31 09:00:00 +0200 CEST\t\n" + // seven, empty ports
				"ccc333\tapi\tgolang\trunning\n", // four
		})

		got, err := ListContainers(true)

		if err != nil || len(got) != 3 {
			t.Fatalf("ListContainers() = %d rows, %v, want the 3 rows", len(got), err)
		}
		for _, c := range got {
			if c.Project != "" {
				t.Errorf("%s: Project = %q, want none from an output without the field", c.Name, c.Project)
			}
		}
		if len(got[0].Ports) != 1 {
			t.Errorf("web: %d ports, want the one the seven-field line holds", len(got[0].Ports))
		}
	})
}

// The recorded fixtures (OC-09b2) hold seven-field `ps` outputs. Whatever happens to the template,
// those bytes still parse, with the health they hold and no project.
func TestTheRecordedSevenFieldPSOutputsStillParse(t *testing.T) {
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
			if c.Project != "" {
				t.Errorf("%s: %s has Project %q, the fixture has no such field", f.Name, c.Name, c.Project)
			}
		}
	}
	if seen != 4 {
		t.Fatalf("%d ps-health fixtures, want the 4 recorded", seen)
	}
}

// A value that is not what `json` prints is not trusted as text: no project, and the row stays.
// (Fail closed: an unknown shape is an absence, never the raw bytes.)
func TestAProjectFieldThatIsNotAJSONStringIsNoProject(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{
			argv: []string{"ps", "--all", "--format", shape.Templates.PS},
			out: psLine("aaa111", "raw", "running", "", "shop") + // not quoted
				psLine("bbb222", "num", "running", "", "42") + // JSON, but not a string
				psLine("ccc333", "obj", "running", "", `{"a":1}`) +
				psLine("ddd444", "cut", "running", "", `"unterminated`),
		})

		got, err := ListContainers(true)

		if err != nil || len(got) != 4 {
			t.Fatalf("ListContainers() = %d rows, %v, want the 4 rows kept", len(got), err)
		}
		for _, c := range got {
			if c.Project != "" {
				t.Errorf("%s: Project = %q, want none for a field that is not a JSON string", c.Name, c.Project)
			}
		}
	})
}

// The value is the container's, and a label can hold anything. Through `json` a tab or a newline in it
// is escaped, so it cannot add a field or a row: one container comes out, with the value intact (the view
// is what makes it printable). A control character, an escape sequence and a bidi mark are kept as data.
func TestAHostileProjectNeitherShiftsNorForgesARow(t *testing.T) {
	hostile := "a\tb\nforged\tevil\timg\trunning\x1b[31m\u202e"
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{
			argv: []string{"ps", "--all", "--format", shape.Templates.PS},
			out:  psLine("aaa111", "web", "running", "0.0.0.0:80->80/tcp", projectField(t, hostile)),
		})

		got, err := ListContainers(true)

		if err != nil || len(got) != 1 {
			t.Fatalf("ListContainers() = %d rows, %v, want exactly the one row", len(got), err)
		}
		if got[0].Project != hostile {
			t.Errorf("Project = %q, want the value as the container carries it, %q", got[0].Project, hostile)
		}
		if got[0].Name != "web" || len(got[0].Ports) != 1 {
			t.Errorf("the row is %+v, want web with its one port", got[0])
		}
	})
}

// ── Constraint: one engine call, and a fallback that never empties the list ──

func psArgv(shape engine.Shape, template string, all bool) []string {
	if all {
		return []string{"ps", "--all", "--format", template}
	}
	return []string{"ps", "--format", template}
}

func invocations(fake *fakecli.Fake) [][]string {
	var out [][]string
	for _, call := range fake.Invocations() {
		out = append(out, call.Args)
	}
	return out
}

// The journal of a listing is the one `ps` it always was: no `inspect`, no second `ps`, no `compose`.
func TestListingTheProjectsIsOneEngineCall(t *testing.T) {
	for _, all := range []bool{true, false} {
		forEachEngine(t, func(t *testing.T, shape engine.Shape) {
			argv := psArgv(shape, shape.Templates.PS, all)
			fake := fakecli.Install(t, fakecli.Scenario{
				{Tool: shape.Binary, Args: argv, Reply: fakecli.Reply{Stdout: psLine("aaa111", "web", "running", "", projectField(t, "shop"))}},
			}, shape.Binary)
			useRealRunner(t)

			got, err := ListContainers(all)

			if err != nil || len(got) != 1 || got[0].Project != "shop" {
				t.Fatalf("ListContainers(%v) = %+v, %v, want the one container of project shop", all, got, err)
			}
			if journal := invocations(fake); !slices.EqualFunc(journal, [][]string{argv}, slices.Equal) {
				t.Errorf("journal = %q, want exactly %q", journal, [][]string{argv})
			}
		})
	}
}

// NOT MEASURED on Podman: an engine that refuses the placeholder fails the whole `ps`, which would
// empty the view. Ask once more without the field: the containers are listed, no project, no error.
func TestListContainersAsksAgainWithoutTheLabelWhenTheEngineRefusesIt(t *testing.T) {
	for _, all := range []bool{true, false} {
		forEachEngine(t, func(t *testing.T, shape engine.Shape) {
			first := psArgv(shape, shape.Templates.PS, all)
			second := psArgv(shape, legacyPSTemplate, all)
			fake := fakecli.Install(t, fakecli.Scenario{
				{Tool: shape.Binary, Args: first, Reply: fakecli.Reply{Stderr: refusedLabelPlaceholder, Exit: refusedExit(shape)}},
				{Tool: shape.Binary, Args: second, Reply: fakecli.Reply{
					Stdout: "aaa111\tweb\tnginx\trunning\tUp 2 hours\t2026-08-01 10:00:00 +0200 CEST\t0.0.0.0:80->80/tcp\n" +
						"bbb222\tdb\tpostgres\texited\tExited (0) 5 minutes ago\t2026-07-31 09:00:00 +0200 CEST\t\n"}},
			}, shape.Binary)
			useRealRunner(t)

			got, err := ListContainers(all)

			if err != nil {
				t.Fatalf("ListContainers(%v) error = %v, want the list from the second call", all, err)
			}
			if p := projects(got); !mapsEqual(p, map[string]string{"web": "", "db": ""}) {
				t.Errorf("containers = %q, want web and db with no project", p)
			}
			if journal, want := invocations(fake), [][]string{first, second}; !slices.EqualFunc(journal, want, slices.Equal) {
				t.Errorf("journal = %q, want %q (the refused template, then the seven-field one)", journal, want)
			}
		})
	}
}

// An engine that cannot be asked is not asked twice.
func TestListContainersDoesNotAskAgainWhenTheEngineIsUnavailable(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, answer := range readAnswers[shape.Name] {
			t.Run(answer.name, func(t *testing.T) {
				argv := psArgv(shape, shape.Templates.PS, true)
				fake := fakecli.Install(t, fakecli.Scenario{
					{Tool: shape.Binary, Args: argv, Reply: fakecli.Reply{Stderr: answer.stderr, Exit: refusedExit(shape)}},
				}, shape.Binary)
				useRealRunner(t)

				_, err := ListContainers(true)

				var unavailable *UnavailableError
				if !errors.As(err, &unavailable) || unavailable.Reason != answer.want {
					t.Errorf("ListContainers() = %v, want an *UnavailableError of reason %d", err, answer.want)
				}
				if n := len(fake.Invocations()); n != 1 {
					t.Errorf("the engine was started %d times, want 1: %q", n, invocations(fake))
				}
			})
		}
	})
}

// Both calls failing is the failure of the list, with the label of `ps`.
func TestListContainersReportsAFailureOfBothCalls(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		first := psArgv(shape, shape.Templates.PS, true)
		second := psArgv(shape, legacyPSTemplate, true)
		fake := fakecli.Install(t, fakecli.Scenario{
			{Tool: shape.Binary, Args: first, Reply: fakecli.Reply{Stderr: refusedLabelPlaceholder, Exit: refusedExit(shape)}},
			{Tool: shape.Binary, Args: second, Reply: fakecli.Reply{Stderr: "Error: the plumbing exploded\n", Exit: refusedExit(shape)}},
		}, shape.Binary)
		useRealRunner(t)

		got, err := ListContainers(true)

		if err == nil || len(got) != 0 {
			t.Fatalf("ListContainers() = %+v, %v, want an error and no container", got, err)
		}
		if !strings.HasPrefix(err.Error(), shape.Name+" ps failed") {
			t.Errorf("Error() = %q, want it to name %s ps", err, shape.Name)
		}
		if n := len(fake.Invocations()); n != 2 {
			t.Errorf("the engine was started %d times, want 2", n)
		}
	})
}

// A project name is data, never a command: nothing a list reads from the engine reaches an argv of the
// listing (OC-53 and OC-54 freeze identifiers, never a project name in a command).
func TestAProjectNameIsNeverPartOfAnArgv(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		const name = "--privileged-canary"
		argv := psArgv(shape, shape.Templates.PS, true)
		fake := fakecli.Install(t, fakecli.Scenario{
			{Tool: shape.Binary, Args: argv, Reply: fakecli.Reply{Stdout: psLine("aaa111", "web", "running", "", projectField(t, name))}},
		}, shape.Binary)
		useRealRunner(t)

		if _, err := ListContainers(true); err != nil {
			t.Fatalf("ListContainers() error = %v", err)
		}
		for _, call := range fake.Invocations() {
			for _, word := range call.Args {
				if strings.Contains(word, name) {
					t.Errorf("the project name reached an argv: %q", call.Args)
				}
			}
		}
	})
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}
