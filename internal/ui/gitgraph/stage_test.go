package gitgraph

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-31 (DEVDESK-923): the words and the decisions of staging and unstaging. All of it is pure. The contract the tests
// hold, for the code to be written against (internal/ui/gitgraph/stage.go, refusal.go, actions.go, files.go):
//
// The rows. A row of the Changes level is what the status says of a file in ONE area (a file changed in the index and
// again in the work tree is two rows, `MM`), and the decisions read it as a copy:
//
//	type StageArea int  // AreaStaged, AreaUnstaged, AreaUntracked, AreaConflict
//	type StageRow struct { File gitread.StatusFile; Area StageArea }
//	type StageFacts struct { Unborn, StatusWhole bool } // Unborn: HEAD names no commit; StatusWhole: nothing of the status was cut
//
//	func StagePaths(r StageRow) []string
//	    the paths one `space` hands to the command, in the order of the argument list: ONE path, except for a STAGED
//	    rename (Index 'R'), which is [From, Path] (Q5: unstaging the new name alone leaves the deletion of the old one in
//	    the index) -- a copy (Index 'C') is the destination alone, and an UNSTAGED row of a renamed entry (`RM`) is its
//	    new name alone. A folder is as written, with its slash (Q7). Never nil, a fresh slice at each call.
//	type UnstageKind int  // UnstageRestore, UnstageRemove
//	func UnstageForm(f StageFacts) UnstageKind
//	    `restore --staged` once HEAD names a commit, `rm --cached` (one path) on a branch with no commit.
//	func StageRefusal(r StageRow, f StageFacts) (Refusal, bool)
//	    the refusal that greys `space` on a row, or false. Pure, one answer for the header and the handler (Rule 130):
//	      a conflict row, whatever its letters ................ ReasonStageConflict            (Q4)
//	      an unstaged submodule whose folder is missing ('D') .. ReasonStageSubmoduleMissing    (Q8)
//	      a STAGED row 'A' changed since ('M' or 'T' in the work tree), on a branch with no commit
//	                                                      ........ ReasonUnstageUnbornChanged     (Q2)
//	    and nothing else: `MM` goes both ways (Q3), a deleted file is staged (Q6), a folder is staged as it is (Q7), an
//	    `AD` on an unborn branch unstages (git finds nothing to lose: measured), the same `AM` on a born branch unstages.
//	type StageAll struct { Paths []string; Folders, Deletions int }
//	func PlanStageAll(rows []StageRow, f StageFacts) (StageAll, Refusal, bool)
//	    "stage all": the distinct paths of the UNSTAGED and UNTRACKED rows, in the order of the rows, minus the rows
//	    StageRefusal refuses (a conflict, a submodule with no folder); Folders counts the paths that end in a slash,
//	    Deletions the unstaged rows whose work tree letter is 'D'. The bool is true when a refusal applies (the zero
//	    StageAll then), in this order: the status is not whole, or the paths are more than MaxStageArgBytes bytes in
//	    all (Q11, D-b: a list the command line cannot take is refused as an incomplete status) -> ReasonStageStatusIncomplete;
//	    nothing to stage -> ReasonNothingToStage (Info).
//	const MaxStageArgBytes = 512 << 10   // the sum of the lengths of the paths, in bytes; equal is accepted
//
// The reasons (refusal.go; Level; the sentence, which is the registry's own):
//
//	CodeStageCleanFilter       "stage-clean-filter"        Error  StageCleanFilter(paths []string): one path "This file has a clean filter defined by the repository: staging would run it", n > 1 "<n> files have a clean filter defined by the repository: staging would run it"
//	CodeStageConflict          "stage-conflict"            Warn   ReasonStageConflict           "Resolve the conflict in an editor first: staging would mark it resolved"
//	CodeStageSubmoduleMissing  "stage-submodule-missing"   Warn   ReasonStageSubmoduleMissing   "Staging a submodule whose folder is missing would remove it from the index"
//	CodeUnstageUnbornChanged   "unstage-unborn-changed"    Warn   ReasonUnstageUnbornChanged    "Unstaging this file on a branch with no commit would lose the version you staged"
//	CodeNothingToStage         "nothing-to-stage"          Info   ReasonNothingToStage          "Nothing to stage"
//	CodeStageStatusIncomplete  "stage-status-incomplete"   Warn   ReasonStageStatusIncomplete   "Not every change is listed: stage them from a terminal"
//	CodeStageIgnored           "stage-ignored"             Warn   StageIgnored(path)            "<file> is ignored: DevDesk never forces it in"
//	CodeStageLineEndings       "stage-line-endings"        Error  StageLineEndings(path)        "Not staged: core.safecrlf refuses to convert the line endings of <file>"
//	CodeStagePathTooLong       "stage-path-too-long"       Error  StagePathTooLong(path)        "Cannot stage <file>: its path is too long for this system"
//	CodeStageFailed            "stage-failed"              Error  ReasonStageFailed            "Staging did not complete — check logs"
//	CodeUnstageFailed          "unstage-failed"            Error  ReasonUnstageFailed          "Unstaging did not complete — check logs"
//
// A name is the repository's own text: made drawable, masked, and shown by its END (the file name is what tells two
// paths apart), cut so that the line fits the 80 cells of the footer. An empty path, or one that holds the separator
// `: `, is "a file" (as the sentences of a switch cut short say it). Every constructor's result survives Checked().
//
// The sentences of what was done (plain strings; the level is the view's: the first four are Info, the next two Warn):
//
//	StagedSentence(r StageRow) string               "Staged src/a.go"; a deletion (work tree letter 'D'): "Staged the deletion of gone.txt"; a folder: "Staged d/ (folder)"
//	UnstagedSentence(r StageRow) string             "Unstaged src/a.go"; a rename: "Unstaged the rename of old.txt to new.txt"; a copy: the destination alone
//	StagedAllSentence(n int) string                 "Staged 12 files", "Staged 1 file"
//	StagedEmbeddedSentence(path string) string      "Staged inner/ as an embedded repository, not as its files"          (Warn)
//	StagedLineEndingsSentence(path string, toCRLF bool) string  "Staged f.txt — git will replace LF with CRLF in it" / "... CRLF with LF in it"  (Warn)
//
// Declarations: ActStage lists the registry's write reasons, CodeLFSNotInstalled and the reasons above that a stage of
// files can meet; ActUnstage the write reasons, CodeUnstageUnbornChanged and CodeUnstageFailed; ActStageAll what a stage
// can meet and the two of the plan (CodeNothingToStage, CodeStageStatusIncomplete). ActUnstage starts either `restore`
// or `rm` (WriteLocal), ActStage and ActStageAll `add`. The files gate refuses a stage routed to Git LFS with no
// `git-lfs` and says nothing of a download: `add` stores into .git/lfs and fetches nothing (Q12).
//
// What the plan proposed and the tests do NOT keep: Q4's sentence was 84 cells ("... staging it here would record it as
// resolved"), too wide for the 80 of the footer, and Q14's ("LF will be replaced by CRLF in it the next time git
// touches it") left 7 cells for a name; both are shorter here.

