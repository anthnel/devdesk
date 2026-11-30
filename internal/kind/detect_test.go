package kind

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b1 (DEVDESK-970), step 1.5: Detect (plan D49, criterion 7). What the code is expected to
// offer (detect.go):
//
//	func (b *Backend) Detect(ctx context.Context) (cluster.Tool, error)
//	func parseVersion(stdout []byte) string
//
// Detect finds the tool on PATH (an absolute path), runs `kind version` once and reads the first
// v?MAJOR.MINOR.PATCH of stdout as "0.33.0". It downloads nothing and checks no sum (D12). An
// unreadable version is "not tested", never a refusal: Tool{Path, Version: ""} and a nil error
// (OC-61a: nothing greyed). It is called once, from a Cmd.
//
// What `kind version` prints is NOT MEASURED (plan D49, question Q1): the strings below are the
// form the tool documents (measured_test.go: documentedVersion033), kept as a hypothesis until
// the probe of Q1 replaces them.

func TestParseVersion(t *testing.T) {
	for in, want := range map[string]string{
		documentedVersion033: "0.33.0",
		documentedVersion032: "0.32.0",
		"v0.33.0\n":          "0.33.0",
		"0.33.0":             "0.33.0",
		"kind v0.34.0-rc.1 go1.25.1 linux/amd64\n": "0.34.0",
		"kind v1.2.3": "1.2.3",
		"  kind v0.33.0 go1.25.1 linux/amd64  \r\n": "0.33.0",
		"weird":                "",
		"":                     "",
		"v1.2":                 "",
		"kind version unknown": "",
	} {
		if got := parseVersion([]byte(in)); got != want {
			t.Errorf("parseVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDetect(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		t.Run("the tool is not on PATH", func(t *testing.T) {
			fake := install(t, shape, nil, shape.Name) // the engine only
			b := open(t, shape)

			tool, err := b.Detect(context.Background())

			classified := wantClass(t, err, cluster.ClassToolNotFound, cluster.OpDetect)
			if got := classified.UserMessage(); got != cluster.MsgToolNotFound {
				t.Errorf("UserMessage = %q, want %q", got, cluster.MsgToolNotFound)
			}
			if got, want := classified.Error(), "cluster detect failed: tool not found"; got != want {
				t.Errorf("Error() = %q, want %q", got, want)
			}
			if tool != (cluster.Tool{}) {
				t.Errorf("Tool = %+v with an error, want the zero Tool", tool)
			}
			assertNeutral(t, err)
			if n := len(fake.Invocations()); n != 0 {
				t.Errorf("%d process(es) started with no tool to start", n)
			}
		})

		for _, tt := range []struct {
			name, stdout, want string
		}{
			{"version 0.33.0", documentedVersion033, "0.33.0"},
			{"version 0.32.0", documentedVersion032, "0.32.0"},
			{"an output it cannot read", "weird\n", ""},
			{"an empty output", "", ""},
		} {
			t.Run(tt.name, func(t *testing.T) {
				fake := install(t, shape, []fakecli.Exchange{
					kindExchange([]string{"version"}, tt.stdout, podmanPreamble(shape), 0),
				})
				b := open(t, shape)

				tool, err := b.Detect(context.Background())
				if err != nil {
					t.Fatalf("Detect = %v, want no error: an unreadable version is a tool that is not tested, never a refusal", err)
				}
				if tool.Version != tt.want {
					t.Errorf("Version = %q, want %q", tool.Version, tt.want)
				}
				if !filepath.IsAbs(tool.Path) || filepath.Dir(tool.Path) != fake.Dir() || !strings.HasPrefix(filepath.Base(tool.Path), toolBinary) {
					t.Errorf("Path = %q, want the absolute path of the tool in %s", tool.Path, fake.Dir())
				}
				if got := tool.Tested(b.Capabilities()); got != (tt.want == "0.33.0" || tt.want == "0.32.0") {
					t.Errorf("Tested = %v for version %q", got, tt.want)
				}
				inv := invocationsOf(fake, toolBinary)
				if len(inv) != 1 || len(inv[0].Args) != 1 || inv[0].Args[0] != "version" {
					t.Errorf("tool invocations = %+v, want exactly one `version` (nothing downloaded, nothing else read)", inv)
				}
				if v, _ := envValue(inv[0].Env, providerVariable); v != shape.Name {
					t.Errorf("%s = %q, want %q: the provider is always set (plan D6)", providerVariable, v, shape.Name)
				}
			})
		}

		t.Run("the tool exits with an error", func(t *testing.T) {
			install(t, shape, []fakecli.Exchange{
				kindExchange([]string{"version"}, "", podmanPreamble(shape)+"ERROR: something broke\n", 1),
			})
			tool, err := open(t, shape).Detect(context.Background())
			classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpDetect)
			if classified.UserMessage() != cluster.MsgFailed {
				t.Errorf("UserMessage = %q, want %q", classified.UserMessage(), cluster.MsgFailed)
			}
			if !strings.Contains(classified.LogText(), "ERROR: something broke") {
				t.Errorf("LogText = %q, want the line of the tool that explains it (the Podman preamble is not the cause)", classified.LogText())
			}
			if tool != (cluster.Tool{}) {
				t.Errorf("Tool = %+v with an error, want the zero Tool", tool)
			}
			assertNeutral(t, err)
		})
	})
}
