package enginecontract_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/enginecontract"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// The cluster suite of the contract gate. The contracts of the cluster tool live in their own package
// and take minutes each, so a run of the engine contracts must never reach them, and a run of the
// cluster ones needs more than the engine gate:
//
//	const ClusterToolEnv = "DEVDESK_CLUSTER_CONTRACT_TOOL"
//	func DecideClusterSuite(getenv func(string) string) (skip, refuse string)
//	type SkipError struct{ Reason string }                 // a Probe returns it: Require skips with Reason
//	func CheckClusterLine(e Engine, toolVersion string, s enginefixture.Supported) error
//	func (s *Session) RecordCluster(t testing.TB, toolVersion, campaign, scenario, text string, ex enginefixture.Exchange, r enginefixture.Redaction)
//	func (s *Session) VerifyCluster(t testing.TB, toolVersion, campaign, scenario string, ex enginefixture.Exchange, r enginefixture.Redaction, cmp Comparer)
//	func (s *Session) VerifyClusterAgainst(t testing.TB, fixtures []enginefixture.Fixture, toolVersion, scenario string, ex enginefixture.Exchange, r enginefixture.Redaction, cmp Comparer)
//
// DecideClusterSuite is pure. The variable unset (or empty) is a skip that names it and the task that
// sets it up; any value but the tool the suite is about is a refusal that names the variable. It never
// opens anything: the engine gate (Decide) is still the first rule, and Require still comes first in
// every contract, so a package whose Probe answers a SkipError keeps the shape guard G5 reads.

func suiteEnv(kv ...string) func(string) string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return func(name string) string { return m[name] }
}

func TestDecideClusterSuite(t *testing.T) {
	tests := []struct {
		name         string
		value        string
		wantSkip     []string
		wantRefuse   []string
		wantContinue bool
	}{
		{"unset", "", []string{enginecontract.ClusterToolEnv, "mise run cluster-contract"}, nil, false},
		{"the tool", "kind", nil, nil, true},
		{"another case", "Kind", nil, []string{enginecontract.ClusterToolEnv, "kind"}, false},
		{"padded", " kind", nil, []string{enginecontract.ClusterToolEnv}, false},
		{"an engine", "docker", nil, []string{enginecontract.ClusterToolEnv}, false},
		{"another cluster tool", "k3d", nil, []string{enginecontract.ClusterToolEnv}, false},
		{"a list", "kind,k3d", nil, []string{enginecontract.ClusterToolEnv}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			skip, refuse := enginecontract.DecideClusterSuite(suiteEnv(enginecontract.ClusterToolEnv, tt.value))

			if tt.wantContinue {
				if skip != "" || refuse != "" {
					t.Errorf("DecideClusterSuite(%q) = skip %q, refuse %q, want both empty", tt.value, skip, refuse)
				}
				return
			}
			if (skip == "") == (refuse == "") {
				t.Fatalf("DecideClusterSuite(%q) = skip %q, refuse %q, want exactly one of them", tt.value, skip, refuse)
			}
			if (tt.wantSkip != nil) != (skip != "") {
				t.Errorf("DecideClusterSuite(%q) = skip %q, refuse %q, want a skip: %v", tt.value, skip, refuse, tt.wantSkip != nil)
			}
			for _, w := range append(tt.wantSkip, tt.wantRefuse...) {
				if !strings.Contains(skip+refuse, w) {
					t.Errorf("DecideClusterSuite(%q) = %q, want it to contain %q", tt.value, skip+refuse, w)
				}
			}
		})
	}
}

func TestDecideClusterSuiteReadsNothingButItsVariable(t *testing.T) {
	read := map[string]bool{}
	getenv := func(name string) string { read[name] = true; return "" }

	enginecontract.DecideClusterSuite(getenv)

	if len(read) != 1 || !read[enginecontract.ClusterToolEnv] {
		t.Errorf("DecideClusterSuite read %v, want only %s: the engine gate is Decide's, and a second reading of it could disagree", read, enginecontract.ClusterToolEnv)
	}
}