func plainFile(index, worktree byte, path string) gitread.StatusFile {
	return gitread.StatusFile{Kind: gitread.FileOrdinary, Index: index, Worktree: worktree, Path: path}
}

func row(area StageArea, f gitread.StatusFile) StageRow { return StageRow{File: f, Area: area} }

func renamed(index, worktree byte, from, to string) gitread.StatusFile {
	return gitread.StatusFile{Kind: gitread.FileRenamed, Index: index, Worktree: worktree, Path: to, From: from, Score: 100}
}

func untrackedFile(path string) gitread.StatusFile {
	return gitread.StatusFile{Kind: gitread.FileUntracked, Path: path}
}

func submodule(index, worktree byte, path string) gitread.StatusFile {
	f := plainFile(index, worktree, path)
	f.Submodule = gitread.Submodule{Is: true, CommitChanged: worktree == 'M' || worktree == 'D'}
	return f
}

var (
	whole      = StageFacts{StatusWhole: true}
	wholeBorn  = StageFacts{StatusWhole: true}
	wholeUnbrn = StageFacts{StatusWhole: true, Unborn: true}
)

func TestTheStageReasonsAreInTheRegistry(t *testing.T) {
	want := []struct {
		code  Code
		id    string
		level components.Level
		text  string // the fixed sentence, "" for a code with a subject
	}{
		{CodeStageCleanFilter, "stage-clean-filter", components.LevelError, ""},
		{CodeStageConflict, "stage-conflict", components.LevelWarning, "Resolve the conflict in an editor first: staging would mark it resolved"},
		{CodeStageSubmoduleMissing, "stage-submodule-missing", components.LevelWarning, "Staging a submodule whose folder is missing would remove it from the index"},
		{CodeUnstageUnbornChanged, "unstage-unborn-changed", components.LevelWarning, "Unstaging this file on a branch with no commit would lose the version you staged"},
		{CodeNothingToStage, "nothing-to-stage", components.LevelInfo, "Nothing to stage"},
		{CodeStageStatusIncomplete, "stage-status-incomplete", components.LevelWarning, "Not every change is listed: stage them from a terminal"},
		{CodeStageIgnored, "stage-ignored", components.LevelWarning, ""},
		{CodeStageLineEndings, "stage-line-endings", components.LevelError, ""},
		{CodeStagePathTooLong, "stage-path-too-long", components.LevelError, ""},
		{CodeStageFailed, "stage-failed", components.LevelError, "Staging did not complete — check logs"},
		{CodeUnstageFailed, "unstage-failed", components.LevelError, "Unstaging did not complete — check logs"},
	}
	for _, w := range want {
		if string(w.code) != w.id {
			t.Errorf("code %v is %q, want %q", w.code, string(w.code), w.id)
		}
		e, ok := Lookup(w.code)
		if !ok {
			t.Errorf("%s is not in the registry", w.id)
			continue
		}
		if e.Level != w.level {
			t.Errorf("%s is at level %v, want %v", w.id, e.Level, w.level)
		}
		if w.text != "" {
			if !e.Fixed() || e.Sample().Text != w.text {
				t.Errorf("%s: %q, want the fixed sentence %q", w.id, e.Sample().Text, w.text)
			}
			if got := ansi.StringWidth(w.text); got > 80 {
				t.Errorf("%s: %d cells, the footer holds 80", w.id, got)
			}
		}
	}
	for r, code := range map[Refusal]Code{
		ReasonStageConflict: CodeStageConflict, ReasonStageSubmoduleMissing: CodeStageSubmoduleMissing,
		ReasonUnstageUnbornChanged: CodeUnstageUnbornChanged, ReasonNothingToStage: CodeNothingToStage,
		ReasonStageStatusIncomplete: CodeStageStatusIncomplete, ReasonStageFailed: CodeStageFailed, ReasonUnstageFailed: CodeUnstageFailed,
	} {
		if r.Code != code {
			t.Errorf("a fixed reason has the code %s, want %s", r.Code, code)
		}
		if again, ok := r.Checked(); !ok || again != r {
			t.Errorf("%s does not survive Checked: %+v", code, again)
		}
	}
}

