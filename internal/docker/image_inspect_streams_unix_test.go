//go:build unix

package docker

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-42 (DEVDESK-853): like InspectContainer (OC-04), the image inspect is the engine's
// stdout and nothing from its stderr. The engine is a fakecli, run through the real
// cliRunner, which answers a deprecation warning on stderr and the document on stdout;
// no real docker or podman is reached. Hand-written output, NOT RECORDED (see
// image_inspect_test.go).
func TestInspectImageReturnsStdoutOnly(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		doc := imageInspectDoc(shape)
		fake := fakecli.Install(t, fakecli.Scenario{{
			Tool: shape.Binary, Args: wholeImageInspectArgv(historyID12),
			Reply: fakecli.Reply{Stdout: doc, Stderr: "WARNING: this engine version is deprecated\n"},
		}}, shape.Binary)
		previous := runner
		runner = cliRunner{}
		t.Cleanup(func() { runner = previous })

		got, err := InspectImageContext(t.Context(), historyID12)

		if err != nil {
			t.Fatalf("InspectImageContext() error = %v", err)
		}
		if strings.Contains(string(got), "WARNING") {
			t.Errorf("the document carries the engine's stderr:\n%s", got)
		}
		var parsed []map[string]any
		if err := json.Unmarshal(got, &parsed); err != nil {
			t.Errorf("the result is not valid JSON (%v):\n%s", err, got)
		}
		if calls := fake.Invocations(); len(calls) != 1 || !calls[0].Matched {
			t.Errorf("engine calls = %+v, want exactly one matched `image inspect`", calls)
		}
	})
}
