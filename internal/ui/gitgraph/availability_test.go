package gitgraph

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// report is what scan.Detect would have answered on a machine, without a git to install: the
// seam of the story is the Report itself.
func report(available bool, version string) *scan.Report {
	return &scan.Report{GitAvailable: available, GitVersion: version}
}

func TestTheEntryIsGreyedWithTheReasonOfTheFirstProblem(t *testing.T) {
	tests := []struct {
		name  string
		tools *scan.Report
		repo  bool
		want  string // "" is lit
	}{
		{"git absent", report(false, ""), true, "Git is not installed or not on the PATH"},
		{"git absent wins over a version left in the report", report(false, "git version 2.47.3"), true, "Git is not installed or not on the PATH"},
		{"git too old", report(true, "git version 2.30.2"), true, "Git 2.30.2 is too old: DevDesk needs 2.32 or later"},
		{"git one release too old", report(true, "git version 2.31.9"), true, "Git 2.31.9 is too old: DevDesk needs 2.32 or later"},
		{"git exactly the minimum", report(true, "git version 2.32.0"), true, ""},
		{"git recent", report(true, "git version 2.47.3"), true, ""},
		{"git of a later major", report(true, "git version 3.0.0"), true, ""},
		{"git of an older major", report(true, "git version 1.9.5"), true, "Git 1.9.5 is too old: DevDesk needs 2.32 or later"},
		{"an Apple build", report(true, "git version 2.39.5 (Apple Git-154)"), true, ""},
		{"a Windows build", report(true, "git version 2.51.0.windows.1"), true, ""},
		{"an old Windows build", report(true, "git version 2.30.0.windows.2"), true, "Git 2.30.0 is too old: DevDesk needs 2.32 or later"},
		{"a version already cleaned", report(true, "2.47.3"), true, ""},
		{"not a repository", report(true, "git version 2.47.3"), false, "Not a git repository"},
		{"git absent beats not a repository", report(false, ""), false, "Git is not installed or not on the PATH"},
		{"too old beats not a repository", report(true, "git version 2.30.2"), false, "Git 2.30.2 is too old: DevDesk needs 2.32 or later"},
		// D14: not knowing is not knowing that not. An answer that cannot be read stops nothing.
		{"an unreadable version stops nothing", report(true, "git version banana"), true, ""},
		{"an empty version stops nothing", report(true, ""), true, ""},
		{"an unreadable version on a folder", report(true, "git version banana"), false, "Not a git repository"},
		// The router has not answered yet: the detection is not in, so nothing is known.
		{"no detection yet", nil, true, ""},
		{"no detection yet, not a repository", nil, false, "Not a git repository"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := EntryAvailability(FactsOf(tc.tools, tc.repo))
			if a.Reason != tc.want {
				t.Errorf("reason = %q, want %q", a.Reason, tc.want)
			}
			if a.Enabled() != (tc.want == "") {
				t.Errorf("Enabled() = %v with reason %q", a.Enabled(), a.Reason)
			}
		})
	}
}

// Rule 130: one computation, two readers. The header greys the key from the verdict and the
// handler refuses with the verdict's reason; there is no second place that decides.
// The folder of a row that is gone is a fact the router reads (a stat, off the update loop) and
// hands over; it refuses with its own sentence, after git's own problems and before the one of a
// folder that is not a repository.
func TestAFolderThatIsGoneIsItsOwnProblem(t *testing.T) {
	tests := []struct {
		name  string
		tools *scan.Report
		repo  bool
		gone  bool
		want  string
	}{
		{"gone", report(true, "git version 2.47.3"), true, true, "Folder no longer exists"},
		{"gone and no longer a repository", report(true, "git version 2.47.3"), false, true, "Folder no longer exists"},
		{"there", report(true, "git version 2.47.3"), true, false, ""},
		{"git absent comes first", report(false, ""), true, true, "Git is not installed or not on the PATH"},
		{"git too old comes first", report(true, "git version 2.30.2"), true, true, "Git 2.30.2 is too old: DevDesk needs 2.32 or later"},
		{"no detection yet", nil, true, true, "Folder no longer exists"},
		{"an unreadable version does not hide it", report(true, "git version banana"), true, true, "Folder no longer exists"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := FactsOf(tc.tools, tc.repo)
			f.FolderGone = tc.gone
			v := Assess(f)
			if got := EntryAvailability(f).Reason; got != tc.want {
				t.Errorf("reason = %q, want %q", got, tc.want)
			}
			if tc.want == "Folder no longer exists" {
				if v.Problem != ProblemFolderGone {
					t.Errorf("problem = %v", v.Problem)
				}
				if r, _ := v.Refusal(); r.Code != CodeFolderGone {
					t.Errorf("code = %q", r.Code)
				}
			}
		})
	}
}

