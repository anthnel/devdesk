package docker

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
)

// OC-35 (DEVDESK-833), criteria 1, 4 and 6: the health of a container is read from the Status
// text the existing `ps` already returns, by a pure function that never fails. An unexpected
// wording is HealthNone, which the view shows as "-".
//
// The sources of the wordings, so a reviewer can check them:
//   - "(healthy)" for the four engines: the versioned fixtures ps-health (docker 29.10.1 and
//     28.5.2, podman 6.2.1 and 5.8.11), replayed below;
//   - "(unhealthy)" and "(health: starting)" for Docker, "(starting)" for Podman: the probes of
//     docs/measurements/2026-11-27-engines.md section 1 (not in the versioned fixtures, which
//     only record the healthy state; DEVDESK-949 holds the contracts to record);
//   - Podman keeps the health suffix after a stop ("Exited (137) 1 second ago (starting)", same
//     measurement): a stopped container has no health, whatever the leftover text says.
//
// No test here calls t.Parallel.

func TestParseHealth(t *testing.T) {
	tests := []struct {
		name   string
		status string
		want   Health
	}{
		// What the engines print.
		{"docker healthy", "Up 5 seconds (healthy)", HealthHealthy},
		{"docker healthy, hours", "Up 3 hours (healthy)", HealthHealthy},
		{"docker starting", "Up 2 minutes (health: starting)", HealthStarting},
		{"docker unhealthy", "Up 5 seconds (unhealthy)", HealthUnhealthy},
		{"docker unhealthy, hours", "Up 3 hours (unhealthy)", HealthUnhealthy},
		{"podman starting", "Up Less than a second (starting)", HealthStarting},
		{"podman starting, one second", "Up 1 second (starting)", HealthStarting},
		{"podman healthy", "Up 2 seconds (healthy)", HealthHealthy},
		{"podman unhealthy", "Up 1 second (unhealthy)", HealthUnhealthy},
		{"podman up with a trailing ago", "Up 3 hours ago (healthy)", HealthHealthy},
		{"surrounding whitespace is not part of the text", "  Up 3 hours (healthy)\n", HealthHealthy},

		// No healthcheck, or a container that is not up.
		{"up without a healthcheck", "Up 5 seconds", HealthNone},
		{"up, paused", "Up 3 hours (Paused)", HealthNone},
		{"exited", "Exited (0) 3 minutes ago", HealthNone},
		{"exited, podman leftover suffix", "Exited (137) 1 second ago (starting)", HealthNone},
		{"exited, leftover healthy", "Exited (0) 3 seconds ago (healthy)", HealthNone},
		{"restarting", "Restarting (1) 3 seconds ago", HealthNone},
		{"created", "Created", HealthNone},
		{"dead", "Dead", HealthNone},
		{"empty", "", HealthNone},
		{"blank", "   \t", HealthNone},

		// Wordings this build does not know: never an error, never a guess.
		{"unknown health word", "Up (health: bizarre)", HealthNone},
		{"unknown word in plain parentheses", "Up 3 hours (bizarre)", HealthNone},
		{"upper case is another word", "Up 3 hours (HEALTHY)", HealthNone},
		{"capitalised is another word", "Up 3 hours (Healthy)", HealthNone},
		{"health prefix on healthy", "Up 3 hours (health: healthy)", HealthNone},
		{"the word without parentheses", "Up 3 hours unhealthy", HealthNone},
		{"unterminated", "Up 3 hours (unhealthy", HealthNone},
		{"doubled closing parenthesis", "Up 3 hours (healthy))", HealthNone},
		{"text after the marker", "Up 3 hours (healthy) and well", HealthNone},
		{"a space inside", "Up 3 hours ( healthy)", HealthNone},

		// Anchored on the final parenthesis: only the last group is read.
		{"two markers, the last wins (unhealthy last)", "Up 1 hour (healthy) (unhealthy)", HealthUnhealthy},
		{"two markers, the last wins (healthy last)", "Up 1 hour (unhealthy) (healthy)", HealthHealthy},
		{"a marker then a known word that is not health", "Up 1 hour (healthy) (Paused)", HealthNone},
		{"a marker inside the age phrase", "Up (healthy) 3 hours", HealthNone},

		// Hostile text: terminal sequences, control characters, look-alikes, size.
		{"escape sequence after the marker", "Up 1 hour (healthy)\x1b[31m", HealthNone},
		{"escape sequence around the text", "\x1b[31mUp 1 hour (unhealthy)\x1b[0m", HealthNone},
		{"escape sequence inside the marker", "Up 1 hour (unhealthy\x1b[0m)", HealthNone},
		{"control character inside the marker", "Up 1 hour (unhe\x00althy)", HealthNone},
		{"newline injects a second line", "Up 1 hour\n(healthy)", HealthNone},
		{"cyrillic look-alike", "Up 1 hour (hеalthy)", HealthNone},
		{"right-to-left override", "Up 1 hour (\u202ehtlaehnu)", HealthNone},
		{"many opening parentheses", "Up 1 hour " + strings.Repeat("(", 10_000) + "unhealthy)", HealthNone},
		{"a megabyte of text without a marker", "Up " + strings.Repeat("x", 1<<20), HealthNone},
		{"a canary where the word should be", "Up 1 hour (SECRET=canary)", HealthNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseHealth(tt.status); got != tt.want {
				t.Errorf("ParseHealth(%q) = %v (%d), want %v (%d)", tt.status, got, got, tt.want, tt.want)
			}
		})
	}
}