func TestTheSentencesOfTheCleanFilterRefusalCountTheFiles(t *testing.T) {
	one := StageCleanFilter([]string{"a.bin"})
	if one.Text != "This file has a clean filter defined by the repository: staging would run it" || one.Code != CodeStageCleanFilter || one.Level != components.LevelError {
		t.Errorf("one file: %+v", one)
	}
	for _, n := range []int{2, 12, 5000} {
		paths := make([]string, n)
		for i := range paths {
			paths[i] = "f" + strconv.Itoa(i)
		}
		got := StageCleanFilter(paths)
		if want := strconv.Itoa(n) + " files have a clean filter defined by the repository: staging would run it"; got.Text != want {
			t.Errorf("%d files: %q, want %q", n, got.Text, want)
		}
		if w := ansi.StringWidth(got.Text); w > 80 {
			t.Errorf("%d files: %d cells", n, w)
		}
		if again, ok := got.Checked(); !ok || again != got {
			t.Errorf("%d files: does not survive Checked: %+v", n, again)
		}
	}
	if again, ok := one.Checked(); !ok || again != one {
		t.Errorf("one file: does not survive Checked: %+v", again)
	}
	// the registry accepts no other count: a number of the text of a repository is no refusal of the registry
	bad := Refusal{Code: CodeStageCleanFilter, Level: components.LevelError, Text: "many files have a clean filter defined by the repository: staging would run it"}
	if _, ok := bad.Checked(); ok {
		t.Error("a count that is not a number was accepted")
	}
}

func TestStagePathsOfEveryKindOfRow(t *testing.T) {
	tests := []struct {
		name string
		row  StageRow
		want []string
	}{
		{"a modified file", row(AreaUnstaged, plainFile('.', 'M', "src/a.go")), []string{"src/a.go"}},
		{"a staged file", row(AreaStaged, plainFile('M', '.', "src/a.go")), []string{"src/a.go"}},
		{"an added file", row(AreaStaged, plainFile('A', '.', "new.go")), []string{"new.go"}},
		{"a type change", row(AreaUnstaged, plainFile('.', 'T', "link")), []string{"link"}},
		{"a deleted file", row(AreaUnstaged, plainFile('.', 'D', "gone.txt")), []string{"gone.txt"}},
		{"a staged deletion", row(AreaStaged, plainFile('D', '.', "gone.txt")), []string{"gone.txt"}},
		{"an untracked file", row(AreaUntracked, untrackedFile("notes.txt")), []string{"notes.txt"}},
		{"an untracked folder, as written", row(AreaUntracked, untrackedFile("d/")), []string{"d/"}},
		{"a staged rename: the old and the new name (Q5)", row(AreaStaged, renamed('R', '.', "old name.txt", "new.txt")), []string{"old name.txt", "new.txt"}},
		{"a staged rename modified since, on its staged row", row(AreaStaged, renamed('R', 'M', "a", "b")), []string{"a", "b"}},
		{"a staged rename modified since, on its unstaged row: the new name", row(AreaUnstaged, renamed('R', 'M', "a", "b")), []string{"b"}},
		{"a staged copy: the destination alone", row(AreaStaged, renamed('C', '.', "orig", "copy")), []string{"copy"}},
		{"a submodule with a new commit", row(AreaUnstaged, submodule('.', 'M', "libs/sub")), []string{"libs/sub"}},
		{"a staged submodule", row(AreaStaged, submodule('M', '.', "libs/sub")), []string{"libs/sub"}},
		{"a conflict (refused elsewhere, still has its path)", row(AreaConflict, gitread.StatusFile{Kind: gitread.FileUnmerged, Index: 'U', Worktree: 'U', Path: "c.go"}), []string{"c.go"}},
		{"names that are no pathspec", row(AreaUntracked, untrackedFile(":(top)x")), []string{":(top)x"}},
		{"a name like an option", row(AreaUnstaged, plainFile('.', 'M', "-x")), []string{"-x"}},
		{"a rename with an unknown old name", row(AreaStaged, renamed('R', '.', "", "b")), []string{"b"}},
	}
	for _, tc := range tests {
		got := StagePaths(tc.row)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		if got == nil {
			t.Errorf("%s: nil", tc.name)
		}
		got[0] = "changed"
		if again := StagePaths(tc.row); again[0] == "changed" {
			t.Errorf("%s: the slice is shared between calls", tc.name)
		}
	}
}