// A Probe is a function of the package under contract and has no *testing.T: a SkipError is how it says
// "this contract is for another run" without starting the engine, and Require turns it into the skip.
func TestRequireSkipsWhenTheProbeSaysTheContractIsForAnotherRun(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"as it is", &enginecontract.SkipError{Reason: "contract test skipped: the cluster suite is off"}},
		{"wrapped", fmt.Errorf("probe: %w", &enginecontract.SkipError{Reason: "contract test skipped: the cluster suite is off"})},
	} {
		t.Run(tt.name, func(t *testing.T) {
			openGate(t, enginefixture.Podman)

			got := callRequire(t, enginecontract.Engine{}, tt.err)

			if !got.c.skipped || got.c.failed {
				t.Fatalf("Require skipped = %v, failed = %v (%q), want a skip", got.c.skipped, got.c.failed, got.c.msg)
			}
			if !strings.Contains(got.c.msg, "the cluster suite is off") {
				t.Errorf("skip message = %q, want the reason the probe gave", got.c.msg)
			}
			if got.session != nil {
				t.Errorf("Require returned a session %+v for a skipped contract", got.session)
			}
		})
	}
}

func TestRequireStillFailsWhenTheProbeFails(t *testing.T) {
	openGate(t, enginefixture.Podman)

	got := callRequire(t, enginecontract.Engine{}, errors.New("podman is not answering"))

	if !got.c.failed || got.c.skipped {
		t.Errorf("Require failed = %v, skipped = %v (%q), want a failure: only a SkipError skips", got.c.failed, got.c.skipped, got.c.msg)
	}
}

// ---- The line of the matrix. ----

func TestClusterLinesMustMatch(t *testing.T) {
	dockerN := enginecontract.Engine{Tool: enginefixture.Docker, Version: "29.10.1", Mode: enginefixture.Rootful}
	dockerN1 := enginecontract.Engine{Tool: enginefixture.Docker, Version: "28.5.2", Mode: enginefixture.Rootful}
	podmanN1 := enginecontract.Engine{Tool: enginefixture.Podman, Version: "5.8.11", Mode: enginefixture.Rootless}
	tests := []struct {
		name    string
		engine  enginecontract.Engine
		tool    string
		wantErr []string // substrings; nil: the pair is accepted
	}{
		{"docker N with the tool N", dockerN, "0.33.0", nil},
		{"docker N-1 with the tool N-1", dockerN1, "0.32.0", nil},
		{"rootless podman N with the tool N", podmanN, "0.33.0", nil},
		{"rootless podman N-1 with the tool N-1", podmanN1, "0.32.0", nil},
		{"docker N with the tool N-1", dockerN, "0.32.0", []string{"0.32.0", "29.10.1", "same line"}},
		{"docker N-1 with the tool N", dockerN1, "0.33.0", []string{"0.33.0", "28.5.2", "same line"}},
		{"podman N with the tool N-1", podmanN, "0.32.0", []string{"0.32.0", "6.2.1"}},
		{"podman N-1 with the tool N", podmanN1, "0.33.0", []string{"0.33.0", "5.8.11"}},
		{"a tool version that is neither", podmanN, "0.31.0", []string{"0.31.0", "0.33.0, 0.32.0"}},
		{"no tool version", podmanN, "", []string{"tool"}},
		{"podman rootful is outside what was measured", enginecontract.Engine{Tool: enginefixture.Podman, Version: "6.2.1", Mode: enginefixture.Rootful}, "0.33.0", []string{"rootful", "podman"}},
		{"docker rootless is not a lab VM", enginecontract.Engine{Tool: enginefixture.Docker, Version: "29.10.1", Mode: enginefixture.Rootless}, "0.33.0", []string{"rootless", "docker"}},
		{"an engine the versions file does not list", enginecontract.Engine{Tool: enginefixture.Tool("nerdctl"), Version: "1.0.0", Mode: enginefixture.Rootful}, "0.33.0", []string{"nerdctl"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := enginecontract.CheckClusterLine(tt.engine, tt.tool, supported(t))

			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("CheckClusterLine() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("CheckClusterLine() = nil, want an error")
			}
			for _, w := range tt.wantErr {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("CheckClusterLine() = %q, want it to contain %q", err, w)
				}
			}
		})
	}
}

// ---- Record and Verify of an exchange of the cluster tool. ----

const (
	clusterCampaign = "cluster-tool"
	clusterScenario = "create-one-node"
	clusterFile     = "create-one-node--kind-0.33.0-podman-6.2.1-rootless.cli"
	clusterHome     = "/tmp/ddc-home-1234"
	clusterStdin    = "kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\nnetworking:\n  apiServerAddress: 127.0.0.1\nnodes:\n  - role: control-plane\n"
)

