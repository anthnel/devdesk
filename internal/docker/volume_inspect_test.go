package docker

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-44 (DEVDESK-855), the engine half: `enter` on a volume opens the inspect JSON, so the
// package needs ONE read of it.
//
// Expected contract (written from the story, not read back from the code):
//
//   - InspectVolume(name string) ([]byte, error) runs exactly `<engine> volume inspect <name>`
//     (no --format: the viewer shows the engine's own JSON document) and returns its stdout
//     unchanged. A warning on stderr is never part of the document;
//   - the name is validated by IsVolumeName BEFORE any argv is built: a malformed one returns
//     an error wrapping ErrInvalidVolumeName and starts nothing. An anonymous volume (64 hex)
//     is a valid name and goes to the engine whole;
//   - a failure never carries the document: a failing call that printed JSON on stdout (an
//     engine that half-answers) puts none of it in Error() or LogText();
//   - an engine that cannot be asked comes back typed (*UnavailableError, OC-24), like every
//     other read of the package.
//
// THE ENGINE'S OUTPUT IS HAND-WRITTEN, NOT RECORDED ("NOT RECORDED", DEVDESK-962 is the model):
// `volume inspect` has no versioned fixture. Docker prints an indented JSON array with
// CreatedAt, Driver, Labels, Mountpoint, Name, Options (null when the volume has none) and
// Scope; Podman adds Anonymous, MountCount, NeedsCopyUp, NeedsChown and LockNumber. Both are
// to be replaced by a recording (OC-09 scenario `volumes/inspect`).

const anonymousVolume = "0f9e8d7c6b5a49382716f5e4d3c2b1a09f8e7d6c5b4a39281706f5e4d3c2b1a0"

// volumeInspectDoc is a docker-shaped inspect with a CIFS option.
const volumeInspectDoc = `[
    {
        "CreatedAt": "2026-11-28T10:00:00Z",
        "Driver": "local",
        "Labels": {"app": "web"},
        "Mountpoint": "/var/lib/docker/volumes/pgdata/_data",
        "Name": "pgdata",
        "Options": null,
        "Scope": "local"
    }
]
`

func TestInspectVolumeAsksOneVolumeInspectForTheNameItWasGiven(t *testing.T) {
	for _, name := range []string{"pgdata", "projectname_database_data", "a.b-c_d9", anonymousVolume} {
		t.Run(name[:min(len(name), 12)], func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				s := stubStrict(t, reply{argv: []string{"volume", "inspect", name}, out: volumeInspectDoc})

				got, err := InspectVolume(name)

				if err != nil {
					t.Fatalf("InspectVolume(%q) error = %v", name, err)
				}
				if string(got) != volumeInspectDoc {
					t.Errorf("InspectVolume(%q) = %q, want the engine's stdout unchanged", name, got)
				}
				if n := len(s.used); n != 1 {
					t.Errorf("the engine was asked %d times, want exactly one `volume inspect`", n)
				}
			})
		})
	}
}

// A volume name that is not one never reaches an argv: no engine call, an error that wraps the
// sentinel, and nothing of the name in a shell-visible place (the stub is strict with no reply).
func TestInspectVolumeRefusesAMalformedNameBeforeAnyArgv(t *testing.T) {
	for _, name := range []string{
		"", "-v", "--all", "-", " pgdata", "pgdata ", "a b", "a/b", "../x", "a;b", "$(x)", "a`b`", "a\nb", "a\x00b", "é", "_x", ".x",
		strings.Repeat("a", 64) + "/",
	} {
		t.Run(strings.ReplaceAll(name, "\x00", "NUL"), func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				stubStrict(t) // no reply declared: any argv fails the test

				got, err := InspectVolume(name)

				if err == nil {
					t.Fatalf("InspectVolume(%q) returned no error", name)
				}
				if !errors.Is(err, ErrInvalidVolumeName) {
					t.Errorf("InspectVolume(%q) error = %v, want it to wrap ErrInvalidVolumeName", name, err)
				}
				if len(got) != 0 {
					t.Errorf("InspectVolume(%q) returned %d bytes with an error", name, len(got))
				}
			})
		})
	}
}

