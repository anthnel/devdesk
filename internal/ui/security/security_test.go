package security

import (
	"errors"
	"io"
	"log"
	"os"
	"testing"
	"time"

	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/imagepull"
	"github.com/anthnel/devdesk/internal/imageupdate"
	"github.com/anthnel/devdesk/internal/netproxy"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// The scan itself runs Trivy and Gitleaks in containers, and the browser and
// cache commands reach the desktop and the disk. No test executes one: results,
// progress updates and dependency checks are fed in as messages, and the
// assertions are on model state.
//
// These tests drive Update() and View() only — model.go is 1977 lines, the
// largest file in the project and due to be split, so assertions on its
// internals would pin the current layout.
//
// The form persists every toggle with config.Save, so HOME is redirected for
// the whole package: a test must not rewrite the developer's ~/.devdesk.

func TestMain(m *testing.M) {
	// The fake trivy of a rescan test is this binary started under another name (OC-02): answered
	// before anything else, and before the temporary HOME a subprocess must neither create nor delete.
	if code, ok := fakecli.AsTool(); ok {
		os.Exit(code)
	}
	log.SetOutput(io.Discard)
	// No engine and no registry is reached from a test (§3.88).
	localImageDigests = func([]string) map[string][]string { return nil }
	checkImageUpdates = func([]string) map[string]imageupdate.Facts { return nil }
	// Nor the daemon, through the inventory load (DEVDESK-799): "cannot tell" keeps
	// every cached image, as a machine without an engine does. pulled(t, ...)
	// answers a name list for the length of one test and restores this stub.
	docker.ImageNames = func() (docker.ImageIndex, bool) { return nil, false }
	// Nor the engine, through the ID a rescan from the inventory records (DEVDESK-975): "cannot
	// resolve" is an entry with no ID, as on a machine with no engine. A test that rescans installs
	// its own answer with resolvingImageIDs.
	imageIDOf = func(string) (string, error) { return "", errors.New("DEVDESK-799: no engine in a test") }
	// Nor cosign, through the Remediation tab's signature checks (§3.82).
	newPullDeps = func(*config.Config, *scan.Report) imagepull.Deps { return imagepull.Deps{} }
	// Nor the developer's own HTTPS_PROXY, which would add a footer warning to
	// every remediation scan (DEVDESK-583).
	containerForward = func() netproxy.Forward { return netproxy.Forward{} }
	// Nor the machine's clipboard, through the detail's Y (DEVDESK-751). A test
	// that copies installs its own recorder with stubClipboard; reaching this
	// one means a key wrote to the real clipboard.
	writeClipboard = func(text string) error {
		panic("DEVDESK-751: a test wrote to the real clipboard: " + text)
	}

	home, err := os.MkdirTemp("", "devdesk-security-test")
	if err != nil {
		log.SetOutput(os.Stderr)
		panic(err)
	}
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("USERPROFILE", home)

	code := m.Run()

	_ = os.RemoveAll(home)
	log.SetOutput(os.Stderr)
	os.Exit(code)
}

func testConfig() *config.Config {
	cfg := config.Default()
	cfg.Scan.Categories.Vuln.Enabled = true
	cfg.Scan.Categories.Secret.Enabled = true
	cfg.Scan.Tools.Trivy.Image = "aquasec/trivy:latest"
	cfg.Scan.Tools.Gitleaks.Image = "zricethezav/gitleaks:latest"
	return cfg
}

// findingFixtures cover one finding per tab plus a second CVE at a different
// severity, so the tab and severity filters can be told apart.
func findingFixtures() []scan.Finding {
	return []scan.Finding{
		{
			ID: "CVE-2026-0001", Title: "Critical flaw in libfoo", Severity: scan.SeverityCritical,
			Source: "trivy", PkgName: "libfoo", Version: "1.0.0", FixedIn: "1.0.1",
			References: []string{"https://nvd.example/CVE-2026-0001"},
		},
		{
			ID: "CVE-2026-0002", Title: "Medium flaw in libbar", Severity: scan.SeverityMedium,
			Source: "trivy", PkgName: "libbar", Version: "2.0.0",
		},
		{
			ID: "aws-access-token", Title: "AWS key committed", Severity: scan.SeverityHigh,
			Source: "gitleaks", File: "config/prod.env", Line: 12,
			Match: "AKIA...", Fingerprint: "config/prod.env:aws-access-token:12",
		},
		{
			ID: "GPL-3.0", Title: "Copyleft licence on a dependency", Severity: scan.SeverityLow,
			Source: "trivy-license", File: "go.mod",
		},
		{
			ID: "DS002", Title: "Container runs as root", Severity: scan.SeverityHigh,
			Source: "trivy-misconfig", File: "Dockerfile",
		},
	}
}

func resultFixture() *scan.Result {
	return &scan.Result{
		Target:     "/tmp/repo",
		TargetType: scan.TargetDirectory,
		StartTime:  time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC),
		EndTime:    time.Date(2026, 8, 1, 10, 0, 30, 0, time.UTC),
		Duration:   30 * time.Second,
		Counts:     scan.SeverityCounts{Critical: 1, High: 1, Medium: 1, Low: 1},
		Findings:   findingFixtures(),
	}
}