func rawCreate() (enginefixture.Exchange, enginefixture.Redaction) {
	kubeconfig := clusterHome + "/.kube/devdesk-ddc-" + recRun + "-a.yaml"
	return enginefixture.Exchange{
		Argv:   []string{"create", "cluster", "--name", "ddc-" + recRun + "-a", "--kubeconfig", kubeconfig, "--config", "-", "--wait", "5m0s"},
		Stdin:  []byte(clusterStdin + "# " + clusterHome + "\n"),
		Stdout: []byte(""),
		Stderr: []byte("Creating cluster \"ddc-" + recRun + "-a\" ...\nSet kubectl context to \"kind-ddc-" + recRun + "-a\"\n"),
	}, enginefixture.Redaction{
		RunID: recRun, Home: clusterHome,
	}
}

func recordCluster(t *testing.T, s *enginecontract.Session, scenario string, ex enginefixture.Exchange, r enginefixture.Redaction) *recT {
	t.Helper()
	rt := &recT{TB: t}
	rt.run(func() { s.RecordCluster(rt, "0.33.0", clusterCampaign, scenario, "a creation of one node", ex, r) })
	return rt
}

func TestRecordClusterWritesTheProviderInTheNameAndTheStdinInTheFile(t *testing.T) {
	s, out := recordingSession(t, enginecontract.Record)
	ex, red := rawCreate()

	rt := recordCluster(t, s, clusterScenario, ex, red)

	if !rt.quiet() {
		t.Fatalf("RecordCluster reported: %s", rt.text())
	}
	path := filepath.Join(out, clusterCampaign, clusterFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the fixture was not written under the name the importer expects (<scenario>--<tool>-<version>-<provider>-<provider version>-<mode>): %v\ntree: %v", err, treeOf(t, out))
	}
	f, err := enginefixture.Parse(clusterCampaign, clusterFile, data)
	if err != nil {
		t.Fatalf("what RecordCluster wrote is not a valid fixture: %v", err)
	}
	m := f.Meta
	if m.Tool != enginefixture.Kind || m.Version != "0.33.0" || m.Mode != enginefixture.Rootless ||
		m.Provider != (enginefixture.Provider{Tool: enginefixture.Podman, Version: "6.2.1"}) {
		t.Errorf("configuration = %+v, want kind 0.33.0 on podman 6.2.1, rootless (the mode of the engine)", m)
	}
	if m.RecordedBy != enginefixture.RecordedByClusterContract {
		t.Errorf("recorded-by = %q, want %q: the engine recorder's stamp is refused by the importer for a cluster tool", m.RecordedBy, enginefixture.RecordedByClusterContract)
	}
	wantStdin := strings.ReplaceAll(clusterStdin+"# "+clusterHome+"\n", clusterHome, "/home/fixture-user")
	if string(f.Exchange.Stdin) != wantStdin {
		t.Errorf("stdin = %q, want the redacted one %q: the request is part of the exchange and it is redacted like the argv", f.Exchange.Stdin, wantStdin)
	}
	for _, real := range []string{recRun, clusterHome} {
		if strings.Contains(string(data), real) {
			t.Errorf("the file holds %q, which Redact had to replace", real)
		}
	}
	t.Run("mode", func(t *testing.T) {
		skip.OnWindows(t, "Windows reports every writable file as 0666: permission bits say nothing about who can write it")
		if st, err := os.Stat(path); err != nil || st.Mode().Perm()&0o022 != 0 {
			t.Errorf("mode of the fixture = %v (%v), want it not writable by group or others", st.Mode(), err)
		}
	})
}

