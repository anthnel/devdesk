package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// DEVDESK-981: .github/scripts/go-test-summary.sh turns the log of a `go test` run
// into the Markdown of the job summary. The log is written by the code under test,
// so a test or a package can carry any text: the summary must hold none of it as
// active Markdown nor as a workflow command, and must count the tests that failed
// (the leaves), not a parent and its subtests.

func summarize(t *testing.T, log, outcome string) string {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on this machine")
	}
	root := moduleRoot(t)
	file := filepath.Join(t.TempDir(), "test.log")
	if err := os.WriteFile(file, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(bash, filepath.Join(root, ".github", "scripts", "go-test-summary.sh"), file, outcome).CombinedOutput()
	if err != nil {
		t.Fatalf("go-test-summary.sh: %v\n%s", err, out)
	}
	return string(out)
}

const sampleLog = "ok  \tgithub.com/anthnel/devdesk/internal/cluster\t0.5s\n" +
	"--- FAIL: TestParent (0.01s)\n" +
	"    --- FAIL: TestParent/one (0.00s)\n" +
	"    --- FAIL: TestParent/two (0.00s)\n" +
	"--- FAIL: TestAlone (1.20s)\n" +
	"FAIL\tgithub.com/anthnel/devdesk/internal/docker\t3.1s\n" +
	"FAIL\tgithub.com/anthnel/devdesk/internal/kind [build failed]\n" +
	"?   \tgithub.com/anthnel/devdesk/internal/x\t[no test files]\n"

func TestTheSummaryCountsTheTestsThatFailedNotTheirParents(t *testing.T) {
	out := summarize(t, sampleLog, "failure")
	for _, want := range []string{
		"| passed | 1 |", "| failed | 1 |", "| did not build | 1 |", "| no test files | 1 |",
		"- `internal/docker` (3 failing)", "  - `TestParent/one`", "  - `TestParent/two`", "  - `TestAlone`",
		"- `internal/kind`",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the summary has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "`TestParent`") {
		t.Errorf("the parent of failed subtests is listed next to them:\n%s", out)
	}
}

var (
	tableRow = regexp.MustCompile("^\\|[^`<>\\[]*\\|$")
	// A list item holds one code span, and nothing in it can close the span or open a
	// link, a tag or a table cell.
	moreLines = regexp.MustCompile(`^[0-9]+ more lines are in the step log\.$`)
	listItem  = regexp.MustCompile("^ *- `[^`|<>\\[]*`( \\([0-9]+ failing\\))?$")
)

func TestTheSummaryHoldsNoActiveMarkdownNorWorkflowCommand(t *testing.T) {
	log := "--- FAIL: TestA/sub_`evil`_|_x (0.00s)\n" +
		"--- FAIL: TestB/<img_src=x>_[link](http://x) (0.00s)\n" +
		"::add-mask::x\n" +
		"--- FAIL: TestC/::set-output_name=a::b (0.00s)\n" +
		"FAIL\tgithub.com/anthnel/devdesk/internal/`bad`|pkg<b>\t1.0s\n" +
		"ok  \tgithub.com/anthnel/devdesk/internal/ok\t0.1s\n"
	// The outcome comes from the workflow, but it is sanitized all the same.
	out := summarize(t, log, "fail`ure|<x>")
	if strings.Contains(out, "::") {
		t.Errorf("the summary holds a workflow command marker:\n%s", out)
	}
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		switch {
		case line == "", strings.HasPrefix(line, "### "), strings.HasPrefix(line, "#### "):
			if strings.ContainsAny(line, "`|<>[") {
				t.Errorf("the heading %q holds active Markdown", line)
			}
		case strings.HasPrefix(line, "|"):
			if !tableRow.MatchString(line) {
				t.Errorf("the table row %q holds active Markdown", line)
			}
		case listItem.MatchString(line):
		case moreLines.MatchString(line) || strings.HasPrefix(line, "A test binary"):
		default:
			t.Errorf("the line %q is neither a heading, a table row nor a safe list item", line)
		}
	}
	if !strings.Contains(out, "TestA/sub_") || !strings.Contains(out, "evil") {
		t.Errorf("the hostile name is not shown at all (it should be, made harmless):\n%s", out)
	}
}

// DEVDESK-1057: on macOS a test printed a path that is not UTF-8, the awk of the runner stopped on it in
// the UTF-8 locale of the job ("towc: multibyte conversion failure") and the summary step wrote neither
// the summary nor the warning. The script reads the log as bytes whatever locale it is started in.
func TestTheSummaryReadsALogThatIsNotUTF8InAUTF8Locale(t *testing.T) {
	t.Setenv("LC_ALL", "en_US.UTF-8")
	t.Setenv("LANG", "en_US.UTF-8")
	log := "--- FAIL: TestBad/name_\xff\xfe_x (0.00s)\n" +
		"    status_test.go:141: gitrepo: open /tmp/repo/bad\xff\xfeutf8: illegal byte sequence\n" +
		"FAIL\tgithub.com/anthnel/devdesk/internal/gitread\t1.0s\n"
	out := summarize(t, log, "failure")
	if !strings.Contains(out, "- `internal/gitread` (1 failing)") || !strings.Contains(out, "  - `TestBad/name____x`") {
		t.Errorf("the summary of a log that is not UTF-8 is wrong:\n%s", out)
	}
	src, err := os.ReadFile(filepath.Join(moduleRoot(t), ".github", "scripts", "go-test-summary.sh"))
	if err != nil {
		t.Fatal(err)
	}
	// the awk of this machine may read any byte in any locale; the one of macOS does not, so the
	// script must say so itself
	if !regexp.MustCompile(`(?m)^export LC_ALL=C$`).Match(src) {
		t.Error("go-test-summary.sh does not set LC_ALL=C: the awk of macOS stops on a byte that is not UTF-8")
	}
}

func TestTheSummaryOfAnEmptyLogSaysSo(t *testing.T) {
	out := summarize(t, "", "failure")
	if !strings.Contains(out, "wrote no output") {
		t.Errorf("summary of an empty log = %q", out)
	}
}

func TestTheSummaryIsCapped(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 400; i++ {
		b.WriteString("--- FAIL: TestMany" + strings.Repeat("x", i%7) + "N" + string(rune('a'+i%26)) + "\n")
	}
	b.WriteString("FAIL\tgithub.com/anthnel/devdesk/internal/many\t1.0s\n")
	out := summarize(t, b.String(), "failure")
	if n := strings.Count(out, "\n"); n > 200 {
		t.Errorf("the summary has %d lines, want a capped one", n)
	}
	if !strings.Contains(out, "more lines are in the step log") {
		t.Errorf("the cut is not announced:\n%s", out)
	}
}