// newTestModel returns a laid-out model on the empty form.
//
// The form is asked for rather than assumed: New() opens on the inventory, and
// a view rooted there returns to it from the results and from a failed scan.
// The form's own tests are about the form, so they say so — and they go with it
// in phase 3.
// inventoryModel returns a laid-out model on the inventory, holding targets.
func inventoryModel(t *testing.T, targets ...scanTarget) Model {
	t.Helper()
	m := feed(t, New(testConfig(), nil), tea.WindowSizeMsg{Width: 160, Height: 30})
	return feed(t, m, InventoryLoadedMsg{Targets: targets})
}

// inventoryFixtures cover both kinds and both ends of the CRITICAL order.
func inventoryFixtures() []scanTarget {
	return []scanTarget{
		{
			Kind: kindImage, Name: "nexus/api:1.4", Scanned: true,
			Counts:    scan.SeverityCounts{Critical: 3, High: 11, Medium: 4, Low: 1},
			ScannedAt: time.Date(2026, 8, 1, 8, 0, 0, 0, time.UTC),
		},
		{
			Kind: kindRepo, Name: "/home/dev/workspaces/devdesk", Scanned: true,
			Counts:    scan.SeverityCounts{Critical: 0, High: 2},
			ScannedAt: time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC),
		},
	}
}

// scannedModel returns a model showing results for the fixture scan.
//
// Built through NewWithPreloadedResult, which is how a result reaches the screen
// now: from the cache, either from a row of the inventory or from a row of the
// list it was scanned in. Nothing runs a scan and then shows it in place any
// more — that was the form's path.
func scannedModel(t *testing.T) Model {
	t.Helper()
	return feed(t, NewWithPreloadedResult(testConfig(), nil, resultFixture()),
		tea.WindowSizeMsg{Width: 160, Height: 30})
}

// detailsModel returns a model in the details view for the first CVE.
func detailsModel(t *testing.T) Model {
	t.Helper()
	return feed(t, scannedModel(t), testutil.Key("enter"))
}

func feed(t *testing.T, m Model, msgs ...tea.Msg) Model {
	t.Helper()
	for _, msg := range msgs {
		m, _ = step(t, m, msg)
	}
	return m
}

func step(t *testing.T, m Model, msg tea.Msg) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	updated, ok := next.(Model)
	if !ok {
		t.Fatalf("Update() returned %T, want security.Model", next)
	}
	return updated, cmd
}

// scanAll runs A and answers its modal, which is what one key used to do.
// purge is the checkbox: ctrl+a's half of the old pair (§3.26).
func scanAll(t *testing.T, m Model, purge bool) (Model, tea.Cmd) {
	t.Helper()
	m, _ = step(t, m, testutil.Key(keymap.ScanAll))
	if m.scanAllModal == nil {
		t.Fatal("A did not open the scan-all confirmation")
	}
	return step(t, m, sharedcomponents.OptionConfirmModalYesMsg{Option: purge})
}

// rowIDs returns the ID cell of every table row.
func rowIDs(rows []table.Row) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row[1])
	}
	return ids
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The details name what has to move: a base image package and an application
// dependency are cleared by different things, and a result cached before the
// class was recorded says nothing rather than guessing.
func TestDetailsNameThePackageKind(t *testing.T) {
	tests := []struct {
		class string
		want  string
	}{
		{scan.ClassOSPackages, "Base image package"},
		{scan.ClassLangPackages, "Application dependency"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := packageKind(tt.class); got != tt.want {
			t.Errorf("packageKind(%q) = %q, want %q", tt.class, got, tt.want)
		}
	}
}