func TestRecordClusterRefusesWhatRecordRefuses(t *testing.T) {
	t.Run("the same scenario twice", func(t *testing.T) {
		s, _ := recordingSession(t, enginecontract.Record)
		ex, red := rawCreate()
		if rt := recordCluster(t, s, clusterScenario, ex, red); !rt.quiet() {
			t.Fatalf("first RecordCluster reported: %s", rt.text())
		}

		rt := recordCluster(t, s, clusterScenario, ex, red)

		if len(rt.fatals) != 1 || !strings.Contains(rt.fatals[0], "already exists") {
			t.Errorf("fatals = %q, want one that says the file exists", rt.fatals)
		}
	})
	t.Run("a verifying session", func(t *testing.T) {
		s, out := recordingSession(t, enginecontract.Verify)
		ex, red := rawCreate()

		rt := recordCluster(t, s, clusterScenario, ex, red)

		if len(rt.fatals) != 1 || len(treeOf(t, out)) != 0 {
			t.Errorf("fatals = %q, tree = %v, want a Fatal and nothing written", rt.fatals, treeOf(t, out))
		}
	})
	t.Run("outside a test VM", func(t *testing.T) {
		s, out := recordingSession(t, enginecontract.Record)
		enginecontract.SetLabMarkerForTest(t, filepath.Join(t.TempDir(), "absent"))
		ex, red := rawCreate()

		rt := recordCluster(t, s, clusterScenario, ex, red)

		if len(rt.fatals) != 1 || !strings.Contains(rt.fatals[0], "test VM") || len(treeOf(t, out)) != 0 {
			t.Errorf("fatals = %q, tree = %v, want a Fatal that says a test VM is needed and nothing written", rt.fatals, treeOf(t, out))
		}
	})
	t.Run("a name that could leave the directory", func(t *testing.T) {
		s, out := recordingSession(t, enginecontract.Record)
		ex, red := rawCreate()

		rt := recordCluster(t, s, "../x", ex, red)

		if len(rt.fatals) != 1 || len(treeOf(t, out)) != 0 {
			t.Errorf("fatals = %q, tree = %v, want a Fatal and nothing written", rt.fatals, treeOf(t, out))
		}
	})
	t.Run("a leak", func(t *testing.T) {
		s, out := recordingSession(t, enginecontract.Record)
		ex, red := rawCreate()
		ex.Stderr = append(ex.Stderr, []byte("token ghp_"+strings.Repeat("a1B2", 9)+"\n")...)

		rt := recordCluster(t, s, clusterScenario, ex, red)

		if len(rt.fatals) != 1 || len(treeOf(t, out)) != 0 {
			t.Errorf("fatals = %q, tree = %v, want a Fatal and nothing written: the leak check covers the cluster tool too", rt.fatals, treeOf(t, out))
		}
	})
}

// clusterFixture is what a recording of rawCreate on rootless podman 6.2.1 and the tool 0.33.0 produced.
func clusterFixture(toolVersion string, provider enginefixture.Provider, mode enginefixture.Mode) enginefixture.Fixture {
	ex, red := rawCreate()
	redacted, header := enginefixture.Redact(ex, red)
	return enginefixture.Fixture{
		Campaign: clusterCampaign,
		Name:     fmt.Sprintf("%s--kind-%s-%s-%s-%s", clusterScenario, toolVersion, provider.Tool, provider.Version, mode),
		Scenario: clusterScenario,
		Meta: enginefixture.Meta{
			Tool: enginefixture.Kind, Version: toolVersion, Mode: mode, Provider: provider, Recorded: "2026-12-04",
			Scenario: "a creation of one node", Redacted: header, RecordedBy: enginefixture.RecordedByClusterContract,
		},
		Exchange: redacted,
	}
}

var podman621 = enginefixture.Provider{Tool: enginefixture.Podman, Version: "6.2.1"}

func verifyCluster(t *testing.T, fixtures []enginefixture.Fixture, scenario string, ex enginefixture.Exchange, r enginefixture.Redaction, cmp enginecontract.Comparer) *recT {
	t.Helper()
	rt := &recT{TB: t}
	rt.run(func() { verifySession().VerifyClusterAgainst(rt, fixtures, "0.33.0", scenario, ex, r, cmp) })
	return rt
}

func TestVerifyClusterComparesWhatItSawToTheFixtureOfItsConfiguration(t *testing.T) {
	ex, red := rawCreate()

	rt := verifyCluster(t, []enginefixture.Fixture{clusterFixture("0.33.0", podman621, enginefixture.Rootless)}, clusterScenario, ex, red, nil)

	if !rt.quiet() {
		t.Fatalf("an exchange equal to the recorded one, once redacted, was reported: %s", rt.text())
	}
	if want := "compared cluster-tool/create-one-node against " + strings.TrimSuffix(clusterFile, ".cli"); !strings.Contains(strings.Join(rt.logs, "\n"), want) {
		t.Errorf("logs = %q, want one that says %q: contract.sh counts those lines", rt.logs, want)
	}
}

// The tool, its version, its provider, the provider's version and the mode are five keys of one
// configuration: a fixture of any other value is not compared, whatever it holds.
func TestVerifyClusterIgnoresTheFixturesOfOtherConfigurations(t *testing.T) {
	ex, red := rawCreate()
	wrong := func(f enginefixture.Fixture) enginefixture.Fixture {
		f.Exchange.Exit = 99 // would be reported if it were compared
		return f
	}
	fixtures := []enginefixture.Fixture{
		wrong(clusterFixture("0.32.0", podman621, enginefixture.Rootless)),
		wrong(clusterFixture("0.33.0", enginefixture.Provider{Tool: enginefixture.Podman, Version: "5.8.11"}, enginefixture.Rootless)),
		wrong(clusterFixture("0.33.0", enginefixture.Provider{Tool: enginefixture.Docker, Version: "6.2.1"}, enginefixture.Rootless)),
		wrong(clusterFixture("0.33.0", podman621, enginefixture.Rootful)),
		clusterFixture("0.33.0", podman621, enginefixture.Rootless),
	}

	rt := verifyCluster(t, fixtures, clusterScenario, ex, red, nil)

	if !rt.quiet() {
		t.Errorf("a fixture of another configuration was compared: %s", rt.text())
	}
}