// The words the column and the footer print. HealthNone prints nothing: the view puts its own
// "-", so a new value can never print an empty cell by accident, and a value no one declared
// (a conversion from an int) prints nothing either.
func TestHealthNamesItself(t *testing.T) {
	for h, want := range map[Health]string{
		HealthHealthy:   "healthy",
		HealthStarting:  "starting",
		HealthUnhealthy: "unhealthy",
		HealthNone:      "",
		Health(99):      "",
		Health(-1):      "",
	} {
		if got := h.String(); got != want {
			t.Errorf("Health(%d).String() = %q, want %q", int(h), got, want)
		}
	}
	if HealthNone != Health(0) {
		t.Error("the zero Health is not HealthNone: a Container built by hand would claim a healthcheck")
	}
}

// ParseStatus reads the health once, with the age: the view reads Facts and never the engine's
// wording ("the view must not learn to read Docker's output", Container.Facts).
func TestParseStatusCarriesTheHealth(t *testing.T) {
	tests := []struct {
		status string
		want   StatusFacts
	}{
		{"Up 3 hours (healthy)", StatusFacts{Age: 3 * time.Hour, HasAge: true, Health: HealthHealthy}},
		{"Up 3 hours (unhealthy)", StatusFacts{Age: 3 * time.Hour, HasAge: true, Health: HealthUnhealthy}},
		{"Up 2 minutes (health: starting)", StatusFacts{Age: 2 * time.Minute, HasAge: true, Health: HealthStarting}},
		{"Up 1 second (starting)", StatusFacts{Age: time.Second, HasAge: true, Health: HealthStarting}},
		{"Up 3 hours", StatusFacts{Age: 3 * time.Hour, HasAge: true}},
		{"Up 3 hours (Paused)", StatusFacts{Age: 3 * time.Hour, HasAge: true}},
		{"Exited (137) 1 second ago (starting)", StatusFacts{ExitCode: 137, HasExitCode: true, Age: time.Second, HasAge: true}},
	}
	for _, tt := range tests {
		if got := ParseStatus(tt.status); got != tt.want {
			t.Errorf("ParseStatus(%q) = %+v, want %+v", tt.status, got, tt.want)
		}
	}
}

