package docker

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-45 (DEVDESK-856), the engine half: the size of each volume, read from `system df -v`.
//
// Expected, written from the criteria and the constraints of the story, not read back from the code:
//
//   - ListVolumeSizes is ONE `docker system df -v --format {{json .}}` (never a call per volume, never
//     `volume ls`, never `volume inspect`): it is independent of ListVolumes, so a volume list that
//     works never depends on it and its failure never fails the list. The JSON form was chosen over
//     the `Volumes space usage:` table because the table is fixed-width and read by offsets taken
//     from a header (the very thing images.go warns about), while `{{json .}}` is the documented
//     machine form and the one every other read of this package asks for. The object has a `Volumes`
//     array whose elements carry `Name` and `Size`, a human string (`1.5MB`, `12.3kB`, `0B`, `N/A`);
//   - the result is a VolumeSizes: bytes by name. `0B` is a KNOWN size (docker prints it for a volume that
//     is really empty): it is IN the map, at 0. A volume whose size is not readable is ABSENT, never zero:
//     `N/A` (a driver that cannot say), a negative size, an empty or garbage string, and an element that is
//     not a volume. The map never holds a negative value;
//   - tolerant: one bad element leaves the others; a huge output is read; an output that is not the
//     JSON object (or is empty) is an error, whose text holds no word of the engine;
//   - podman: ErrVolumeSizeUnsupported, with NO engine call (story criterion 2, to be confirmed by
//     OC-01: `podman system df -v` may well have a size per volume, which nobody measured here);
//   - a read that cannot ask the engine is a typed *UnavailableError, exactly like every other read
//     (OC-24), with the label `docker system df`;
//   - a deadline of 5 s of its own (a variable, volumeSizesDeadline), a caller's context that also
//     stops it, and an error that wraps context.DeadlineExceeded / context.Canceled so the view can
//     tell "slow" from "failed".
//
// NOT RECORDED: the JSON below is written by hand from the documented shape of `docker system df -v
// --format {{json .}}` (docker/cli, formatter/disk_usage.go). No docker was reachable to record it;
// to be replaced by a recording (the DEVDESK-962 / 963 model, a follow-up story is to be created).
// No test here calls t.Parallel: the runner and the engine are global.

// volumeSizesArgv is the one invocation the read makes.
func volumeSizesArgv() []string {
	return []string{"system", "df", "-v", "--format", "{{json .}}"}
}

// dfVolumesJSON is the whole object `system df -v --format {{json .}}` prints: the three other
// families are there too and carry sizes that must never be taken for a volume's.
const dfVolumesJSON = `{"BuildCache":[{"ID":"bc1","Size":"900MB","Type":"regular"}],` +
	`"Containers":[{"ID":"c1","Names":"web","Size":"2B (virtual 5MB)"}],` +
	`"Images":[{"ID":"i1","Repository":"nginx","Tag":"1.27","Size":"192MB","UniqueSize":"1.2GB"}],` +
	`"Volumes":[` +
	`{"Driver":"local","Labels":"","Links":"1","Mountpoint":"/var/lib/docker/volumes/pgdata/_data","Name":"pgdata","Scope":"local","Size":"1.5MB"},` +
	`{"Driver":"local","Labels":"a=b","Links":"3","Mountpoint":"/var/lib/docker/volumes/shared/_data","Name":"shared","Scope":"local","Size":"12.3kB"},` +
	`{"Driver":"local","Labels":"","Links":"0","Mountpoint":"/var/lib/docker/volumes/big/_data","Name":"big","Scope":"local","Size":"2.25GB"},` +
	`{"Driver":"local","Labels":"","Links":"0","Mountpoint":"/var/lib/docker/volumes/tiny/_data","Name":"tiny","Scope":"local","Size":"512B"},` +
	`{"Driver":"local","Labels":"","Links":"0","Mountpoint":"/var/lib/docker/volumes/empty/_data","Name":"empty","Scope":"local","Size":"0B"},` +
	`{"Driver":"nfs","Labels":"","Links":"N/A","Mountpoint":"","Name":"remote","Scope":"local","Size":"N/A"}` +
	`]}`

