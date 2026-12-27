package enginefixture_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
)

// The supported versions of the cluster tool, and the freshness of its fixtures:
// a fixture of the cluster tool is as old as the older of the two versions it
// names, and the two must be on the same line of tools/engine-vms/versions.env.

// minClusterFixtures is how many cluster tool fixtures the embedded set must hold.
// Four configurations (N and N-1 of the tool, each on the engine of its line) times
// thirteen scenarios; the number goes up when a scenario or a configuration is recorded
// and never down.
const minClusterFixtures = 52

func TestParseVersionsReadsTheClusterTool(t *testing.T) {
	got, err := enginefixture.ParseVersions([]byte(goodVersions))
	if err != nil {
		t.Fatalf("ParseVersions: %v", err)
	}
	if want := []string{"0.33.0", "0.32.0"}; !slices.Equal(got[enginefixture.Kind], want) {
		t.Errorf("Kind = %v, want %v (N first, then N-1)", got[enginefixture.Kind], want)
	}
	if len(got) != 3 {
		t.Errorf("%d tools, want docker, podman and the cluster tool: %v", len(got), got)
	}
}

func TestParseVersionsOfTheClusterToolErrorsNameTheKey(t *testing.T) {
	for _, key := range []string{"KIND_N_VERSION", "KIND_N1_VERSION"} {
		t.Run("missing "+key, func(t *testing.T) {
			_, err := enginefixture.ParseVersions([]byte(without(goodVersions, key+"=")))
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("err = %v, want one that names %s", err, key)
			}
		})
		t.Run("malformed "+key, func(t *testing.T) {
			for _, bad := range []string{"latest", "0", "v0.33.0", "0.33.0; rm -rf /", "$KIND_N_VERSION"} {
				text := without(goodVersions, key+"=") + "\n" + key + "=" + bad + "\n"
				if _, err := enginefixture.ParseVersions([]byte(text)); err == nil || !strings.Contains(err.Error(), key) {
					t.Errorf("%s=%q: err = %v, want one that names the key", key, bad, err)
				}
			}
		})
	}
	// The other keys of the tool (its checksum, its node image) are not versions.
	text := goodVersions + "KIND_N_SHA256=aee6151561422756b764a4ae28e7f44cda5af5a9eead3cc9985112b1de8d8e0d\n" +
		"KIND_N_NODE=kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5\n" +
		"KIND_N_NODE_2=kindest/node:v1.36.4@sha256:099e049362a1526b2db71494e1947aae99bd16290d7c895f2b7ea312e3cbfaed\n"
	got, err := enginefixture.ParseVersions([]byte(text))
	if err != nil || !slices.Equal(got[enginefixture.Kind], []string{"0.33.0", "0.32.0"}) {
		t.Errorf("ParseVersions = %v, %v, want the versions and not the node image", got[enginefixture.Kind], err)
	}
}

func TestParseVersionsOnTheRealFileHoldsTheClusterTool(t *testing.T) {
	got := realVersions(t)
	if want := []string{"0.33.0", "0.32.0"}; !slices.Equal(got[enginefixture.Kind], want) {
		t.Errorf("Kind = %v, want %v", got[enginefixture.Kind], want)
	}
}

func TestSupportedLineSaysWhichLineAVersionIsOn(t *testing.T) {
	tests := []struct {
		tool    enginefixture.Tool
		version string
		line    int
		ok      bool
	}{
		{enginefixture.Docker, "29.10.1", 0, true},
		{enginefixture.Docker, "28.5.2", 1, true},
		{enginefixture.Podman, "6.2.1", 0, true},
		{enginefixture.Podman, "5.8.11", 1, true},
		{enginefixture.Kind, "0.33.0", 0, true},
		{enginefixture.Kind, "0.32.0", 1, true},
		{enginefixture.Kind, "0.31.0", 0, false},
		{enginefixture.Kind, "0.33", 0, false},
		{enginefixture.Kind, "", 0, false},
		{enginefixture.Docker, "0.33.0", 0, false}, // the version of another tool
		{enginefixture.Podman, "29.10.1", 0, false},
		{"containerd", "29.10.1", 0, false}, // a tool with no versions
	}
	for _, tt := range tests {
		line, ok := testSupported.Line(tt.tool, tt.version)
		if ok != tt.ok || (ok && line != tt.line) {
			t.Errorf("Line(%s, %q) = %d, %v, want %d, %v", tt.tool, tt.version, line, ok, tt.line, tt.ok)
		}
	}
	if _, ok := (enginefixture.Supported)(nil).Line(enginefixture.Docker, "29.10.1"); ok {
		t.Error("Line on no supported version at all found a line")
	}
}

// ---- freshness ----