func TestTheUnstageFormFollowsTheBranch(t *testing.T) {
	if got := UnstageForm(StageFacts{StatusWhole: true}); got != UnstageRestore {
		t.Errorf("a branch with a commit: %v, want restore", got)
	}
	if got := UnstageForm(StageFacts{StatusWhole: true, Unborn: true}); got != UnstageRemove {
		t.Errorf("a branch with no commit: %v, want rm --cached", got)
	}
	if UnstageRestore == UnstageRemove {
		t.Error("the two forms are one value")
	}
}

// Every combination of area, letters, submodule and branch, against the three rules and nothing else.
func TestStageRefusalOfEveryRow(t *testing.T) {
	letters := []byte{'.', 'M', 'A', 'D', 'T', 'R', 'C', 'U'}
	areas := []StageArea{AreaStaged, AreaUnstaged, AreaUntracked, AreaConflict}
	for _, area := range areas {
		for _, index := range letters {
			for _, wt := range letters {
				for _, sub := range []bool{false, true} {
					for _, unborn := range []bool{false, true} {
						f := plainFile(index, wt, "p")
						if area == AreaConflict {
							f.Kind = gitread.FileUnmerged
						}
						if area == AreaUntracked {
							f = untrackedFile("p")
						}
						f.Submodule.Is = sub
						facts := StageFacts{StatusWhole: true, Unborn: unborn}
						var want Code
						switch {
						case area == AreaConflict:
							want = CodeStageConflict
						case area == AreaUnstaged && sub && wt == 'D':
							want = CodeStageSubmoduleMissing
						case area == AreaStaged && unborn && index == 'A' && (wt == 'M' || wt == 'T'):
							want = CodeUnstageUnbornChanged
						}
						got, refused := StageRefusal(row(area, f), facts)
						if (want != "") != refused || (refused && got.Code != want) {
							t.Errorf("area %d, letters %c%c, submodule %v, unborn %v: %+v (refused %v), want %q", area, index, wt, sub, unborn, got, refused, want)
						}
						if refused {
							if again, ok := got.Checked(); !ok || again != got {
								t.Errorf("%q: the refusal does not survive Checked", want)
							}
						}
					}
				}
			}
		}
	}
}

// The cases of the questions, one by one, so that a change of one of them says which.
func TestTheCasesOfTheQuestionsAreAnswered(t *testing.T) {
	for _, tc := range []struct {
		name    string
		row     StageRow
		facts   StageFacts
		refused Refusal
	}{
		{"Q3: MM is unstaged without a question", row(AreaStaged, plainFile('M', 'M', "f")), whole, Refusal{}},
		{"Q3: MM is staged without a question", row(AreaUnstaged, plainFile('M', 'M', "f")), whole, Refusal{}},
		{"Q2: AM on a branch with no commit is greyed", row(AreaStaged, plainFile('A', 'M', "f")), wholeUnbrn, ReasonUnstageUnbornChanged},
		{"Q2: AT on a branch with no commit is greyed too", row(AreaStaged, plainFile('A', 'T', "f")), wholeUnbrn, ReasonUnstageUnbornChanged},
		{"Q2: A on a branch with no commit unstages (rm --cached)", row(AreaStaged, plainFile('A', '.', "f")), wholeUnbrn, Refusal{}},
		{"Q2: AD on a branch with no commit unstages: git finds nothing to lose", row(AreaStaged, plainFile('A', 'D', "f")), wholeUnbrn, Refusal{}},
		{"Q2: AM on a branch with a commit unstages (restore)", row(AreaStaged, plainFile('A', 'M', "f")), wholeBorn, Refusal{}},
		{"Q2: the file that changed since can still be staged again", row(AreaUnstaged, plainFile('A', 'M', "f")), wholeUnbrn, Refusal{}},
		{"Q4: a conflict is greyed", row(AreaConflict, gitread.StatusFile{Kind: gitread.FileUnmerged, Index: 'U', Worktree: 'U', Path: "f"}), whole, ReasonStageConflict},
		{"Q6: a deleted file is staged", row(AreaUnstaged, plainFile('.', 'D', "f")), whole, Refusal{}},
		{"Q7: an untracked folder is staged as it is", row(AreaUntracked, untrackedFile("d/")), whole, Refusal{}},
		{"Q8: a submodule with a new commit is staged", row(AreaUnstaged, submodule('.', 'M', "s")), whole, Refusal{}},
		{"Q8: a submodule whose folder is missing is greyed", row(AreaUnstaged, submodule('.', 'D', "s")), whole, ReasonStageSubmoduleMissing},
		{"Q8: its staged pointer can still be unstaged", row(AreaStaged, submodule('M', 'D', "s")), whole, Refusal{}},
	} {
		got, refused := StageRefusal(tc.row, tc.facts)
		if (tc.refused != Refusal{}) != refused || (refused && got != tc.refused) {
			t.Errorf("%s: %+v (refused %v), want %+v", tc.name, got, refused, tc.refused)
		}
	}
}

