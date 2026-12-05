package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func TestMain(m *testing.M) { os.Exit(gitrepo.RunIsolated(m)) }

// count is a line of the report: the label padded to the report's column, then the number.
func count(label string, n int) string { return fmt.Sprintf("%-38s %d", label, n) }

func sample(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return out.String(), errb.String(), code
}

// The report is counts only: no path, no value, no key name, however hostile the repositories.
func TestTheReportHoldsCountsAndNothingElse(t *testing.T) {
	clean := gitrepo.New(t)
	unknown := gitrepo.New(t)
	unknown.SetConfig("secretsection.secretvar", "SECRETVALUE")
	refused := gitrepo.New(t)
	refused.SetConfig("core.sshCommand", "SECRETVALUE")
	refused.SetConfig("merge.SECRETNAME.driver", "SECRETVALUE")
	notARepo := gitrepo.NotARepository(t)

	out, errText, code := sample(t, clean.Root, unknown.Root, refused.Root, notARepo)
	if code != 0 || errText != "" {
		t.Fatalf("code %d, stderr %q", code, errText)
	}
	for _, want := range []string{
		count("repositories given:", 4),
		count("  could not be read:", 1),
		count("    only known settings:", 1),
		count("    an unknown setting, none refused:", 1),
		count("    a refused setting:", 1),
		"outside the safe list: 2 of 3 (67%)",
		"WARNING: 67% of the repositories hold a setting outside the safe list",
		"NOTE: 3 repositories read",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report lacks %q:\n%s", want, out)
		}
	}
	for _, leak := range []string{"SECRET", "secretsection", "sshcommand", "merge", clean.Root, filepath.Dir(clean.Root), notARepo} {
		if strings.Contains(out, leak) {
			t.Errorf("%q is in the report:\n%s", leak, out)
		}
	}
}

func TestShapesAreOptInAndHoldNoSubsection(t *testing.T) {
	refused := gitrepo.New(t)
	refused.SetConfig("merge.SECRETNAME.driver", "SECRETVALUE")
	refused.SetConfig("secretsection.var", "SECRETVALUE")
	out, _, code := sample(t, "-shapes", refused.Root)
	if code != 0 {
		t.Fatalf("code %d", code)
	}
	for _, want := range []string{"refused  merge.<name>.driver", "unknown  secretsection.var"} {
		if !strings.Contains(out, want) {
			t.Errorf("the shapes lack %q:\n%s", want, out)
		}
	}
	for _, leak := range []string{"SECRET", refused.Root} {
		if strings.Contains(out, leak) {
			t.Errorf("%q is in the report:\n%s", leak, out)
		}
	}
}

func TestScanFindsTheRepositoriesOfAFolder(t *testing.T) {
	a := gitrepo.New(t)
	parent := filepath.Dir(a.Root)
	if err := os.MkdirAll(filepath.Join(parent, "not-a-repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, _, code := sample(t, "-scan", parent)
	if code != 0 || !strings.Contains(out, count("repositories given:", 1)) {
		t.Errorf("code %d:\n%s", code, out)
	}
}

func TestUsageAndFolderErrorsPrintNoPath(t *testing.T) {
	if _, _, code := sample(t); code != 2 {
		t.Errorf("no argument: code %d", code)
	}
	missing := filepath.Join(gitrepo.NotARepository(t), "SECRETDIR", "gone")
	_, errText, code := sample(t, "-scan", missing)
	if code != 2 || strings.Contains(errText, "SECRETDIR") {
		t.Errorf("code %d, stderr %q", code, errText)
	}
}

func TestTheStrictThresholdIsStated(t *testing.T) {
	var args []string
	for i := 0; i < 20; i++ {
		args = append(args, gitrepo.New(t).Root)
	}
	out, _, _ := sample(t, args...)
	if !strings.Contains(out, "the strict audit would refuse: 0 of 20 (0%)") || !strings.Contains(out, ": met") || strings.Contains(out, "NOTE:") {
		t.Errorf("report:\n%s", out)
	}
}