// Stdout only, through the real runner: a warning the engine writes on stderr is not part of the
// JSON document the viewer parses and shows.
func TestInspectVolumeReturnsStdoutOnly(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fakecli.Install(t, fakecli.Scenario{{
			Tool: shape.Binary, Args: []string{"volume", "inspect", "pgdata"},
			Reply: fakecli.Reply{Stdout: volumeInspectDoc, Stderr: "WARNING: this engine version is deprecated\n"},
		}}, shape.Binary)
		useRealRunner(t)

		got, err := InspectVolume("pgdata")

		if err != nil {
			t.Fatalf("InspectVolume() error = %v", err)
		}
		if strings.Contains(string(got), "WARNING") {
			t.Errorf("InspectVolume() carries the engine's stderr:\n%s", got)
		}
		if string(got) != volumeInspectDoc {
			t.Errorf("InspectVolume() = %q, want the stdout unchanged", got)
		}
	})
}

// The whole argv, through the real runner and its journal: one invocation, the volume named by
// its full name, no option other than the ones the engine needs (none), nothing else.
func TestInspectVolumeStartsOneProcessWithTheExactArgv(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := fakecli.Install(t, fakecli.Scenario{{
			Tool: shape.Binary, Args: []string{"volume", "inspect"}, Prefix: true,
			Reply: fakecli.Reply{Stdout: volumeInspectDoc},
		}}, shape.Binary)
		useRealRunner(t)

		if _, err := InspectVolume(anonymousVolume); err != nil {
			t.Fatalf("InspectVolume() error = %v", err)
		}

		calls := fake.Invocations()
		if len(calls) != 1 {
			t.Fatalf("the engine was started %d times, want 1: %v", len(calls), calls)
		}
		if want := []string{"volume", "inspect", anonymousVolume}; !slices.Equal(calls[0].Args, want) {
			t.Errorf("argv = %q, want %q (the full 64-digit name)", calls[0].Args, want)
		}
	})
}

// A failure keeps the document out of the error and the log: an engine that printed (part of)
// the inspect and then failed must not have it repeated by DevDesk. The document holds a
// secret option, as a CIFS volume's does (decision of the orchestrator, OC-44).
func TestInspectVolumeFailureNeverCarriesTheDocument(t *testing.T) {
	const leaked = `[{"Name":"smb","Options":{"o":"username=u,password=hunter2","type":"cifs"}}]`
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fakecli.Install(t, fakecli.Scenario{{
			Tool: shape.Binary, Args: []string{"volume", "inspect", "smb"},
			Reply: fakecli.Reply{Stdout: leaked, Stderr: "Error: No such volume: smb\n", Exit: 1},
		}}, shape.Binary)
		useRealRunner(t)

		got, err := InspectVolume("smb")

		if err == nil {
			t.Fatal("InspectVolume() of a failing engine returned no error")
		}
		if len(got) != 0 {
			t.Errorf("InspectVolume() returned %q with an error, want nothing", got)
		}
		// The failure is reported under the engine's label, like every read of the package.
		if want := shape.Name + " volume inspect"; !strings.Contains(err.Error(), want) {
			t.Errorf("Error() = %q, want it to name %q", err, want)
		}
		for name, text := range map[string]string{"Error()": err.Error(), "LogText()": LogText(err)} {
			if strings.Contains(text, "hunter2") || strings.Contains(text, "password") {
				t.Errorf("%s carries the document: %q", name, text)
			}
		}
	})
}

// An engine that cannot be asked is typed (OC-24), for the probed answers of both engines and
// for an absent binary, and in no case is the document read.
func TestInspectVolumeTypesAnEngineThatCannotBeAsked(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, answer := range readAnswers[shape.Name] {
			t.Run(answer.name, func(t *testing.T) {
				fakecli.Install(t, fakecli.Scenario{
					{Tool: shape.Binary, Args: []string{"volume", "inspect"}, Prefix: true, Reply: fakecli.Reply{Exit: 1, Stderr: answer.stderr}},
				}, shape.Binary)
				useRealRunner(t)

				_, err := InspectVolume("pgdata")

				var unavailable *UnavailableError
				if !errors.As(err, &unavailable) || unavailable.Reason != answer.want {
					t.Errorf("InspectVolume() = %v, want an *UnavailableError of reason %d", err, answer.want)
				}
			})
		}
	})
}

