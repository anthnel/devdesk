package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-42 (DEVDESK-853), the engine half: the JSON of an image, read with ONE
// `image inspect <id>` per opening of the viewer, by the identifier of the image and by
// nothing else.
//
// THE ENGINE'S OUTPUT IS HAND-WRITTEN, NOT RECORDED. No `image inspect` exchange of a whole
// document exists in internal/enginefixture/fixtures (campaigns containers, images, launch,
// networks, volumes) and none in docs/measurements (the ones there read a --format of one
// field). The two documents below carry the shape the documentation and the OC-13 inspect
// give (an array of one object; docker: Config and, on the classic image store,
// ContainerConfig; podman: Config, a top-level Labels and a History). They are NOT versioned
// fixtures and must be replaced by a recording (`mise run engine-contract:record`, scenario
// `images/inspect`, docker 29.10.1 and 28.5.2, podman 6.2.1 and 5.8.11), the same follow-up as
// the history of OC-41 (DEVDESK-962). Until then the criterion "formats of Docker and Podman,
// N and N-1" is NOT RECORDED for OC-42.
//
// The contract these tests pin (TO CONFIRM against the recording):
//
//   - the function is InspectImageContext(ctx, id) ([]byte, error), next to
//     ImageHistoryContext (image_history.go): the ID is validated (IsImageID) BEFORE any
//     argv is built, a malformed one gives ErrInvalidImageID and the engine is never started;
//   - argv: `image inspect <id>` with the `sha256:` prefix removed, as image_history.go does,
//     and NO --format: the document is the engine's own JSON, the one the viewer shows;
//   - the result is stdout only (a warning on stderr never lands in the document);
//   - Error() holds no word of the engine and none of the document (readFailure): the view
//     logs docker.LogText(err) and the footer says a fixed sentence;
//   - the seams are global (the runner, the current engine): none of these tests calls
//     t.Parallel.

const imageInspectCanary = "SECRET=canary-in-an-image-inspect"

// imageInspectDoc is what the fake engine prints for an image, hand-written (see above).
// The canary sits in Config.Env, where a failure must not repeat it.
func imageInspectDoc(shape engine.Shape) string {
	id := "sha256:" + historyID64
	if shape.Name == engine.Podman {
		id = historyID64
	}
	return `[
    {
        "Id": "` + id + `",
        "RepoTags": ["nginx:1.27"],
        "Config": {
            "User": "nginx",
            "Env": ["` + imageInspectCanary + `", "PATH=/usr/local/bin"],
            "Cmd": ["nginx", "-g", "daemon off;"]
        }
    }
]
`
}

func wholeImageInspectArgv(id string) []string {
	return []string{"image", "inspect", strings.TrimPrefix(id, "sha256:")}
}

// Criterion 1 and the constraint "one call": the exact argv on both engines, the document
// returned byte for byte, and the three spellings of an ID the package reads elsewhere.
func TestInspectImageAsksTheEngineOnceByID(t *testing.T) {
	for _, id := range []string{historyID12, historyID64, "sha256:" + historyID64} {
		t.Run(id, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				doc := imageInspectDoc(shape)
				s := stubStrict(t, reply{argv: wholeImageInspectArgv(id), out: doc})

				got, err := InspectImageContext(context.Background(), id)
				if err != nil {
					t.Fatalf("InspectImageContext(%q) = %v, want the document", id, err)
				}

				if string(got) != doc {
					t.Errorf("the document was changed on its way:\n got: %q\nwant: %q", got, doc)
				}
				if len(s.calls) != 1 {
					t.Errorf("the engine was started %d times, want exactly one `image inspect`: %+v", len(s.calls), s.calls)
				}
				var parsed []map[string]any
				if err := json.Unmarshal(got, &parsed); err != nil {
					t.Errorf("the result is not the engine's JSON array: %v", err)
				}
			})
		})
	}
}

