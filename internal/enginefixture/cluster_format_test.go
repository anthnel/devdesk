package enginefixture_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
)

// The file format of a cluster tool fixture: the tool, the engine it ran on, what
// it read on its standard input. See cluster_access_test.go for the API.

func TestParseAcceptsAClusterToolFixture(t *testing.T) {
	c := defaultCl()
	f, err := enginefixture.Parse("cluster-tool", clusterName, []byte(c.text()))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if f.Meta.Tool != enginefixture.Kind || string(enginefixture.Kind) != "kind" {
		t.Errorf("Tool = %q (Kind = %q), want kind", f.Meta.Tool, enginefixture.Kind)
	}
	if f.Meta.Version != "0.33.0" || f.Meta.Mode != enginefixture.Rootless {
		t.Errorf("Version/Mode = %q/%q, want 0.33.0/rootless", f.Meta.Version, f.Meta.Mode)
	}
	if tool, version := f.Meta.Provider.Tool, f.Meta.Provider.Version; tool != enginefixture.Podman || version != "6.2.1" {
		t.Errorf("Provider = %q %q, want podman 6.2.1", tool, version)
	}
	if f.Meta.RecordedBy != enginefixture.RecordedByClusterContract || enginefixture.RecordedByClusterContract != "cluster-contract:record" {
		t.Errorf("RecordedBy = %q, want cluster-contract:record", f.Meta.RecordedBy)
	}
	if f.Scenario != "create-one-node" || f.Name != strings.TrimSuffix(clusterName, ".cli") {
		t.Errorf("Scenario/Name = %q/%q, want create-one-node and the file name without .cli", f.Scenario, f.Name)
	}
	if !slices.Equal(f.Exchange.Argv, c.argv) {
		t.Errorf("Argv = %q, want %q", f.Exchange.Argv, c.argv)
	}
	if got := f.Exchange.Stdin; string(got) != clusterConfig {
		t.Errorf("Stdin = %q, want the configuration the tool read", got)
	}
	if f.Exchange.Exit != 0 || string(f.Exchange.Stderr) != clusterStderr {
		t.Errorf("Exit/Stderr = %d/%q, want 0 and the log of the creation", f.Exchange.Exit, f.Exchange.Stderr)
	}
	if got := string(enginefixture.Format(f)); got != c.text() {
		t.Errorf("Format(Parse(b)) != b\n got: %q\nwant: %q", got, c.text())
	}
}

// Every configuration N and N-1 of the tool, on each engine and mode it is
// recorded on, is a valid file.
func TestParseAcceptsEveryClusterToolConfiguration(t *testing.T) {
	tests := []struct {
		kindVersion, prov, provVersion, mode string
	}{
		{"0.33.0", "docker", "29.10.1", "rootful"},
		{"0.33.0", "podman", "6.2.1", "rootless"},
		{"0.32.0", "docker", "28.5.2", "rootful"},
		{"0.32.0", "podman", "5.8.11", "rootless"},
	}
	for _, tt := range tests {
		t.Run(tt.kindVersion+" on "+tt.prov+" "+tt.provVersion, func(t *testing.T) {
			c := defaultCl()
			c.kindVersion, c.provTool, c.provVersion, c.mode = tt.kindVersion, tt.prov, tt.provVersion, tt.mode
			f := parseCluster(t, c)
			if tool, version := f.Meta.Provider.Tool, f.Meta.Provider.Version; string(tool) != tt.prov || version != tt.provVersion {
				t.Errorf("Provider = %q %q, want %s %s", tool, version, tt.prov, tt.provVersion)
			}
			if got := string(enginefixture.Format(f)); got != c.text() {
				t.Errorf("round trip changed the file\n got: %q\nwant: %q", got, c.text())
			}
		})
	}
}

