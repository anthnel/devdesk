package gitgraph

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitread"
)

// What staging and unstaging decide and say (GG-31, DEVDESK-923). All of it is pure: the view hands copies of the
// rows of the Changes level and of what it knows of the repository, and the executor holds the shape of the commands
// (internal/gitexec/stage.go). The decisions here are the ones the status can make: what the status cannot see (a
// file the repository's own filter would run on) is the check before the write's.

// StageArea is the area of the Changes level a row is in. A file changed in the index and again in the work tree is
// two rows, one in each.
type StageArea int

// The areas of the Changes level.
const (
	AreaStaged StageArea = iota
	AreaUnstaged
	AreaUntracked
	AreaConflict
)

// StageRow is what a row of the Changes level is, as the decisions read it.
type StageRow struct {
	File gitread.StatusFile
	Area StageArea
}

// StageFacts is what the decisions need of the repository besides the row: Unborn says HEAD names no commit, and
// StatusWhole that nothing of the status was cut (a status cut at its cap, or with files left out, is not "all").
type StageFacts struct {
	Unborn, StatusWhole bool
}

// MaxStageArgBytes bounds the paths of one "stage all": they are on a command line, so a list the system could refuse
// is refused first, like an incomplete status, since a part of the list would be "all" no longer (D-b of the plan).
// The bound is the sum of the lengths of the paths, in bytes; a sum equal to it is accepted.
const MaxStageArgBytes = 512 << 10

// StagePaths are the paths one `space` hands to the command, in the order of the argument list: the path of the row,
// except for a STAGED rename, which is the old name and the new one (unstaging the new name alone leaves the deletion
// of the old one in the index: measured, Q5). A copy is its destination alone, and so is the unstaged row of a renamed
// entry. A folder is as written, with its slash. The slice is a fresh one at each call.
func StagePaths(r StageRow) []string {
	if r.Area == AreaStaged && r.File.Index == 'R' && r.File.From != "" {
		return []string{r.File.From, r.File.Path}
	}
	return []string{r.File.Path}
}

// UnstageKind is the form of the command an unstage starts.
type UnstageKind int

// The two forms of an unstage.
const (
	// UnstageRestore is `restore --staged`, once HEAD names a commit.
	UnstageRestore UnstageKind = iota
	// UnstageRemove is `rm --cached` of ONE path, on a branch with no commit, where `restore --staged` cannot resolve
	// HEAD (measured). It runs the user's own global clean filter, as any staging does; the filters a repository
	// declares are refused by the audit before the command, so the program is the user's (class G of "What runs").
	UnstageRemove
)

// UnstageForm says which command an unstage starts.
func UnstageForm(f StageFacts) UnstageKind {
	if f.Unborn {
		return UnstageRemove
	}
	return UnstageRestore
}

// StageRefusal is the refusal that greys `space` on a row, and false when there is none. One answer for the header
// and for the handler (Rule 130):
//
//   - a conflict row, whatever its letters: staging it would record it as resolved and unstaging it erases its stages
//     (Q4);
//   - the unstaged row of a submodule whose folder is missing: `add` would remove it from the index (Q8);
//   - a staged `A` that changed since, on a branch with no commit: `rm --cached` refuses it and the executor has no
//     force, so unstaging it would lose the version that was staged (Q2).
//
// A file staged and changed again (`MM`) goes both ways without a question (Q3), a deleted file is staged (Q6) and a
// folder is staged as it is (Q7).
func StageRefusal(r StageRow, f StageFacts) (Refusal, bool) {
	switch {
	case r.Area == AreaConflict:
		return ReasonStageConflict, true
	case r.Area == AreaUnstaged && r.File.Submodule.Is && r.File.Worktree == 'D':
		return ReasonStageSubmoduleMissing, true
	case r.Area == AreaStaged && f.Unborn && r.File.Index == 'A' && (r.File.Worktree == 'M' || r.File.Worktree == 'T'):
		return ReasonUnstageUnbornChanged, true
	}
	return Refusal{}, false
}

