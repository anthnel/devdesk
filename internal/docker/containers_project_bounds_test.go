package docker

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-51 (DEVDESK-866), review follow-up: a label is the container's text and an image can carry a
// huge one. A raw field over maxProjectField bytes is no project; a decoded value is cut to
// maxProjectBytes without splitting a rune.

func projectOf(t *testing.T, value string) string {
	t.Helper()
	got := parseContainers([]byte(psLine("aaa111", "web", "running", "", projectField(t, value))))
	if len(got) != 1 {
		t.Fatalf("%d rows parsed, want the one", len(got))
	}
	return got[0].Project
}

func TestAMegabyteProjectIsNoProjectAndTheRowStays(t *testing.T) {
	if got := projectOf(t, strings.Repeat("a", 1<<20)); got != "" {
		t.Errorf("a 1 MiB label gave a project of %d bytes, want none", len(got))
	}
}

func TestAProjectIsCutToTheBoundWithoutSplittingARune(t *testing.T) {
	exact := strings.Repeat("a", maxProjectBytes)
	if got := projectOf(t, exact); got != exact {
		t.Errorf("a label of exactly %d bytes came back as %d bytes, want it whole", maxProjectBytes, len(got))
	}
	if got := projectOf(t, exact+"b"); got != exact {
		t.Errorf("a label of %d bytes came back as %d bytes, want it cut to %d", maxProjectBytes+1, len(got), maxProjectBytes)
	}
	// 300 bytes of 3-byte runes: the cut falls inside a rune (256 is not a multiple of 3).
	long := strings.Repeat("€", 100)
	got := projectOf(t, long)
	if !utf8.ValidString(got) || strings.ContainsRune(got, utf8.RuneError) {
		t.Errorf("the cut label is not valid UTF-8: %q", got)
	}
	if want := strings.Repeat("€", 85); got != want {
		t.Errorf("cut label = %d bytes, want 85 whole runes (255 bytes)", len(got))
	}
	// A field a little under the raw bound is still read.
	if got := projectOf(t, strings.Repeat("a", 3000)); len(got) != maxProjectBytes {
		t.Errorf("a 3000-byte label gave %d bytes, want %d", len(got), maxProjectBytes)
	}
}

// cancellingRunner fails its first Run and cancels the context of the call as it does: the answer
// of an engine whose caller gave up, which is not a refusal of the template.
type cancellingRunner struct {
	dockerRunner
	cancel context.CancelFunc
	calls  [][]string
}

func (r *cancellingRunner) Run(dc dockerCmd) ([]byte, error) {
	r.calls = append(r.calls, dc.Args)
	r.cancel()
	return nil, errors.New("signal: killed")
}

// A context that is done is not a refusal of the template: one call, no second `ps`.
func TestListContainersDoesNotAskAgainWhenTheContextIsDone(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		base := stub(t, &stubRunner{})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r := &cancellingRunner{dockerRunner: base, cancel: cancel}
		runner = r

		if _, err := ListContainersContext(ctx, true); err == nil {
			t.Error("ListContainersContext() with a context that ended returned no error")
		}
		if want := [][]string{psArgv(shape, shape.Templates.PS, true)}; !slices.EqualFunc(r.calls, want, slices.Equal) {
			t.Errorf("calls = %q, want only %q: no second ps once the context is done", r.calls, want)
		}
	})
}
