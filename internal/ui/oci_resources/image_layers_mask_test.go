package ociresources

import (
	"testing"

	"github.com/anthnel/devdesk/internal/secretenv"
)

// OC-41 (DEVDESK-852), criterion 2: a sensitive value in the instruction that made a layer
// is hidden by the rules of OC-12 (secretenv: the default patterns plus the context's
// `containers.sensitive_env`), with the mask of OC-13 (`********`, one length whatever the
// secret's, since a length is a hint).
//
// Where the instructions come from. `image history` prints, per layer, the instruction that
// made it: `ENV NAME=value` and `ARG NAME=value` on a BuildKit build, the same behind
// `/bin/sh -c #(nop)  ` on the legacy builder, and, for a RUN that received build arguments,
// a `|N NAME=value ... ` prefix before `/bin/sh -c`. These shapes are what the docker and
// podman documentation and the images they build show; NONE of them is a recorded fixture
// (see the header of internal/docker/image_history_test.go). To confirm with the recording.
//
// What is NOT hidden, on purpose: a secret inside the free text of a RUN (`curl -H "Authorization:
// ..."`, `export TOKEN=...`). The pass reads assignments, not shell, and the footer says it
// can miss secrets. These tests pin only what must be hidden, never that the rest is left.

func TestMaskLayerCommand(t *testing.T) {
	configured, err := secretenv.New([]string{"INTERNAL_URL"})
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	tests := []struct {
		name    string
		command string
		matcher *secretenv.Matcher
		want    string
		count   int
	}{
		{"buildkit ENV", "ENV API_TOKEN=hunter2", nil, "ENV API_TOKEN=********", 1},
		{"legacy builder ENV", "/bin/sh -c #(nop)  ENV API_TOKEN=hunter2", nil, "/bin/sh -c #(nop)  ENV API_TOKEN=********", 1},
		{"ARG with a value", "ARG DB_PASSWORD=hunter2", nil, "ARG DB_PASSWORD=********", 1},
		{"legacy builder ARG", "/bin/sh -c #(nop)  ARG DB_PASSWORD=hunter2", nil, "/bin/sh -c #(nop)  ARG DB_PASSWORD=********", 1},
		{"ARG with no value has nothing to hide", "ARG DB_PASSWORD", nil, "ARG DB_PASSWORD", 0},
		{"lower case name", "ENV db_password=hunter2", nil, "ENV db_password=********", 1},
		{"a harmless variable is left", "ENV LOG_LEVEL=info", nil, "ENV LOG_LEVEL=info", 0},
		{"a false positive is accepted (OC-12 criterion 2)", "ENV KEYBOARD_LAYOUT=us", nil, "ENV KEYBOARD_LAYOUT=********", 1},
		{"several pairs, only the sensitive one", "ENV LOG_LEVEL=info API_TOKEN=hunter2 PORT=80", nil, "ENV LOG_LEVEL=info API_TOKEN=******** PORT=80", 1},
		{"several sensitive pairs are counted", "ENV A_TOKEN=x B_SECRET=y", nil, "ENV A_TOKEN=******** B_SECRET=********", 2},
		{"the mask has one length whatever the value's", "ENV API_TOKEN=averyveryveryverylongsecretvaluethatwouldgiveitslengthaway", nil, "ENV API_TOKEN=********", 1},
		{"an empty value is masked like any other", "ENV API_TOKEN=", nil, "ENV API_TOKEN=********", 1},
		{"a quoted value is hidden whole, spaces included", `ENV API_TOKEN="hunter2 and more"`, nil, "ENV API_TOKEN=********", 1},
		{"an unquoted value with spaces is hidden up to the next assignment (fail closed)", "ENV API_TOKEN=hunter2 and more LOG_LEVEL=info", nil, "ENV API_TOKEN=******** LOG_LEVEL=info", 1},
		{"build arguments of a RUN", "|2 API_TOKEN=hunter2 VERSION=1 /bin/sh -c make", nil, "|2 API_TOKEN=******** VERSION=1 /bin/sh -c make", 1},
		{"a configured pattern applies", "ENV INTERNAL_URL=http://corp.example", configured, "ENV INTERNAL_URL=********", 1},
		{"the defaults still apply with a configured list", "ENV API_TOKEN=hunter2", configured, "ENV API_TOKEN=********", 1},
		{"without the configured pattern it is not hidden", "ENV INTERNAL_URL=http://corp.example", nil, "ENV INTERNAL_URL=http://corp.example", 0},
		{"an instruction with no assignment", "EXPOSE map[80/tcp:{}]", nil, "EXPOSE map[80/tcp:{}]", 0},
		{"a plain RUN is left as it is", "RUN /bin/sh -c apt-get install -y curl # buildkit", nil, "RUN /bin/sh -c apt-get install -y curl # buildkit", 0},
		{"no command", "", nil, "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, count := maskLayerCommand(tt.command, tt.matcher)
			if got != tt.want || count != tt.count {
				t.Errorf("maskLayerCommand(%q) = %q, %d, want %q, %d", tt.command, got, count, tt.want, tt.count)
			}
		})
	}
}