// StageAll is the plan of "stage all": the distinct paths, in the order of the rows, how many are folders (everything
// in them that is not ignored is staged) and how many are deletions.
type StageAll struct {
	Paths              []string
	Folders, Deletions int
}

// PlanStageAll plans "stage all": the paths of the unstaged and untracked rows, minus the rows StageRefusal refuses (a
// conflict, a submodule with no folder), each path once. It refuses, with the zero plan, when the status is not whole
// or the paths are more than MaxStageArgBytes bytes (Q11, D-b: "all" never means "a part"), and when there is nothing
// to stage.
func PlanStageAll(rows []StageRow, f StageFacts) (StageAll, Refusal, bool) {
	if !f.StatusWhole {
		return StageAll{}, ReasonStageStatusIncomplete, true
	}
	var plan StageAll
	seen := map[string]bool{}
	bytes := 0
	for _, r := range rows {
		if r.Area != AreaUnstaged && r.Area != AreaUntracked {
			continue
		}
		if _, refused := StageRefusal(r, f); refused {
			continue
		}
		for _, p := range StagePaths(r) {
			if seen[p] {
				continue
			}
			seen[p] = true
			plan.Paths = append(plan.Paths, p)
			bytes += len(p)
			if strings.HasSuffix(p, "/") {
				plan.Folders++
			}
			if r.Area == AreaUnstaged && r.File.Worktree == 'D' {
				plan.Deletions++
			}
		}
	}
	switch {
	case bytes > MaxStageArgBytes:
		return StageAll{}, ReasonStageStatusIncomplete, true
	case len(plan.Paths) == 0:
		return StageAll{}, ReasonNothingToStage, true
	}
	return plan, Refusal{}, false
}

// The fixed reasons of staging.
var (
	ReasonStageConflict         = fixed(CodeStageConflict)
	ReasonStageSubmoduleMissing = fixed(CodeStageSubmoduleMissing)
	ReasonUnstageUnbornChanged  = fixed(CodeUnstageUnbornChanged)
	ReasonNothingToStage        = fixed(CodeNothingToStage)
	ReasonStageStatusIncomplete = fixed(CodeStageStatusIncomplete)
	ReasonStageFailed           = fixed(CodeStageFailed)
	ReasonUnstageFailed         = fixed(CodeUnstageFailed)
)

// oneCleanFilter is how the sentence of the clean filter says a single file; for more it says `<n> files have`.
const oneCleanFilter = "This file has"

// cleanFilterSubject writes the subject of the clean-filter sentence for n files.
func cleanFilterSubject(n int) string {
	if n <= 1 {
		return oneCleanFilter
	}
	return strconv.Itoa(n) + " files have"
}

// isCleanFilterSubject reports whether s is a subject cleanFilterSubject writes.
func isCleanFilterSubject(s string) bool {
	if s == oneCleanFilter {
		return true
	}
	n, ok := strings.CutSuffix(s, " files have")
	v, err := strconv.Atoi(n)
	return ok && err == nil && v >= 2 && cleanFilterSubject(v) == s
}

// StageCleanFilter is the refusal of a stage of files the repository's own clean filter would run on: `This file has
// a clean filter defined by the repository: staging would run it`, or `3 files have ...`. The audit refuses every
// write in such a repository; this is the sentence it is sharpened into when a file asked for goes through the
// filter (Q1 b). The names are not in it: the count is the repository's own fact, and the list is the Changes level.
func StageCleanFilter(paths []string) Refusal {
	return build(CodeStageCleanFilter, cleanFilterSubject(len(paths)))
}

// StageIgnored is the refusal of a stage git refused because the file is ignored: `a.log is ignored: DevDesk never
// forces it in`. The name is the repository's own text, shown by its end.
func StageIgnored(path string) Refusal { return cutFileSentence(CodeStageIgnored, path) }

// StageLineEndings is the refusal of a stage `core.safecrlf` refused: nothing was staged.
func StageLineEndings(path string) Refusal { return cutFileSentence(CodeStageLineEndings, path) }