func TestVerifyClusterComparesTheStdin(t *testing.T) {
	ex, red := rawCreate()
	ex.Stdin = []byte(strings.Replace(string(ex.Stdin), "127.0.0.1", "0.0.0.0", 1))

	rt := verifyCluster(t, []enginefixture.Fixture{clusterFixture("0.33.0", podman621, enginefixture.Rootless)}, clusterScenario, ex, red, nil)

	if len(rt.errs) == 0 || !strings.Contains(strings.Join(rt.errs, "\n"), "stdin") {
		t.Errorf("errs = %q, want a difference that names stdin: what DevDesk sends the tool is part of the contract", rt.errs)
	}
}

func TestVerifyClusterReportsTheArgvTheExitAndTheStreams(t *testing.T) {
	tests := []struct {
		name   string
		change func(ex *enginefixture.Exchange)
		want   string
	}{
		{"argv", func(ex *enginefixture.Exchange) { ex.Argv = append(ex.Argv[:len(ex.Argv)-1:len(ex.Argv)-1], "5s") }, "argv"},
		{"exit", func(ex *enginefixture.Exchange) { ex.Exit = 1 }, "exit code"},
		{"stderr", func(ex *enginefixture.Exchange) { ex.Stderr = append(ex.Stderr, "x\n"...) }, "stderr"},
		{"stdout", func(ex *enginefixture.Exchange) { ex.Stdout = []byte("x\n") }, "stdout"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ex, red := rawCreate()
			tt.change(&ex)

			rt := verifyCluster(t, []enginefixture.Fixture{clusterFixture("0.33.0", podman621, enginefixture.Rootless)}, clusterScenario, ex, red, nil)

			if len(rt.errs) == 0 || !strings.Contains(strings.Join(rt.errs, "\n"), tt.want) {
				t.Errorf("errs = %q, want a difference that names %q", rt.errs, tt.want)
			}
		})
	}
}

func TestVerifyClusterGivesTheComparerTheRecordedAndTheRedactedExchange(t *testing.T) {
	ex, red := rawCreate()
	ex.Stderr = append(ex.Stderr, "Ready after 23s\n"...)
	called := false
	cmp := func(recorded, got enginefixture.Exchange) error {
		called = true
		if len(got.Stderr) <= len(recorded.Stderr) {
			t.Errorf("the comparer got stderr %q after %q, want the longer redacted one second", got.Stderr, recorded.Stderr)
		}
		return nil
	}

	rt := verifyCluster(t, []enginefixture.Fixture{clusterFixture("0.33.0", podman621, enginefixture.Rootless)}, clusterScenario, ex, red, cmp)

	if !called || !rt.quiet() {
		t.Errorf("comparer called = %v, reports = %s, want it called and the tolerated difference not reported", called, rt.text())
	}
}

func TestVerifyClusterFailsOnAScenarioNobodyRecordedWhenTheConfigurationHasFixtures(t *testing.T) {
	ex, red := rawCreate()

	rt := verifyCluster(t, []enginefixture.Fixture{clusterFixture("0.33.0", podman621, enginefixture.Rootless)}, "create-two-nodes", ex, red, nil)

	if len(rt.fatals) != 1 || !strings.Contains(rt.fatals[0], "create-two-nodes") || !strings.Contains(rt.fatals[0], "cluster-contract:record") {
		t.Errorf("fatals = %q, want one that names the scenario and the task that records it: a contract that compares nothing is worse than none", rt.fatals)
	}
}

func TestVerifyClusterNamesTheClusterRecorderWhenNothingIsRecorded(t *testing.T) {
	ex, red := rawCreate()

	rt := verifyCluster(t, nil, clusterScenario, ex, red, nil)

	text := rt.text()
	if strings.Contains(text, "engine-contract:record") {
		t.Errorf("reports = %q: the advice is the task of the cluster suite, not the engine's", text)
	}
	if !strings.Contains(text, "cluster-contract:record") {
		t.Errorf("reports = %q, want them to name mise run cluster-contract:record, failure or log", text)
	}
}