// pinDocker pins docker for the test and puts the engine back afterwards.
func pinDocker(t *testing.T) {
	t.Helper()
	previous := engine.Current()
	t.Cleanup(func() { engine.SetCurrent(previous) })
	useEngine(t, engine.Docker)
}

// ── The shape: one call, one size per readable volume ───────────────────────

func TestListVolumeSizesReadsTheSizeOfEachVolumeWithOneCall(t *testing.T) {
	pinDocker(t)
	s := stubStrict(t, reply{argv: volumeSizesArgv(), out: dfVolumesJSON})

	got, err := ListVolumeSizes()

	if err != nil {
		t.Fatalf("ListVolumeSizes() error = %v", err)
	}
	want := VolumeSizes{"pgdata": 1_500_000, "shared": 12_300, "big": 2_250_000_000, "tiny": 512, "empty": 0}
	if len(got) != len(want) {
		t.Errorf("ListVolumeSizes() = %v, want %v (`empty` is a known zero, `remote` N/A is absent)", got, want)
	}
	for name, size := range want {
		if n, ok := got[name]; !ok || n != size {
			t.Errorf("size of %q = %d (known %v), want %d", name, n, ok, size)
		}
	}
	// The other families of the same object are not volumes.
	for _, name := range []string{"bc1", "c1", "i1", "nginx", "web"} {
		if _, ok := got[name]; ok {
			t.Errorf("%q, a build cache, a container or an image, is in the volume sizes", name)
		}
	}
	if len(s.calls) != 1 {
		t.Errorf("%d engine calls (%v), want exactly one `system df -v`: no volume ls, no call per volume", len(s.calls), s.calls)
	}
}

// What `system df -v` cannot measure is unknown, never zero: `N/A`, a negative size, an empty or
// an unreadable string. A zero would read as an empty volume, a measure nobody made.
func TestAVolumeWithoutAReadableSizeIsAbsentNotZero(t *testing.T) {
	cases := map[string]string{
		"N/A":                 `"N/A"`,
		"negative":            `"-1B"`,
		"minus one":           `"-1"`,
		"empty":               `""`,
		"garbage":             `"lots"`,
		"two decimals points": `"1.2.3MB"`,
		"a unit alone":        `"MB"`,
		"a JSON null":         `null`,
		"a JSON number":       `1500000`,
		"a JSON object":       `{"v":1}`,
	}
	for name, size := range cases {
		t.Run(name, func(t *testing.T) {
			pinDocker(t)
			out := `{"Volumes":[{"Name":"one","Size":` + size + `},{"Name":"two","Size":"3kB"}]}`
			stubStrict(t, reply{argv: volumeSizesArgv(), out: out})

			got, err := ListVolumeSizes()

			if err != nil {
				t.Fatalf("ListVolumeSizes() error = %v: one unreadable size must not fail the read", err)
			}
			for name, n := range got {
				if n < 0 {
					t.Errorf("the map holds a negative size for %q: %d", name, n)
				}
			}
			if n, ok := got["one"]; ok {
				t.Errorf("size of the volume with %s = %d, want it ABSENT (unknown), never a number", size, n)
			}
			if n, ok := got["two"]; !ok || n != 3000 {
				t.Errorf("size of the next volume = %d (known %v), want 3000: a bad element leaves the others", n, ok)
			}
		})
	}
}