func TestAClusterFixtureIsStaleWhenItsProviderIsOnAnotherLine(t *testing.T) {
	tests := []struct {
		name            string
		kindVersion     string
		provider        enginefixture.Tool
		providerVersion string
		stale           bool
	}{
		{"N on a docker N", "0.33.0", enginefixture.Docker, "29.10.1", false},
		{"N on a podman N", "0.33.0", enginefixture.Podman, "6.2.1", false},
		{"N-1 on a docker N-1", "0.32.0", enginefixture.Docker, "28.5.2", false},
		{"N-1 on a podman N-1", "0.32.0", enginefixture.Podman, "5.8.11", false},
		{"N on a docker N-1", "0.33.0", enginefixture.Docker, "28.5.2", true},
		{"N on a podman N-1", "0.33.0", enginefixture.Podman, "5.8.11", true},
		{"N-1 on a docker N", "0.32.0", enginefixture.Docker, "29.10.1", true},
		{"N-1 on a podman N", "0.32.0", enginefixture.Podman, "6.2.1", true},
		{"a tool older than N-1", "0.31.0", enginefixture.Podman, "5.8.11", true},
		{"a tool newer than N", "0.34.0", enginefixture.Podman, "6.2.1", true},
		{"a provider older than N-1", "0.32.0", enginefixture.Docker, "27.0.0", true},
		{"a provider newer than N", "0.33.0", enginefixture.Docker, "30.0.0", true},
		{"the version of the tool given to the provider", "0.33.0", enginefixture.Docker, "0.33.0", true},
		{"the cluster tool as its own provider", "0.33.0", enginefixture.Kind, "0.33.0", true},
		{"a provider that is no engine", "0.33.0", "containerd", "1.7.0", true},
		{"no provider", "0.33.0", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := enginefixture.Fixture{
				Campaign: "cluster-tool", Name: "x",
				Meta: enginefixture.Meta{
					Tool: enginefixture.Kind, Version: tt.kindVersion,
					Provider: enginefixture.Provider{Tool: tt.provider, Version: tt.providerVersion},
				},
			}

			got := stale([]enginefixture.Fixture{f}, testSupported)

			if (len(got) == 1) != tt.stale {
				t.Errorf("stale = %v, want %v", len(got) == 1, tt.stale)
			}
		})
	}
}

// The same rule on the lines of the real file: whatever versions.env says today,
// the tool and the engine of one line are fresh together and a crossing is stale.
func TestClusterFreshnessFollowsTheRealLines(t *testing.T) {
	current := realVersions(t)
	if len(current[enginefixture.Kind]) != 2 {
		t.Fatalf("the real file lists %v for the cluster tool, want N and N-1", current[enginefixture.Kind])
	}
	for line, kindVersion := range current[enginefixture.Kind] {
		for _, provider := range []enginefixture.Tool{enginefixture.Docker, enginefixture.Podman} {
			for providerLine, providerVersion := range current[provider] {
				f := enginefixture.Fixture{
					Name: "x", Meta: enginefixture.Meta{
						Tool: enginefixture.Kind, Version: kindVersion,
						Provider: enginefixture.Provider{Tool: provider, Version: providerVersion},
					},
				}
				got := len(stale([]enginefixture.Fixture{f}, current)) == 1
				if want := line != providerLine; got != want {
					t.Errorf("kind %s on %s %s: stale = %v, want %v", kindVersion, provider, providerVersion, got, want)
				}
			}
		}
	}
}

func TestStaleMessageNamesTheProviderOfAClusterFixture(t *testing.T) {
	f := enginefixture.Fixture{
		Campaign: "cluster-tool", Name: "create-one-node--kind-0.33.0-podman-5.8.11-rootless",
		Meta: enginefixture.Meta{
			Tool: enginefixture.Kind, Version: "0.33.0",
			Provider: enginefixture.Provider{Tool: enginefixture.Podman, Version: "5.8.11"},
		},
	}

	msg := staleMessage([]enginefixture.Fixture{f}, testSupported)

	for _, want := range []string{
		"cluster-tool/create-one-node--kind-0.33.0-podman-5.8.11-rootless",
		"kind 0.33.0", "podman 5.8.11", "same line", "6.2.1, 5.8.11", recordHint,
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message does not contain %q:\n%s", want, msg)
		}
	}
}

// The embedded fixtures of the cluster tool, when there are some, are fresh and
// not fewer than the floor.
func TestEmbeddedClusterFixturesAreFresh(t *testing.T) {
	all, err := enginefixture.All()
	if err != nil {
		t.Fatalf("All: %v", err)
	}
	var cluster []enginefixture.Fixture
	for _, f := range all {
		if f.Meta.Tool == enginefixture.Kind {
			cluster = append(cluster, f)
		}
	}
	t.Logf("%d cluster tool fixture(s) (floor minClusterFixtures = %d)", len(cluster), minClusterFixtures)
	if len(cluster) < minClusterFixtures {
		t.Fatalf("%d cluster tool fixtures, want at least %d: a fixture was deleted", len(cluster), minClusterFixtures)
	}
	if s := stale(cluster, realVersions(t)); len(s) > 0 {
		t.Fatal("\n" + staleMessage(s, realVersions(t)))
	}
}

// A synthetic fixture of the cluster tool exists for each line of versions.env on
// each engine, so the mechanisms (replay, leak check, stale check, fuzz seeds) run on
// the tool at N and at N-1, over docker and over podman, before anything is recorded.
func TestSyntheticFixturesCoverTheClusterToolOnBothEngines(t *testing.T) {
	supported := realVersions(t)
	if len(supported[enginefixture.Kind]) != 2 {
		t.Fatalf("versions.env lists %v for the cluster tool, want N and N-1", supported[enginefixture.Kind])
	}
	seen := map[string]bool{}
	for _, name := range syntheticNames(t) {
		f := parseSynthetic(t, name)
		if f.Meta.Tool != enginefixture.Kind {
			continue
		}
		tool, version := f.Meta.Provider.Tool, f.Meta.Provider.Version
		seen[f.Meta.Version+" on "+string(tool)+" "+version] = true
		if f.Meta.RecordedBy != "synthetic" {
			t.Errorf("%s: recorded-by %q, want synthetic", name, f.Meta.RecordedBy)
		}
	}
	var missing []string
	for line, kindVersion := range supported[enginefixture.Kind] {
		for _, provider := range []enginefixture.Tool{enginefixture.Docker, enginefixture.Podman} {
			want := kindVersion + " on " + string(provider) + " " + supported[provider][line]
			if !seen[want] {
				missing = append(missing, want)
			}
		}
	}
	if len(missing) > 0 {
		t.Errorf("no synthetic fixture of the cluster tool for %v", missing)
	}
}
