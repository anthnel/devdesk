package ociresources

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/secretenv"
)

// OC-42 (DEVDESK-853), decision 2: besides Config.Env and ContainerConfig.Env, the strings of an
// image's inspect that repeat an instruction of the build are masked with the rules of the
// layers: History[].created_by (Podman), ContainerConfig.Cmd (the last `#(nop) ENV ...` of the
// classic builder of Docker) and Config.OnBuild. Config.Cmd, Config.Entrypoint and the labels are
// NOT read, like the container inspect (OC-13): a limit, documented in network.md.
//
// The documents are hand-written, NOT RECORDED (see internal/docker/image_inspect_test.go).

const dockerInstructionsDoc = `[{"Id":"sha256:x",` +
	`"Config":{"Env":["LOG_LEVEL=info"],"Cmd":["run","--token=keep1"],"Entrypoint":["start","API_TOKEN=keep2"],"OnBuild":["ENV DB_PASSWORD=canary1","RUN true"],"Labels":{"note":"API_TOKEN=keep3"}},` +
	`"ContainerConfig":{"Env":["LOG_LEVEL=info"],"Cmd":["/bin/sh","-c","#(nop) ENV API_TOKEN=canary2"]}}]`

const podmanInstructionsDoc = `[{"Id":"x","Config":{"Env":["LOG_LEVEL=info"],"Cmd":["run","--token=keep1"],"Entrypoint":["start","API_TOKEN=keep2"],"OnBuild":["ENV DB_PASSWORD=canary1"]},` +
	`"Labels":{"note":"API_TOKEN=keep3"},` +
	`"History":[{"created":"2023-03-14T09:26:53Z","created_by":"/bin/sh -c #(nop)  ENV API_TOKEN=canary2"},` +
	`{"created":"2023-03-14T09:26:53Z","created_by":"ARG SECRET_KEY=canary3"},` +
	`{"created":"2023-03-14T09:26:53Z","created_by":"RUN |1 DB_PASSWORD=canary4 /bin/sh -c make # buildkit","comment":"API_TOKEN=keep4"},` +
	`{"created":"2023-03-14T09:26:53Z","created_by":"RUN curl -H token=keep5"}]}]`

func TestTheImageInspectMasksTheInstructionsOfTheBuildOnDocker(t *testing.T) {
	src := inspectSource(t, pinEngine(t, engine.Docker))

	out, n, err := src.Mask([]byte(dockerInstructionsDoc), nil)

	if err != nil {
		t.Fatalf("Mask = %v", err)
	}
	text := string(out)
	for _, leaked := range []string{"canary1", "canary2"} {
		if strings.Contains(text, leaked) {
			t.Errorf("%s was not masked: %s", leaked, text)
		}
	}
	if n != 2 {
		t.Errorf("Mask counted %d values, want 2 (Config.OnBuild and the ContainerConfig.Cmd instruction)", n)
	}
	want := strings.NewReplacer("DB_PASSWORD=canary1", "DB_PASSWORD=********", "#(nop) ENV API_TOKEN=canary2", "#(nop) ENV API_TOKEN=********").Replace(dockerInstructionsDoc)
	if text != want {
		t.Errorf("the masked document differs beyond the values.\n got: %s\nwant: %s", text, want)
	}
	for _, kept := range []string{"keep1", "keep2", "keep3"} {
		if !strings.Contains(text, kept) {
			t.Errorf("%s is out of scope (Config.Cmd, Entrypoint, Labels) and must be shown: %s", kept, text)
		}
	}
}

