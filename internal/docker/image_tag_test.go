package docker

import (
	"errors"
	"fmt"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-49 (DEVDESK-860), the engine's half of "Add tag": TagImage(source, target) is what
// the Images tab runs when the user gives an image a second name. Until now only the
// verified pull used it (imagepull.Deps.Tag, `tag <repo>@<digest> <ref>`), and nothing
// pinned its argv or its failures.
//
// What these tests hold:
//
//   - the argv is exactly `tag <source> <target>` on Docker AND Podman: no `--`, no
//     option, no `image tag`, no second call (the views freeze the source as an image
//     ID, so the verb must not resolve anything on its own);
//   - a source or a target that is empty or starts with a dash is refused BEFORE any
//     argv is built (defense in depth, like OC-21's ErrInvalidLaunchOption: the view
//     validates the reference with imagepull.ValidateReference, but an exported
//     function that takes two strings must not trust every caller). docker cannot
//     import imagepull, so only the shape that would read as a flag is checked here;
//   - an engine that cannot be asked is typed (OC-24): the error carries an
//     *UnavailableError whose UserMessage is the fixed sentence of its class, so a view
//     never has to show the engine's text. TagImage used to return the raw
//     `docker tag failed: <output>` for it.
//
// No test here calls t.Parallel (the runner is a package variable).

const (
	tagSourceID = "a1a1a1a1a1a1"
	tagTarget   = "registry.example.com:5000/team/web:dev"
)

func TestTagImageRunsTheBareTagVerbOnBothEngines(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		s := stubStrict(t, reply{argv: []string{"tag", tagSourceID, tagTarget}})

		if err := TagImage(tagSourceID, tagTarget); err != nil {
			t.Fatalf("%s: TagImage() error = %v", shape.Name, err)
		}
		if len(s.calls) != 1 {
			t.Errorf("%s: %d engine calls, want exactly the one `tag`: %v", shape.Name, len(s.calls), allArgs(s))
		}
	})
}

func TestTagImageRefusesAnArgumentThatReadsAsAFlagBeforeBuildingAnArgv(t *testing.T) {
	cases := []struct{ name, source, target string }{
		{"a source that starts with a dash", "-x", tagTarget},
		{"a source that is an option with a value", "--force=1", tagTarget},
		{"a target that starts with a dash", tagSourceID, "-x"},
		{"a target that is the end-of-options mark", tagSourceID, "--"},
		{"an empty source", "", tagTarget},
		{"an empty target", tagSourceID, ""},
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				// No reply declared: a strict stub fails the test on any call.
				s := stubStrict(t)

				err := TagImage(tt.source, tt.target)

				if err == nil {
					t.Errorf("TagImage(%q, %q) = nil, want a refusal", tt.source, tt.target)
				}
				if len(s.calls) != 0 {
					t.Errorf("TagImage(%q, %q) reached the engine: %v", tt.source, tt.target, allArgs(s))
				}
			})
		}
	})
}

// An engine that cannot be asked is a typed error with a fixed sentence per class and
// per engine, whichever words the engine used (the probed texts of
// unavailable_probe_test.go, never a guessed one).
func TestTagImageTypesAnEngineThatCannotBeAsked(t *testing.T) {
	cases := []struct {
		name   string
		engine string
		out    string
		want   Unavailability
	}{
		{"docker, the daemon does not answer", engine.Docker, dkAText, EngineUnreachable},
		{"docker, the socket refuses this user", engine.Docker, dkC, EnginePermissionDenied},
		{"podman, the socket does not answer", engine.Podman, fmt.Sprintf(pmA, "/run/user/2000/podman/podman.sock", causeRefused), EngineUnreachable},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			useEngine(t, tt.engine)
			stubStrict(t, reply{argv: []string{"tag", tagSourceID, tagTarget}, out: tt.out, err: errExit})

			err := TagImage(tagSourceID, tagTarget)

			var unavailable *UnavailableError
			if !errors.As(err, &unavailable) {
				t.Fatalf("TagImage() error = %v (%T), want an *UnavailableError in the chain", err, err)
			}
			if unavailable.Reason != tt.want {
				t.Errorf("Reason = %v, want %v", unavailable.Reason, tt.want)
			}
			if message, ok := UnavailableMessage(err); !ok || message == "" {
				t.Errorf("UnavailableMessage() = %q, %v, want the fixed sentence", message, ok)
			}
		})
	}
}

// A binary that is absent is the same typed error, found before any argv is built.
func TestTagImageSaysWhenTheEngineBinaryIsAbsent(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		s := stub(t, &stubRunner{missing: true})

		err := TagImage(tagSourceID, tagTarget)

		var unavailable *UnavailableError
		if !errors.As(err, &unavailable) || unavailable.Reason != EngineNotFound {
			t.Errorf("%s: TagImage() error = %v, want EngineNotFound", shape.Name, err)
		}
		if len(s.calls) != 0 {
			t.Errorf("%s: an absent binary was asked for %v", shape.Name, s.calls)
		}
	})
}

// A failure no class explains stays a plain failure: the view says its own fixed
// sentence and logs the rest.
func TestAnUnclassifiedTagFailureIsNotAnUnavailableEngine(t *testing.T) {
	stubStrict(t, reply{
		argv: []string{"tag", tagSourceID, tagTarget},
		out:  "Error response from daemon: No such image: " + tagSourceID,
		err:  errExit,
	})

	err := TagImage(tagSourceID, tagTarget)

	if err == nil {
		t.Fatal("TagImage() = nil, want the engine's failure")
	}
	var unavailable *UnavailableError
	if errors.As(err, &unavailable) {
		t.Errorf("a refused tag was read as an unavailable engine: %v", err)
	}
}