func TestStageAllIsTheUnstagedAndUntrackedRowsThatAreNotRefused(t *testing.T) {
	rows := []StageRow{
		row(AreaUnstaged, plainFile('.', 'M', "a.go")),
		row(AreaStaged, plainFile('M', '.', "s.go")),                                                               // already staged: not in the list
		row(AreaConflict, gitread.StatusFile{Kind: gitread.FileUnmerged, Index: 'U', Worktree: 'U', Path: "c.go"}), // Q4
		row(AreaUnstaged, plainFile('.', 'D', "gone.go")),
		row(AreaUntracked, untrackedFile("new.txt")),
		row(AreaUnstaged, submodule('.', 'D', "libs/gone")), // Q8: it would remove the submodule
		row(AreaUntracked, untrackedFile("dir/")),
		row(AreaUnstaged, renamed('R', 'M', "old.go", "moved.go")), // the new name, once
		row(AreaStaged, renamed('R', 'M', "old.go", "moved.go")),
		row(AreaUnstaged, submodule('.', 'M', "libs/sub")),
		row(AreaUnstaged, plainFile('.', 'M', "a.go")), // the same path twice: once
	}
	plan, refusal, refused := PlanStageAll(rows, whole)
	if refused {
		t.Fatalf("refused: %+v", refusal)
	}
	if want := []string{"a.go", "gone.go", "new.txt", "dir/", "moved.go", "libs/sub"}; !slices.Equal(plan.Paths, want) {
		t.Errorf("paths = %q, want %q", plan.Paths, want)
	}
	if plan.Folders != 1 || plan.Deletions != 1 {
		t.Errorf("folders %d, deletions %d, want 1 and 1", plan.Folders, plan.Deletions)
	}
	if (refusal != Refusal{}) {
		t.Errorf("a plan that goes on carries a refusal: %+v", refusal)
	}
}

func TestStageAllRefusesWhatItCannotDoWholly(t *testing.T) {
	changes := []StageRow{row(AreaUnstaged, plainFile('.', 'M', "a.go")), row(AreaUntracked, untrackedFile("b.txt"))}
	nothing := []StageRow{
		row(AreaStaged, plainFile('M', '.', "s.go")),
		row(AreaConflict, gitread.StatusFile{Kind: gitread.FileUnmerged, Index: 'U', Worktree: 'U', Path: "c.go"}),
		row(AreaUnstaged, submodule('.', 'D', "libs/gone")),
	}
	for _, tc := range []struct {
		name  string
		rows  []StageRow
		facts StageFacts
		want  Refusal
	}{
		{"nothing at all", nil, whole, ReasonNothingToStage},
		{"only what is staged, in conflict or refused", nothing, whole, ReasonNothingToStage},
		{"a status that was cut (Q11)", changes, StageFacts{}, ReasonStageStatusIncomplete},
		{"a cut status with nothing in the part that was read: it is not 'nothing'", nil, StageFacts{}, ReasonStageStatusIncomplete},
		{"a cut status on a branch with no commit", changes, StageFacts{Unborn: true}, ReasonStageStatusIncomplete},
	} {
		plan, got, refused := PlanStageAll(tc.rows, tc.facts)
		if !refused || got != tc.want {
			t.Errorf("%s: %+v (refused %v), want %+v", tc.name, got, refused, tc.want)
		}
		if len(plan.Paths) != 0 || plan.Folders != 0 || plan.Deletions != 0 {
			t.Errorf("%s: a refusal carries a plan: %+v", tc.name, plan)
		}
	}
	if ReasonNothingToStage.Level != components.LevelInfo {
		t.Errorf("nothing to stage is %v, want Info", ReasonNothingToStage.Level)
	}
}

// The paths are on a command line: past MaxStageArgBytes bytes in all, "stage all" is refused like a cut status, since
// a part of the list would be "all" no longer (D-b of the plan).
func TestStageAllIsBoundedByTheBytesOfItsPaths(t *testing.T) {
	if MaxStageArgBytes != 512<<10 {
		t.Fatalf("MaxStageArgBytes = %d, want 512 KiB", MaxStageArgBytes)
	}
	const each = 4096
	rowsOf := func(n int, last int) []StageRow {
		var rows []StageRow
		for i := 0; i < n; i++ {
			name := strconv.Itoa(i) + strings.Repeat("x", each-len(strconv.Itoa(i)))
			rows = append(rows, row(AreaUntracked, untrackedFile(name)))
		}
		if last > 0 {
			rows = append(rows, row(AreaUntracked, untrackedFile(strings.Repeat("y", last))))
		}
		return rows
	}
	n := MaxStageArgBytes / each // 128 paths of 4096 bytes: exactly the bound
	if plan, got, refused := PlanStageAll(rowsOf(n, 0), whole); refused || len(plan.Paths) != n {
		t.Errorf("exactly the bound: %d paths, refused %v (%+v), want accepted", len(plan.Paths), refused, got)
	}
	if plan, got, refused := PlanStageAll(rowsOf(n, 1), whole); !refused || got != ReasonStageStatusIncomplete || len(plan.Paths) != 0 {
		t.Errorf("one byte more: %+v (refused %v), want %+v", got, refused, ReasonStageStatusIncomplete)
	}
	// a name counted once, whichever the number of rows that give it
	same := []StageRow{row(AreaUnstaged, plainFile('.', 'M', strings.Repeat("z", MaxStageArgBytes))), row(AreaUnstaged, plainFile('.', 'M', strings.Repeat("z", MaxStageArgBytes)))}
	if plan, _, refused := PlanStageAll(same, whole); refused || len(plan.Paths) != 1 {
		t.Errorf("one distinct path of exactly the bound: %d paths, refused %v", len(plan.Paths), refused)
	}
}

