package gitview

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// measuredSwitch is what `git switch` printed, as it printed it, when it could not put every file of the
// branch in the work tree (GG-26c, DEVDESK-928). The texts are the dated measurement
// docs/measurements/2026-12-08-switch-cut-short.md, taken with LC_ALL=C through the executor (`gitexec.Run`,
// `WriteLocal`, `switch --no-guess --no-overwrite-ignore <branch>`), the way the view starts it: on Linux with
// git 2.47.3 (Platform "linux") and on a GitHub-hosted Windows runner with git 2.56.1.windows.1 (Platform
// "windows", run 48018834972, read from the log of the probe switch_probe_windows_test.go). Rules, the ones of
// the other measured tables (internal/gitnet/measured_test.go):
//
//   - a text is added to this table only after it was observed; a text a design needs and nobody
//     measured is not in it (nothing here was measured on macOS);
//   - the 300-character name of the long-name cases is written `<x300>`, and the 168-character folder of the
//     Windows long-path case `deep/<d40>/<d40>/<d40>/<d40>` (`<d40>` is a run of 40 `d`);
//   - TestMeasuredSwitchTextsAreInTheMeasurement fails on an anchor that is not in the note, so a typo here
//     cannot pass for a measured text, and measured_switch_linux_test.go replays the Linux scenarios on the
//     git of the machine and fails when it words a line otherwise (a Windows row is not replayed anywhere).
//
// Two of the three Linux cases and the Windows locked file end with exit 0 and "Switched to branch": git went on
// after it could not write a file, said so on an `error:` line, and moved HEAD. The others did nothing.
var measuredSwitch = []struct {
	ID       string
	Platform string // "linux" or "windows"
	Scenario string
	// Exit is the exit code of the switch; HeadAfter is `git symbolic-ref HEAD` after it.
	Exit      int
	Stdout    string
	Stderr    string
	HeadAfter string
	// StatusOut and StatusErr are the standard output and error of `git status --porcelain` after it.
	StatusOut string
	StatusErr string
	// Anchors are the lines of the note that hold these texts.
	Anchors []string
}{
	{
		ID:        "read-only-directory",
		Platform:  "linux",
		Scenario:  "the branch changes d/f, and d is a directory the user cannot write in (the stand-in of a locked file)",
		Exit:      0,
		Stdout:    "M\td/f\n",
		Stderr:    "error: unable to unlink old 'd/f': Permission denied\nSwitched to branch 'feat'\n",
		HeadAfter: "refs/heads/feat",
		StatusOut: " M d/f",
		Anchors:   []string{"error: unable to unlink old 'd/f': Permission denied", "Switched to branch 'feat'"},
	},
	{
		ID:        "top-level-name-too-long",
		Platform:  "linux",
		Scenario:  "the branch adds a file at the top of the work tree whose name is 300 bytes (the limit is 255 per component)",
		Exit:      1,
		Stdout:    "",
		Stderr:    "error: cannot stat '<x300>': File name too long\n",
		HeadAfter: "refs/heads/main",
		StatusOut: "",
		Anchors:   []string{"error: cannot stat '<x300>': File name too long"},
	},
	{
		ID:        "nested-name-too-long",
		Platform:  "linux",
		Scenario:  "the branch adds d/<300 bytes>, and d does not exist yet",
		Exit:      0,
		Stdout:    "D\td/<x300>\n",
		Stderr:    "error: unable to create file d/<x300>: File name too long\nSwitched to branch 'feat'\n",
		HeadAfter: "refs/heads/feat",
		StatusOut: "",
		StatusErr: "d/<x300>: File name too long",
		Anchors:   []string{"error: unable to create file d/<x300>: File name too long"},
	},
	{
		ID:        "windows-locked-file",
		Platform:  "windows",
		Scenario:  "the branch changes a.txt, m/locked.txt and z.txt, and another handle holds m/locked.txt open without FILE_SHARE_DELETE; git 2.56.1.windows.1",
		Exit:      0,
		Stdout:    "M\tm/locked.txt\n",
		Stderr:    "error: unable to unlink old 'm/locked.txt': Invalid argument\nSwitched to branch 'feat'\n",
		HeadAfter: "refs/heads/feat",
		// read with the harness's commands, which cut the system configuration off, after a switch that did not: a.txt and
		// z.txt are in it with CRLF content (the note says why this is not a count of files not updated)
		StatusOut: " M a.txt\n M m/locked.txt\n M z.txt",
		Anchors:   []string{"error: unable to unlink old 'm/locked.txt': Invalid argument", "Switched to branch 'feat'"},
	},
	{
		ID:        "windows-path-too-long",
		Platform:  "windows",
		Scenario:  "the branch adds a file whose path is 300 characters, with core.longpaths=false; git 2.56.1.windows.1",
		Exit:      128,
		Stdout:    "",
		Stderr:    "fatal: cannot create directory at 'deep/<d40>/<d40>/<d40>/<d40>': Filename too long\n",
		HeadAfter: "refs/heads/main",
		StatusOut: "",
		Anchors:   []string{"fatal: cannot create directory at 'deep/<d40>/<d40>/<d40>/<d40>': Filename too long"},
	},
}

const switchMeasurementFile = "../../../../docs/measurements/2026-12-08-switch-cut-short.md"

func TestMeasuredSwitchTextsAreInTheMeasurement(t *testing.T) {
	raw, err := os.ReadFile(switchMeasurementFile)
	if err != nil {
		t.Fatalf("the measurement note: %v", err)
	}
	doc := string(raw)
	for _, m := range measuredSwitch {
		if len(m.Anchors) == 0 {
			t.Errorf("%s has no anchor: say where in the note it is", m.ID)
		}
		for _, a := range m.Anchors {
			if !strings.Contains(doc, a) {
				t.Errorf("%s: %q is not in %s", m.ID, a, switchMeasurementFile)
			}
		}
		// the note quotes each text the way Go writes a string, so the whole text is looked for, not its lines
		for _, text := range []string{m.Stdout, m.Stderr, m.StatusOut, m.StatusErr} {
			if text != "" && !strings.Contains(doc, strconv.Quote(text)) {
				t.Errorf("%s: %s is not in the note", m.ID, strconv.Quote(text))
			}
		}
	}
}

// What a switch that was cut short says when it exits 0 must not be read as a success by a test that only
// looks at the exit code: two of the measured cases are exactly that.
func TestMeasuredSwitchHasTheSuccessThatIsNotOne(t *testing.T) {
	partial := map[string]int{}
	for _, m := range measuredSwitch {
		if m.Exit == 0 && strings.Contains(m.Stderr, "error: ") {
			partial[m.Platform]++
		}
	}
	if partial["linux"] != 2 || partial["windows"] != 1 {
		t.Errorf("cases that exit 0 with an error line: %v, want 2 on linux and 1 on windows (the note says so)", partial)
	}
}
