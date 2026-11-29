package docker

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
)

// OC-41 (DEVDESK-852), the engine half: the layers of an image, read with ONE
// `image history` per image opened, never one call per row.
//
// THE FORMAT IS NOT RECORDED YET. No `image history` exchange exists in
// internal/enginefixture/fixtures (campaigns containers, images, launch, networks,
// volumes) and none in docs/measurements, so criterion 4 ("the formats of Docker and
// Podman, N and N-1, come from the fixtures") cannot be met by this file. What the
// samples below carry is the shape the docker and podman documentation give
// (`docker image history --format` prints the fields ID, CreatedAt, CreatedBy, Size;
// `--human=false` prints the size in bytes; a layer the engine no longer holds an image
// for has the ID <missing>), written by hand. They are NOT versioned fixtures and must be
// replaced by a recording (`mise run engine-contract:record`, scenario `images/history`,
// docker 29.10.1 and 28.5.2, podman 6.2.1 and 5.8.11), which is the follow-up story
// DEVDESK-962; TestImageHistoryReadsTheRecordedFixtures starts running as soon as those exist.
//
// The contract these tests pin (TO CONFIRM against the recording):
//
//   - argv: `image history --no-trunc --human=false --format <Templates.ImageHistory> <id>`.
//     --no-trunc because the engine cuts CreatedBy at 45 characters otherwise, --human=false
//     so the size is a number of bytes the footer can add up;
//   - the template prints one line per layer, newest first (the engine's order), four
//     tab-separated fields in this order: ID, CreatedAt, Size, CreatedBy. CreatedBy is the
//     last one, so a tab inside it cannot shift the others;
//   - the seams are global (the runner, the current engine): none of these tests calls
//     t.Parallel.

const (
	historyID12 = "e1e1e1e1e1e1"
	historyID64 = "e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1"
)

// historyArgv is the argv of one read, for the engine of shape.
func historyArgv(shape engine.Shape, id string) []string {
	return []string{"image", "history", "--no-trunc", "--human=false", "--format", shape.Templates.ImageHistory, id}
}

// historyText is what the fake engine prints for a three-layer image (hand-written,
// NOT recorded: see the header of this file).
const historyText = "sha256:" + historyID64 + "\t2024-06-12T21:11:51Z\t0\tCMD [\"nginx\" \"-g\" \"daemon off;\"]\n" +
	"<missing>\t2024-06-12T21:11:51Z\t4620\tCOPY 30-tune-worker-processes.sh /docker-entrypoint.d # buildkit\n" +
	"<missing>\t2024-05-29T21:19:05+02:00\t124998000\t/bin/sh -c #(nop) ADD file:abc123 in / \n"

// OC-41, criterion 4: both engines have a template, and it prints what the parser reads.
func TestEveryEngineDeclaresAnImageHistoryTemplate(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		tpl := shape.Templates.ImageHistory
		if tpl == "" {
			t.Fatal("Templates.ImageHistory is empty: `--format \"\"` would print blank rows")
		}
		fields := strings.Split(tpl, "\t")
		if len(fields) != 4 {
			t.Fatalf("template %q has %d tab-separated fields, want 4 (ID, CreatedAt, Size, CreatedBy)", tpl, len(fields))
		}
		for i, want := range []string{".ID", ".Created", ".Size", ".CreatedBy"} {
			if !strings.Contains(fields[i], want) {
				t.Errorf("field %d of the template is %q, want it to read %s", i, fields[i], want)
			}
		}
		// The size comes as bytes only when --human=false is on the argv; a template that
		// wanted the human form would sum "7.08MB" strings.
		if strings.Contains(tpl, "CreatedSince") {
			t.Errorf("template %q reads CreatedSince, a relative time the footer cannot date", tpl)
		}
	})
}

// Criterion 1 and the constraints: ONE history per image, by ID, with the exact argv, on
// both engines, and the engine's order kept (newest first).
func TestImageHistoryAsksTheEngineOnceForOneImage(t *testing.T) {
	for _, id := range []string{historyID12, historyID64} {
		t.Run(id, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				s := stubStrict(t, reply{argv: historyArgv(shape, id), out: historyText})

				layers, err := ImageHistoryContext(context.Background(), id)
				if err != nil {
					t.Fatalf("ImageHistoryContext(%q) = %v, want the layers", id, err)
				}

				if len(s.calls) != 1 {
					t.Errorf("the engine was started %d times, want exactly one `image history`: %+v", len(s.calls), s.calls)
				}
				if len(layers) != 3 {
					t.Fatalf("%d layers, want 3: %+v", len(layers), layers)
				}
				if got := layers[0].CreatedBy; got != `CMD ["nginx" "-g" "daemon off;"]` {
					t.Errorf("first layer CreatedBy = %q, want the engine's first line (newest first)", got)
				}
				if got := layers[2].CreatedBy; !strings.Contains(got, "ADD file:abc123 in /") {
					t.Errorf("last layer CreatedBy = %q, want the engine's last line", got)
				}
			})
		})
	}
}