func TestProviderIsRequiredForTheClusterToolAndRefusedForAnEngine(t *testing.T) {
	good := defaultCl().text()
	engine := goodText()
	tests := []struct {
		name     string
		file     string
		text     string
		contains []string
	}{
		{name: "the cluster tool without a provider", file: "create-one-node--kind-0.33.0-rootless.cli", contains: []string{"provider"},
			text: replaceOnce(t, good, "# provider: podman 6.2.1\n", "")},
		{name: "an engine with a provider", file: goodName, contains: []string{"provider"},
			text: replaceOnce(t, engine, "# mode: rootful\n", "# mode: rootful\n# provider: podman 6.2.1\n")},
		{name: "a provider that is the cluster tool", file: "create-one-node--kind-0.33.0-kind-0.33.0-rootless.cli", contains: []string{"kind"},
			text: replaceOnce(t, good, "# provider: podman 6.2.1", "# provider: kind 0.33.0")},
		{name: "a provider that is neither docker nor podman", file: "create-one-node--kind-0.33.0-containerd-1.7.0-rootless.cli", contains: []string{"containerd"},
			text: replaceOnce(t, good, "# provider: podman 6.2.1", "# provider: containerd 1.7.0")},
		{name: "a provider in the wrong case", file: "create-one-node--kind-0.33.0-Podman-6.2.1-rootless.cli", contains: []string{"Podman"},
			text: replaceOnce(t, good, "# provider: podman 6.2.1", "# provider: Podman 6.2.1")},
		{name: "a provider with no version", file: "create-one-node--kind-0.33.0-podman-rootless.cli", contains: []string{"podman"},
			text: replaceOnce(t, good, "# provider: podman 6.2.1", "# provider: podman")},
		{name: "a provider version with a v", file: "create-one-node--kind-0.33.0-podman-v6.2.1-rootless.cli", contains: []string{"v6.2.1"},
			text: replaceOnce(t, good, "# provider: podman 6.2.1", "# provider: podman v6.2.1")},
		{name: "a provider version with one number", file: "create-one-node--kind-0.33.0-podman-6-rootless.cli",
			text: replaceOnce(t, good, "# provider: podman 6.2.1", "# provider: podman 6")},
		{name: "a provider with a word more", file: "create-one-node--kind-0.33.0-podman-6.2.1-rootless.cli",
			text: replaceOnce(t, good, "# provider: podman 6.2.1", "# provider: podman 6.2.1 rootless")},
		{name: "a provider with two spaces", file: "create-one-node--kind-0.33.0-podman-6.2.1-rootless.cli",
			text: replaceOnce(t, good, "# provider: podman 6.2.1", "# provider: podman  6.2.1")},
		{name: "a provider before the mode", file: clusterName, contains: []string{"provider"},
			text: replaceOnce(t, good, "# mode: rootless\n# provider: podman 6.2.1\n", "# provider: podman 6.2.1\n# mode: rootless\n")},
		{name: "a provider after the date", file: clusterName, contains: []string{"provider"},
			text: replaceOnce(t, replaceOnce(t, good, "# provider: podman 6.2.1\n", ""), "# recorded: 2026-12-04\n", "# recorded: 2026-12-04\n# provider: podman 6.2.1\n")},
		{name: "a duplicate provider", file: clusterName, contains: []string{"provider"},
			text: replaceOnce(t, good, "# provider: podman 6.2.1\n", "# provider: podman 6.2.1\n# provider: podman 6.2.1\n")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := enginefixture.Parse("c", tt.file, []byte(tt.text))
			if err == nil {
				t.Fatalf("Parse(%s) accepted the file", tt.file)
			}
			if !strings.Contains(err.Error(), tt.file) {
				t.Errorf("error %q does not name the file %s", err, tt.file)
			}
			msg := strings.ReplaceAll(err.Error(), tt.file, "")
			for _, want := range tt.contains {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q does not mention %q", msg, want)
				}
			}
		})
	}
}

