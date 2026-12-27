package gitgraph

import (
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/logredact"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// What the registry says about switching to a local branch (GG-26a), and the one decision of the view
// that is pure: which changed files of the work tree a switch could overwrite.

// maxBranchPathCells bounds the place of a work tree in a sentence: its end is what tells two apart.
const (
	maxBranchPathCells      = 36
	maxElsewhereBranchCells = 22
)

// homeDir is the home folder a path is written relative to; a seam, so a test fixes it.
var homeDir = func() string {
	h, _ := os.UserHomeDir()
	return h
}

// pathSubject makes the path of a work tree a repository gave drawable and short: escape sequences and
// control characters replaced, the credentials of anything that reads as a URL masked (the order of
// subject: masking after the text is printable, before it is cut), the home folder written `~`, and what
// does not fit cut from its front.
func pathSubject(path string) string {
	p := logredact.URLs(components.Printable(path))
	if h := components.Printable(homeDir()); h != "" && h != "/" {
		switch {
		case p == h:
			p = "~"
		case strings.HasPrefix(p, h+"/"):
			p = "~" + p[len(h):]
		}
	}
	return endCells(p, maxBranchPathCells)
}

// BranchElsewhere is the refusal of an action on a branch that another worktree has checked out, naming
// where: "feature/x is checked out at ~/work/feature-x". The path is the one `for-each-ref` gave
// (`%(worktreepath)`), raw, and is made a path subject here.
func BranchElsewhere(branch, path string) Refusal {
	return build(CodeBranchElsewhere, ansi.Truncate(subject(branch), maxElsewhereBranchCells, "…"), pathSubject(path))
}

// AlreadyOn is the refusal of a switch to the branch that is checked out.
func AlreadyOn(branch string) Refusal { return build(CodeAlreadyOn, subject(branch)) }

// ReasonBranchNotFound is a switch to a branch that is no longer there: the list shown is out of date.
var ReasonBranchNotFound = fixed(CodeBranchNotFound)

// ReasonBranchNameUnsafe is a switch to a name the executor cannot take literally (`HEAD`, `-`, a name
// git would rewrite): it is done in a terminal.
var ReasonBranchNameUnsafe = fixed(CodeBranchNameUnsafe)

// ReasonSwitchPartialClone is a switch in a partial clone: the files of the other branch may be on the
// remote, and a view that never downloads would leave the work tree half written.
var ReasonSwitchPartialClone = fixed(CodeSwitchPartialClone)

// operationPhrases are the closed words a sentence about an unfinished operation may hold, one per
// operation gitlock detects.
var operationPhrases = []string{"A merge", "A rebase", "A cherry-pick", "A revert", "An am session", "A cherry-pick or revert"}

var operationPhrase = map[gitlock.Operation]string{
	gitlock.OpMerge: "A merge", gitlock.OpRebase: "A rebase", gitlock.OpCherryPick: "A cherry-pick",
	gitlock.OpRevert: "A revert", gitlock.OpAm: "An am session", gitlock.OpSequence: "A cherry-pick or revert",
}

// OperationInProgress is the refusal of a switch in the middle of a merge, a rebase, a cherry-pick, a
// revert or an am session: "A merge is in progress: finish or abort it in a terminal".
func OperationInProgress(op gitlock.Operation) Refusal {
	phrase, ok := operationPhrase[op]
	if !ok {
		panic("gitgraph: " + string(op) + " is not an operation a switch is refused for")
	}
	return build(CodeOperationInProgress, phrase)
}

// ConflictsUnresolved is the refusal of a switch while the index holds unmerged entries: they are what
// the user has to resolve first.
func ConflictsUnresolved(paths []string, total int) Refusal {
	return build(CodeConflictsUnresolved, subject(fileList(paths, total)))
}

// SwitchOverwrite is the refusal of a switch that would overwrite a changed file: the branch it was
// asked for and the changed files the two branches differ on, in the order the status gave them. Each
// name is made drawable and cut from its front, three at most, and the count of the rest is always said.
func SwitchOverwrite(branch string, paths []string, total int) Refusal {
	return build(CodeSwitchOverwrite, subject(branch), subject(fileList(paths, total)))
}

// SwitchUnchecked is the refusal of a switch whose changed files could not all be compared with the other
// branch: a status or a list of differences cut at its cap. Nothing is said of any file.
func SwitchUnchecked(branch string) Refusal { return build(CodeSwitchUnchecked, subject(branch)) }

// SwitchUnreadable is the refusal of a switch whose status misses folders git could not open, or whose warnings were
// cut short (DEVDESK-1067): a changed file in them cannot be compared with the other branch. No folder is named.
func SwitchUnreadable(branch string) Refusal { return build(CodeSwitchUnreadable, subject(branch)) }

// SwitchSubmodule is the refusal of a switch that would replace a submodule whose work tree holds files: the
// files of a submodule are no part of the status of the repository that holds it, so they cannot be told from
// nothing, and the switch deletes them. The paths are the submodule's, in the order git listed them.
func SwitchSubmodule(branch string, paths []string, total int) Refusal {
	return build(CodeSwitchSubmodule, subject(branch), subject(fileList(paths, total)))
}

// SwitchIgnored is the refusal of a switch that would overwrite an ignored file of the work tree: the other branch
// tracks a file where the work tree holds one the ignore files hide, and git would replace it with no word of it
// (it refuses only when told to, and the view tells it to: this is the same refusal said before git is asked). The
// files are the work tree's, in the order git listed them, each made drawable and cut from its front, three at most,
// the count of the rest always said.
func SwitchIgnored(branch string, paths []string, total int) Refusal {
	return build(CodeSwitchIgnored, subject(branch), subject(fileList(paths, total)))
}

// SwitchFilter is the refusal of a switch whose files the attributes of the branch route to a filter driver of the
// machine other than Git LFS (`filter=crypt`): the program is the user's own and would run on files nobody looked at.
func SwitchFilter(branch string) Refusal { return build(CodeSwitchFilter, subject(branch)) }

// SwitchAttributes is the refusal of a switch that changes attribute files while the work tree holds one that no
// commit and no index tracks, in a folder the switch writes in: git reads the attributes of the new index first and
// the work tree's for what the index lacks, so a macro defined in one of them and used by the other makes a file
// go through a driver neither the work tree's attributes nor the commit's say alone.
func SwitchAttributes(branch string) Refusal { return build(CodeSwitchAttributes, subject(branch)) }

// SwitchLFSConfig is the refusal of a switch that changes `.gitattributes` or `.lfsconfig` in a repository whose
// configuration declares the `lfs` filter: the attributes and the server of the branch it goes to are not the
// ones the check read, so what the user's own smudge program would do is not known.
func SwitchLFSConfig(branch string) Refusal { return build(CodeSwitchLFSConfig, subject(branch)) }

// SwitchIncomplete is the failure of a switch git began and did not finish, with where HEAD is now: a
// branch name, or a few words when HEAD is detached or could not be read. It is the one sentence of a
// failure of git that names no word of git's.
func SwitchIncomplete(head string) Refusal { return build(CodeSwitchIncomplete, subject(head)) }

// maxFooterCells is the width of the footer the sentences of a switch cut short are written to fit: a line is cut from
// its end, so the fact a sentence states stays whole and the name in it is what gives way.
const maxFooterCells = 80

// whatFile is what a sentence names when git did not say which file.
const whatFile = "a file"

// fileSubject makes a file name of the switch drawable, masks the credentials of anything that reads as a URL, then
// keeps its end, which is what tells two files apart (the order of subject: masking after the text is printable,
// before it is cut). Nothing of the name leaves a sentence git's own words are not in. An empty name is `a file`, and
// so is one that holds the separator of the sentences (`: `): a file called `a: it is in use by another process` would
// otherwise read as the proof the sentence ends in.
func fileSubject(path string, cells int) string {
	if path == "" {
		return whatFile
	}
	drawable := logredact.URLs(components.Printable(path))
	if strings.Contains(drawable, ": ") {
		return whatFile
	}
	return endCells(drawable, cells)
}

// nameCells is how many cells the name in a sentence of this format may take so that the line fits the footer.
func nameCells(format string) int {
	return min(maxSubjectCells, maxFooterCells-ansi.StringWidth(strings.Replace(format, "%s", "", 1)))
}

// cutFileSentence builds the sentence of a code that has one file name in it.
func cutFileSentence(code Code, path string) Refusal {
	e, ok := Lookup(code)
	if !ok {
		panic("gitgraph: " + string(code) + " is not in the registry")
	}
	return e.refusal(fileSubject(path, nameCells(e.Format)))
}

// SwitchFileInUse is the failure of a switch that could not write a file because another program holds it open:
// `Cannot update a.txt: it is in use by another process`. It is said only for a cause that was proved (a probe of
// the file), never from git's text, which says the same for a permission and a lock; path is a file the switch
// writes, or empty.
func SwitchFileInUse(path string) Refusal { return cutFileSentence(CodeSwitchFileInUse, path) }

// SwitchPathTooLong is the failure of a switch that could not write a path the file system of this machine cannot
// hold: `Cannot update deep/x.txt: its path is too long for this system`. path is a file the switch writes, or the
// folder git could not create on the way to one, or empty.
func SwitchPathTooLong(path string) Refusal { return cutFileSentence(CodeSwitchPathTooLong, path) }

// SwitchFileFailed is the failure of a switch that could not write a file for a cause nothing proved:
// `Cannot update a.txt`. Git's words are in the log only.
func SwitchFileFailed(path string) Refusal { return cutFileSentence(CodeSwitchFileFailed, path) }

// filesCount writes a count of files with its grammar: `1 file`, `2 files`.
func filesCount(n int) string {
	if n == 1 {
		return "1 file"
	}
	return strconv.Itoa(n) + " files"
}

// isFileCount reports whether s is a count of files as filesCount writes it, one at least.
func isFileCount(s string) bool {
	n, ok := strings.CutSuffix(s, " files")
	if !ok {
		n, ok = strings.CutSuffix(s, " file")
	}
	v, err := strconv.Atoi(n)
	return ok && err == nil && v >= 1 && filesCount(v) == s
}

// headCells is how many cells the place of HEAD may take in a sentence of the state a switch left, once the words
// around it are counted.
func headCells(format, tail string) int {
	rest := strings.Replace(format, "%s", "", 1)
	rest = strings.Replace(rest, "%s", tail, 1)
	return max(8, min(maxSubjectCells, maxFooterCells-ansi.StringWidth(rest)))
}

// SwitchPartial is the state a switch left when git moved HEAD and left files of the other branch in the work tree:
// `Switch did not complete: HEAD is on feat, 2 files not updated`. head is a branch name or one of the words of
// SwitchIncomplete, and n at least 1: a count is never guessed, so a state with no file not updated is
// SwitchUnchanged and one whose count is not known is SwitchIncomplete.
func SwitchPartial(head string, n int) Refusal {
	if n < 1 {
		panic("gitgraph: a switch with " + strconv.Itoa(n) + " files not updated is not a partial switch")
	}
	e, _ := Lookup(CodeSwitchPartial)
	count := filesCount(n)
	return e.refusal(ansi.Truncate(subject(head), headCells(e.Format, count), "…"), count)
}

// SwitchUnchanged is the failure of a switch whose HEAD stayed on the branch it started from and that changed no
// file: `Switch did not complete: HEAD is on main, no file was changed`.
func SwitchUnchanged(head string) Refusal {
	e, _ := Lookup(CodeSwitchUnchanged)
	return e.refusal(ansi.Truncate(subject(head), headCells(e.Format, ""), "…"))
}

// parseSwitchPartial finds the place of HEAD and the count in the sentence of SwitchPartial, reading the count from
// the end: a branch may be called like the words around it, and the lazy reading of a format would take its first
// comma for the end of the name.
func parseSwitchPartial(text string) ([]string, bool) {
	rest, ok := strings.CutPrefix(text, "Switch did not complete: HEAD is on ")
	if !ok {
		return nil, false
	}
	rest, ok = strings.CutSuffix(rest, " not updated")
	if !ok {
		return nil, false
	}
	i := strings.LastIndex(rest, ", ")
	if i <= 0 || !isFileCount(rest[i+2:]) {
		return nil, false
	}
	return []string{rest[:i], rest[i+2:]}, true
}

// The words SwitchIncomplete says where HEAD is when no branch name can.
const (
	HeadDetachedCommit = "a detached commit"
	HeadUnknown        = "an unknown branch"
)

// SwitchOverlap says which of the changed files of a work tree the switch to another branch could
// overwrite: the ones a branch differs on, which are the files a switch writes. changed is the status
// (every kind of record: modified, staged, renamed, in conflict, untracked), differing the paths that
// differ between the commit HEAD is on and the tip of the branch (gitread.ReadPathsChangedBetween). A
// changed path overlaps a differing one when they are the same, when the differing one is under the
// changed one (an untracked directory the other branch has a file in) or the changed one is under the
// differing one (a file here where the other branch has a directory, or the other way round). A renamed
// file counts at both its names. The answer holds each changed path once, in the order of the status, as
// the status wrote it (a directory with its trailing slash).
//
// It is stricter than git: a staged file that is equal on both branches is a hit here, and git would let
// it through. A refusal is a false alarm and never a loss.
func SwitchOverlap(changed []gitread.StatusFile, differing []string) []string {
	if len(differing) == 0 || len(changed) == 0 {
		return nil
	}
	exact := make(map[string]bool, len(differing))
	dirs := map[string]bool{}
	for _, d := range differing {
		d = strings.TrimSuffix(d, "/")
		exact[d] = true
		for i := len(d) - 1; i > 0; i-- {
			if d[i] == '/' {
				dirs[d[:i]] = true
			}
		}
	}
	overlaps := func(p string) bool {
		p = strings.TrimSuffix(p, "/")
		if p == "" {
			return false
		}
		if exact[p] || dirs[p] {
			return true
		}
		for i := len(p) - 1; i > 0; i-- {
			if p[i] == '/' && exact[p[:i]] {
				return true
			}
		}
		return false
	}
	var hit []string
	seen := map[string]bool{}
	for _, f := range changed {
		if seen[f.Path] {
			continue
		}
		if overlaps(f.Path) || (f.From != "" && overlaps(f.From)) {
			seen[f.Path] = true
			hit = append(hit, f.Path)
		}
	}
	return hit
}

// IgnoredOverwrite says which ignored files of the work tree a switch would overwrite: the ones at a path the other
// branch tracks and the current commit does not (added), which git replaces with no word when the file is ignored.
// ignored is what `ls-files --others --ignored --directory` lists: files, and directories whose every file is ignored
// as one entry with a trailing slash. A file overlaps an added path when they are the same, when the branch has a
// directory where the ignored file is (the file is the added path's parent) or a file where the ignored file's folder
// is (an added path above it). A collapsed directory overlaps an added path that is the directory itself, or above
// it; when an added path is under it, whether an ignored file is at that path is not told by the entry, and the
// directory is returned in descend for a second, narrower listing. The hits are the ignored entries as git wrote them,
// once each, in the order of the listing.
func IgnoredOverwrite(ignored, added []string) (hit, descend []string) {
	if len(ignored) == 0 || len(added) == 0 {
		return nil, nil
	}
	addedSet := make(map[string]bool, len(added))
	parents := map[string]bool{}
	for _, a := range added {
		a = strings.TrimSuffix(a, "/")
		addedSet[a] = true
		for i := len(a) - 1; i > 0; i-- {
			if a[i] == '/' {
				parents[a[:i]] = true
			}
		}
	}
	underAdded := func(p string) bool {
		for i := len(p) - 1; i > 0; i-- {
			if p[i] == '/' && addedSet[p[:i]] {
				return true
			}
		}
		return false
	}
	seen := map[string]bool{}
	for _, e := range ignored {
		if seen[e] {
			continue
		}
		seen[e] = true
		p, isDir := strings.CutSuffix(e, "/")
		if p == "" {
			continue
		}
		switch {
		case addedSet[p] || underAdded(p):
			hit = append(hit, e)
		case !isDir && parents[p]:
			hit = append(hit, e) // an ignored file where the branch has a directory
		case isDir && parents[p]:
			descend = append(descend, e)
		}
	}
	return hit, descend
}

// FileList writes the changed files a sentence of the view names, as the refusals do (three at most, each
// cut from its front, the count of the rest always said): the confirmation of a switch says which local
// changes go with the user in the same words the refusal of one says which would be overwritten.
func FileList(paths []string, total int) string { return fileList(paths, total) }

// ElsewhereUnknown stands for the place of a work tree when only git's own refusal said the branch is
// checked out in another one: git's text names a path, and a path from git's text is never shown.
const ElsewhereUnknown = "another worktree"