// Criterion 4 and S1: the identifier is validated BEFORE any argv is built (the strict
// stub has no declared argv, so any call fails the test and names it), and a malformed
// one never reaches an option position.
func TestImageHistoryRefusesAMalformedIDBeforeAnyCall(t *testing.T) {
	bad := []string{
		"", "nginx:1.27", "abc", "E1E1E1E1E1E1", "e1e1e1e1e1e", // empty, a reference, short, upper case, 11 digits
		"-f", "--help", "--all", "-H=tcp://evil", // an option
		historyID12 + " --all", historyID12 + ";rm", historyID12 + "\n", "\n" + historyID12, // glued text
		"<none>", "<missing>", "sha256:", "../" + historyID12,
	}
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, id := range bad {
			t.Run(strings.ReplaceAll(id, "\n", `\n`), func(t *testing.T) {
				s := stubStrict(t) // no reply declared: any call is a failure
				layers, err := ImageHistoryContext(context.Background(), id)
				if !errors.Is(err, ErrInvalidImageID) {
					t.Errorf("ImageHistoryContext(%q) error = %v, want one wrapping ErrInvalidImageID", id, err)
				}
				if len(layers) != 0 {
					t.Errorf("ImageHistoryContext(%q) returned %d layers for a malformed ID", id, len(layers))
				}
				if len(s.calls) != 0 {
					t.Errorf("the engine was asked for a malformed ID %q: %+v", id, s.calls)
				}
			})
		}
	})
}

// Rule 110 and the repository's `...Context` convention: a cancelled context asks the
// engine nothing, and the context is the one the runner is handed, so a quit stops the read.
func TestImageHistoryHonoursItsContext(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		s := stubStrict(t)
		if _, err := ImageHistoryContext(cancelled, historyID12); !errors.Is(err, context.Canceled) {
			t.Errorf("a cancelled context gave %v, want one wrapping context.Canceled", err)
		}
		if len(s.calls) != 0 {
			t.Errorf("a cancelled context still asked the engine: %+v", s.calls)
		}

		type key struct{}
		ctx := context.WithValue(context.Background(), key{}, "marker")
		s = stubStrict(t, reply{argv: historyArgv(shape, historyID12), out: historyText})
		if _, err := ImageHistoryContext(ctx, historyID12); err != nil {
			t.Fatalf("ImageHistoryContext = %v", err)
		}
		if len(s.calls) != 1 || s.calls[0].Ctx == nil || s.calls[0].Ctx.Value(key{}) != "marker" {
			t.Errorf("the runner was not handed the caller's context: %+v", s.calls)
		}
	})
}

// OC-24: an engine that is not there is the typed unavailability, and nothing else is run.
func TestImageHistoryWithNoEngineIsUnavailable(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		stub(t, &stubRunner{missing: true})

		_, err := ImageHistoryContext(context.Background(), historyID12)

		var unavailable *UnavailableError
		if !errors.As(err, &unavailable) || unavailable.Reason != EngineNotFound {
			t.Fatalf("error = %v, want an *UnavailableError of reason EngineNotFound", err)
		}
	})
}

// A refusal of the engine is an error and no layers, and what it says stays out of the
// error text (the logs have it, `LogText`): the view puts Error() in front of the user.
func TestImageHistoryFailureIsAnErrorAndShowsNoEngineText(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		const secret = "SECRET=canary-in-a-stderr"
		boom := &exec.ExitError{Stderr: []byte("Error response from daemon: No such image: " + historyID12 + " " + secret + "\n")}
		stubStrict(t, reply{argv: historyArgv(shape, historyID12), err: boom})

		layers, err := ImageHistoryContext(context.Background(), historyID12)

		if err == nil || len(layers) != 0 {
			t.Fatalf("got %d layers and error %v, want no layer and an error", len(layers), err)
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("Error() = %q, want none of the engine's text", err.Error())
		}
		if !strings.Contains(err.Error(), "image history") {
			t.Errorf("Error() = %q, want it to name the command (`image history`)", err.Error())
		}
	})
}