// The name carries the provider and its version, between the version of the tool
// and the mode, and an engine name does not.
func TestClusterFixtureNameCarriesTheProvider(t *testing.T) {
	text := defaultCl().text()
	for _, name := range []string{
		"create-one-node--kind-0.33.0-rootless.cli",                // no provider
		"create-one-node--kind-0.33.0-podman-5.8.11-rootless.cli",  // another provider version
		"create-one-node--kind-0.33.0-docker-6.2.1-rootless.cli",   // another provider
		"create-one-node--kind-0.33.0-rootless-podman-6.2.1.cli",   // wrong order
		"create-one-node--kind-podman-6.2.1-0.33.0-rootless.cli",   // wrong order
		"create-one-node--kind-0.32.0-podman-6.2.1-rootless.cli",   // another tool version
		"create-one-node--kind-0.33.0-podman-6.2.1-rootful.cli",    // another mode
		"create-one-node--podman-6.2.1-rootless.cli",               // not the tool the headers name
		"create-one-node--kind-0.33.0-podman-6.2.1-rootless.txt",   // not a fixture
		"a--b--kind-0.33.0-podman-6.2.1-rootless.cli",              // "--" in the scenario
		"--kind-0.33.0-podman-6.2.1-rootless.cli",                  // no scenario
		"create-one-node-kind-0.33.0-podman-6.2.1-rootless.cli",    // no "--"
		"create-one-node--kind-0.33.0-podman-6.2.1-rootless",       // no .cli
		"create-one-node--kind-0.33.0-podman-6.2.1-rootless.cli.x", // an extension more
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := enginefixture.Parse("c", name, []byte(text)); err == nil {
				t.Fatalf("Parse accepted the name %s for these headers", name)
			} else if !strings.Contains(err.Error(), name) {
				t.Errorf("error %q does not name the file", err)
			}
		})
	}

	f, err := enginefixture.Parse("c", clusterName, []byte(text))
	if err != nil || f.Scenario != "create-one-node" {
		t.Fatalf("Parse(%s) = scenario %q, %v, want create-one-node", clusterName, f.Scenario, err)
	}

	// An engine fixture is named without a provider: the name of a cluster tool does not fit it.
	if _, err := enginefixture.Parse("c", "rm-running--docker-29.10.1-podman-6.2.1-rootful.cli", []byte(goodText())); err == nil {
		t.Error("an engine fixture was accepted under a name that carries a provider")
	}
}

// ---- stdin ----

func TestStdinRoundTrips(t *testing.T) {
	binary := []byte{0xff, 0x00, '\r', 'o', 'k'}
	long := bytes.Repeat([]byte{0xfe, 0x01}, 100) // base64 over several lines
	tests := []struct {
		name  string
		stdin []byte
	}{
		{"text", []byte(clusterConfig)},
		{"text without a final newline", []byte("kind: Cluster")},
		{"a single line feed", []byte("\n")},
		{"a tab", []byte("a:\n\tb\n")},
		{"lines that look like the markers", []byte("--- stdout\n--- stderr\n--- stdin\n")},
		{"the marker that ends the section", []byte("x\n--- stdout\ny")},
		{"a stdin that looks like a header", []byte("# exit: 1\n\n")},
		{"non UTF-8 bytes, base64", binary},
		{"a carriage return, base64", []byte("a\r\nb\r\n")},
		{"an escape sequence, base64", []byte("\x1b[31mred\x1b[0m\n")},
		{"base64 over several lines", long},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := defaultCl()
			c.stdin = tt.stdin
			text := c.text()

			f, err := enginefixture.Parse("c", clusterName, []byte(text))
			if err != nil {
				t.Fatalf("Parse: %v\n%q", err, text)
			}
			if got := f.Exchange.Stdin; !bytes.Equal(got, tt.stdin) {
				t.Errorf("Stdin = %q, want %q", got, tt.stdin)
			}
			if got := string(enginefixture.Format(f)); got != text {
				t.Errorf("Format(Parse(b)) != b\n got: %q\nwant: %q", got, text)
			}
			again, err := enginefixture.Parse("c", clusterName, enginefixture.Format(f))
			if err != nil || !bytes.Equal(again.Exchange.Stdin, tt.stdin) {
				t.Errorf("Parse(Format(f)) lost the stdin: %v", err)
			}
		})
	}
}

// Format writes a stdin set on a fixture built in memory the one way the file has.
func TestFormatWritesTheStdinOfAFixtureBuiltInMemory(t *testing.T) {
	without := defaultCl()
	without.stdin = nil
	f := parseCluster(t, without)
	f.Exchange.Stdin = []byte(clusterConfig)

	if got, want := string(enginefixture.Format(f)), defaultCl().text(); got != want {
		t.Errorf("Format wrote\n%q\nwant\n%q", got, want)
	}

	// An empty stdin, nil or not, is no stdin: no header, no section.
	for _, empty := range [][]byte{nil, {}} {
		f.Exchange.Stdin = empty
		if got := string(enginefixture.Format(f)); got != without.text() {
			t.Errorf("Format of an empty stdin (%#v) wrote\n%q\nwant\n%q", empty, got, without.text())
		}
	}
}