// S1: an identifier that is not an image ID never reaches the engine, and it never reaches an
// option position (the strict stub has no declared argv, so any call fails the test).
func TestInspectImageRefusesAMalformedIDBeforeAnyCall(t *testing.T) {
	bad := []string{
		"", "nginx:1.27", "abc", "E1E1E1E1E1E1", "e1e1e1e1e1e", // empty, a reference, short, upper case, 11 digits
		"-f", "--help", "--format={{json .}}", "-H=tcp://evil", // an option
		historyID12 + " --all", historyID12 + ";rm", historyID12 + "\n", "\n" + historyID12, // glued text
		"<none>", "<missing>", "sha256:", "../" + historyID12,
	}
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, id := range bad {
			t.Run(strings.ReplaceAll(id, "\n", `\n`), func(t *testing.T) {
				s := stubStrict(t)
				got, err := InspectImageContext(context.Background(), id)
				if !errors.Is(err, ErrInvalidImageID) {
					t.Errorf("InspectImageContext(%q) error = %v, want one wrapping ErrInvalidImageID", id, err)
				}
				if len(got) != 0 {
					t.Errorf("InspectImageContext(%q) returned %d bytes for a malformed ID", id, len(got))
				}
				if len(s.calls) != 0 {
					t.Errorf("the engine was asked for a malformed ID %q: %+v", id, s.calls)
				}
			})
		}
	})
}

// The `...Context` convention and Rule 110: a cancelled context asks the engine nothing, and
// the context is the one the runner is handed, so a quit stops the read.
func TestInspectImageHonoursItsContext(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		s := stubStrict(t)
		if _, err := InspectImageContext(cancelled, historyID12); !errors.Is(err, context.Canceled) {
			t.Errorf("a cancelled context gave %v, want one wrapping context.Canceled", err)
		}
		if len(s.calls) != 0 {
			t.Errorf("a cancelled context still asked the engine: %+v", s.calls)
		}

		type key struct{}
		ctx := context.WithValue(context.Background(), key{}, "marker")
		s = stubStrict(t, reply{argv: wholeImageInspectArgv(historyID12), out: imageInspectDoc(shape)})
		if _, err := InspectImageContext(ctx, historyID12); err != nil {
			t.Fatalf("InspectImageContext = %v", err)
		}
		if len(s.calls) != 1 || s.calls[0].Ctx == nil || s.calls[0].Ctx.Value(key{}) != "marker" {
			t.Errorf("the runner was not handed the caller's context: %+v", s.calls)
		}
	})
}

// OC-24: an engine that is not there is the typed unavailability, and nothing else is run.
func TestInspectImageWithNoEngineIsUnavailable(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		stub(t, &stubRunner{missing: true})

		_, err := InspectImageContext(context.Background(), historyID12)

		var unavailable *UnavailableError
		if !errors.As(err, &unavailable) || unavailable.Reason != EngineNotFound {
			t.Fatalf("error = %v, want an *UnavailableError of reason EngineNotFound", err)
		}
	})
}

// A failure is an error and no bytes. What the engine printed (its stderr, and a stdout that
// holds the document) stays out of Error(): the view puts Error() in front of the user and
// logs LogText, and the document carries Config.Env.
func TestInspectImageFailureHoldsNoEngineTextAndNoDocument(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		boom := &exec.ExitError{Stderr: []byte("Error response from daemon: No such image: " + historyID12 + " " + imageInspectCanary + "\n")}
		stubStrict(t, reply{argv: wholeImageInspectArgv(historyID12), out: imageInspectDoc(shape), err: boom})

		got, err := InspectImageContext(context.Background(), historyID12)

		if err == nil || len(got) != 0 {
			t.Fatalf("got %d bytes and error %v, want no byte and an error", len(got), err)
		}
		if strings.Contains(err.Error(), imageInspectCanary) || strings.Contains(err.Error(), "canary") {
			t.Errorf("Error() = %q, want none of the engine's text nor of the document", err.Error())
		}
		if !strings.Contains(err.Error(), "image inspect") {
			t.Errorf("Error() = %q, want it to name the command (`image inspect`)", err.Error())
		}
	})
}

// A classified unavailability keeps its sentence and its redacted cause (OC-24), never the
// document. The texts are the probed ones of unavailable_probe_test.go (docker 29 and podman 6).
func TestInspectImageOfAnUnreachableEngineIsTyped(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stderr := fmt.Sprintf(dkA, "unix:///var/run/docker.sock")
		if shape.Name == engine.Podman {
			stderr = fmt.Sprintf(pmA, "/run/user/2000/podman/podman.sock", causeNoSocket)
		}
		stubStrict(t, reply{argv: wholeImageInspectArgv(historyID12), err: &exec.ExitError{Stderr: []byte(stderr)}})

		_, err := InspectImageContext(context.Background(), historyID12)

		var unavailable *UnavailableError
		if !errors.As(err, &unavailable) || unavailable.Reason != EngineUnreachable {
			t.Fatalf("error = %v, want an *UnavailableError of reason EngineUnreachable", err)
		}
	})
}