// Criterion 4 (tolerance): output that holds text but no layer is an engine that did not
// obey --format (the default table, an error on stdout). It is refused rather than shown as
// "no layers", which would say something false about the image.
func TestImageHistoryReadsNothingFromAnUnreadableOutput(t *testing.T) {
	table := "IMAGE          CREATED        CREATED BY                                      SIZE      COMMENT\n" +
		"e1e1e1e1e1e1   2 weeks ago    /bin/sh -c #(nop)  CMD [\"nginx\"]               0B        \n"
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{argv: historyArgv(shape, historyID12), out: table})

		layers, err := ImageHistoryContext(context.Background(), historyID12)

		if err == nil {
			t.Fatalf("got %d layers and no error from an output with no tab-separated layer", len(layers))
		}
	})
}

// A real answer that holds nothing is not an error: an image may have no history row.
func TestImageHistoryOfNothingIsNoLayers(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		stubStrict(t, reply{argv: historyArgv(shape, historyID12), out: "\n"})

		layers, err := ImageHistoryContext(context.Background(), historyID12)

		if err != nil || len(layers) != 0 {
			t.Errorf("got %d layers and error %v from a blank answer, want none and nil", len(layers), err)
		}
	})
}

// ParseImageHistory is tolerant: what it cannot read is absent, never a failure and never
// a zero (an unknown size is not a 0-byte layer, an unknown date is not 1970).
func TestParseImageHistory(t *testing.T) {
	june := time.Date(2024, 6, 12, 21, 11, 51, 0, time.UTC)
	tests := []struct {
		name string
		out  string
		want []ImageLayer
	}{
		{
			name: "a built layer, an empty one and an imported one",
			out:  historyText,
			want: []ImageLayer{
				{ID: "sha256:" + historyID64, CreatedAt: june, Size: 0, SizeKnown: true, CreatedBy: `CMD ["nginx" "-g" "daemon off;"]`},
				{ID: "<missing>", CreatedAt: june, Size: 4620, SizeKnown: true, CreatedBy: "COPY 30-tune-worker-processes.sh /docker-entrypoint.d # buildkit"},
				{ID: "<missing>", CreatedAt: time.Date(2024, 5, 29, 19, 19, 5, 0, time.UTC), Size: 124998000, SizeKnown: true, CreatedBy: "/bin/sh -c #(nop) ADD file:abc123 in /"},
			},
		},
		{
			name: "a date with fractions, a Unix date",
			out: historyID12 + "\t2024-06-12T21:11:51.123456789Z\t10\tRUN a\n" +
				historyID12 + "\t1718226711\t11\tRUN b\n",
			want: []ImageLayer{
				{ID: historyID12, CreatedAt: time.Date(2024, 6, 12, 21, 11, 51, 123456789, time.UTC), Size: 10, SizeKnown: true, CreatedBy: "RUN a"},
				{ID: historyID12, CreatedAt: time.Unix(1718226711, 0), Size: 11, SizeKnown: true, CreatedBy: "RUN b"},
			},
		},
		{
			name: "a date and a size that cannot be read",
			out:  "<missing>\tlast Tuesday\tN/A\tRUN true\n<missing>\t\t\tRUN false\n<missing>\t2024-06-12T21:11:51Z\t-5\tRUN neg\n",
			want: []ImageLayer{
				{ID: "<missing>", CreatedBy: "RUN true"},
				{ID: "<missing>", CreatedBy: "RUN false"},
				{ID: "<missing>", CreatedAt: june, CreatedBy: "RUN neg"},
			},
		},
		{
			name: "CRLF line ends and blank lines",
			out:  "\r\n" + historyID12 + "\t2024-06-12T21:11:51Z\t7\tRUN a\r\n\r\n" + historyID12 + "\t2024-06-12T21:11:51Z\t8\tRUN b\r\n",
			want: []ImageLayer{
				{ID: historyID12, CreatedAt: june, Size: 7, SizeKnown: true, CreatedBy: "RUN a"},
				{ID: historyID12, CreatedAt: june, Size: 8, SizeKnown: true, CreatedBy: "RUN b"},
			},
		},
		{
			name: "a line that is not a layer is left out and the others are read",
			out:  "this is not a layer\n" + historyID12 + "\t2024-06-12T21:11:51Z\t7\tRUN a\n",
			want: []ImageLayer{
				{ID: historyID12, CreatedAt: june, Size: 7, SizeKnown: true, CreatedBy: "RUN a"},
			},
		},
		{
			name: "no output",
			out:  "",
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseImageHistory([]byte(tt.out))
			if len(got) != len(tt.want) {
				t.Fatalf("%d layers, want %d: %+v", len(got), len(tt.want), got)
			}
			for i := range tt.want {
				g, w := got[i], tt.want[i]
				if g.ID != w.ID || g.Size != w.Size || g.SizeKnown != w.SizeKnown || g.CreatedBy != w.CreatedBy || !g.CreatedAt.Equal(w.CreatedAt) {
					t.Errorf("layer %d = %+v, want %+v", i, g, w)
				}
			}
		})
	}
}