// An engine fixture may carry a stdin too: the extension is the format's, not the
// cluster tool's.
func TestAnEngineFixtureMayCarryAStdin(t *testing.T) {
	text := replaceOnce(t, goodText(), "# exit: 1\n", "# stdin: 6 bytes, text\n# exit: 1\n")
	text = replaceOnce(t, text, "\n--- stdout\n", "\n--- stdin\nhello\n\n--- stdout\n")

	f, err := enginefixture.Parse("c", goodName, []byte(text))
	if err != nil {
		t.Fatalf("Parse: %v\n%q", err, text)
	}
	if got := f.Exchange.Stdin; string(got) != "hello\n" {
		t.Errorf("Stdin = %q, want hello", got)
	}
	if got := string(enginefixture.Format(f)); got != text {
		t.Errorf("round trip changed the file\n got: %q\nwant: %q", got, text)
	}
}

// refusalStdin is a short stdin, so a case can lie about its length.
const refusalStdin = "kind: Cluster\n"

func TestParseRefusesAStdinItCouldNotWriteBack(t *testing.T) {
	base := defaultCl()
	base.stdin = []byte(refusalStdin)
	good := base.text()
	if _, err := enginefixture.Parse("c", clusterName, []byte(good)); err != nil {
		t.Fatalf("the base text of the cases is refused: %v", err)
	}
	tests := []struct {
		name     string
		text     string
		contains []string
	}{
		{"a length that is too long", replaceOnce(t, good, "# stdin: 14 bytes, text", "# stdin: 15 bytes, text"), []string{"stdin", "15"}},
		{"a length that is too short", replaceOnce(t, good, "# stdin: 14 bytes, text", "# stdin: 10 bytes, text"), []string{"stdin", "10"}},
		{"an empty stdin written as a header", replaceOnce(t, replaceOnce(t, good, "# stdin: 14 bytes, text", "# stdin: 0 bytes, text"), "--- stdin\n"+refusalStdin+"\n", "--- stdin\n\n"), []string{"stdin"}},
		{"a header with no section", replaceOnce(t, good, "--- stdin\n"+refusalStdin+"\n", ""), []string{"stdin"}},
		{"a section with no header", replaceOnce(t, good, "# stdin: 14 bytes, text\n", ""), nil},
		{"a header after the exit code", replaceOnce(t, replaceOnce(t, good, "# stdin: 14 bytes, text\n", ""), "# exit: 0\n", "# exit: 0\n# stdin: 14 bytes, text\n"), []string{"stdin"}},
		{"a header before the argv", replaceOnce(t, replaceOnce(t, good, "# stdin: 14 bytes, text\n", ""), "# argv:", "# stdin: 14 bytes, text\n# argv:"), []string{"stdin"}},
		{"a duplicate header", replaceOnce(t, good, "# stdin: 14 bytes, text\n", "# stdin: 14 bytes, text\n# stdin: 14 bytes, text\n"), []string{"stdin"}},
		{"a section after the stdout", replaceOnce(t, good, "--- stdin\n"+refusalStdin+"\n--- stdout\n\n", "--- stdout\n\n--- stdin\n"+refusalStdin+"\n"), []string{"stdin"}},
		{"an encoding that is neither text nor base64", replaceOnce(t, good, "14 bytes, text", "14 bytes, hex"), []string{"hex"}},
		{"a count that is not a plain number", replaceOnce(t, good, "# stdin: 14 bytes", "# stdin: 014 bytes"), []string{"014"}},
		{"a negative count", replaceOnce(t, good, "# stdin: 14 bytes", "# stdin: -1 bytes"), []string{"-1"}},
		{"a carriage return in the stdin", replaceOnce(t, replaceOnce(t, good, "# stdin: 14 bytes, text", "# stdin: 15 bytes, text"), "kind: Cluster\n", "kind: Cluster\r\n"), nil},
		{"an escape character declared as text", replaceOnce(t, replaceOnce(t, good, "# stdin: 14 bytes, text", "# stdin: 15 bytes, text"), "kind: Cluster\n", "kind: \x1bCluster\n"), []string{"stdin"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := enginefixture.Parse("c", clusterName, []byte(tt.text))
			if err == nil {
				t.Fatalf("Parse accepted the file:\n%q", tt.text)
			}
			if !strings.Contains(err.Error(), clusterName) {
				t.Errorf("error %q does not name the file", err)
			}
			msg := strings.ReplaceAll(err.Error(), clusterName, "")
			for _, want := range tt.contains {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q does not mention %q", msg, want)
				}
			}
		})
	}
}

