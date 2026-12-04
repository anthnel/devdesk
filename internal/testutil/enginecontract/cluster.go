package enginecontract

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/enginefixture"
)

// ClusterToolEnv is the variable that says a run is the cluster suite, and for which tool. contract.sh writes
// it in the environment of the test binary, in the VM, for `--suite cluster`; the user never sets it in a
// task or a workflow (TestNothingOpensTheClusterContractGate).
const ClusterToolEnv = "DEVDESK_CLUSTER_CONTRACT_TOOL"

// DecideClusterSuite is the second gate, for a package that holds contracts of the cluster tool. It is pure
// and reads only ClusterToolEnv through getenv: the variable unset is a skip that names it and the task that
// sets it up, any value but the tool the suite is about (compared exactly, case and spaces included) is a
// refusal. It opens nothing: Decide, the engine gate, is still the first rule, and Require still comes first
// in every contract.
func DecideClusterSuite(getenv func(string) string) (skip, refuse string) {
	switch v := getenv(ClusterToolEnv); v {
	case "":
		return "contract test skipped: it creates clusters, and only the cluster suite does; set " + ClusterToolEnv +
			"=kind (mise run cluster-contract runs the contracts in the test VMs; mise run engine-contract never does)", ""
	case string(enginefixture.Kind):
		return "", ""
	default:
		return "", fmt.Sprintf("contract test refused: %s must be kind, it is %q", ClusterToolEnv, v)
	}
}

// SkipError is what a Probe returns when the contract is not meant for this run: Require skips the test with
// Reason. A probe has no *testing.T, so this is how it says so without starting anything.
type SkipError struct{ Reason string }

func (e *SkipError) Error() string { return e.Reason }

// CheckClusterLine checks that the cluster tool and its engine sit on the same line of versions.env (N with
// N, N-1 with N-1) and that the pair is one the lab measured: Docker rootful, Podman rootless.
func CheckClusterLine(e Engine, toolVersion string, s enginefixture.Supported) error {
	if toolVersion == "" {
		return errors.New("the cluster tool answered no version")
	}
	measured := (e.Tool == enginefixture.Docker && e.Mode == enginefixture.Rootful) || (e.Tool == enginefixture.Podman && e.Mode == enginefixture.Rootless)
	if !measured {
		return fmt.Errorf("%s %s: the cluster contracts cover docker rootful and podman rootless, not %s", e.Tool, e.Mode, e.Mode)
	}
	el, ok := s.Line(e.Tool, e.Version)
	if !ok {
		return fmt.Errorf("%s %s is not a version versions.env lists (%s)", e.Tool, e.Version, strings.Join(s[e.Tool], ", "))
	}
	tl, ok := s.Line(enginefixture.Kind, toolVersion)
	if !ok {
		return fmt.Errorf("kind %s is neither N nor N-1: versions.env pins %s (N, N-1)", toolVersion, strings.Join(s[enginefixture.Kind], ", "))
	}
	if el != tl {
		return fmt.Errorf("kind %s and %s %s are not on the same line of versions.env", toolVersion, e.Tool, e.Version)
	}
	return nil
}

// RecordCluster is Record for an exchange of the cluster tool run on s.Engine: the file is
// <OutDir>/<campaign>/<scenario>--kind-<version>-<provider>-<provider version>-<mode>.cli, stamped
// RecordedByClusterContract, and the stdin (the configuration sent to the tool) is redacted with the rest.
func (s *Session) RecordCluster(t testing.TB, toolVersion, campaign, scenario, text string, ex enginefixture.Exchange, r enginefixture.Redaction) {
	t.Helper()
	if s.Mode != Record {
		t.Fatalf("recording needs a recording session: mode %q", s.Mode)
	}
	s.recordWith(t, campaign, scenario, text, ex, r, enginefixture.Meta{
		Tool: enginefixture.Kind, Version: toolVersion, Mode: s.Engine.Mode,
		Provider: enginefixture.Provider{Tool: s.Engine.Tool, Version: s.Engine.Version},
		Recorded: time.Now().UTC().Format(time.DateOnly), RecordedBy: enginefixture.RecordedByClusterContract,
	})
}

// ClusterRequireFixtures says whether VerifyCluster fails when the cluster tool has no recorded fixture at all
// for the configuration it runs on. It is false while no fixture of the cluster tool is versioned (the first
// recording is a run in the test VMs, by hand), and TestClusterRequireFixturesFollowsTheVersionedFixtures fails
// when the first one is versioned and this stays false. Until then the contracts log that nothing was compared.
const ClusterRequireFixtures = false

// VerifyCluster is Verify for an exchange of the cluster tool run on s.Engine: it loads the campaign and
// compares the scenario with the fixture of the configuration (the tool, its version, the provider, its
// version and the mode).
func (s *Session) VerifyCluster(t testing.TB, toolVersion, campaign, scenario string, ex enginefixture.Exchange, r enginefixture.Redaction, cmp Comparer) {
	t.Helper()
	fixtures, err := enginefixture.Load(campaign)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("loading the recorded fixtures of %q: %v", campaign, err)
	}
	s.VerifyClusterAgainst(t, fixtures, toolVersion, scenario, ex, r, cmp)
}

// VerifyClusterAgainst is VerifyCluster over the fixtures it was given. A configuration with fixtures but
// none for the scenario is a failure (the scenario was renamed or misspelled); a configuration with none at
// all is logged, nothing is compared, until ClusterRequireFixtures is true. The argv,
// the exit code, the stdin and the streams are compared, the last two through cmp when there is one.
func (s *Session) VerifyClusterAgainst(t testing.TB, fixtures []enginefixture.Fixture, toolVersion, scenario string, ex enginefixture.Exchange, r enginefixture.Redaction, cmp Comparer) {
	t.Helper()
	config := enginefixture.ForCluster(fixtures, toolVersion, s.Engine.Tool, s.Engine.Version, s.Engine.Mode)
	var recorded *enginefixture.Fixture
	for i := range config {
		if config[i].Scenario == scenario {
			recorded = &config[i]
			break
		}
	}
	switch {
	case recorded == nil && len(config) > 0:
		t.Fatalf("no recorded fixture for scenario %q, but %d exist for kind %s on %s %s %s: the scenario is misspelled or was renamed; record it with mise run cluster-contract:record",
			scenario, len(config), toolVersion, s.Engine.Tool, s.Engine.Version, s.Engine.Mode)
	case recorded == nil && ClusterRequireFixtures:
		t.Fatalf("no recorded fixture for kind %s on %s %s %s, scenario %q: fixtures are versioned, so a contract may not go without; record it with mise run cluster-contract:record",
			toolVersion, s.Engine.Tool, s.Engine.Version, s.Engine.Mode, scenario)
	case recorded == nil:
		t.Logf("no recorded fixture for kind %s on %s %s %s, scenario %q: nothing was compared; record it with mise run cluster-contract:record",
			toolVersion, s.Engine.Tool, s.Engine.Version, s.Engine.Mode, scenario)
		return
	}
	t.Logf("compared %s/%s against %s", recorded.Campaign, scenario, recorded.Name)
	got, _ := enginefixture.Redact(ex, withPinnedImage(r))
	for _, d := range differences(recorded.Exchange, got, cmp) {
		t.Errorf("scenario %q differs from %s: %s", scenario, recorded.Name, d)
	}
}