// CreatedBy is the last field: a tab inside it neither shifts the fields nor loses what
// follows. (Docker turns a tab into a space itself; podman is not known to.)
func TestParseImageHistoryKeepsATabInsideCreatedBy(t *testing.T) {
	got := ParseImageHistory([]byte(historyID12 + "\t2024-06-12T21:11:51Z\t7\tRUN echo\tone\ttwo\n"))

	if len(got) != 1 {
		t.Fatalf("%d layers, want 1: %+v", len(got), got)
	}
	if got[0].Size != 7 || !got[0].SizeKnown {
		t.Errorf("the size = %d (known %v), want 7: the tabs of the command shifted the fields", got[0].Size, got[0].SizeKnown)
	}
	for _, word := range []string{"echo", "one", "two"} {
		if !strings.Contains(got[0].CreatedBy, word) {
			t.Errorf("CreatedBy = %q, lost %q", got[0].CreatedBy, word)
		}
	}
}

// The text of a layer is kept as the engine printed it: cleaning it for the screen is the
// view's job (components.Printable), and a parser that did it would hide what the engine said
// from the view's own test.
func TestParseImageHistoryDoesNotRewriteTheCommand(t *testing.T) {
	const command = "RUN echo \x1b[31mred\x1b[0m \u202edcba"
	got := ParseImageHistory([]byte(historyID12 + "\t2024-06-12T21:11:51Z\t7\t" + command + "\n"))

	if len(got) != 1 || got[0].CreatedBy != command {
		t.Errorf("CreatedBy = %+v, want the engine's text byte for byte", got)
	}
}

// Criterion 4: the recorded fixtures of the campaign `images`, scenario `history`, replayed
// byte for byte. NOT RUNNING YET: no such fixture is versioned (see the header). It skips
// with its reason rather than passing on nothing; once the recording lands it fails on any
// engine whose recorded output the parser cannot read.
func TestImageHistoryReadsTheRecordedFixtures(t *testing.T) {
	all, err := enginefixture.Load("images")
	if err != nil {
		t.Fatalf("loading the recorded image fixtures: %v", err)
	}
	ran := 0
	for _, c := range launchConfigs {
		for _, f := range enginefixture.ForConfig(all, c.tool, c.version, c.mode) {
			if f.Scenario != "history" {
				continue
			}
			ran++
			t.Run(f.Name, func(t *testing.T) {
				argv := f.Exchange.Argv
				if len(argv) < 2 || !slices.Equal(argv[:2], []string{"image", "history"}) {
					t.Fatalf("the fixture was recorded with %q, want an `image history`", argv)
				}
				usingEngine(t, string(f.Meta.Tool))
				useFixtures(t, f)

				layers, err := ImageHistoryContext(context.Background(), argv[len(argv)-1])

				if err != nil {
					t.Fatalf("ImageHistoryContext on the recording = %v", err)
				}
				if len(layers) == 0 {
					t.Fatal("no layer read from the recorded output")
				}
				for i, l := range layers {
					if strings.TrimSpace(l.CreatedBy) == "" {
						t.Errorf("layer %d has no CreatedBy: %+v", i, l)
					}
					if !l.SizeKnown {
						t.Errorf("layer %d has an unreadable size: %+v", i, l)
					}
				}
			})
		}
	}
	if ran == 0 {
		t.Skip("OC-41, criterion 4: no `images/history` fixture is versioned yet; record docker 29.10.1 and 28.5.2 and podman 6.2.1 and 5.8.11 (mise run engine-contract:record) so the formats come from the engines and not from this file")
	}
}