func TestParseRefusesABase64StdinThatIsNotCanonical(t *testing.T) {
	c := defaultCl()
	c.stdin = []byte{0xff, 0x00, '\r', 'o', 'k'}
	good := c.text()
	if _, err := enginefixture.Parse("c", clusterName, []byte(good)); err != nil {
		t.Fatalf("the base text is refused: %v", err)
	}
	for name, bad := range map[string]string{
		"not base64":      replaceOnce(t, good, wrap76(c.stdin), "!!!!"),
		"no padding":      replaceOnce(t, good, wrap76(c.stdin), strings.TrimRight(wrap76(c.stdin), "=")),
		"a wrong length":  replaceOnce(t, good, "# stdin: 5 bytes, base64", "# stdin: 6 bytes, base64"),
		"too short":       replaceOnce(t, good, "# stdin: 5 bytes, base64", "# stdin: 2 bytes, base64"),
		"not a canonical": replaceOnce(t, good, wrap76(c.stdin), wrap76(c.stdin)+"\n"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := enginefixture.Parse("c", clusterName, []byte(bad)); err == nil {
				t.Fatalf("Parse accepted the file:\n%q", bad)
			}
		})
	}

	// Text is text: the only writing of a text stdin is text.
	asText := defaultCl()
	asText.stdin = []byte("plain\n")
	b64 := replaceOnce(t, asText.text(), "# stdin: 6 bytes, text", "# stdin: 6 bytes, base64")
	b64 = replaceOnce(t, b64, "--- stdin\nplain\n", "--- stdin\n"+wrap76([]byte("plain\n"))+"\n")
	if _, err := enginefixture.Parse("c", clusterName, []byte(b64)); err == nil {
		t.Error("a text stdin written as base64 was accepted")
	}
}

// A pending file is a request with no answer and ends at its argv: the stdin is
// part of the recording, not of the request.
func TestAPendingFileRefusesAStdin(t *testing.T) {
	c := defaultCl()
	c.record = enginefixture.RecordPending
	c.recordedBy = ""
	pending := c.text()
	// A pending file stops after the blank line: no stream header, no body.
	head, _, _ := strings.Cut(pending, "# exit:")
	pending = head + "\n"
	if _, err := enginefixture.Parse("c", clusterName, []byte(pending)); err == nil {
		t.Errorf("a pending file with a stdin header was accepted:\n%q", pending)
	}

	c.stdin = nil
	head, _, _ = strings.Cut(c.text(), "# exit:")
	if _, err := enginefixture.Parse("c", clusterName, []byte(head+"\n")); err != nil {
		t.Errorf("a pending cluster tool file with a provider and no stdin was refused: %v", err)
	}
}

func TestRecordedByTheClusterRecorderIsAccepted(t *testing.T) {
	good := defaultCl().text()
	for _, by := range []string{"cluster-contract:record", "engine-contract:record", "synthetic"} {
		text := replaceOnce(t, good, "# recorded-by: cluster-contract:record", "# recorded-by: "+by)
		f, err := enginefixture.Parse("c", clusterName, []byte(text))
		if err != nil || f.Meta.RecordedBy != by {
			t.Errorf("recorded-by %s: %q, %v, want it accepted", by, f.Meta.RecordedBy, err)
		}
	}
	for _, by := range []string{"cluster-contract:recorder", "cluster-contract", "Cluster-contract:record", "recorder"} {
		text := replaceOnce(t, good, "# recorded-by: cluster-contract:record", "# recorded-by: "+by)
		if _, err := enginefixture.Parse("c", clusterName, []byte(text)); err == nil {
			t.Errorf("recorded-by %s was accepted", by)
		}
	}
}