// What a `ps` line becomes: the health lands on Facts, from the Status column, and nothing else
// of the container changes. Both engines, with their own template.
func TestListContainersFillsTheHealth(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{
			argv: []string{"ps", "--all", "--format", shape.Templates.PS},
			out: "aaa111\tweb\tnginx\trunning\tUp 3 hours (unhealthy)\t2026-07-31 09:00:00 +0200 CEST\t\n" +
				"bbb222\tapi\tgolang\trunning\tUp 3 hours\t2026-07-31 09:00:00 +0200 CEST\t\n" +
				"ccc333\tjob\tbusybox\texited\tExited (0) 1 minute ago (healthy)\t2026-07-31 09:00:00 +0200 CEST\t\n",
		})

		got, err := ListContainers(true)
		if err != nil {
			t.Fatalf("ListContainers() error = %v", err)
		}
		health := map[string]Health{}
		for _, c := range got {
			health[c.Name] = c.Facts.Health
		}
		want := map[string]Health{"web": HealthUnhealthy, "api": HealthNone, "job": HealthNone}
		for name, h := range want {
			if health[name] != h {
				t.Errorf("%s: Facts.Health = %v, want %v", name, health[name], h)
			}
		}
	})
}

// ── The recorded fixtures (OC-08b, DEVDESK-805), replayed ───────────────────

// psHealthConfigs are the four configurations ps-health was recorded on, N and N-1 of each
// engine (docs/architecture/network.md, "Engine contracts"). The test fails when one is
// missing, so a bump of versions.env that re-records the fixtures is read here too.
var psHealthConfigs = []struct {
	tool    enginefixture.Tool
	version string
	mode    enginefixture.Mode
}{
	{enginefixture.Docker, "29.10.1", enginefixture.Rootful},
	{enginefixture.Docker, "28.5.2", enginefixture.Rootful},
	{enginefixture.Podman, "6.2.1", enginefixture.Rootless},
	{enginefixture.Podman, "5.8.11", enginefixture.Rootless},
}