// `0B` is what docker prints for a volume that is really empty: a KNOWN size, present in the map
// at zero (the view shows `0 B` and counts it in a total). `0.0kB` and `0.00MB` are the same size.
func TestAnEmptyVolumeIsKnownAtZero(t *testing.T) {
	for _, text := range []string{"0B", "0.0kB", "0.00MB"} {
		t.Run(text, func(t *testing.T) {
			pinDocker(t)
			stubStrict(t, reply{argv: volumeSizesArgv(), out: `{"Volumes":[{"Name":"empty","Size":"` + text + `"},{"Name":"other","Size":"N/A"}]}`})

			got, err := ListVolumeSizes()

			if err != nil {
				t.Fatalf("ListVolumeSizes() error = %v", err)
			}
			if n, ok := got["empty"]; !ok || n != 0 {
				t.Errorf("size of the empty volume = %d (known %v), want known and 0", n, ok)
			}
			if _, ok := got["other"]; ok {
				t.Error("a volume whose size is N/A is in the map: it is unknown, not zero")
			}
		})
	}
}

// A volume list with nothing in it is a read that worked.
func TestAnEmptyVolumesArrayIsAKnownEmptyAnswer(t *testing.T) {
	for name, out := range map[string]string{
		"an empty array":  `{"Volumes":[],"Images":[]}`,
		"a null array":    `{"Volumes":null}`,
		"no Volumes key":  `{"Images":[]}`,
		"an empty object": `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			pinDocker(t)
			stubStrict(t, reply{argv: volumeSizesArgv(), out: out})

			got, err := ListVolumeSizes()

			if err != nil || len(got) != 0 {
				t.Errorf("ListVolumeSizes() = %v, %v, want no size and no error", got, err)
			}
		})
	}
}

// A malformed element is skipped, the others are read: a name that is not a string, an element
// that is not an object, a volume with no name, a name read twice.
func TestAMalformedElementLeavesTheOthers(t *testing.T) {
	pinDocker(t)
	out := `{"Volumes":[` +
		`42,"text",null,[],` +
		`{"Size":"1kB"},` +
		`{"Name":7,"Size":"1kB"},` +
		`{"Name":"","Size":"1kB"},` +
		`{"Name":"good","Size":"2kB"},` +
		`{"Name":"other","Size":"4kB","Extra":{"deep":[1,2,3]}}` +
		`]}`
	stubStrict(t, reply{argv: volumeSizesArgv(), out: out})

	got, err := ListVolumeSizes()

	if err != nil {
		t.Fatalf("ListVolumeSizes() error = %v, want the readable elements to be read", err)
	}
	if got["good"] != 2000 || got["other"] != 4000 {
		t.Errorf("ListVolumeSizes() = %v, want good = 2000 and other = 4000", got)
	}
	if len(got) != 2 {
		t.Errorf("ListVolumeSizes() = %v, want only the two volumes that have a name and a size", got)
	}
}

// ── An output that is not the object ─────────────────────────────────────────

// Not JSON, empty, a JSON value that is not the object: an error and no map, and no word of
// what the engine printed in the error (it could be anything: a banner, a proxy page).
func TestAnOutputThatIsNotTheObjectIsAnErrorWithoutTheEnginesText(t *testing.T) {
	cases := map[string]string{
		"a table, the default format": "Images space usage:\n\nREPOSITORY   TAG   IMAGE ID\n",
		"an error on stdout":          "Error: canary exploded at https://u:canary@host.example\n",
		"empty":                       "",
		"blank":                       " \n\n",
		"an array":                    `[{"Name":"x","Size":"1kB"}]`,
		"a string":                    `"canary"`,
		"truncated":                   `{"Volumes":[{"Name":"canary","Size":"1k`,
		"a Volumes that is a string":  `{"Volumes":"canary"}`,
		"a Volumes that is an object": `{"Volumes":{"canary":1}}`,
	}
	for name, out := range cases {
		t.Run(name, func(t *testing.T) {
			pinDocker(t)
			stubStrict(t, reply{argv: volumeSizesArgv(), out: out})

			got, err := ListVolumeSizes()

			if err == nil {
				t.Fatalf("ListVolumeSizes() = %v, nil, want an error for %q", got, out)
			}
			if got != nil {
				t.Errorf("ListVolumeSizes() returned %v with an error, want no sizes", got)
			}
			if strings.Contains(err.Error(), "canary") {
				t.Errorf("Error() = %q, holds a word of the engine's output", err)
			}
		})
	}
}

// A huge answer is read, and so is a huge answer that is not the object: neither hangs nor
// returns the text.
func TestAHugeOutputIsReadOrRefusedWithoutTheText(t *testing.T) {
	t.Run("fifty thousand volumes", func(t *testing.T) {
		pinDocker(t)
		var b strings.Builder
		b.WriteString(`{"Volumes":[`)
		for i := range 50_000 {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `{"Name":"vol-%d","Driver":"local","Labels":"","Mountpoint":"/var/lib/docker/volumes/vol-%d/_data","Size":"%dkB"}`, i, i, i+1)
		}
		b.WriteString(`]}`)
		stubStrict(t, reply{argv: volumeSizesArgv(), out: b.String()})
		// This test is about the CORRECTNESS of a big read, not its speed: the race detector slows the
		// parser by an order of magnitude, so the deadline is raised out of the way (restored after).
		previous := volumeSizesDeadline
		volumeSizesDeadline = 120 * time.Second
		t.Cleanup(func() { volumeSizesDeadline = previous })

		got, err := ListVolumeSizes()

		if err != nil || len(got) != 50_000 {
			t.Fatalf("ListVolumeSizes() = %d sizes, %v, want 50000 and no error", len(got), err)
		}
		for _, i := range []int{0, 1, 24_999, 49_999} {
			if got[fmt.Sprintf("vol-%d", i)] != int64(i+1)*1000 {
				t.Errorf("size of vol-%d = %d, want %d", i, got[fmt.Sprintf("vol-%d", i)], (i+1)*1000)
			}
		}
	})
	t.Run("ten megabytes of garbage", func(t *testing.T) {
		pinDocker(t)
		stubStrict(t, reply{argv: volumeSizesArgv(), out: strings.Repeat("canary ", 1_500_000)})

		got, err := ListVolumeSizes()

		if err == nil || got != nil {
			t.Fatalf("ListVolumeSizes() = %v, %v, want an error and no sizes", got, err)
		}
		if strings.Contains(err.Error(), "canary") {
			t.Errorf("Error() holds the engine's output (%d bytes)", len(err.Error()))
		}
	})
}

// ── Podman, no engine ───────────────────────────────────────────────────────

// Story criterion 2: under podman there is no size and no call. The engine is not asked, not
// even for its path (the answer is the same whether or not it is there).
func TestPodmanHasNoVolumeSizeAndIsNotAsked(t *testing.T) {
	useEngine(t, engine.Podman)
	s := stubStrict(t) // no reply declared: any argv fails the test

	got, err := ListVolumeSizes()

	if !errors.Is(err, ErrVolumeSizeUnsupported) {
		t.Errorf("ListVolumeSizes() error = %v, want ErrVolumeSizeUnsupported", err)
	}
	if got != nil {
		t.Errorf("ListVolumeSizes() = %v, want no sizes", got)
	}
	if len(s.calls) != 0 {
		t.Errorf("podman was started %d times (%v), want none", len(s.calls), s.calls)
	}
	var unavailable *UnavailableError
	if errors.As(err, &unavailable) {
		t.Error("the unsupported engine is an *UnavailableError: it would show the engine as down")
	}
}

// ── Unavailable engine: typed, with the fixed sentence ───────────────────────

func TestAnEngineThatCannotBeAskedIsATypedUnavailability(t *testing.T) {
	for _, answer := range readAnswers[engine.Docker] {
		t.Run(answer.name, func(t *testing.T) {
			pinDocker(t)
			stubStrict(t, reply{argv: volumeSizesArgv(), err: exitWith(answer.stderr)})

			_, err := ListVolumeSizes()

			var unavailable *UnavailableError
			if !errors.As(err, &unavailable) {
				t.Fatalf("ListVolumeSizes() = %v, want an *UnavailableError", err)
			}
			if unavailable.Reason != answer.want || unavailable.Engine != engine.Docker {
				t.Errorf("Reason = %d, Engine = %q, want %d and docker", unavailable.Reason, unavailable.Engine, answer.want)
			}
			if want := "docker system df"; unavailable.Label != want {
				t.Errorf("Label = %q, want %q", unavailable.Label, want)
			}
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Error("errors.As(*exec.ExitError) is false: the cause chain is cut")
			}
			if message, ok := UnavailableMessage(err); !ok || message == "" {
				t.Errorf("UnavailableMessage(%v) = %q, %v, want the fixed sentence", err, message, ok)
			}
		})
	}
}

func TestAMissingEngineBinaryIsEngineNotFoundAndNothingIsRun(t *testing.T) {
	pinDocker(t)
	s := stub(t, &stubRunner{missing: true})

	_, err := ListVolumeSizes()

	var unavailable *UnavailableError
	if !errors.As(err, &unavailable) || unavailable.Reason != EngineNotFound {
		t.Fatalf("ListVolumeSizes() = %v, want an *UnavailableError of reason EngineNotFound", err)
	}
	if len(s.calls) != 0 {
		t.Errorf("%d calls with no binary, want none", len(s.calls))
	}
}

// A failure nobody classifies stays generic: the label, the exit error, and no word of the
// engine in Error(); the log line has its first line, redacted.
func TestAnUnknownFailureKeepsTheLabelAndNoEngineText(t *testing.T) {
	pinDocker(t)
	failure := exitWith("Error: canary exploded at https://u:canary@host.example\nsecond canary line\n")
	stubStrict(t, reply{argv: volumeSizesArgv(), err: failure})

	_, err := ListVolumeSizes()

	if err == nil {
		t.Fatal("ListVolumeSizes() of a failing engine returned no error")
	}
	if !strings.HasPrefix(err.Error(), "docker system df") {
		t.Errorf("Error() = %q, want it to name docker system df", err)
	}
	var unavailable *UnavailableError
	if errors.As(err, &unavailable) {
		t.Errorf("an unclassified failure became %v: the engine would show as down", unavailable)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Error("errors.As(*exec.ExitError) is false: the cause chain is cut")
	}
	if strings.Contains(LogText(err), "canary:") || strings.Contains(LogText(err), "u:canary@") || strings.Contains(LogText(err), "second") {
		t.Errorf("LogText() = %q, want the redacted first line only", LogText(err))
	}
}

// ── The deadline ─────────────────────────────────────────────────────────────

// The plain call is bounded to 5 s: a `system df -v` can take a minute on a big machine, and
// the Volumes tab must stay usable (criterion 3).
func TestListVolumeSizesHasADeadlineOfFiveSeconds(t *testing.T) {
	pinDocker(t)
	s := stubStrict(t, reply{argv: volumeSizesArgv(), out: `{"Volumes":[]}`})

	if _, err := ListVolumeSizes(); err != nil {
		t.Fatalf("ListVolumeSizes() error = %v", err)
	}

	if len(s.calls) != 1 || s.calls[0].Ctx == nil {
		t.Fatalf("calls = %v, want one call carrying a context: nothing would stop a hung engine", s.calls)
	}
	deadline, ok := s.calls[0].Ctx.Deadline()
	if !ok || time.Until(deadline) > 5*time.Second || time.Until(deadline) < 3*time.Second {
		t.Errorf("deadline = %v (set %v), want one about 5 s away", deadline, ok)
	}
	if volumeSizesDeadline != 5*time.Second {
		t.Errorf("volumeSizesDeadline = %v, want 5s (the story's)", volumeSizesDeadline)
	}
}

// hungRunner is an engine that never answers: it waits for the context and then fails the way
// a killed process does ("signal: killed"), which is NOT a context error. The read must still
// say the context ended.
type hungRunner struct{ calls int }

func (h *hungRunner) LookPath() error { return nil }
func (h *hungRunner) Build(...string) *exec.Cmd {
	panic("a size read builds no command for a terminal")
}
func (h *hungRunner) Run(dc dockerCmd) ([]byte, error) {
	h.calls++
	if dc.Ctx == nil {
		return nil, errors.New("no context: the real engine would hang the tab")
	}
	<-dc.Ctx.Done()
	return nil, errors.New("signal: killed")
}

func TestASlowEngineEndsAtTheDeadlineWithADeadlineError(t *testing.T) {
	pinDocker(t)
	stub(t, &stubRunner{}) // restores the runner when the test ends
	h := &hungRunner{}
	runner = h
	previous := volumeSizesDeadline
	volumeSizesDeadline = 40 * time.Millisecond
	t.Cleanup(func() { volumeSizesDeadline = previous })
	start := time.Now()

	got, err := ListVolumeSizes()

	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("a hung engine held the read for %v", took)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ListVolumeSizes() error = %v, want it to wrap context.DeadlineExceeded (the view says \"slow\" from it)", err)
	}
	if got != nil {
		t.Errorf("ListVolumeSizes() = %v with an error, want no sizes", got)
	}
	var unavailable *UnavailableError
	if errors.As(err, &unavailable) {
		t.Error("a slow engine is an *UnavailableError: it would show as down")
	}
	if h.calls != 1 {
		t.Errorf("the engine was asked %d times, want 1 (no retry)", h.calls)
	}
}

