package gitrepo

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// replaySkip is the pattern the replayed run leaves out: this very test.
const replaySkip = "^TestTheSuiteSkipsWhenGitCannotBeUsed$"

// A git that is absent or older than 2.32 must turn the suite of the harness
// into skips with the reason, never into failures: a machine that cannot run it
// is not a broken build. The suite runs again in a child process, the test
// binary itself, with a PATH that holds only a fake git (fakecli) or nothing.
func TestTheSuiteSkipsWhenGitCannotBeUsed(t *testing.T) {
	tests := []struct {
		name    string
		install func(t *testing.T)
		reason  string
	}{
		{"git 2.30.0", func(t *testing.T) {
			fakecli.Install(t, fakecli.Scenario{
				{Tool: "git", Args: []string{"--version"}, Reply: fakecli.Reply{Stdout: "git version 2.30.0\n"}},
			}, "git")
		}, "git 2.30.0 is older than 2.32"},
		{"git absent", func(t *testing.T) { fakecli.Install(t, nil) }, "git is not available"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.install(t) // sets PATH and the fake's state; the child inherits them
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(self, "-test.v", "-test.count=1", "-test.skip="+replaySkip).CombinedOutput()
			text := string(out)
			if err != nil {
				t.Errorf("the replayed suite failed: %v\n%s", err, text)
			}
			if strings.Contains(text, "--- FAIL") {
				t.Errorf("the replayed suite has failures:\n%s", text)
			}
			if !strings.Contains(text, "--- SKIP: TestFactories") {
				t.Errorf("TestFactories must be skipped:\n%s", text)
			}
			if !strings.Contains(text, tt.reason) {
				t.Errorf("the skips must say %q:\n%s", tt.reason, text)
			}
		})
	}
}