func TestInspectVolumeWithTheEngineMissingIsNamedAfterTheConfiguredOne(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		other := engine.Podman
		if shape.Name == engine.Podman {
			other = engine.Docker
		}
		fake := fakecli.Install(t, fakecli.Scenario{}, other)
		useRealRunner(t)

		_, err := InspectVolume("pgdata")

		var unavailable *UnavailableError
		if !errors.As(err, &unavailable) || unavailable.Reason != EngineNotFound || unavailable.Engine != shape.Name {
			t.Fatalf("InspectVolume() with only %s on PATH = %v, want EngineNotFound for %s", other, err, shape.Name)
		}
		if got := fake.Invocations(); len(got) != 0 {
			t.Errorf("the other engine was started: %v", got)
		}
	})
}

// ── Criterion 2: the creation date of ListVolumes ────────────────────────────

// ListVolumes keeps the creation date the engine's `volume ls` printed, as text, in
// Volume.Created (the field already exists; the view parses it, as it does for an image's
// CreatedAt). It is the fourth tab-separated field, after the mountpoint. With no fourth field
// Created is empty, and the row is kept. The argv stays the engine's Templates.VolumeLS: the
// test does not name the template, only what comes back.
//
// NOT RECORDED: the date layouts below are the ones the two engines are expected to print
// (RFC 3339 for `volume inspect`, Go's time.String for a template); the real `volume ls`
// outputs are to be recorded (DEVDESK-962 model). See TestVolumeLSTemplates.
func TestListVolumesReadsTheCreationDateAsTheFourthField(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{
			argv: []string{"volume", "ls", "--format", shape.Templates.VolumeLS},
			out: "pgdata\tlocal\t/var/lib/docker/volumes/pgdata/_data\t2026-11-28 10:00:00.123456789 +0100 CET\n" +
				"nomount\tlocal\t\t2026-11-27T09:00:00Z\n" +
				"nodate\tlocal\t/mnt/nodate\t\n" +
				"threefields\tlocal\t/mnt/three\n",
		})

		got, err := ListVolumes()

		if err != nil {
			t.Fatalf("ListVolumes() error = %v", err)
		}
		want := []Volume{
			{Name: "pgdata", Driver: "local", Mountpoint: "/var/lib/docker/volumes/pgdata/_data", Created: "2026-11-28 10:00:00.123456789 +0100 CET"},
			{Name: "nomount", Driver: "local", Mountpoint: "", Created: "2026-11-27T09:00:00Z"},
			{Name: "nodate", Driver: "local", Mountpoint: "/mnt/nodate", Created: ""},
			{Name: "threefields", Driver: "local", Mountpoint: "/mnt/three", Created: ""},
		}
		if len(got) != len(want) {
			t.Fatalf("ListVolumes() returned %d volumes, want %d: %+v", len(got), len(want), got)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("volume %d = %+v, want %+v", i, got[i], want[i])
			}
		}
	})
}

// A template naming a field the engine does not have fails the WHOLE command (podman did that
// for NetworkLS, docker does for an unknown field), so the template of each engine must ask only
// for what it has. Docker's `volume ls --format` has no creation date (its placeholders are
// Availability, Driver, Group, Labels, Links, Mountpoint, Name, Scope, Size, Status: the
// date lives in `volume inspect` only), podman's has `.CreatedAt`.
//
// NOT MEASURED: written from the engines' documentation, no engine of this machine could be
// asked (the docker socket is not readable here, podman is absent). To be confirmed on the
// test VMs (`mise run engine-contract`); if it is wrong the orchestrator's decision on
// criterion 2 changes (see the report). The three first columns keep the order every
// existing caller reads.
func TestVolumeLSTemplates(t *testing.T) {
	docker, podman := engine.ShapeFor(engine.Docker).Templates.VolumeLS, engine.ShapeFor(engine.Podman).Templates.VolumeLS
	const base = "{{.Name}}\t{{.Driver}}\t{{.Mountpoint}}"
	if !strings.HasPrefix(docker, base) || !strings.HasPrefix(podman, base) {
		t.Errorf("the templates changed their first three columns:\n docker: %q\n podman: %q", docker, podman)
	}
	if strings.Contains(docker, "CreatedAt") || strings.Contains(docker, "Created") {
		t.Errorf("docker's VolumeLS names a creation date, which `docker volume ls --format` rejects: %q", docker)
	}
	if podman != base+"\t{{.CreatedAt}}" {
		t.Errorf("podman's VolumeLS = %q, want %q (its fourth column is the creation date)", podman, base+"\t{{.CreatedAt}}")
	}
}