// StagePathTooLong is the failure of a stage git could not do for a path no file system of this machine can hold.
func StagePathTooLong(path string) Refusal { return cutFileSentence(CodeStagePathTooLong, path) }

// fitNames writes a sentence that holds names of the repository, each made drawable, masked and shown by its end,
// sharing what the 80 cells of the footer leave once the words are counted. format has one %s per name.
func fitNames(format string, names ...string) string {
	rest := ansi.StringWidth(strings.ReplaceAll(format, "%s", ""))
	cells := max(8, min(maxSubjectCells, (maxFooterCells-rest)/len(names)))
	args := make([]any, len(names))
	for i, n := range names {
		args[i] = fileSubject(n, cells)
	}
	return fmt.Sprintf(format, args...)
}

// StagedSentence says what a stage did: `Staged src/a.go`, `Staged the deletion of gone.txt`, `Staged d/ (folder)`.
func StagedSentence(r StageRow) string {
	switch {
	case strings.HasSuffix(r.File.Path, "/"):
		return fitNames("Staged %s (folder)", r.File.Path)
	case r.Area == AreaUnstaged && r.File.Worktree == 'D':
		return fitNames("Staged the deletion of %s", r.File.Path)
	}
	return fitNames("Staged %s", r.File.Path)
}

// UnstagedSentence says what an unstage did: `Unstaged src/a.go`, `Unstaged the rename of old.txt to new.txt`.
func UnstagedSentence(r StageRow) string {
	if r.Area == AreaStaged && r.File.Index == 'R' && r.File.From != "" {
		return fitNames("Unstaged the rename of %s to %s", r.File.From, r.File.Path)
	}
	return fitNames("Unstaged %s", r.File.Path)
}

// StatusUnreadableNote says the status leaves out folders git could not open (DEVDESK-1067): `Not every change is
// listed: git could not read sub/deep/` for one, `... could not read 3 folders` for more. The path is the repository's
// own text, made drawable and shown by its end so that the line fits the footer. Empty when total is zero.
func StatusUnreadableNote(paths []string, total int) string {
	switch {
	case total <= 0:
		return ""
	case total == 1 && len(paths) == 1:
		return fitNames("Not every change is listed: git could not read %s", paths[0])
	case total == 1:
		return "Not every change is listed: git could not read a folder"
	}
	return "Not every change is listed: git could not read " + strconv.Itoa(total) + " folders"
}

// StagedAllSentence says what a "stage all" did: `Staged 12 files`.
func StagedAllSentence(n int) string { return "Staged " + filesCount(n) }

// StagedEmbeddedSentence is the Warn of a stage git made as an embedded repository: the folder is one entry, a
// gitlink, and none of its files is in the index.
func StagedEmbeddedSentence(path string) string {
	return fitNames("Staged %s as an embedded repository, not as its files", path)
}

// StagedLineEndingsSentence is the Warn of a stage git did and said it will convert the line endings of
// (`core.autocrlf`): toCRLF says LF becomes CRLF, otherwise CRLF becomes LF.
func StagedLineEndingsSentence(path string, toCRLF bool) string {
	if toCRLF {
		return fitNames("Staged %s — git will replace LF with CRLF in it", path)
	}
	return fitNames("Staged %s — git will replace CRLF with LF in it", path)
}

// StagedAllLineEndingsSentence is the Warn of a "stage all" that git said it converted line endings in (`core.autocrlf`):
// how many of the files, never which (a lot names none), `Staged 12 files — git will convert line endings in 2 of them`.
// No count of converted files is the plain sentence of the lot.
func StagedAllLineEndingsSentence(total, converted int) string {
	switch {
	case converted <= 0:
		return StagedAllSentence(total)
	case total == 1:
		return StagedAllSentence(total) + " — git will convert its line endings"
	case converted >= total:
		return StagedAllSentence(total) + " — git will convert line endings in all of them"
	}
	return StagedAllSentence(total) + " — git will convert line endings in " + strconv.Itoa(converted) + " of them"
}