func TestTheImageInspectMasksTheInstructionsOfTheBuildOnPodman(t *testing.T) {
	src := inspectSource(t, pinEngine(t, engine.Podman))

	out, n, err := src.Mask([]byte(podmanInstructionsDoc), nil)

	if err != nil {
		t.Fatalf("Mask = %v", err)
	}
	text := string(out)
	for _, leaked := range []string{"canary1", "canary2", "canary3", "canary4"} {
		if strings.Contains(text, leaked) {
			t.Errorf("%s was not masked: %s", leaked, text)
		}
	}
	if n != 4 {
		t.Errorf("Mask counted %d values, want 4 (Config.OnBuild and three History instructions)", n)
	}
	for _, kept := range []string{"keep1", "keep2", "keep3", "keep4", "keep5", "LOG_LEVEL=info"} {
		if !strings.Contains(text, kept) {
			t.Errorf("%s must be shown (out of scope, or not sensitive): %s", kept, text)
		}
	}
	if !strings.Contains(text, "/bin/sh -c #(nop)  ENV API_TOKEN=********") || !strings.Contains(text, "ARG SECRET_KEY=********") || !strings.Contains(text, "RUN |1 DB_PASSWORD=******** /bin/sh -c make # buildkit") {
		t.Errorf("the instructions are not masked in place: %s", text)
	}
}

// A configured pattern applies to the instructions as it does to the variables.
func TestTheImageInspectInstructionsFollowTheConfiguredPatterns(t *testing.T) {
	src := inspectSource(t, pinEngine(t, engine.Podman))
	raw := `[{"History":[{"created_by":"ENV INTERNAL_URL=http://corp.example"}]}]`

	matcher, err := secretenv.New([]string{"INTERNAL_URL"})
	if err != nil {
		t.Fatalf("secretenv.New = %v", err)
	}
	out, n, err := src.Mask([]byte(raw), matcher)
	if err != nil || n != 1 || strings.Contains(string(out), "corp.example") {
		t.Errorf("Mask = %q, %d, %v, want the configured value hidden once", out, n, err)
	}
}

// S9 fails closed: the classic builder records a RUN with build arguments as separate elements of
// ContainerConfig.Cmd, and the ENV instruction as `#(nop) ` then `ENV A=b`. The Cmd is read as a
// whole, the count says so (`m` is lit) and both engines get the same answer.
func TestTheImageInspectReadsContainerConfigCmdAsAWhole(t *testing.T) {
	cases := map[string]struct {
		cmd, want string
		hidden    int
	}{
		"a build argument":              {`["|1","API_TOKEN=canary","/bin/sh","-c","make"]`, `["|1","API_TOKEN=********","/bin/sh","-c","make"]`, 1},
		"two, one sensitive":            {`["|2","A=1","API_TOKEN=canary","/bin/sh","-c","x"]`, `["|2","A=1","API_TOKEN=********","/bin/sh","-c","x"]`, 1},
		"a count beyond the elements":   {`["|3","A=1","API_TOKEN=canary"]`, `["|3","A=1","API_TOKEN=********"]`, 1},
		"ENV in two elements":           {`["/bin/sh","-c","#(nop) ","ENV API_TOKEN=canary"]`, `["/bin/sh","-c","#(nop) ","ENV API_TOKEN=********"]`, 1},
		"ENV in one element":            {`["/bin/sh","-c","#(nop) ENV API_TOKEN=canary"]`, `["/bin/sh","-c","#(nop) ENV API_TOKEN=********"]`, 1},
		"a plain command is left alone": {`["/bin/sh","-c","make"]`, `["/bin/sh","-c","make"]`, 0},
	}
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		src := inspectSource(t, shape)
		for name, c := range cases {
			t.Run(name, func(t *testing.T) {
				raw := `[{"Id":"x","ContainerConfig":{"Cmd":` + c.cmd + `}}]`

				out, n, err := src.Mask([]byte(raw), nil)

				if err != nil {
					t.Fatalf("Mask = %v", err)
				}
				if want := `[{"Id":"x","ContainerConfig":{"Cmd":` + c.want + `}}]`; string(out) != want || n != c.hidden {
					t.Errorf("Mask = %s, %d\nwant   %s, %d", out, n, want, c.hidden)
				}
			})
		}
	})
}