func TestTheHeaderAndTheHandlerReadOneVerdict(t *testing.T) {
	for _, tools := range []*scan.Report{nil, report(false, ""), report(true, "git version 2.30.2"), report(true, "git version 2.47.3"), report(true, "git version ?")} {
		for _, repo := range []bool{true, false} {
			f := FactsOf(tools, repo)
			f.FolderGone = !repo
			v := Assess(f)
			header := EntryAvailability(f)
			refusal, blocked := v.Refusal()
			if blocked == header.Enabled() {
				t.Errorf("%+v: blocked=%v but the header says enabled=%v", f, blocked, header.Enabled())
			}
			if blocked && refusal.Text != header.Reason {
				t.Errorf("%+v: the handler says %q, the header %q", f, refusal.Text, header.Reason)
			}
			if blocked != v.Blocks() {
				t.Errorf("%+v: Blocks() = %v, Refusal() says %v", f, v.Blocks(), blocked)
			}
		}
	}
}

func TestAnUnreadableVersionIsANoticeAndNeverARefusal(t *testing.T) {
	v := Assess(FactsOf(report(true, "git version banana"), true))
	if v.Blocks() {
		t.Fatal("an unreadable version blocks the entry")
	}
	n, ok := v.Notice()
	if !ok {
		t.Fatal("no notice for an unreadable version")
	}
	if !strings.HasPrefix(n.Text, "Cannot read the git version") {
		t.Errorf("notice = %q", n.Text)
	}
	for _, tc := range []struct {
		name  string
		tools *scan.Report
		repo  bool
	}{
		{"readable", report(true, "git version 2.47.3"), true},
		{"too old", report(true, "git version 2.30.2"), true},
		{"absent", report(false, ""), true},
		{"no detection", nil, true},
	} {
		if n, ok := Assess(FactsOf(tc.tools, tc.repo)).Notice(); ok {
			t.Errorf("%s: unexpected notice %q", tc.name, n.Text)
		}
	}
	// The notice stays whatever else is true of the row.
	if _, ok := Assess(FactsOf(report(true, "git version banana"), false)).Notice(); !ok {
		t.Error("the notice goes away on a folder that is not a repository")
	}
}

func TestTheVerdictNamesItsProblem(t *testing.T) {
	tests := []struct {
		tools *scan.Report
		repo  bool
		want  Problem
	}{
		{report(false, ""), true, ProblemGitAbsent},
		{report(true, "git version 2.30.2"), true, ProblemGitTooOld},
		{report(true, "git version 2.47.3"), false, ProblemNotARepository},
		{report(true, "git version 2.47.3"), true, ProblemNone},
		{report(true, "git version banana"), true, ProblemNone},
		{nil, true, ProblemNone},
	}
	for _, tc := range tests {
		if got := Assess(FactsOf(tc.tools, tc.repo)).Problem; got != tc.want {
			t.Errorf("%+v repo=%v: problem = %v, want %v", tc.tools, tc.repo, got, tc.want)
		}
	}
}

func TestFactsAreACopyOfTheReport(t *testing.T) {
	r := report(true, "git version 2.47.3")
	f := FactsOf(r, true)
	r.GitAvailable = false
	r.GitVersion = "git version 2.1.0"
	if !f.GitAvailable || f.GitVersion != "git version 2.47.3" {
		t.Errorf("the facts follow the report: %+v", f)
	}
}

// What the router keeps is the answer of scan.Detect, uncleaned; the same text cleaned by
// scan.CleanVersion reads the same.
func TestTheCleanedVersionReadsLikeTheRawOne(t *testing.T) {
	for _, raw := range []string{"git version 2.47.3", "git version 2.39.5 (Apple Git-154)", "git version 2.30.2"} {
		a := EntryAvailability(FactsOf(report(true, raw), true))
		b := EntryAvailability(FactsOf(report(true, scan.CleanVersion(raw)), true))
		if a != b {
			t.Errorf("%q: raw %q, cleaned %q", raw, a.Reason, b.Reason)
		}
	}
}

// D211: the view reads wherever git runs, and writes only where the process layer was measured.
func TestWritesAreGreyedOutsideLinuxAndWSL2(t *testing.T) {
	tests := []struct {
		goos string
		wsl  wslenv.Kind
		lit  bool
	}{
		{"linux", wslenv.KindNone, true},
		{"linux", wslenv.KindWSL2, true},
		{"linux", wslenv.KindWSL1, false},
		{"darwin", wslenv.KindNone, false},
		{"windows", wslenv.KindNone, false},
		{"freebsd", wslenv.KindNone, false},
		{"", wslenv.KindNone, false},
		{"darwin", wslenv.KindWSL2, false},
		{"windows", wslenv.KindWSL2, false},
	}
	for _, tc := range tests {
		a := WritesAvailability(tc.goos, tc.wsl)
		if a.Enabled() != tc.lit {
			t.Errorf("%s/%v: enabled = %v, want %v (%q)", tc.goos, tc.wsl, a.Enabled(), tc.lit, a.Reason)
		}
		if !tc.lit && a.Reason != ReasonWritesNeedLinux.Text {
			t.Errorf("%s/%v: reason = %q", tc.goos, tc.wsl, a.Reason)
		}
	}
}

// Reading is not a write: the entry is lit on a platform where writes are greyed.
func TestTheEntryDoesNotDependOnThePlatform(t *testing.T) {
	if a := EntryAvailability(FactsOf(report(true, "git version 2.47.3"), true)); !a.Enabled() {
		t.Errorf("the entry is greyed: %q", a.Reason)
	}
}