func FuzzPlanStageAll(f *testing.F) {
	f.Add([]byte{0, 'M', 0, 1, 'D', 1, 2, 'M', 2, 3, 'M', 3}, true, false)
	f.Add([]byte{1, 'M', 0, 1, 'M', 0}, false, false)
	f.Add([]byte{3, 'M', 0, 3, 'M', 1}, true, true)
	f.Add([]byte{}, true, false)
	f.Add([]byte{2, 'M', 9, 2, 'M', 9, 0, 'D', 9}, true, false)
	f.Fuzz(func(t *testing.T, data []byte, whole, unborn bool) {
		names := []string{"a", "b/", "c d", "-x", "dir/", "e f", "libs/sub", "z.go", "d/e", "a", "q"}
		var rows []StageRow
		for i := 0; i+2 < len(data) && len(rows) < 64; i += 3 {
			area := StageArea(int(data[i]) % 4)
			letter := data[i+1]
			path := names[int(data[i+2])%len(names)]
			var file gitread.StatusFile
			switch area {
			case AreaUntracked:
				file = untrackedFile(path)
			case AreaConflict:
				file = gitread.StatusFile{Kind: gitread.FileUnmerged, Index: 'U', Worktree: 'U', Path: path}
			default:
				file = plainFile('.', letter, path)
				if area == AreaStaged {
					file = plainFile(letter, '.', path)
				}
				file.Submodule.Is = data[i+2]%2 == 0
			}
			rows = append(rows, row(area, file))
		}
		facts := StageFacts{StatusWhole: whole, Unborn: unborn}
		plan, refusal, refused := PlanStageAll(rows, facts)
		if refused {
			if len(plan.Paths) != 0 || plan.Folders != 0 || plan.Deletions != 0 {
				t.Fatalf("a refusal carries a plan: %+v", plan)
			}
			if _, ok := refusal.Checked(); !ok {
				t.Fatalf("a refusal that is not the registry's: %+v", refusal)
			}
			if !whole && refusal.Code != CodeStageStatusIncomplete {
				t.Fatalf("a cut status is refused with %s", refusal.Code)
			}
			return
		}
		if !whole {
			t.Fatal("a status that was cut was planned")
		}
		if len(plan.Paths) == 0 {
			t.Fatal("an empty plan is not a plan: it is Nothing to stage")
		}
		seen := map[string]bool{}
		bytes := 0
		for _, p := range plan.Paths {
			if seen[p] {
				t.Fatalf("%q twice", p)
			}
			seen[p] = true
			bytes += len(p)
		}
		if bytes > MaxStageArgBytes {
			t.Fatalf("%d bytes of paths", bytes)
		}
		if plan.Folders > len(plan.Paths) || plan.Deletions > len(plan.Paths) {
			t.Fatalf("%+v counts more than it holds", plan)
		}
		// a partition: what is listed is exactly the paths of the unstaged and untracked rows nobody refuses
		want := map[string]bool{}
		for _, r := range rows {
			if r.Area != AreaUnstaged && r.Area != AreaUntracked {
				continue
			}
			if _, no := StageRefusal(r, facts); no {
				continue
			}
			for _, p := range StagePaths(r) {
				want[p] = true
			}
		}
		for p := range seen {
			if !want[p] {
				t.Fatalf("%q is in the plan and is no path of a row that can be staged", p)
			}
		}
		for p := range want {
			if !seen[p] {
				t.Fatalf("%q is a path of a row that can be staged and is not in the plan", p)
			}
		}
	})
}