// psHealthFixture returns the one ps-health fixture of a configuration.
func psHealthFixture(t *testing.T, tool enginefixture.Tool, version string, mode enginefixture.Mode) enginefixture.Fixture {
	t.Helper()
	all, err := enginefixture.Load("containers")
	if err != nil {
		t.Fatalf("loading the recorded fixtures: %v", err)
	}
	var found []enginefixture.Fixture
	for _, f := range enginefixture.ForConfig(all, tool, version, mode) {
		if f.Scenario == "ps-health" {
			found = append(found, f)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d ps-health fixtures for %s %s %s, want exactly one", len(found), tool, version, mode)
	}
	return found[0]
}

// underTheCurrentPS answers a recorded ps-health exchange to the template DevDesk builds today.
//
// The four versioned fixtures were recorded before OC-51 (DEVDESK-866), with the seven-field
// template; DevDesk now asks for an eighth field, the Compose project. A recorded file is never
// edited by hand, so the exchange is replayed under the current argv, and only after checking that
// the recorded template plus the eighth field IS the current one: a template that changed in any
// other way fails here. The recorded output has seven fields and is read with no project, the
// behavior wanted of an older output. The contract `ps-health` in verify mode fails on the VMs
// until the fixtures are recorded again (DEVDESK-969).
func underTheCurrentPS(t *testing.T, f enginefixture.Fixture, tool enginefixture.Tool) enginefixture.Fixture {
	t.Helper()
	templates := engine.ShapeFor(string(tool)).Templates
	if len(f.Exchange.Argv) != 4 || f.Exchange.Argv[0] != "ps" || f.Exchange.Argv[1] != "--all" || f.Exchange.Argv[2] != "--format" {
		t.Fatalf("%s: argv %q is not a `ps --all --format <template>`", f.Name, f.Exchange.Argv)
	}
	if without, ok := templates.PSWithoutProject(); !ok || without != f.Exchange.Argv[3] {
		t.Fatalf("%s recorded the template %q, but the current one is %q: record the fixture again (DEVDESK-969)",
			f.Name, f.Exchange.Argv[3], templates.PS)
	}
	f.Exchange.Argv = []string{"ps", "--all", "--format", templates.PS}
	return f
}

// Criterion 4: the formats of Docker and Podman, N and N-1, come from the fixtures. The health
// container is healthy on all four, the sentinel (no healthcheck) has none, and the argv is the
// one DevDesk already sends: the replay refuses any other, so a second call would fail the test.
func TestTheRecordedPSHealthIsReadOnEveryConfiguration(t *testing.T) {
	for _, c := range psHealthConfigs {
		t.Run(string(c.tool)+" "+c.version, func(t *testing.T) {
			f := underTheCurrentPS(t, psHealthFixture(t, c.tool, c.version, c.mode), c.tool)
			runner := useFixtures(t, f)
			engine.SetCurrent(engine.ShapeFor(string(c.tool)))

			got, err := ListContainers(true)
			if err != nil {
				t.Fatalf("ListContainers() error = %v", err)
			}

			health := map[string]Health{}
			for _, ct := range got {
				health[ct.Name] = ct.Facts.Health
			}
			want := map[string]Health{"ddc-fixture-run-h1": HealthHealthy, "ddc-sentinel-fixture-run": HealthNone}
			if len(health) != len(want) {
				t.Fatalf("%d containers, want the 2 recorded: %v", len(got), health)
			}
			for name, h := range want {
				if health[name] != h {
					t.Errorf("%s: Facts.Health = %v, want %v", name, health[name], h)
				}
			}

			// Criterion 6: one call, the recorded argv, nothing more.
			if n := len(runner.calls); n != 1 {
				t.Fatalf("%d engine calls to list the containers, want exactly the one `ps`: %v", n, runner.calls)
			}
			wantArgv := []string{"ps", "--all", "--format", engine.ShapeFor(string(c.tool)).Templates.PS}
			if got := runner.calls[0].Args; !slices.Equal(got, wantArgv) {
				t.Errorf("argv = %q, want %q (the health comes from the existing ps)", got, wantArgv)
			}
		})
	}
}

// Every Status text of the recorded fixtures goes through ParseHealth by itself too, so the
// function and the list agree on what the engines wrote.
func TestParseHealthReadsTheStatusOfEveryRecordedRow(t *testing.T) {
	for _, c := range psHealthConfigs {
		f := psHealthFixture(t, c.tool, c.version, c.mode)
		seen := 0
		for _, line := range strings.Split(string(f.Exchange.Stdout), "\n") {
			cols := strings.Split(line, "\t")
			if len(cols) < 5 {
				continue
			}
			seen++
			want := HealthNone
			if strings.HasSuffix(cols[4], "(healthy)") {
				want = HealthHealthy
			}
			if got := ParseHealth(cols[4]); got != want {
				t.Errorf("%s %s: ParseHealth(%q) = %v, want %v", c.tool, c.version, cols[4], got, want)
			}
		}
		if seen != 2 {
			t.Errorf("%s %s: %d rows read, want the 2 recorded", c.tool, c.version, seen)
		}
	}
}

// Criterion 6, the template: the health rides on `{{.Status}}`, which `ps` already prints. A
// column added to the template (or a second call such as `inspect`) is a change to this test.
//
// OC-51 (DEVDESK-866) adds one: the Compose project label, as ONE MORE field at the END. The seven
// fields before it are what this test holds; the field itself is held by internal/engine
// (ps_project_test.go) and the parse by containers_project_test.go.
func TestThePSTemplateIsUnchangedByTheHealthColumn(t *testing.T) {
	const want = "{{.ID}}\t{{.Names}}\t{{.Image}}\t{{.State}}\t{{.Status}}\t{{.CreatedAt}}\t{{.Ports}}"
	for _, name := range []string{"docker", "podman"} {
		if got := engine.ShapeFor(name).Templates.PS; !strings.HasPrefix(got, want) {
			t.Errorf("%s ps template = %q, want it to start with %q", name, got, want)
		}
	}
}