// The caller's context reaches the engine, and an ended one is an error before the call.
func TestListVolumeSizesContextHonoursTheCallersContext(t *testing.T) {
	type key struct{}
	t.Run("the context reaches the engine", func(t *testing.T) {
		pinDocker(t)
		s := stubStrict(t, reply{argv: volumeSizesArgv(), out: `{"Volumes":[]}`})
		ctx := context.WithValue(context.Background(), key{}, "mine")

		if _, err := ListVolumeSizesContext(ctx); err != nil {
			t.Fatalf("error = %v", err)
		}

		if len(s.calls) != 1 || s.calls[0].Ctx == nil || s.calls[0].Ctx.Value(key{}) != "mine" {
			t.Errorf("calls = %v, want the one call to carry the context of the caller", s.calls)
		}
	})
	t.Run("a context that is over starts nothing", func(t *testing.T) {
		pinDocker(t)
		s := stubStrict(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		got, err := ListVolumeSizesContext(ctx)

		if !errors.Is(err, context.Canceled) || got != nil {
			t.Errorf("ListVolumeSizesContext() = %v, %v, want no sizes and an error wrapping context.Canceled", got, err)
		}
		if len(s.calls) != 0 {
			t.Errorf("%d calls with a cancelled context, want none", len(s.calls))
		}
	})
	t.Run("a context cancelled while the engine works", func(t *testing.T) {
		pinDocker(t)
		stub(t, &stubRunner{})
		runner = &hungRunner{}
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(30*time.Millisecond, cancel)
		defer cancel()

		_, err := ListVolumeSizesContext(ctx)

		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want it to wrap context.Canceled (a cancel is not a failure to report)", err)
		}
	})
}

// The set of argv the read may run is the one: the list and the usage are not its business.
func TestListVolumeSizesIsIndependentOfTheVolumeList(t *testing.T) {
	pinDocker(t)
	s := stubStrict(t, reply{argv: volumeSizesArgv(), out: dfVolumesJSON})

	if _, err := ListVolumeSizes(); err != nil {
		t.Fatalf("error = %v", err)
	}

	for _, call := range s.calls {
		if slices.Contains(call.Args, "ls") || slices.Contains(call.Args, "inspect") || slices.Contains(call.Args, "ps") {
			t.Errorf("the size read ran %q: it must not depend on the list or the usage", call.Args)
		}
	}
}