// The sentences of what was done, and of the names that get in them.
func TestTheSentencesOfWhatWasDone(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{StagedSentence(row(AreaUnstaged, plainFile('.', 'M', "src/a.go"))), "Staged src/a.go"},
		{StagedSentence(row(AreaUntracked, untrackedFile("new.txt"))), "Staged new.txt"},
		{StagedSentence(row(AreaUnstaged, plainFile('.', 'D', "gone.txt"))), "Staged the deletion of gone.txt"},
		{StagedSentence(row(AreaUntracked, untrackedFile("d/"))), "Staged d/ (folder)"},
		{StagedSentence(row(AreaUnstaged, submodule('.', 'M', "libs/sub"))), "Staged libs/sub"},
		{UnstagedSentence(row(AreaStaged, plainFile('M', '.', "src/a.go"))), "Unstaged src/a.go"},
		{UnstagedSentence(row(AreaStaged, plainFile('A', '.', "f"))), "Unstaged f"},
		{UnstagedSentence(row(AreaStaged, plainFile('D', '.', "gone.txt"))), "Unstaged gone.txt"},
		{UnstagedSentence(row(AreaStaged, renamed('R', '.', "old.txt", "new.txt"))), "Unstaged the rename of old.txt to new.txt"},
		{UnstagedSentence(row(AreaStaged, renamed('C', '.', "orig.txt", "copy.txt"))), "Unstaged copy.txt"},
		{StagedAllSentence(12), "Staged 12 files"},
		{StagedAllSentence(1), "Staged 1 file"},
		{StagedEmbeddedSentence("inner/"), "Staged inner/ as an embedded repository, not as its files"},
		{StagedLineEndingsSentence("f.txt", true), "Staged f.txt — git will replace LF with CRLF in it"},
		{StagedLineEndingsSentence("g.txt", false), "Staged g.txt — git will replace CRLF with LF in it"},
		{StageIgnored("ign.log").Text, "ign.log is ignored: DevDesk never forces it in"},
		{StageLineEndings("h.txt").Text, "Not staged: core.safecrlf refuses to convert the line endings of h.txt"},
		{StagePathTooLong("deep/x.txt").Text, "Cannot stage deep/x.txt: its path is too long for this system"},
		{StagePathTooLong("").Text, "Cannot stage a file: its path is too long for this system"},
		{StageIgnored("a: b").Text, "a file is ignored: DevDesk never forces it in"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
	for r, want := range map[Refusal]components.Level{
		StageIgnored("f"): components.LevelWarning, StageLineEndings("f"): components.LevelError, StagePathTooLong("f"): components.LevelError,
	} {
		if r.Level != want {
			t.Errorf("%s is at level %v, want %v", r.Code, r.Level, want)
		}
	}
}

// A name of the repository is a name: drawable, kept by its end, and every sentence fits the 80 cells of the footer
// with its words whole, whatever the name is.
func TestTheStageSentencesFitEightyColumnsWhateverTheName(t *testing.T) {
	long := strings.Repeat("a/", 25) + "important-file.go" // 67 cells
	hostile := "dir/\x1b[2Jevil\x1b]0;title\x07.go"
	wide := strings.Repeat("日本語", 30) + "/last.go"
	for _, name := range []string{long, hostile, wide, strings.Repeat("x", 300), "a\u202eb.go"} {
		sentences := map[string]string{
			"staged":          StagedSentence(row(AreaUnstaged, plainFile('.', 'M', name))),
			"staged deletion": StagedSentence(row(AreaUnstaged, plainFile('.', 'D', name))),
			"staged folder":   StagedSentence(row(AreaUntracked, untrackedFile(name+"/"))),
			"unstaged":        UnstagedSentence(row(AreaStaged, plainFile('M', '.', name))),
			"unstaged rename": UnstagedSentence(row(AreaStaged, renamed('R', '.', name, name+"2"))),
			"embedded":        StagedEmbeddedSentence(name + "/"),
			"to CRLF":         StagedLineEndingsSentence(name, true),
			"from CRLF":       StagedLineEndingsSentence(name, false),
			"ignored":         StageIgnored(name).Text,
			"safecrlf":        StageLineEndings(name).Text,
			"path too long":   StagePathTooLong(name).Text,
		}
		for what, text := range sentences {
			if w := ansi.StringWidth(text); w > 80 {
				t.Errorf("%s of %q: %d cells: %q", what, name, w, text)
			}
			if strings.ContainsAny(text, "\x1b\x07\u202e") {
				t.Errorf("%s of %q: a control or bidirectional character reached the sentence: %q", what, name, text)
			}
		}
	}
	// the file name is what tells two paths apart: it is the end that is kept
	for what, text := range map[string]string{
		"staged":   StagedSentence(row(AreaUnstaged, plainFile('.', 'M', long))),
		"unstaged": UnstagedSentence(row(AreaStaged, plainFile('M', '.', long))),
		"ignored":  StageIgnored(long).Text,
	} {
		if !strings.Contains(text, "important-file.go") {
			t.Errorf("%s: %q lost the end of the name", what, text)
		}
	}
	// what the registry builds from a name is the registry's own sentence
	for _, r := range []Refusal{StageIgnored(long), StageLineEndings(long), StagePathTooLong(long), StageIgnored(hostile), StageLineEndings("x"), StagePathTooLong("")} {
		if again, ok := r.Checked(); !ok || again != r {
			t.Errorf("%s does not survive Checked: %+v -> %+v", r.Code, r, again)
		}
	}
	// the registry's Sample of each reason is a clean one-line sentence at its level (the tests of the registry read it too)
	for _, c := range []Code{CodeStageCleanFilter, CodeStageIgnored, CodeStageLineEndings, CodeStagePathTooLong} {
		e, ok := Lookup(c)
		if !ok {
			t.Errorf("%s is not in the registry", c)
			continue
		}
		if s := e.Sample(); s.Text == "" || ansi.StringWidth(s.Text) > 80 {
			t.Errorf("%s: sample %q", c, s.Text)
		}
	}
}

// Q12: a stage may be refused for Git LFS (the program is absent), and says nothing of a download, since `add` fetches
// nothing; every other action that converts files keeps its notice.
func TestTheGateOfTheFilesSaysNoDownloadForAStage(t *testing.T) {
	for _, a := range []keymap.GitAction{keymap.ActStage, keymap.ActStageAll} {
		if !TouchesFiles(a) {
			t.Errorf("%q no longer goes through the gate: the refusal for an LFS file with no git-lfs is lost", a)
		}
		g := GateFiles(a, FilesFacts{LFS: activeLFS, Tool: withLFS})
		if g.Refused || len(g.Notices) != 0 {
			t.Errorf("%q with git-lfs: %+v, want no refusal and no notice (nothing is downloaded by a stage)", a, g)
		}
		g = GateFiles(a, FilesFacts{LFS: activeLFS, Tool: withLFS, Recursion: true})
		if g.Refused || len(g.Notices) != 0 {
			t.Errorf("%q with git-lfs and the recursion on: %+v", a, g)
		}
		g = GateFiles(a, FilesFacts{LFS: activeLFS, Tool: noLFS})
		if !g.Refused || g.Refusal.Code != CodeLFSNotInstalled || len(g.Notices) != 0 {
			t.Errorf("%q without git-lfs: %+v, want the refusal", a, g)
		}
		if g := GateFiles(a, FilesFacts{LFS: activeLFS, Tool: LFSTool{}}); !g.Refused || g.Refusal != ReasonCheckFailed {
			t.Errorf("%q before the detection answered: %+v", a, g)
		}
	}
	for _, a := range []keymap.GitAction{keymap.ActFetch, keymap.ActSwitchBranch, keymap.ActTrackBranch, keymap.ActStash, keymap.ActPop} {
		g := GateFiles(a, FilesFacts{LFS: activeLFS, Tool: withLFS})
		if g.Refused || len(g.Notices) != 1 || g.Notices[0] != ReasonLFSMayDownload {
			t.Errorf("%q: %+v, want the notice of a download as before", a, g)
		}
	}
}

// The declarations of the three actions: what each can meet and what each starts.
func TestTheStageActionsDeclareTheirReasonsAndTheirCommands(t *testing.T) {
	stageMeets := []Code{CodeLFSNotInstalled, CodeStageCleanFilter, CodeStageConflict, CodeStageSubmoduleMissing, CodeStageIgnored,
		CodeStageLineEndings, CodeStagePathTooLong, CodeStageFailed}
	allMeets := []Code{CodeLFSNotInstalled, CodeStageCleanFilter, CodeNothingToStage, CodeStageStatusIncomplete, CodeStageIgnored,
		CodeStageLineEndings, CodeStagePathTooLong, CodeStageFailed}
	unstageMeets := []Code{CodeUnstageUnbornChanged, CodeUnstageFailed}
	for a, meets := range map[keymap.GitAction][]Code{keymap.ActStage: stageMeets, keymap.ActStageAll: allMeets, keymap.ActUnstage: unstageMeets} {
		codes, ok := ActionRefusals(a)
		if !ok {
			t.Errorf("%q is not declared", a)
			continue
		}
		for _, w := range append(slices.Clone(writeRefusals), meets...) {
			if !slices.Contains(codes, w) {
				t.Errorf("%q does not list %s", a, w)
			}
		}
	}
	// the words that belong to the other actions are not claimed by these
	if codes, _ := ActionRefusals(keymap.ActUnstage); slices.ContainsFunc(codes, func(c Code) bool {
		return c == CodeStageCleanFilter || c == CodeStageIgnored || c == CodeStageLineEndings || c == CodeLFSNotInstalled || c == CodeNothingToStage
	}) {
		t.Errorf("unstage lists what only a stage can meet: %v", codes)
	}
	if codes, _ := ActionRefusals(keymap.ActStage); slices.Contains(codes, CodeNothingToStage) || slices.Contains(codes, CodeStageStatusIncomplete) || slices.Contains(codes, CodeUnstageUnbornChanged) {
		t.Errorf("the stage of one file lists what belongs to the others: %v", codes)
	}

	runs := func(a keymap.GitAction) []string {
		rs, ok := ActionRuns(a)
		if !ok {
			t.Fatalf("%q declares no command", a)
		}
		var subs []string
		for _, r := range rs {
			if r.Profile != gitexec.WriteLocal || !gitexec.Allows(r.Profile, r.Sub) {
				t.Errorf("%q: %+v is not a command of the WriteLocal profile", a, r)
			}
			subs = append(subs, r.Sub)
		}
		slices.Sort(subs)
		return subs
	}
	if got := runs(keymap.ActStage); !slices.Equal(got, []string{"add"}) {
		t.Errorf("stage starts %q, want add", got)
	}
	if got := runs(keymap.ActStageAll); !slices.Equal(got, []string{"add"}) {
		t.Errorf("stage all starts %q, want add", got)
	}
	// one or the other: `restore --staged` once HEAD names a commit, `rm --cached` on a branch with no commit (D-d)
	if got := runs(keymap.ActUnstage); !slices.Equal(got, []string{"restore", "rm"}) {
		t.Errorf("unstage starts %q, want restore and rm", got)
	}
}
