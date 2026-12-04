package enginefixture_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
)

// Selecting the fixtures of one cluster tool configuration, and replaying them.
// A configuration is the version of the tool, the engine it ran on with its
// version, and the mode of that engine; a test picks one with ForCluster, then
// NewReplay answers by the tool and the argv as for an engine.

// clusterSet holds one scenario of several configurations, an engine fixture of
// the same versions and a skipped fixture.
func clusterSet(t *testing.T) []enginefixture.Fixture {
	t.Helper()
	skipped := defaultCl()
	skipped.scenario = "skipped-one"
	skipped.record = "skip: the output carries a duration"
	skipped.recordedBy = ""
	fixtures := []enginefixture.Fixture{
		clusterFx(t, "0.33.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless, "create-one-node"),
		clusterFx(t, "0.33.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless, "list-one"),
		clusterFx(t, "0.33.0", enginefixture.Docker, "29.10.1", enginefixture.Rootful, "create-one-node"),
		clusterFx(t, "0.33.0", enginefixture.Podman, "6.2.1", enginefixture.Rootful, "create-one-node"),
		clusterFx(t, "0.33.0", enginefixture.Podman, "5.8.11", enginefixture.Rootless, "create-one-node"),
		clusterFx(t, "0.32.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless, "create-one-node"),
		// Another engine whose version reads like podman's: the engine is part of the configuration.
		clusterFx(t, "0.33.0", enginefixture.Docker, "6.2.1", enginefixture.Rootless, "create-one-node"),
		parseCluster(t, skipped),
	}
	// An engine fixture of the same versions and mode must never be taken for a cluster one.
	engine, err := enginefixture.Parse("c", "ps-all--podman-6.2.1-rootless.cli",
		[]byte(strings.NewReplacer("docker", "podman", "29.10.1", "6.2.1", "rootful", "rootless").Replace(goodText())))
	if err != nil {
		t.Fatalf("test bug: %v", err)
	}
	return append(fixtures, engine)
}

func TestForClusterSelectsByToolProviderAndMode(t *testing.T) {
	set := clusterSet(t)
	tests := []struct {
		name            string
		toolVersion     string
		provider        enginefixture.Tool
		providerVersion string
		mode            enginefixture.Mode
		want            []string
	}{
		{"podman 6.2.1 rootless", "0.33.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless,
			[]string{"create-one-node--kind-0.33.0-podman-6.2.1-rootless", "list-one--kind-0.33.0-podman-6.2.1-rootless"}},
		{"docker 29.10.1 rootful", "0.33.0", enginefixture.Docker, "29.10.1", enginefixture.Rootful,
			[]string{"create-one-node--kind-0.33.0-docker-29.10.1-rootful"}},
		{"docker with the version of a podman", "0.33.0", enginefixture.Docker, "6.2.1", enginefixture.Rootless,
			[]string{"create-one-node--kind-0.33.0-docker-6.2.1-rootless"}},
		{"podman 6.2.1 rootful", "0.33.0", enginefixture.Podman, "6.2.1", enginefixture.Rootful,
			[]string{"create-one-node--kind-0.33.0-podman-6.2.1-rootful"}},
		{"another provider version", "0.33.0", enginefixture.Podman, "5.8.11", enginefixture.Rootless,
			[]string{"create-one-node--kind-0.33.0-podman-5.8.11-rootless"}},
		{"another tool version", "0.32.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless,
			[]string{"create-one-node--kind-0.32.0-podman-6.2.1-rootless"}},
		{"a tool version nobody recorded", "0.31.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless, nil},
		{"a prefix of the tool version", "0.33", enginefixture.Podman, "6.2.1", enginefixture.Rootless, nil},
		{"a prefix of the provider version", "0.33.0", enginefixture.Podman, "6.2", enginefixture.Rootless, nil},
		{"a docker provider in a mode nobody recorded", "0.33.0", enginefixture.Docker, "29.10.1", enginefixture.Rootless, nil},
		{"the cluster tool as its own provider", "0.33.0", enginefixture.Kind, "0.33.0", enginefixture.Rootless, nil},
		{"no provider", "0.33.0", "", "", enginefixture.Rootless, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := namesOf(enginefixture.ForCluster(set, tt.toolVersion, tt.provider, tt.providerVersion, tt.mode))
			if !slices.Equal(got, tt.want) {
				t.Errorf("ForCluster = %v, want %v", got, tt.want)
			}
		})
	}
}

// A skipped fixture stays in the tree and is never selected for a replay; the
// selection keeps the order it was given and the input is not modified.
func TestForClusterLeavesOutASkippedFixtureAndKeepsTheOrder(t *testing.T) {
	set := clusterSet(t)
	before := namesOf(set)

	got := namesOf(enginefixture.ForCluster(set, "0.33.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless))

	if slices.Contains(got, "skipped-one--kind-0.33.0-podman-6.2.1-rootless") {
		t.Errorf("ForCluster selected a skipped fixture: %v", got)
	}
	if !slices.Equal(namesOf(set), before) {
		t.Errorf("ForCluster modified its input")
	}
	// Reversed input, reversed output: the order is the caller's.
	rev := slices.Clone(set)
	slices.Reverse(rev)
	if r := namesOf(enginefixture.ForCluster(rev, "0.33.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless)); !slices.Equal(r, []string{got[1], got[0]}) {
		t.Errorf("ForCluster on a reversed input = %v, want %v", r, []string{got[1], got[0]})
	}
}

// ForConfig is for the engines: a cluster tool fixture is never taken for one,
// whatever the engine it ran on, and ForCluster never returns an engine fixture.
func TestForConfigNeverSelectsAClusterToolFixture(t *testing.T) {
	set := clusterSet(t)
	for _, c := range []struct {
		tool    enginefixture.Tool
		version string
		mode    enginefixture.Mode
	}{
		{enginefixture.Podman, "6.2.1", enginefixture.Rootless},
		{enginefixture.Docker, "29.10.1", enginefixture.Rootful},
	} {
		for _, f := range enginefixture.ForConfig(set, c.tool, c.version, c.mode) {
			if f.Meta.Tool == enginefixture.Kind {
				t.Errorf("ForConfig(%s) selected the cluster tool fixture %s", c.tool, f.Name)
			}
		}
	}
	// A cluster tool is selected with ForCluster only: ForConfig(Kind) would mix the providers.
	if got := enginefixture.ForConfig(set, enginefixture.Kind, "0.33.0", enginefixture.Rootless); len(got) != 0 {
		t.Errorf("ForConfig(kind) = %v, want nothing: a cluster tool fixture is selected with ForCluster", namesOf(got))
	}
	// The engine fixture of podman 6.2.1 rootless is still found by ForConfig.
	if got := namesOf(enginefixture.ForConfig(set, enginefixture.Podman, "6.2.1", enginefixture.Rootless)); !slices.Equal(got, []string{"ps-all--podman-6.2.1-rootless"}) {
		t.Errorf("ForConfig(podman 6.2.1 rootless) = %v, want the engine fixture only", got)
	}
	for _, f := range enginefixture.ForCluster(set, "0.33.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless) {
		if f.Meta.Tool != enginefixture.Kind {
			t.Errorf("ForCluster selected %s, which is not a cluster tool fixture", f.Name)
		}
	}
}

// ---- replay ----

func TestNewReplayServesAClusterToolExchange(t *testing.T) {
	set := clusterSet(t)
	selected := enginefixture.ForCluster(set, "0.33.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless)
	r, err := enginefixture.NewReplay(selected...)
	if err != nil {
		t.Fatalf("NewReplay: %v", err)
	}
	create := defaultCl()

	got, ok := r.Answer(enginefixture.Kind, create.argv)
	if !ok {
		t.Fatalf("Answer(kind, %q) found nothing", create.argv)
	}
	if got.Scenario != "create-one-node" || string(got.Exchange.Stderr) != clusterStderr {
		t.Errorf("Answer = %s with stderr %q, want the creation", got.Name, got.Exchange.Stderr)
	}
	if in := got.Exchange.Stdin; string(in) != clusterConfig {
		t.Errorf("the answer lost the stdin: %q", in)
	}

	// The key is the tool and the argv: another tool does not answer, and neither does another argv.
	if _, ok := r.Answer(enginefixture.Podman, create.argv); ok {
		t.Error("podman answered an exchange recorded from kind")
	}
	if _, ok := r.Answer(enginefixture.Kind, append(slices.Clone(create.argv), "--retain")); ok {
		t.Error("an argv with a word more was answered")
	}
	if unused := r.Unused(); !slices.Equal(unused, []string{"list-one--kind-0.33.0-podman-6.2.1-rootless"}) {
		t.Errorf("Unused = %v, want the list that nothing asked", unused)
	}
}

func TestAnswerReturnsACopyOfTheStdin(t *testing.T) {
	f := clusterFx(t, "0.33.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless, "create-one-node")
	r, err := enginefixture.NewReplay(f)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := r.Answer(enginefixture.Kind, f.Exchange.Argv)
	in := first.Exchange.Stdin
	for i := range in {
		in[i] = 'X'
	}

	second, _ := r.Answer(enginefixture.Kind, f.Exchange.Argv)

	if got := second.Exchange.Stdin; !bytes.Equal(got, []byte(clusterConfig)) {
		t.Errorf("a caller changed the stdin the replay holds: %q", got)
	}
}

// Two engines for one tool and argv are two fixtures with one key: the selection
// must pick the provider (ForCluster), and NewReplay says so when it does not.
func TestNewReplayRefusesTwoProvidersOfOneClusterToolArgv(t *testing.T) {
	onPodman := clusterFx(t, "0.33.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless, "list-one")
	onDocker := clusterFx(t, "0.33.0", enginefixture.Docker, "29.10.1", enginefixture.Rootful, "list-one")

	_, err := enginefixture.NewReplay(onPodman, onDocker)

	if err == nil {
		t.Fatal("NewReplay accepted two fixtures with the same tool and argv")
	}
	for _, name := range []string{onPodman.Name, onDocker.Name} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
}

// What the tool read on its stdin is not part of the key.
func TestTheStdinIsNotPartOfTheReplayKey(t *testing.T) {
	a := clusterFx(t, "0.33.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless, "create-one-node")
	b := parseCluster(t, func() cl {
		c := defaultCl()
		c.scenario = "create-another"
		c.stdin = []byte("kind: Cluster\n")
		return c
	}())

	if _, err := enginefixture.NewReplay(a, b); err == nil {
		t.Error("NewReplay accepted two fixtures with the same tool and argv and another stdin")
	}
}
