package inspectmask

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/secretenv"
)

// upperCommand is a CommandMasker stand-in: it hides the word after "ENV " and counts it.
func upperCommand(command string, _ *secretenv.Matcher) (string, int) {
	if rest, ok := strings.CutPrefix(command, "ENV "); ok && rest != "" {
		return "ENV ********", 1
	}
	return command, 0
}

func TestImageReadsOnlyTheSpotsItNames(t *testing.T) {
	cases := []struct {
		name, raw, want string
		hidden          int
	}{
		{"Config.Env and ContainerConfig.Env", `[{"Config":{"Env":["API_TOKEN=a","X=1"]},"ContainerConfig":{"Env":["API_TOKEN=b"]}}]`,
			`[{"Config":{"Env":["API_TOKEN=********","X=1"]},"ContainerConfig":{"Env":["API_TOKEN=********"]}}]`, 2},
		{"a document that is not wrapped in an array", `{"Config":{"Env":["API_TOKEN=a"]}}`, `{"Config":{"Env":["API_TOKEN=********"]}}`, 1},
		{"an Env anywhere else is left alone", `[{"Labels":{"Env":["API_TOKEN=a"]},"Other":{"Env":["API_TOKEN=a"]},"Config":{"Labels":{"API_TOKEN":"a"}}}]`,
			`[{"Labels":{"Env":["API_TOKEN=a"]},"Other":{"Env":["API_TOKEN=a"]},"Config":{"Labels":{"API_TOKEN":"a"}}}]`, 0},
		{"Config.Cmd and Entrypoint are out of scope", `[{"Config":{"Cmd":["ENV x"],"Entrypoint":["ENV y"]}}]`,
			`[{"Config":{"Cmd":["ENV x"],"Entrypoint":["ENV y"]}}]`, 0},
		{"OnBuild, ContainerConfig.Cmd and History are instructions", `[{"Config":{"OnBuild":["ENV a"]},"ContainerConfig":{"Cmd":["ENV b"]},"History":[{"created_by":"ENV c","comment":"ENV d"}]}]`,
			`[{"Config":{"OnBuild":["ENV ********"]},"ContainerConfig":{"Cmd":["ENV ********"]},"History":[{"created_by":"ENV ********","comment":"ENV d"}]}]`, 3},
		{"Cmd of Config is not ContainerConfig's", `[{"Config":{"Cmd":["ENV a"]}}]`, `[{"Config":{"Cmd":["ENV a"]}}]`, 0},
		{"a RUN with a build argument is read as a whole", `[{"ContainerConfig":{"Cmd":["|1","API_TOKEN=a","/bin/sh","-c","make"]}}]`,
			`[{"ContainerConfig":{"Cmd":["|1","API_TOKEN=********","/bin/sh","-c","make"]}}]`, 1},
		{"only the sensitive one of two build arguments", `[{"ContainerConfig":{"Cmd":["|2","A=1","API_TOKEN=a","/bin/sh","-c","x"]}}]`,
			`[{"ContainerConfig":{"Cmd":["|2","A=1","API_TOKEN=********","/bin/sh","-c","x"]}}]`, 1},
		{"a count that announces more than follows hides what follows", `[{"ContainerConfig":{"Cmd":["|3","API_TOKEN=a","DB_PASSWORD=b"]}}]`,
			`[{"ContainerConfig":{"Cmd":["|3","API_TOKEN=********","DB_PASSWORD=********"]}}]`, 2},
		{"a count that is too large for an int", `[{"ContainerConfig":{"Cmd":["|99999999999999999999","API_TOKEN=a"]}}]`,
			`[{"ContainerConfig":{"Cmd":["|99999999999999999999","API_TOKEN=********"]}}]`, 1},
		{"the arguments end after N elements", `[{"ContainerConfig":{"Cmd":["|1","A=1","API_TOKEN=a"]}}]`,
			`[{"ContainerConfig":{"Cmd":["|1","A=1","API_TOKEN=********"]}}]`, 1},
		{"an assignment on its own", `[{"ContainerConfig":{"Cmd":["API_TOKEN=a","--token=b","LOG=x"]}}]`,
			`[{"ContainerConfig":{"Cmd":["API_TOKEN=********","--token=b","LOG=x"]}}]`, 1},
		{"the ENV form in two elements", `[{"ContainerConfig":{"Cmd":["/bin/sh","-c","#(nop) ","ENV API_TOKEN=a"]}}]`,
			`[{"ContainerConfig":{"Cmd":["/bin/sh","-c","#(nop) ","ENV ********"]}}]`, 1},
		{"a build argument count outside the Cmd is not read", `[{"Config":{"Cmd":["|1","API_TOKEN=a"]}}]`, `[{"Config":{"Cmd":["|1","API_TOKEN=a"]}}]`, 0},
		{"an escaped name comes back written out", `[{"Config":{"Env":["API_TOKEN=é"]}}]`, `[{"Config":{"Env":["API_TOKEN=********"]}}]`, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, n, err := Image([]byte(c.raw), nil, upperCommand)
			if err != nil {
				t.Fatalf("Image = %v", err)
			}
			if string(out) != c.want || n != c.hidden {
				t.Errorf("Image = %s, %d\nwant   %s, %d", out, n, c.want, c.hidden)
			}
		})
	}
}

// The error of a document that cannot be read is one constant: the log quotes it, and the syntax
// error of encoding/json can quote a character of the document.
func TestAnUnreadableDocumentIsRefusedWithAConstantError(t *testing.T) {
	for _, raw := range []string{`[{"Config":{"Env":["API_TOKEN=hunter2" hunter2`, `Error: hunter2`, ``, `[{"Config":`} {
		_, _, err := Image([]byte(raw), nil, upperCommand)
		if err != ErrUnreadable {
			t.Errorf("Image(%q) error = %v, want ErrUnreadable", raw, err)
		}
		if _, _, err := Container([]byte(raw), nil); err != ErrUnreadable {
			t.Errorf("Container(%q) error = %v, want ErrUnreadable", raw, err)
		}
	}
}

func TestAnUnreadableDocumentIsRefusedWithNoOutput(t *testing.T) {
	for name, raw := range map[string]string{
		"cut short": `[{"Config":{"Env":["API_TOKEN=a"`,
		"empty":     ``,
		"not JSON":  `Error: API_TOKEN=a`,
	} {
		t.Run(name, func(t *testing.T) {
			if out, _, err := Image([]byte(raw), nil, upperCommand); err == nil || len(out) != 0 {
				t.Errorf("Image accepted %q and returned %q", raw, out)
			}
			if out, _, err := Container([]byte(raw), nil); err == nil || len(out) != 0 {
				t.Errorf("Container accepted %q and returned %q", raw, out)
			}
		})
	}
}
